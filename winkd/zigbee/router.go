// Package zigbee runs the Wink Hub EM357 NCP as a Zigbee router on an
// existing network (e.g. a Zigbee2MQTT network). The NCP's stack does the
// routing and answers ZDO itself; this host side restores the network from
// NCP tokens after every reset and answers ZCL Basic reads on endpoint 1
// (interview and availability checks).
package zigbee

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"winkhub/winkd/ezsp"
)

const (
	Endpoint = 1
	Model    = "WinkHub-EM357-Router"
	Mfr      = "Wink"
	SWBuild  = "winkd EmberZNet 5.6.0"
)

var za09 = []byte("ZigBeeAlliance09")

type Router struct {
	C   *ezsp.Client
	Log func(string, ...any)
}

// Setup applies stack configuration and registers endpoint 1. It must run
// after every NCP reset and before networkInit.
func (r *Router) Setup() error {
	for _, kv := range [][2]uint16{{0x0C, 2}, {0x0D, 5}} { // STACK_PROFILE=PRO, SECURITY_LEVEL=5
		p := []byte{byte(kv[0]), byte(kv[1]), byte(kv[1] >> 8)}
		if st, err := r.C.Status(ezsp.SetConfigurationValue, p); err != nil || st != 0 {
			return fmt.Errorf("setConfigurationValue 0x%02x: status 0x%02x err %v", kv[0], st, err)
		}
	}
	// HA profile, Range Extender (0x0008); in: Basic, Identify
	ep := []byte{Endpoint, 0x04, 0x01, 0x08, 0x00, 0, 2, 0, 0x00, 0x00, 0x03, 0x00}
	if st, err := r.C.Status(ezsp.AddEndpoint, ep); err != nil || st != 0 {
		return fmt.Errorf("addEndpoint: status 0x%02x err %v", st, err)
	}
	return nil
}

// ErrNotCommissioned means the NCP holds no network; run zigbee-commission.
var ErrNotCommissioned = errors.New("zigbee: NCP has no network (not commissioned)")

// Run brings the network up from NCP tokens and serves until the link fails.
func (r *Router) Run(stop <-chan struct{}) error {
	st, err := r.C.Status(ezsp.NetworkInit, nil)
	if err != nil {
		return err
	}
	if st == ezsp.StatusNotJoined {
		return ErrNotCommissioned
	}
	if st != 0 {
		return fmt.Errorf("networkInit status 0x%02x", st)
	}
	var downSince time.Time
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return nil
		case cb := <-r.C.Callbacks():
			switch cb.ID {
			case ezsp.StackStatusHandler:
				if len(cb.Params) < 1 {
					continue
				}
				switch cb.Params[0] {
				case ezsp.StatusNetworkUp:
					downSince = time.Time{}
					r.logUp()
				case ezsp.StatusNetworkDown:
					r.Log("zigbee: network down")
					downSince = time.Now()
				default:
					r.Log("zigbee: stack status 0x%02x", cb.Params[0])
				}
			case ezsp.IncomingMessageHandler:
				if m, ok := ezsp.ParseIncoming(cb.Params); ok {
					r.incoming(m)
				}
			}
		case <-tick.C:
			if !downSince.IsZero() && time.Since(downSince) > 30*time.Second {
				r.Log("zigbee: still down, findAndRejoinNetwork")
				st, err := r.C.Status(ezsp.FindAndRejoinNetwork, []byte{1, 0, 0, 0, 0}) // have key, current channel
				if err != nil {
					return err
				}
				r.Log("zigbee: findAndRejoinNetwork status 0x%02x", st)
				downSince = time.Now()
			}
		}
	}
}

func (r *Router) logUp() {
	id, _ := r.C.Command(ezsp.GetNodeID, nil)
	p, _ := r.C.Command(ezsp.GetNetworkParameters, nil)
	if len(id) >= 2 && len(p) >= 22 {
		n := ezsp.ParseNetworkParameters(p[2:])
		r.Log("zigbee: network up, router 0x%04x, channel %d, PAN 0x%04x", binary.LittleEndian.Uint16(id), n.Channel, n.PAN)
	} else {
		r.Log("zigbee: network up")
	}
}

func zclString(s string) []byte { return append([]byte{0x42, byte(len(s))}, s...) }

func basicAttr(id uint16) []byte {
	switch id {
	case 0x0000:
		return []byte{0x20, 3} // ZCL version
	case 0x0001:
		return []byte{0x20, 1} // application version
	case 0x0002:
		return []byte{0x20, 0x56} // stack version (5.6)
	case 0x0003:
		return []byte{0x20, 1} // hardware version
	case 0x0004:
		return zclString(Mfr)
	case 0x0005:
		return zclString(Model)
	case 0x0006:
		return zclString("20261205")
	case 0x0007:
		return []byte{0x30, 1} // power source: mains single phase
	case 0x4000:
		return zclString(SWBuild)
	}
	return nil
}

