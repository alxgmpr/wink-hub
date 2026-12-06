package hci

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// ATT opcodes (Core spec Vol 3 Part F).
const (
	attErrorRsp         = 0x01
	attMTUReq           = 0x02
	attMTURsp           = 0x03
	attFindInfoReq      = 0x04
	attFindInfoRsp      = 0x05
	attReadByTypeReq    = 0x08
	attReadByTypeRsp    = 0x09
	attReadReq          = 0x0A
	attReadRsp          = 0x0B
	attReadBlobReq      = 0x0C
	attReadBlobRsp      = 0x0D
	attReadByGroupReq   = 0x10
	attReadByGroupRsp   = 0x11
	attWriteReq         = 0x12
	attWriteRsp         = 0x13
	attNotify           = 0x1B
	attIndicate         = 0x1D
	attConfirm          = 0x1E
	attWriteCmd         = 0x52
	attErrAttrNotFound  = 0x0A
	attErrReqNotSupp    = 0x06
	attErrAttrNotLong   = 0x0B
	attErrInvalidOffset = 0x07
	uuidPrimaryService  = 0x2800
	uuidCharacteristic  = 0x2803
	attTimeout          = 30 * time.Second
	ClientMTU           = 247
	GATTErrTimeout      = 0x85 // ESP-IDF ESP_GATT_ERROR, used for timeouts and link loss
	GATTErrNotConnected = 0x85
	GATTErrValueTooLong = 0x0D // ATT Invalid Attribute Value Length
)

// ATTError is an ATT Error Response from the peer.
type ATTError struct {
	Op     byte
	Handle uint16
	Code   byte
}

func (e *ATTError) Error() string {
	return fmt.Sprintf("att: opcode 0x%02x handle 0x%04x: error 0x%02x", e.Op, e.Handle, e.Code)
}

// ErrDisconnected is returned for requests on a link that has gone away.
var ErrDisconnected = errors.New("att: disconnected")

// UUID is a 128-bit UUID as (high 64 bits, low 64 bits), the form the
// ESPHome API carries.
type UUID [2]uint64

// 0000xxxx-0000-1000-8000-00805F9B34FB
func uuid16(v uint16) UUID { return UUID{uint64(v)<<32 | 0x00001000, 0x800000805F9B34FB} }

// uuidLE decodes a 2- or 16-byte little-endian UUID.
func uuidLE(b []byte) UUID {
	if len(b) == 2 {
		return uuid16(binary.LittleEndian.Uint16(b))
	}
	return UUID{binary.LittleEndian.Uint64(b[8:]), binary.LittleEndian.Uint64(b[:8])}
}

type Descriptor struct {
	UUID   UUID
	Handle uint16
}

type Characteristic struct {
	UUID        UUID
	Handle      uint16 // value handle
	Props       uint8
	Descriptors []Descriptor
}

type Service struct {
	UUID            UUID
	Handle, End     uint16
	Characteristics []Characteristic
}

// ATT is a GATT client on one LE link. Requests are serialized (ATT allows one
// outstanding request); notifications and indications go to Notify.
type ATT struct {
	tr     io.ReadWriteCloser // one ATT PDU per Read/Write (an L2CAP SEQPACKET socket)
	MTU    int
	Notify func(handle uint16, data []byte)

	reqMu  sync.Mutex
	wmu    sync.Mutex
	rsp    chan []byte
	done   chan struct{}
	err    error
	closeO sync.Once
}

func newATT(tr io.ReadWriteCloser) *ATT {
	return &ATT{tr: tr, MTU: 23, rsp: make(chan []byte, 1), done: make(chan struct{})}
}

// Done is closed when the link is lost or closed; Err then says why.
func (a *ATT) Done() <-chan struct{} { return a.done }
func (a *ATT) Err() error            { return a.err }

func (a *ATT) Close() error {
	a.fail(ErrDisconnected)
	return nil
}

