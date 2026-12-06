// Package ash implements the EmberZNet ASH v2 UART link layer (UG101) as
// used by EZSP NCPs: framing, byte stuffing, data randomization, CRC,
// ACK/NAK, retransmission and reset.
package ash

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	flag   = 0x7E
	esc    = 0x7D
	xon    = 0x11
	xoff   = 0x13
	sub    = 0x18
	cancel = 0x1A

	ctlRST    = 0xC0
	ctlRSTACK = 0xC1
	ctlERROR  = 0xC2

	ackTimeout = 800 * time.Millisecond
	maxRetries = 5
)

// ErrReset is returned when the NCP reset (RSTACK/ERROR) or the link failed;
// the caller must re-run its EZSP startup sequence.
var ErrReset = errors.New("ash: NCP reset or link failure")

// CRC16 is CRC-CCITT (poly 0x1021, init 0xFFFF), as ASH uses it.
func CRC16(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// Randomize XORs data with the ASH pseudo-random sequence (seed 0x42).
func Randomize(data []byte) []byte {
	out := make([]byte, len(data))
	r := byte(0x42)
	for i, b := range data {
		out[i] = b ^ r
		if r&1 != 0 {
			r = r>>1 ^ 0xB8
		} else {
			r >>= 1
		}
	}
	return out
}

// Encode builds a complete on-wire frame (stuffed, CRC, flag) from control+body.
func Encode(ctlAndBody []byte) []byte {
	c := CRC16(ctlAndBody)
	raw := append(append([]byte{}, ctlAndBody...), byte(c>>8), byte(c))
	out := make([]byte, 0, len(raw)*2+1)
	for _, b := range raw {
		switch b {
		case flag, esc, xon, xoff, sub, cancel:
			out = append(out, esc, b^0x20)
		default:
			out = append(out, b)
		}
	}
	return append(out, flag)
}

// Link is one ASH session over a byte stream (normally the NCP tty).
type Link struct {
	rw  io.ReadWriter
	log func(string, ...any)

	mu      sync.Mutex // serializes Send
	wmu     sync.Mutex // serializes raw writes
	frmTx   byte       // next frame number we send
	ackRx   byte       // next frame number we expect from the NCP
	acked   chan byte  // ackNum values received (ACK, NAK has bit 0x80 set here)
	data    chan []byte
	resets  chan struct{}
	rstack  chan byte // set by Reset while it waits for RSTACK
	closed  chan struct{}
	readErr error
}

// New starts the reader. Data frames (de-randomized EZSP payloads) arrive on Data().
func New(rw io.ReadWriter, logf func(string, ...any)) *Link {
	l := &Link{rw: rw, log: logf, acked: make(chan byte, 16), data: make(chan []byte, 64),
		resets: make(chan struct{}, 4), closed: make(chan struct{})}
	go l.reader()
	return l
}

func (l *Link) Data() <-chan []byte     { return l.data }
func (l *Link) Resets() <-chan struct{} { return l.resets }
func (l *Link) Closed() <-chan struct{} { return l.closed }
func (l *Link) write(b []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	_, err := l.rw.Write(b)
	return err
}
func (l *Link) sendAck() error { return l.write(Encode([]byte{0x80 | l.ackRx})) }
func (l *Link) sendNak() error { return l.write(Encode([]byte{0xA0 | l.ackRx})) }

// Reset sends RST and waits for RSTACK. Returns the NCP's reset code.
func (l *Link) Reset(timeout time.Duration) (byte, error) {
	for {
		select {
		case <-l.resets: // drain stale notifications
			continue
		default:
		}
		break
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rstack = make(chan byte, 1)
	if err := l.write(append([]byte{cancel}, Encode([]byte{ctlRST})...)); err != nil {
		return 0, err
	}
	select {
	case code := <-l.rstack:
		l.frmTx, l.ackRx = 0, 0
		for len(l.acked) > 0 {
			<-l.acked
		}
		return code, nil
	case <-time.After(timeout):
		return 0, fmt.Errorf("ash: no RSTACK within %v", timeout)
	case <-l.closed:
		return 0, l.readErr
	}
}

// Send transmits one EZSP payload as a DATA frame and waits for it to be ACKed.
func (l *Link) Send(payload []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.frmTx
	l.frmTx = (l.frmTx + 1) & 7
	rand := Randomize(payload)
	for try := 0; try <= maxRetries; try++ {
		ctl := n<<4 | l.ackRx
		if try > 0 {
			ctl |= 0x08 // reTx
		}
		if err := l.write(Encode(append([]byte{ctl}, rand...))); err != nil {
			return err
		}
		deadline := time.After(ackTimeout)
	wait:
		for {
			select {
			case a := <-l.acked:
				if a&0x80 != 0 { // NAK
					break wait
				}
				if (a-n-1)&7 < 4 { // ackNum has moved past n
					return nil
				}
			case <-deadline:
				break wait
			case <-l.closed:
				return l.readErr
			}
		}
	}
	l.resets <- struct{}{}
	return ErrReset
}

func (l *Link) reader() {
	defer close(l.closed)
	buf := make([]byte, 256)
	var frame []byte
	escaped, discard := false, false
	for {
		n, err := l.rw.Read(buf)
		if err != nil {
			l.readErr = err
			return
		}
		for _, b := range buf[:n] {
			switch b {
			case cancel:
				frame, escaped, discard = frame[:0], false, false
			case sub:
				discard = true
			case xon, xoff:
			case flag:
				if !discard && len(frame) >= 3 {
					l.handle(frame)
				}
				frame, escaped, discard = frame[:0], false, false
			case esc:
				escaped = true
			default:
				if escaped {
					b ^= 0x20
					escaped = false
				}
				frame = append(frame, b)
			}
		}
	}
}

func (l *Link) handle(f []byte) {
	body := f[:len(f)-2]
	if CRC16(body) != uint16(f[len(f)-2])<<8|uint16(f[len(f)-1]) {
		l.log("ash: bad CRC, NAK")
		l.sendNak()
		return
	}
	ctl := body[0]
	switch {
	case ctl&0x80 == 0: // DATA
		frm, ack := ctl>>4&7, ctl&7
		l.pushAck(ack)
		if frm != l.ackRx {
			if ctl&0x08 != 0 && frm == (l.ackRx-1)&7 { // duplicate retransmission
				l.sendAck()
			} else {
				l.sendNak()
			}
			return
		}
		l.ackRx = (l.ackRx + 1) & 7
		l.sendAck()
		select {
		case l.data <- Randomize(body[1:]):
		default:
			l.log("ash: data queue full, dropping frame")
		}
	case ctl&0xE0 == 0x80: // ACK
		l.pushAck(ctl & 7)
	case ctl&0xE0 == 0xA0: // NAK
		l.pushAck(0x80 | ctl&7)
	case ctl == ctlRSTACK:
		if len(body) >= 3 && l.rstack != nil {
			select {
			case l.rstack <- body[2]:
			default:
			}
		}
		select {
		case l.resets <- struct{}{}:
		default:
		}
	case ctl == ctlERROR:
		code := byte(0)
		if len(body) >= 3 {
			code = body[2]
		}
		l.log("ash: NCP ERROR frame, code 0x%02x", code)
		select {
		case l.resets <- struct{}{}:
		default:
		}
	}
}

func (l *Link) pushAck(a byte) {
	select {
	case l.acked <- a:
	default:
	}
}
