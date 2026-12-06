package lutron

import (
	"encoding/binary"
	"fmt"
)

// Link layer between lutron-core and the coprocessor (see lutron/PROTOCOL.md):
// 7E | addr | ctrl | payload | crc8 | 7E, with 7E/7D escaped as 7D, b^0x20.
// The check byte is CRC-8/SMBUS (poly 0x07, init 0) over addr+ctrl+payload.

func crc8(b []byte) byte {
	var c byte
	for _, x := range b {
		c ^= x
		for i := 0; i < 8; i++ {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
	}
	return c
}

// Frame is one checked link frame.
type Frame struct {
	Addr, Ctrl byte
	Payload    []byte
}

// IFrame reports whether the frame carries an application message
// (control NS<<4 | 0x08 | NR); RR, SABM and UA frames have bit 7 set.
func (f Frame) IFrame() bool { return f.Ctrl&0x88 == 0x08 }

// Opcode is the application opcode of an I-frame.
func (f Frame) Opcode() (uint16, bool) {
	if !f.IFrame() || len(f.Payload) < 2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(f.Payload), true
}

// Deframer splits a byte stream into frames. Frames with a bad check byte are
// dropped (Bad counts them).
type Deframer struct {
	buf []byte
	esc bool
	Bad int
}

// Feed consumes bytes and returns the complete frames among them.
func (d *Deframer) Feed(p []byte) []Frame {
	var out []Frame
	for _, b := range p {
		switch {
		case b == 0x7E:
			if len(d.buf) >= 3 {
				n := len(d.buf) - 1
				if crc8(d.buf[:n]) == d.buf[n] {
					out = append(out, Frame{Addr: d.buf[0], Ctrl: d.buf[1], Payload: append([]byte(nil), d.buf[2:n]...)})
				} else {
					d.Bad++
				}
			}
			d.buf, d.esc = d.buf[:0], false
		case b == 0x7D:
			d.esc = true
		default:
			if d.esc {
				b ^= 0x20
				d.esc = false
			}
			if len(d.buf) < 1024 {
				d.buf = append(d.buf, b)
			}
		}
	}
	return out
}

// Encode builds a wire frame (used by tests).
func Encode(addr, ctrl byte, payload []byte) []byte {
	body := append([]byte{addr, ctrl}, payload...)
	body = append(body, crc8(body))
	out := []byte{0x7E}
	for _, b := range body {
		if b == 0x7E || b == 0x7D {
			out = append(out, 0x7D, b^0x20)
		} else {
			out = append(out, b)
		}
	}
	return append(out, 0x7E)
}

const opReportEvent = 0x0500

// Report is a coprocessor REPORT_EVENT (0x0500), as captured from a Pico:
//
//	05 00 | seq | serial (4, BE) | component (2, BE) | action | len | data
//
// seq cycles 0x81-0x83; action 0 = press, 1 = release. A held raise/lower
// is one press and one release.
type Report struct {
	Seq       byte
	Serial    uint32
	Component uint16
	Action    byte
	Data      []byte
}

const (
	ActionPress   = 0
	ActionRelease = 1
)

func (r Report) String() string {
	return fmt.Sprintf("serial %d (0x%08X) component %d action %d seq 0x%02X data % X",
		r.Serial, r.Serial, r.Component, r.Action, r.Seq, r.Data)
}

// ParseReport decodes a REPORT_EVENT I-frame.
func ParseReport(f Frame) (Report, bool) {
	op, ok := f.Opcode()
	p := f.Payload
	if !ok || op != opReportEvent || len(p) < 11 {
		return Report{}, false
	}
	r := Report{Seq: p[2], Serial: binary.BigEndian.Uint32(p[3:]), Component: binary.BigEndian.Uint16(p[7:]), Action: p[9]}
	if n := int(p[10]); len(p) >= 11+n {
		r.Data = append([]byte(nil), p[11:11+n]...)
	} else {
		r.Data = append([]byte(nil), p[11:]...)
	}
	return r, true
}