func (a *ATT) fail(err error) {
	a.closeO.Do(func() {
		a.err = err
		a.tr.Close()
		close(a.done)
	})
}

func (a *ATT) send(p []byte) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	_, err := a.tr.Write(p)
	return err
}

// run reads PDUs until the link fails.
func (a *ATT) run() {
	buf := make([]byte, 1024)
	for {
		n, err := a.tr.Read(buf)
		if err != nil || n == 0 {
			if err == nil {
				err = io.EOF
			}
			a.fail(err)
			return
		}
		p := append([]byte(nil), buf[:n]...)
		switch op := p[0]; {
		case op == attNotify || op == attIndicate:
			if op == attIndicate {
				a.send([]byte{attConfirm})
			}
			if len(p) >= 3 && a.Notify != nil {
				a.Notify(binary.LittleEndian.Uint16(p[1:]), p[3:])
			}
		case op == attMTUReq:
			// The peer's own client asks; we have no server, but MTU is link-wide.
			a.send([]byte{attMTURsp, ClientMTU & 0xff, ClientMTU >> 8})
		case op == attErrorRsp || op&1 == 1 && op != attWriteCmd:
			select {
			case a.rsp <- p:
			default:
			}
		case op&0x40 == 0 && op != attConfirm:
			// A request from the peer's client: there is no local GATT server.
			if len(p) >= 3 {
				a.send([]byte{attErrorRsp, op, p[1], p[2], attErrReqNotSupp})
			} else {
				a.send([]byte{attErrorRsp, op, 0, 0, attErrReqNotSupp})
			}
		}
	}
}

// request sends one request and waits for its response (or Error Response).
func (a *ATT) request(req []byte, want byte) ([]byte, error) {
	a.reqMu.Lock()
	defer a.reqMu.Unlock()
	select {
	case <-a.rsp: // stale
	default:
	}
	if err := a.send(req); err != nil {
		a.fail(err)
		return nil, ErrDisconnected
	}
	t := time.NewTimer(attTimeout)
	defer t.Stop()
	for {
		select {
		case p := <-a.rsp:
			if p[0] == attErrorRsp && len(p) >= 5 && p[1] == req[0] {
				return nil, &ATTError{Op: p[1], Handle: binary.LittleEndian.Uint16(p[2:]), Code: p[4]}
			}
			if p[0] == want {
				return p[1:], nil
			}
		case <-a.done:
			return nil, ErrDisconnected
		case <-t.C:
			// An ATT transaction timeout ends the bearer (spec).
			a.fail(errors.New("att: request timeout"))
			return nil, ErrDisconnected
		}
	}
}

func notFound(err error) bool {
	var e *ATTError
	return errors.As(err, &e) && e.Code == attErrAttrNotFound
}

// ExchangeMTU negotiates the ATT MTU.
func (a *ATT) ExchangeMTU() error {
	p, err := a.request([]byte{attMTUReq, ClientMTU & 0xff, ClientMTU >> 8}, attMTURsp)
	var ae *ATTError
	if errors.As(err, &ae) {
		return nil // stays 23
	}
	if err != nil {
		return err
	}
	if len(p) >= 2 {
		if m := int(binary.LittleEndian.Uint16(p)); m >= 23 {
			a.MTU = min(m, ClientMTU)
		}
	}
	return nil
}

func le16(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }

