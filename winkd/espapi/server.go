// Package espapi implements the server side of the ESPHome native API:
// plaintext or Noise-encrypted framing, a Bluetooth proxy (raw advertisements
// and GATT connections), and a few sensor and light entities.
package espapi

import (
	"bufio"
	"fmt"
	"hash/fnv"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Message type IDs (esphome/components/api/api.proto).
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
	msgListEntitiesLight         = 15
	msgListEntitiesSensor        = 16
	msgListEntitiesTextSensor    = 18
	msgListEntitiesDone          = 19
	msgSubscribeStates           = 20
	msgLightState                = 24
	msgSensorState               = 25
	msgTextSensorState           = 27
	msgSubscribeLogs             = 28
	msgLightCommand              = 32
	msgSubscribeHAServices       = 34
	msgGetTimeRequest            = 36
	msgGetTimeResponse           = 37
	msgSubscribeHAStates         = 38
	msgSubscribeBLEAdvertise     = 66
	msgBLEDeviceRequest          = 68
	msgBLEConnectionResponse     = 69
	msgBLEGetServices            = 70
	msgBLEServices               = 71
	msgBLEServicesDone           = 72
	msgBLERead                   = 73
	msgBLEReadResponse           = 74
	msgBLEWrite                  = 75
	msgBLEReadDescriptor         = 76
	msgBLEWriteDescriptor        = 77
	msgBLENotify                 = 78
	msgBLENotifyData             = 79
	msgSubscribeConnectionsFree  = 80
	msgConnectionsFreeResponse   = 81
	msgBLEGATTError              = 82
	msgBLEWriteResponse          = 83
	msgBLENotifyResponse         = 84
	msgBLEPairingResponse        = 85
	msgBLEUnpairingResponse      = 86
	msgUnsubscribeBLEAdvertise   = 87
	msgBLEClearCacheResponse     = 88
	msgListEntitiesButton        = 61
	msgButtonCommand             = 62
	msgBLERawAdvertisements      = 93
	msgListEntitiesEvent         = 107
	msgEventResponse             = 108
	msgScannerStateResponse      = 126
	msgScannerSetModeRequest     = 127
	msgDeviceCapabilitiesRequest = 149
	msgDeviceCapabilities        = 150
)

// Bluetooth proxy feature flags (aioesphomeapi BluetoothProxyFeature).
const (
	FeaturePassiveScan       = 1 << 0
	FeatureActiveConnections = 1 << 1
	FeatureRemoteCaching     = 1 << 2
	FeatureRawAdvertise      = 1 << 5
	FeatureStateAndMode      = 1 << 6
	subscriptionRawAdverts   = 1 << 0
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
	Pause() error
	Resume() error
}

type Info struct {
	Name, FriendlyName, MAC, BTMAC, Model, Manufacturer, Version string
}

type Server struct {
	Info    Info
	Scanner Scanner
	Log     func(string, ...any)
	Key     []byte    // 32-byte Noise PSK; nil serves plaintext
	Dial    DialFunc  // GATT connections; nil advertises scanning only
	Sensors []*Sensor // polled by UpdateSensors
	Lights  []*Light
	Buttons []*Button
	Texts   []*TextSensor

	mu      sync.Mutex
	dyn     []*Event // replaced at runtime (SetEvents)
	devices []SubDevice
	clients map[*conn]struct{}
	ble     map[uint64]*bleConn
}

type conn struct {
	c       net.Conn
	f       framer
	adverts bool // subscribed to raw advertisements
	states  bool // subscribed to entity states
	free    bool // subscribed to connection-slot updates
}

func (c *conn) send(typ int, payload []byte) error { return c.f.write(typ, payload) }

func (s *Server) features() uint64 {
	f := uint64(FeaturePassiveScan | FeatureRawAdvertise | FeatureStateAndMode)
	if s.Dial != nil {
		f |= FeatureActiveConnections | FeatureRemoteCaching
	}
	return f
}

func (s *Server) Serve(l net.Listener) error {
	s.mu.Lock()
	s.clients = map[*conn]struct{}{}
	s.ble = map[uint64]*bleConn{}
	s.mu.Unlock()
	for {
		nc, err := l.Accept()
		if err != nil {
			return err
		}
		go s.handle(nc)
	}
}

