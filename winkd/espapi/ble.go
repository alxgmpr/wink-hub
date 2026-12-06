package espapi

import (
	"errors"
	"sync"
	"time"

	"winkhub/winkd/hci"
)

// DialFunc opens a GATT client to an LE address (ESPHome integer form).
type DialFunc func(addr uint64, random bool, timeout time.Duration, cancel <-chan struct{}) (*hci.ATT, error)

const (
	bleSlots          = 3
	bleConnectTimeout = 20 * time.Second

	reqConnect           = 0
	reqDisconnect        = 1
	reqPair              = 2
	reqUnpair            = 3
	reqConnectWithCache  = 4
	reqConnectNoCache    = 5
	reqClearCache        = 6
	errConnectionFailed  = 0x85 // ESP_GATT_ERROR
	errNotConnectedGATT  = 0x85
	errNotSupportedPairs = 0x106 // ESP_ERR_NOT_SUPPORTED
)

type bleConn struct {
	addr   uint64
	owner  *conn
	cancel chan struct{}

	mu     sync.Mutex
	att    *hci.ATT // nil while connecting
	notify map[uint16]bool
	svcs   []hci.Service
}

// connectionsFree builds a BluetoothConnectionsFreeResponse; s.mu held.
func (s *Server) connectionsFree() []byte {
	var m pbuf
	m = m.forceVarint(1, uint64(bleSlots-len(s.ble))).forceVarint(2, bleSlots)
	for a := range s.ble {
		m = m.forceVarint(3, a)
	}
	return m
}

// broadcastFree sends the slot count to subscribed clients; s.mu held.
func (s *Server) broadcastFree() {
	r := s.connectionsFree()
	for c := range s.clients {
		if c.free {
			c.send(msgConnectionsFreeResponse, r)
		}
	}
}

func connResponse(addr uint64, connected bool, mtu int, errCode int) []byte {
	var m pbuf
	return m.forceVarint(1, addr).boolean(2, connected).varint(3, uint64(mtu)).varint(4, uint64(uint32(errCode)))
}

func gattErrCode(err error) int {
	var ae *hci.ATTError
	if errors.As(err, &ae) {
		return int(ae.Code)
	}
	return errNotConnectedGATT
}

func (s *Server) gattError(c *conn, addr uint64, handle uint32, err error) {
	var m pbuf
	c.send(msgBLEGATTError, m.forceVarint(1, addr).varint(2, uint64(handle)).varint(3, uint64(gattErrCode(err))))
}

// dropBLE disconnects every link a departing API client owned.
func (s *Server) dropBLE(c *conn) {
	s.mu.Lock()
	var mine []*bleConn
	for _, b := range s.ble {
		if b.owner == c {
			mine = append(mine, b)
		}
	}
	s.mu.Unlock()
	for _, b := range mine {
		b.close()
	}
}

func (b *bleConn) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-b.cancel:
	default:
		close(b.cancel)
	}
	if b.att != nil {
		b.att.Close()
	}
}

func (s *Server) bleRequest(c *conn, typ int, m pmsg) {
	addr := m.v[1]
	if s.Dial == nil {
		if typ == msgBLEDeviceRequest {
			c.send(msgBLEConnectionResponse, connResponse(addr, false, 0, errConnectionFailed))
		}
		return
	}
	s.mu.Lock()
	b := s.ble[addr]
	s.mu.Unlock()
	if typ == msgBLEDeviceRequest {
		s.deviceRequest(c, b, addr, m)
		return
	}
	handle := uint32(m.v[2])
	var att *hci.ATT
	if b != nil {
		b.mu.Lock()
		att = b.att
		b.mu.Unlock()
	}
	if att == nil {
		s.gattError(c, addr, handle, errors.New("not connected"))
		return
	}
	go func() {
		var r pbuf
		r = r.forceVarint(1, addr)
		switch typ {
		case msgBLEGetServices:
			b.mu.Lock()
			svcs := b.svcs
			b.mu.Unlock()
			if svcs == nil {
				var err error
				if svcs, err = att.Discover(); err != nil {
					s.gattError(c, addr, 0, err)
					return
				}
				b.mu.Lock()
				b.svcs = svcs
				b.mu.Unlock()
			}
			for _, sv := range svcs {
				c.send(msgBLEServices, r.bytes(2, encodeService(sv)))
			}
			c.send(msgBLEServicesDone, r)
		case msgBLERead, msgBLEReadDescriptor:
			v, err := att.Read(uint16(handle))
			if err != nil {
				s.gattError(c, addr, handle, err)
				return
			}
			c.send(msgBLEReadResponse, r.forceVarint(2, uint64(handle)).bytes(3, v))
		case msgBLEWrite:
			resp := m.v[3] != 0
			if err := att.Write(uint16(handle), m.b[4], resp); err != nil {
				s.gattError(c, addr, handle, err)
				return
			}
			if resp {
				c.send(msgBLEWriteResponse, r.forceVarint(2, uint64(handle)))
			}
		case msgBLEWriteDescriptor:
			if err := att.Write(uint16(handle), m.b[3], true); err != nil {
				s.gattError(c, addr, handle, err)
				return
			}
			c.send(msgBLEWriteResponse, r.forceVarint(2, uint64(handle)))
		case msgBLENotify:
			b.mu.Lock()
			b.notify[uint16(handle)] = m.v[3] != 0
			b.mu.Unlock()
			c.send(msgBLENotifyResponse, r.forceVarint(2, uint64(handle)))
		}
	}()
}

