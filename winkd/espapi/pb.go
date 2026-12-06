// Package espapi implements the server side of the ESPHome native API
// (plaintext framing) with just enough messages for a Bluetooth proxy.
package espapi

import (
	"encoding/binary"
	"errors"
	"math"
)

// Minimal protobuf encoding/decoding: varint, zigzag, length-delimited, fixed32.

type pbuf []byte

func (b pbuf) varint(field int, v uint64) pbuf {
	if v == 0 {
		return b
	}
	b = binary.AppendUvarint(b, uint64(field)<<3)
	return binary.AppendUvarint(b, v)
}

func (b pbuf) forceVarint(field int, v uint64) pbuf {
	b = binary.AppendUvarint(b, uint64(field)<<3)
	return binary.AppendUvarint(b, v)
}

func (b pbuf) sint(field int, v int64) pbuf {
	return b.forceVarint(field, uint64(v<<1)^uint64(v>>63))
}

func (b pbuf) bytes(field int, v []byte) pbuf {
	b = binary.AppendUvarint(b, uint64(field)<<3|2)
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}

func (b pbuf) str(field int, s string) pbuf {
	if s == "" {
		return b
	}
	return b.bytes(field, []byte(s))
}

func (b pbuf) boolean(field int, v bool) pbuf {
	if !v {
		return b
	}
	return b.varint(field, 1)
}

func (b pbuf) fixed32(field int, v uint32) pbuf {
	b = binary.AppendUvarint(b, uint64(field)<<3|5)
	return binary.LittleEndian.AppendUint32(b, v)
}

var errPB = errors.New("espapi: malformed protobuf")

// pmsg is a decoded message: the last value seen for each field, by wire type.
type pmsg struct {
	v   map[int]uint64 // varint
	b   map[int][]byte // length-delimited
	f32 map[int]uint32 // fixed32
}

func (m pmsg) float(f int) float32 { return math.Float32frombits(m.f32[f]) }

func decode(msg []byte) (pmsg, error) {
	out := pmsg{v: map[int]uint64{}, b: map[int][]byte{}, f32: map[int]uint32{}}
	for len(msg) > 0 {
		key, n := binary.Uvarint(msg)
		if n <= 0 {
			return out, errPB
		}
		msg = msg[n:]
		f, wt := int(key>>3), key&7
		switch wt {
		case 0:
			v, n := binary.Uvarint(msg)
			if n <= 0 {
				return out, errPB
			}
			out.v[f], msg = v, msg[n:]
		case 1:
			if len(msg) < 8 {
				return out, errPB
			}
			msg = msg[8:]
		case 2:
			l, n := binary.Uvarint(msg)
			if n <= 0 || l > math.MaxInt32 || uint64(len(msg)-n) < l {
				return out, errPB
			}
			out.b[f] = msg[n : n+int(l)]
			msg = msg[n+int(l):]
		case 5:
			if len(msg) < 4 {
				return out, errPB
			}
			out.f32[f], msg = binary.LittleEndian.Uint32(msg), msg[4:]
		default:
			return out, errPB
		}
	}
	return out, nil
}

func (b pbuf) float(field int, v float32) pbuf {
	if v == 0 {
		return b
	}
	return b.fixed32(field, math.Float32bits(v))
}

func (b pbuf) strs(field int, ss []string) pbuf {
	for _, s := range ss {
		b = b.bytes(field, []byte(s))
	}
	return b
}