// each calls fn for every connected client, under the server lock.
func (s *Server) each(fn func(*conn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		fn(c)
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
	s.each(func(c *conn) {
		if c.adverts {
			if err := c.send(msgBLERawAdvertisements, msg); err != nil {
				c.c.Close()
			}
		}
	})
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
	s.each(func(c *conn) { c.send(msgScannerStateResponse, st) })
}

func (s *Server) handle(nc net.Conn) {
	addr := nc.RemoteAddr().String()
	r := bufio.NewReader(nc)
	c := &conn{c: nc}
	defer nc.Close()
	nc.SetReadDeadline(time.Now().Add(30 * time.Second))
	if s.Key != nil {
		f, err := noiseHandshake(nc, r, s.Key, s.Info.Name, macNoColons(s.Info.MAC))
		if err != nil {
			s.Log("api: %s: %v", addr, err)
			return
		}
		c.f = f
	} else {
		c.f = &plainFramer{c: nc, r: r}
	}
	s.Log("api: client %s connected", addr)
	s.mu.Lock()
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
		s.dropBLE(c)
		s.Log("api: client %s disconnected", addr)
	}()
	// Home Assistant only pings when the device goes quiet, and adverts keep
	// this one busy, so (like ESPHome) the device pings a silent client and
	// drops it if even that gets no answer.
	nc.SetReadDeadline(time.Time{})
	var lastRx atomic.Int64
	lastRx.Store(time.Now().UnixNano())
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(clientIdlePing / 2)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			switch idle := time.Since(time.Unix(0, lastRx.Load())); {
			case idle > clientTimeout:
				s.Log("api: %s: no answer for %v; dropping", addr, idle.Round(time.Second))
				nc.Close()
				return
			case idle > clientIdlePing:
				c.send(msgPingRequest, nil)
			}
		}
	}()
	for {
		typ, p, err := c.f.read()
		if err != nil {
			return
		}
		lastRx.Store(time.Now().UnixNano())
		if err := s.dispatch(c, typ, p); err != nil {
			s.Log("api: %s: %v", addr, err)
			return
		}
	}
}

const (
	clientIdlePing = 60 * time.Second  // ping a client silent this long
	clientTimeout  = 150 * time.Second // drop one silent this long
)

func macNoColons(mac string) string {
	out := make([]byte, 0, 12)
	for i := 0; i < len(mac); i++ {
		ch := mac[i]
		if ch == ':' {
			continue
		}
		if ch >= 'A' && ch <= 'F' {
			ch += 'a' - 'A'
		}
		out = append(out, ch)
	}
	return string(out)
}