func (s *Server) deviceRequest(c *conn, b *bleConn, addr uint64, m pmsg) {
	switch m.v[2] {
	case reqConnect, reqConnectWithCache, reqConnectNoCache:
		if b != nil {
			b.mu.Lock()
			att := b.att
			b.mu.Unlock()
			if att != nil {
				c.send(msgBLEConnectionResponse, connResponse(addr, true, att.MTU, 0))
			}
			return // connecting: the result follows
		}
		s.mu.Lock()
		if len(s.ble) >= bleSlots {
			s.mu.Unlock()
			c.send(msgBLEConnectionResponse, connResponse(addr, false, 0, errConnectionFailed))
			return
		}
		b = &bleConn{addr: addr, owner: c, cancel: make(chan struct{}), notify: map[uint16]bool{}}
		s.ble[addr] = b
		s.broadcastFree()
		s.mu.Unlock()
		random := m.v[3] != 0 && m.v[4] == 1
		go s.runLink(c, b, random)
	case reqDisconnect:
		if b == nil {
			c.send(msgBLEConnectionResponse, connResponse(addr, false, 0, 0))
			return
		}
		b.close()
	case reqClearCache:
		var r pbuf
		c.send(msgBLEClearCacheResponse, r.forceVarint(1, addr).boolean(2, true))
	case reqPair:
		var r pbuf
		c.send(msgBLEPairingResponse, r.forceVarint(1, addr).varint(3, errNotSupportedPairs))
	case reqUnpair:
		var r pbuf
		c.send(msgBLEUnpairingResponse, r.forceVarint(1, addr).varint(3, errNotSupportedPairs))
	}
}

// runLink connects, reports, then waits for the link to end.
func (s *Server) runLink(c *conn, b *bleConn, random bool) {
	defer func() {
		s.mu.Lock()
		delete(s.ble, b.addr)
		s.broadcastFree()
		s.mu.Unlock()
	}()
	s.Scanner.Pause()
	att, err := s.Dial(b.addr, random, bleConnectTimeout, b.cancel)
	if err := s.Scanner.Resume(); err != nil {
		s.Log("btproxy: resume scan: %v", err)
	}
	if err != nil {
		s.Log("btproxy: connect %012X: %v", b.addr, err)
		c.send(msgBLEConnectionResponse, connResponse(b.addr, false, 0, errConnectionFailed))
		return
	}
	att.Notify = func(h uint16, data []byte) {
		b.mu.Lock()
		on := b.notify[h]
		b.mu.Unlock()
		if on {
			var r pbuf
			c.send(msgBLENotifyData, r.forceVarint(1, b.addr).forceVarint(2, uint64(h)).bytes(3, data))
		}
	}
	b.mu.Lock()
	cancelled := false
	select {
	case <-b.cancel:
		cancelled = true
	default:
		b.att = att
	}
	b.mu.Unlock()
	if cancelled {
		att.Close()
		c.send(msgBLEConnectionResponse, connResponse(b.addr, false, 0, 0))
		return
	}
	s.Log("btproxy: connected %012X, mtu %d", b.addr, att.MTU)
	c.send(msgBLEConnectionResponse, connResponse(b.addr, true, att.MTU, 0))
	<-att.Done()
	s.Log("btproxy: disconnected %012X: %v", b.addr, att.Err())
	c.send(msgBLEConnectionResponse, connResponse(b.addr, false, 0, 0))
}

func encodeUUID(m pbuf, field int, u hci.UUID) pbuf {
	return m.forceVarint(field, u[0]).forceVarint(field, u[1])
}

func encodeService(sv hci.Service) []byte {
	var m pbuf
	m = encodeUUID(m, 1, sv.UUID).forceVarint(2, uint64(sv.Handle))
	for _, ch := range sv.Characteristics {
		var cm pbuf
		cm = encodeUUID(cm, 1, ch.UUID).forceVarint(2, uint64(ch.Handle)).forceVarint(3, uint64(ch.Props))
		for _, d := range ch.Descriptors {
			var dm pbuf
			dm = encodeUUID(dm, 1, d.UUID).forceVarint(2, uint64(d.Handle))
			cm = cm.bytes(4, dm)
		}
		m = m.bytes(3, cm)
	}
	return m
}