func (r *Router) incoming(m ezsp.Incoming) {
	if m.APS.Profile != 0x0104 || m.APS.DstEP != Endpoint || len(m.Msg) < 3 {
		return
	}
	fc, hdr := m.Msg[0], 3
	if fc&0x04 != 0 { // manufacturer specific: not ours
		return
	}
	tsn, cmd := m.Msg[1], m.Msg[2]
	var resp []byte
	switch {
	case fc&0x03 == 0 && cmd == 0x00 && m.APS.Cluster == 0x0000: // Read Attributes, Basic
		resp = []byte{0x18, tsn, 0x01}
		for i := hdr; i+1 < len(m.Msg); i += 2 {
			id := binary.LittleEndian.Uint16(m.Msg[i:])
			resp = binary.LittleEndian.AppendUint16(resp, id)
			if v := basicAttr(id); v != nil {
				resp = append(append(resp, 0x00), v...)
			} else {
				resp = append(resp, 0x86) // UNSUPPORTED_ATTRIBUTE
			}
		}
	case fc&0x10 == 0: // anything else that wants an answer: Default Response
		status := byte(0x81) // UNSUP_GENERAL_COMMAND
		if fc&0x03 == 1 {
			status = 0x81 // UNSUP_CLUSTER_COMMAND (ZCL7 merged codes)
			if m.APS.Cluster == 0x0003 {
				status = 0x00 // Identify: accept and ignore
			}
		}
		resp = []byte{0x18, tsn, 0x0B, cmd, status}
	default:
		return
	}
	aps := ezsp.APSFrame{Profile: 0x0104, Cluster: m.APS.Cluster, SrcEP: Endpoint, DstEP: m.APS.SrcEP, Options: 0x0140}
	p := append([]byte{0x00, byte(m.Sender), byte(m.Sender >> 8)}, aps.Bytes()...)
	p = append(append(p, 0, byte(len(resp))), resp...)
	if st, err := r.C.Status(ezsp.SendUnicast, p); err != nil || st != 0 {
		r.Log("zigbee: reply to 0x%04x cluster 0x%04x failed: status 0x%02x err %v", m.Sender, m.APS.Cluster, st, err)
	}
}

// Commission puts the NCP directly onto an existing network as a router
// (EMBER_USE_CONFIGURED_NWK_STATE). EmberZNet 5.6's own join scan rejects
// current Z-Stack coordinators even though association and key transport
// work, so the network key is supplied instead of learned. Afterwards a
// ZDO Device_annce tells the coordinator about the new router.
func (r *Router) Commission(n ezsp.NetworkParameters, key [16]byte, keySeq byte, tcEUI [8]byte) (uint16, error) {
	st, err := r.C.Status(ezsp.NetworkInit, nil)
	if err != nil {
		return 0, err
	}
	if st == 0 {
		return 0, errors.New("zigbee: NCP is already on a network; refusing to overwrite")
	}
	sec := []byte{0x40, 0x03} // HAVE_PRECONFIGURED_KEY | HAVE_NETWORK_KEY | HAVE_TRUST_CENTER_EUI64
	sec = append(append(append(append(sec, za09...), key[:]...), keySeq), tcEUI[:]...)
	if st, err := r.C.Status(ezsp.SetInitialSecurityState, sec); err != nil || st != 0 {
		return 0, fmt.Errorf("setInitialSecurityState: status 0x%02x err %v", st, err)
	}
	n.JoinMethod = 3 // EMBER_USE_CONFIGURED_NWK_STATE
	if st, err := r.C.Status(ezsp.JoinNetwork, append([]byte{2}, n.Bytes()...)); err != nil || st != 0 {
		return 0, fmt.Errorf("joinNetwork: status 0x%02x err %v", st, err)
	}
	deadline := time.After(20 * time.Second)
	for {
		select {
		case cb := <-r.C.Callbacks():
			if cb.ID != ezsp.StackStatusHandler || len(cb.Params) < 1 {
				continue
			}
			if cb.Params[0] != ezsp.StatusNetworkUp {
				return 0, fmt.Errorf("join failed: stack status 0x%02x", cb.Params[0])
			}
			id, err := r.C.Command(ezsp.GetNodeID, nil)
			if err != nil || len(id) < 2 {
				return 0, fmt.Errorf("getNodeId: %v", err)
			}
			nid := binary.LittleEndian.Uint16(id)
			return nid, r.Announce(nid)
		case <-deadline:
			return 0, errors.New("join: no stack status within 20s")
		}
	}
}

// Announce broadcasts a ZDO Device_annce for this node.
func (r *Router) Announce(nid uint16) error {
	eui, err := r.C.Command(ezsp.GetEui64, nil)
	if err != nil || len(eui) < 8 {
		return fmt.Errorf("getEui64: %v", err)
	}
	ann := append([]byte{byte(time.Now().UnixNano()), byte(nid), byte(nid >> 8)}, eui[:8]...)
	ann = append(ann, 0x8E) // FFD, mains, rx-on-when-idle, alloc address
	aps := ezsp.APSFrame{Profile: 0, Cluster: 0x0013}
	p := append([]byte{0xFD, 0xFF}, aps.Bytes()...)
	p = append(append(p, 0x1E, 0, byte(len(ann))), ann...)
	st, err := r.C.Status(ezsp.SendBroadcast, p)
	if err == nil && st != 0 {
		err = fmt.Errorf("sendBroadcast status 0x%02x", st)
	}
	return err
}