func (s *Server) dispatch(c *conn, typ int, p []byte) error {
	m, err := decode(p)
	if err != nil {
		return err
	}
	switch typ {
	case msgHelloRequest:
		var r pbuf
		r = r.forceVarint(1, 1).forceVarint(2, 20).str(3, "winkd "+s.Info.Version).str(4, s.Info.Name)
		return c.send(msgHelloResponse, r)
	case msgAuthRequest:
		return c.send(msgAuthResponse, nil)
	case msgDisconnectRequest:
		c.send(msgDisconnectResponse, nil)
		return fmt.Errorf("client requested disconnect")
	case msgPingRequest:
		return c.send(msgPingResponse, nil)
	case msgPingResponse:
		return nil
	case msgDeviceInfoRequest:
		var r pbuf
		r = r.str(2, s.Info.Name).str(3, s.Info.MAC).str(4, s.Info.Version).
			str(5, time.Now().UTC().Format("Jan 02 2006, 15:04:05")).str(6, s.Info.Model).
			varint(15, s.features()).
			str(12, s.Info.Manufacturer).str(13, s.Info.FriendlyName).str(18, s.Info.BTMAC).
			boolean(19, s.Key != nil)
		s.mu.Lock()
		for _, d := range s.devices {
			var dm pbuf
			r = r.bytes(20, dm.varint(1, uint64(d.ID)).str(2, d.Name))
		}
		s.mu.Unlock()
		return c.send(msgDeviceInfoResponse, r)
	case msgDeviceCapabilitiesRequest:
		var bt, r pbuf
		bt = bt.varint(1, s.features()).bytes(2, []byte(s.Info.BTMAC))
		return c.send(msgDeviceCapabilities, r.bytes(1, bt))
	case msgListEntitiesRequest:
		for _, l := range s.Lights {
			if err := c.send(msgListEntitiesLight, l.list()); err != nil {
				return err
			}
		}
		for _, x := range s.Sensors {
			if err := c.send(msgListEntitiesSensor, x.list()); err != nil {
				return err
			}
		}
		for _, b := range s.Buttons {
			if err := c.send(msgListEntitiesButton, b.list()); err != nil {
				return err
			}
		}
		for _, t := range s.Texts {
			if err := c.send(msgListEntitiesTextSensor, t.list()); err != nil {
				return err
			}
		}
		s.mu.Lock()
		evs := s.dyn
		s.mu.Unlock()
		for _, e := range evs {
			if err := c.send(msgListEntitiesEvent, e.list()); err != nil {
				return err
			}
		}
		return c.send(msgListEntitiesDone, nil)
	case msgSubscribeStates:
		s.mu.Lock()
		c.states = true
		s.mu.Unlock()
		for _, l := range s.Lights {
			c.send(msgLightState, l.state())
		}
		for _, x := range s.Sensors {
			c.send(msgSensorState, x.state())
		}
		for _, t := range s.Texts {
			c.send(msgTextSensorState, t.stateMsg())
		}
		return nil
	case msgLightCommand:
		for _, l := range s.Lights {
			if l.key() == m.f32[1] {
				l.command(m)
				st := l.state()
				s.each(func(c *conn) {
					if c.states {
						c.send(msgLightState, st)
					}
				})
			}
		}
		return nil
	case msgButtonCommand:
		for _, b := range s.Buttons {
			if entityKey(b.ObjectID) == m.f32[1] && b.Press != nil {
				go b.Press()
			}
		}
		return nil
	case msgSubscribeLogs, msgSubscribeHAServices, msgSubscribeHAStates, msgGetTimeResponse:
		return nil
	case msgSubscribeBLEAdvertise:
		if m.v[1]&subscriptionRawAdverts == 0 {
			s.Log("api: client wants parsed advertisements (flags %d); only raw is supported", m.v[1])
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
		s.mu.Lock()
		c.free = true
		r := s.connectionsFree()
		s.mu.Unlock()
		return c.send(msgConnectionsFreeResponse, r)
	case msgScannerSetModeRequest:
		if err := s.Scanner.SetActive(m.v[1] == 1); err != nil {
			s.Log("api: set scanner mode: %v", err)
		}
		s.BroadcastScannerState()
		return nil
	case msgBLEDeviceRequest, msgBLEGetServices, msgBLERead, msgBLEWrite,
		msgBLEReadDescriptor, msgBLEWriteDescriptor, msgBLENotify:
		s.bleRequest(c, typ, m)
		return nil
	default:
		s.Log("api: ignoring message type %d (%d bytes)", typ, len(p))
		return nil
	}
}

// entityKey is the FNV-1 hash ESPHome uses for entity keys.
func entityKey(objectID string) uint32 {
	h := fnv.New32()
	h.Write([]byte(objectID))
	return h.Sum32()
}

// Sensor is a numeric sensor entity, read on each UpdateSensors call.
type Sensor struct {
	ObjectID, Name, Unit, DeviceClass, Icon string
	StateClass, Accuracy                    int // 1 = measurement
	Diagnostic                              bool
	Read                                    func() (float32, bool)

	mu   sync.Mutex
	val  float32
	have bool
}

func (x *Sensor) list() []byte {
	var m pbuf
	m = m.str(1, x.ObjectID).fixed32(2, entityKey(x.ObjectID)).str(3, x.Name).str(5, x.Icon).
		str(6, x.Unit).varint(7, uint64(x.Accuracy)).str(9, x.DeviceClass).varint(10, uint64(x.StateClass))
	if x.Diagnostic {
		m = m.varint(13, 2)
	}
	return m
}

func (x *Sensor) state() []byte {
	x.mu.Lock()
	defer x.mu.Unlock()
	var m pbuf
	m = m.fixed32(1, entityKey(x.ObjectID)).float(2, x.val).boolean(3, !x.have)
	return m
}

// UpdateSensors reads every sensor and pushes the values to subscribed clients.
func (s *Server) UpdateSensors() {
	for _, x := range s.Sensors {
		v, ok := x.Read()
		x.mu.Lock()
		x.val, x.have = v, ok
		x.mu.Unlock()
		st := x.state()
		s.each(func(c *conn) {
			if c.states {
				c.send(msgSensorState, st)
			}
		})
	}
}

// LightState is an RGB light's state; colors are 0..1, already normalized.
type LightState struct {
	On               bool
	Brightness       float32
	Red, Green, Blue float32
}

// Light is an RGB light entity.
type Light struct {
	ObjectID, Name string
	Get            func() LightState
	Set            func(LightState)
	mu             sync.Mutex
}

const colorModeRGB = 35

func (l *Light) key() uint32 { return entityKey(l.ObjectID) }

func (l *Light) list() []byte {
	var m pbuf
	return m.str(1, l.ObjectID).fixed32(2, l.key()).str(3, l.Name).varint(12, colorModeRGB).str(14, "mdi:led-on")
}

func (l *Light) state() []byte {
	st := l.Get()
	var m pbuf
	return m.fixed32(1, l.key()).boolean(2, st.On).float(3, st.Brightness).varint(11, colorModeRGB).
		float(10, 1).float(4, st.Red).float(5, st.Green).float(6, st.Blue)
}

func (l *Light) command(m pmsg) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.Get()
	if m.v[2] != 0 {
		st.On = m.v[3] != 0
	}
	if m.v[4] != 0 {
		st.Brightness = m.float(5)
	}
	if m.v[6] != 0 {
		st.Red, st.Green, st.Blue = m.float(7), m.float(8), m.float(9)
	}
	l.Set(st)
}

