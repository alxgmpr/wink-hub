// Package ezsp speaks the legacy-frame EZSP protocol (versions 4-7) used by
// the Wink Hub's EM357 NCP (EmberZNet 5.6, EZSP v4) over an ASH link.
package ezsp

import (
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"winkhub/winkd/ash"
)

// Frame IDs (EZSP v4).
const (
	Version                 = 0x00
	AddEndpoint             = 0x02
	NetworkInit             = 0x17
	NetworkState            = 0x18
	StackStatusHandler      = 0x19
	JoinNetwork             = 0x1F
	FindAndRejoinNetwork    = 0x21
	GetEui64                = 0x26
	GetNodeID               = 0x27
	GetNetworkParameters    = 0x28
	SendUnicast             = 0x34
	SendBroadcast           = 0x36
	MessageSentHandler      = 0x3F
	IncomingMessageHandler  = 0x45
	SetConfigurationValue   = 0x53
	SetInitialSecurityState = 0x68
)

// EmberStatus values used here.
const (
	StatusSuccess     = 0x00
	StatusNetworkUp   = 0x90
	StatusNetworkDown = 0x91
	StatusNotJoined   = 0x93
	StatusJoinFailed  = 0x94
)

// Callback is an asynchronous NCP callback.
type Callback struct {
	ID     byte
	Params []byte
}

type Client struct {
	link      *ash.Link
	mu        sync.Mutex // one command in flight
	seq       byte
	pending   chan []byte
	pendSeq   byte
	pendID    byte
	pmu       sync.Mutex
	callbacks chan Callback
	log       func(string, ...any)
}

func New(link *ash.Link, logf func(string, ...any)) *Client {
	c := &Client{link: link, callbacks: make(chan Callback, 64), log: logf}
	go c.reader()
	return c
}

func (c *Client) Callbacks() <-chan Callback { return c.callbacks }

func (c *Client) reader() {
	for p := range c.link.Data() {
		if len(p) < 3 {
			continue
		}
		seq, fc, id := p[0], p[1], p[2]
		if fc&0x18 != 0 {
			select {
			case c.callbacks <- Callback{id, p[3:]}:
			default:
				c.log("ezsp: callback queue full, dropped 0x%02x", id)
			}
			continue
		}
		c.pmu.Lock()
		if c.pending != nil && seq == c.pendSeq && id == c.pendID {
			c.pending <- p[3:]
			c.pending = nil
		}
		c.pmu.Unlock()
	}
}

// Command sends one EZSP command and returns the response parameters.
func (c *Client) Command(id byte, params []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan []byte, 1)
	c.pmu.Lock()
	seq := c.seq
	c.seq++
	c.pending, c.pendSeq, c.pendID = ch, seq, id
	c.pmu.Unlock()
	if err := c.link.Send(append([]byte{seq, 0x00, id}, params...)); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		return r, nil
	case <-time.After(3 * time.Second):
		c.pmu.Lock()
		c.pending = nil
		c.pmu.Unlock()
		return nil, fmt.Errorf("ezsp: no response to 0x%02x", id)
	}
}

// Status runs a command whose response starts with an EmberStatus.
func (c *Client) Status(id byte, params []byte) (byte, error) {
	r, err := c.Command(id, params)
	if err != nil {
		return 0, err
	}
	if len(r) < 1 {
		return 0, fmt.Errorf("ezsp: empty response to 0x%02x", id)
	}
	return r[0], nil
}

// Start resets the NCP and negotiates protocol version 4.
func (c *Client) Start() (stackVersion uint16, err error) {
	if _, err = c.link.Reset(5 * time.Second); err != nil {
		return 0, err
	}
	r, err := c.Command(Version, []byte{4})
	if err != nil {
		return 0, err
	}
	if len(r) < 4 || r[0] != 4 {
		return 0, fmt.Errorf("ezsp: NCP speaks protocol %d, want 4", r[0])
	}
	return binary.LittleEndian.Uint16(r[2:]), nil
}

// APSFrame is EmberApsFrame.
type APSFrame struct {
	Profile, Cluster uint16
	SrcEP, DstEP     byte
	Options, Group   uint16
	Seq              byte
}

func (a APSFrame) Bytes() []byte {
	b := make([]byte, 11)
	binary.LittleEndian.PutUint16(b[0:], a.Profile)
	binary.LittleEndian.PutUint16(b[2:], a.Cluster)
	b[4], b[5] = a.SrcEP, a.DstEP
	binary.LittleEndian.PutUint16(b[6:], a.Options)
	binary.LittleEndian.PutUint16(b[8:], a.Group)
	b[10] = a.Seq
	return b
}

func ParseAPS(b []byte) APSFrame {
	return APSFrame{binary.LittleEndian.Uint16(b[0:]), binary.LittleEndian.Uint16(b[2:]), b[4], b[5],
		binary.LittleEndian.Uint16(b[6:]), binary.LittleEndian.Uint16(b[8:]), b[10]}
}

// Incoming is a parsed incomingMessageHandler callback.
type Incoming struct {
	Type   byte
	APS    APSFrame
	LQI    byte
	RSSI   int8
	Sender uint16
	Msg    []byte
}

func ParseIncoming(p []byte) (Incoming, bool) {
	if len(p) < 19 || len(p) < 19+int(p[18]) {
		return Incoming{}, false
	}
	return Incoming{p[0], ParseAPS(p[1:12]), p[12], int8(p[13]), binary.LittleEndian.Uint16(p[14:]), p[19 : 19+int(p[18])]}, true
}

// NetworkParameters is EmberNetworkParameters.
type NetworkParameters struct {
	ExtPAN       [8]byte // little-endian, as on air
	PAN          uint16
	TxPower      int8
	Channel      byte
	JoinMethod   byte
	NwkManagerID uint16
	NwkUpdateID  byte
	Channels     uint32
}

func (n NetworkParameters) Bytes() []byte {
	b := make([]byte, 20)
	copy(b, n.ExtPAN[:])
	binary.LittleEndian.PutUint16(b[8:], n.PAN)
	b[10], b[11], b[12] = byte(n.TxPower), n.Channel, n.JoinMethod
	binary.LittleEndian.PutUint16(b[13:], n.NwkManagerID)
	b[15] = n.NwkUpdateID
	binary.LittleEndian.PutUint32(b[16:], n.Channels)
	return b
}

func ParseNetworkParameters(b []byte) NetworkParameters {
	var n NetworkParameters
	copy(n.ExtPAN[:], b[:8])
	n.PAN = binary.LittleEndian.Uint16(b[8:])
	n.TxPower, n.Channel, n.JoinMethod = int8(b[10]), b[11], b[12]
	n.NwkManagerID = binary.LittleEndian.Uint16(b[13:])
	n.NwkUpdateID = b[15]
	n.Channels = binary.LittleEndian.Uint32(b[16:])
	return n
}