// Discover returns all primary services with their characteristics and descriptors.
func (a *ATT) Discover() ([]Service, error) {
	var svcs []Service
	for start := uint16(1); start != 0; {
		req := append([]byte{attReadByGroupReq}, le16(start)...)
		req = append(req, 0xff, 0xff)
		req = append(req, le16(uuidPrimaryService)...)
		p, err := a.request(req, attReadByGroupRsp)
		if notFound(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(p) < 1 || p[0] < 6 {
			return nil, errors.New("att: bad read-by-group response")
		}
		l := int(p[0])
		next := start
		for d := p[1:]; len(d) >= l; d = d[l:] {
			s := Service{Handle: binary.LittleEndian.Uint16(d), End: binary.LittleEndian.Uint16(d[2:]), UUID: uuidLE(d[4:l])}
			svcs = append(svcs, s)
			next = s.End
		}
		if next < start || next == 0xffff {
			break
		}
		start = next + 1
	}
	for i := range svcs {
		if err := a.discoverChars(&svcs[i]); err != nil {
			return nil, err
		}
	}
	return svcs, nil
}

func (a *ATT) discoverChars(s *Service) error {
	type decl struct {
		handle uint16
		c      Characteristic
	}
	var decls []decl
	for start := s.Handle; start <= s.End && start != 0; {
		req := append([]byte{attReadByTypeReq}, le16(start)...)
		req = append(req, le16(s.End)...)
		req = append(req, le16(uuidCharacteristic)...)
		p, err := a.request(req, attReadByTypeRsp)
		if notFound(err) {
			break
		}
		if err != nil {
			return err
		}
		if len(p) < 1 || p[0] < 7 {
			return errors.New("att: bad read-by-type response")
		}
		l := int(p[0])
		last := start
		for d := p[1:]; len(d) >= l; d = d[l:] {
			h := binary.LittleEndian.Uint16(d)
			decls = append(decls, decl{h, Characteristic{Props: d[2], Handle: binary.LittleEndian.Uint16(d[3:]), UUID: uuidLE(d[5:l])}})
			last = h
		}
		if last < start || last == 0xffff {
			break
		}
		start = last + 1
	}
	for i := range decls {
		end := s.End
		if i+1 < len(decls) {
			end = decls[i+1].handle - 1
		}
		c := &decls[i].c
		for start := c.Handle + 1; start <= end && start != 0; {
			req := append([]byte{attFindInfoReq}, le16(start)...)
			req = append(req, le16(end)...)
			p, err := a.request(req, attFindInfoRsp)
			if notFound(err) {
				break
			}
			if err != nil {
				return err
			}
			if len(p) < 1 {
				return errors.New("att: bad find-info response")
			}
			l := 4
			if p[0] == 2 {
				l = 18
			}
			last := start
			for d := p[1:]; len(d) >= l; d = d[l:] {
				h := binary.LittleEndian.Uint16(d)
				c.Descriptors = append(c.Descriptors, Descriptor{Handle: h, UUID: uuidLE(d[2:l])})
				last = h
			}
			if last < start || last == 0xffff {
				break
			}
			start = last + 1
		}
		s.Characteristics = append(s.Characteristics, *c)
	}
	return nil
}

// Read reads a characteristic value or descriptor, following with Read Blob
// while the value fills the PDU.
func (a *ATT) Read(handle uint16) ([]byte, error) {
	v, err := a.request(append([]byte{attReadReq}, le16(handle)...), attReadRsp)
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), v...)
	for len(v) == a.MTU-1 && len(out) < 512 {
		req := append([]byte{attReadBlobReq}, le16(handle)...)
		req = append(req, le16(uint16(len(out)))...)
		v, err = a.request(req, attReadBlobRsp)
		var ae *ATTError
		if errors.As(err, &ae) && (ae.Code == attErrAttrNotLong || ae.Code == attErrInvalidOffset) {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v...)
	}
	return out, nil
}

// Write writes a value, with Write Request (response=true) or Write Command.
func (a *ATT) Write(handle uint16, data []byte, response bool) error {
	if len(data) > a.MTU-3 {
		return &ATTError{Op: attWriteReq, Handle: handle, Code: GATTErrValueTooLong}
	}
	if !response {
		p := append([]byte{attWriteCmd}, le16(handle)...)
		if err := a.send(append(p, data...)); err != nil {
			a.fail(err)
			return ErrDisconnected
		}
		return nil
	}
	p := append([]byte{attWriteReq}, le16(handle)...)
	_, err := a.request(append(p, data...), attWriteRsp)
	return err
}