// SubDevice is a device shown under this one in Home Assistant (ESPHome
// sub-devices); entities point at it by ID.
type SubDevice struct {
	ID   uint32
	Name string
}

// Button is a stateless button entity.
type Button struct {
	ObjectID, Name, Icon string
	Config               bool
	Press                func()
}

func (b *Button) list() []byte {
	var m pbuf
	m = m.str(1, b.ObjectID).fixed32(2, entityKey(b.ObjectID)).str(3, b.Name).str(5, b.Icon)
	if b.Config {
		m = m.varint(7, 1)
	}
	return m
}

// TextSensor is a string sensor entity.
type TextSensor struct {
	ObjectID, Name, Icon string
	Diagnostic           bool
	mu                   sync.Mutex
	val                  string
}

func (t *TextSensor) list() []byte {
	var m pbuf
	m = m.str(1, t.ObjectID).fixed32(2, entityKey(t.ObjectID)).str(3, t.Name).str(5, t.Icon)
	if t.Diagnostic {
		m = m.varint(7, 2)
	}
	return m
}

func (t *TextSensor) stateMsg() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	var m pbuf
	return m.fixed32(1, entityKey(t.ObjectID)).str(2, t.val)
}

// SetText updates a text sensor and pushes it to subscribed clients.
func (s *Server) SetText(t *TextSensor, v string) {
	t.mu.Lock()
	t.val = v
	t.mu.Unlock()
	st := t.stateMsg()
	s.each(func(c *conn) {
		if c.states {
			c.send(msgTextSensorState, st)
		}
	})
}

// Event is an event entity (HA device triggers), optionally on a sub-device.
type Event struct {
	ObjectID, Name, DeviceClass string
	Types                       []string
	DeviceID                    uint32
}

func (e *Event) list() []byte {
	var m pbuf
	return m.str(1, e.ObjectID).fixed32(2, entityKey(e.ObjectID)).str(3, e.Name).
		str(8, e.DeviceClass).strs(9, e.Types).varint(10, uint64(e.DeviceID))
}

// FireEvent sends one event to subscribed clients.
func (s *Server) FireEvent(e *Event, typ string) {
	var m pbuf
	m = m.fixed32(1, entityKey(e.ObjectID)).str(2, typ).varint(3, uint64(e.DeviceID))
	s.each(func(c *conn) {
		if c.states {
			c.send(msgEventResponse, m)
		}
	})
}

// SetEvents replaces the dynamic event entities and sub-devices. Clients
// only learn entities when they connect, so connected clients are dropped
// and reconnect (Home Assistant does so within seconds).
func (s *Server) SetEvents(devs []SubDevice, evs []*Event) {
	s.mu.Lock()
	s.devices, s.dyn = devs, evs
	for c := range s.clients {
		c.c.Close()
	}
	s.mu.Unlock()
}
