package espapi

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Message type IDs (esphome/components/api/api.proto, API 1.20).
const (
	msgHelloRequest              = 1
	msgHelloResponse             = 2
	msgAuthRequest               = 3
	msgAuthResponse              = 4
	msgDisconnectRequest         = 5
	msgDisconnectResponse        = 6
	msgPingRequest               = 7
	msgPingResponse              = 8
	msgDeviceInfoRequest         = 9
	msgDeviceInfoResponse        = 10
	msgListEntitiesRequest       = 11
	msgListEntitiesDone          = 19
	msgSubscribeStates           = 20
	msgSubscribeLogs             = 28
	msgSubscribeHAServices       = 34
	msgGetTimeRequest            = 36
	msgGetTimeResponse           = 37
	msgSubscribeHAStates         = 38
	msgSubscribeBLEAdvertise     = 66
	msgSubscribeConnectionsFree  = 80
	msgConnectionsFreeResponse   = 81
	msgUnsubscribeBLEAdvertise   = 87
	msgBLERawAdvertisements      = 93
	msgScannerStateResponse      = 126
	msgScannerSetModeRequest     = 127
	msgDeviceCapabilitiesRequest = 149
	msgDeviceCapabilities        = 150
)

// Bluetooth proxy feature flags (aioesphomeapi BluetoothProxyFeature).
const (
	FeaturePassiveScan     = 1 << 0
	FeatureRawAdvertise    = 1 << 5
	FeatureStateAndMode    = 1 << 6
	subscriptionRawAdverts = 1 << 0
)

// Advertisement is one received LE advertising or scan-response report.
type Advertisement struct {
	Address     uint64 // MAC as an integer, most significant byte first
	AddressType uint32 // 0 public, 1 random
	RSSI        int8
	Data        []byte
}

// Scanner is the Bluetooth side the API server drives.
type Scanner interface {
	SetActive(active bool) error
	Active() bool
}

type Info struct {
	Name, FriendlyName, MAC, BTMAC, Model, Manufacturer, Version string
}

type Server struct {
	Info    Info
	Scanner Scanner
	Log     func(string, ...any)

	mu      sync.Mutex
	clients map[*conn]struct{}
}

type conn struct {
	c       net.Conn
	wmu     sync.Mutex
	adverts bool // subscribed to raw advertisements
}

func (c *conn) send(typ int, payload []byte) error {
	b := []byte{0}
	b = binary.AppendUvarint(b, uint64(len(payload)))
	b = binary.AppendUvarint(b, uint64(typ))
	b = append(b, payload...)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.c.Write(b)
	return err
}

func (s *Server) Serve(l net.Listener) error {
	s.clients = map[*conn]struct{}{}
	for {
		nc, err := l.Accept()
		if err != nil {
			return err
		}
		go s.handle(&conn{c: nc})
	}
}

// Publish sends a batch of advertisements to every subscribed client.
func (s *Server) Publish(ads []Advertisement) {
	if len(ads) == 0 {
		return
	}
	var msg pbuf
	for _, a := range ads {
		var m pbuf
		m = m.forceVarint(1, a.Address).sint(2, int64(a.RSSI)).varint(3, uint64(a.AddressType)).bytes(4, a.Data)
		msg = msg.bytes(1, m)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		if c.adverts {
			if err := c.send(msgBLERawAdvertisements, msg); err != nil {
				c.c.Close()
			}
		}
	}
}

func (s *Server) scannerState() []byte {
	mode := uint64(0)
	if s.Scanner.Active() {
		mode = 1
	}
	var m pbuf
	return m.varint(1, 2).varint(2, mode).varint(3, mode) // state RUNNING
}

// BroadcastScannerState tells every client the current scanner mode.
func (s *Server) BroadcastScannerState() {
	st := s.scannerState()
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		c.send(msgScannerStateResponse, st)
	}
}

func (s *Server) handle(c *conn) {
	addr := c.c.RemoteAddr().String()
	s.Log("api: client %s connected", addr)
	s.mu.Lock()
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
		c.c.Close()
		s.Log("api: client %s disconnected", addr)
	}()
	r := bufio.NewReader(c.c)
	for {
		c.c.SetReadDeadline(time.Now().Add(3 * time.Minute)) // HA pings every ~20 s
		pre, err := r.ReadByte()
		if err != nil {
			return
		}
		if pre != 0 {
			s.Log("api: %s: encrypted/unknown framing (0x%02x); this proxy speaks plaintext only", addr, pre)
			return
		}
		n, err := binary.ReadUvarint(r)
		if err != nil || n > 1<<16 {
			return
		}
		typ, err := binary.ReadUvarint(r)
		if err != nil {
			return
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return
		}
		if err := s.dispatch(c, int(typ), payload); err != nil {
			s.Log("api: %s: %v", addr, err)
			return
		}
	}
}

func (s *Server) dispatch(c *conn, typ int, p []byte) error {
	f, err := fields(p)
	if err != nil {
		return err
	}
	switch typ {
	case msgHelloRequest:
		var m pbuf
		m = m.forceVarint(1, 1).forceVarint(2, 20).str(3, "winkd "+s.Info.Version).str(4, s.Info.Name)
		return c.send(msgHelloResponse, m)
	case msgAuthRequest:
		return c.send(msgAuthResponse, nil)
	case msgDisconnectRequest:
		c.send(msgDisconnectResponse, nil)
		return fmt.Errorf("client requested disconnect")
	case msgPingRequest:
		return c.send(msgPingResponse, nil)
	case msgDeviceInfoRequest:
		var m pbuf
		m = m.str(2, s.Info.Name).str(3, s.Info.MAC).str(4, s.Info.Version).
			str(5, time.Now().UTC().Format("Jan 02 2006, 15:04:05")).str(6, s.Info.Model).
			varint(15, FeaturePassiveScan|FeatureRawAdvertise|FeatureStateAndMode).
			str(12, s.Info.Manufacturer).str(13, s.Info.FriendlyName).str(18, s.Info.BTMAC)
		return c.send(msgDeviceInfoResponse, m)
	case msgDeviceCapabilitiesRequest:
		var bt, m pbuf
		bt = bt.varint(1, FeaturePassiveScan|FeatureRawAdvertise|FeatureStateAndMode).bytes(2, []byte(s.Info.BTMAC))
		return c.send(msgDeviceCapabilities, m.bytes(1, bt))
	case msgListEntitiesRequest:
		return c.send(msgListEntitiesDone, nil)
	case msgSubscribeStates, msgSubscribeLogs, msgSubscribeHAServices, msgSubscribeHAStates, msgGetTimeResponse:
		return nil
	case msgSubscribeBLEAdvertise:
		if f[1]&subscriptionRawAdverts == 0 {
			s.Log("api: client wants parsed advertisements (flags %d); only raw is supported", f[1])
		}
		s.mu.Lock()
		c.adverts = true
		s.mu.Unlock()
		return c.send(msgScannerStateResponse, s.scannerState())
	case msgUnsubscribeBLEAdvertise:
		s.mu.Lock()
		c.adverts = false
		s.mu.Unlock()
		return nil
	case msgSubscribeConnectionsFree:
		var m pbuf
		return c.send(msgConnectionsFreeResponse, m.forceVarint(1, 0).forceVarint(2, 0))
	case msgScannerSetModeRequest:
		if err := s.Scanner.SetActive(f[1] == 1); err != nil {
			s.Log("api: set scanner mode: %v", err)
		}
		s.BroadcastScannerState()
		return nil
	default:
		s.Log("api: ignoring message type %d (%d bytes)", typ, len(p))
		return nil
	}
}
