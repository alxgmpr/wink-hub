package hci

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

// fakePeer answers ATT requests from a tiny attribute table:
// 0x0001 service 0x1800, 0x0002 char decl -> 0x0003 Device Name (read),
// 0x0010 service 0x180F, 0x0011 char decl -> 0x0012 Battery Level (read|notify),
// 0x0013 CCCD.
type fakePeer struct {
	in    chan []byte // PDUs from the client
	out   chan []byte // PDUs to the client
	other chan []byte // client PDUs that are not requests (e.g. its error responses)
}

func (f *fakePeer) Read(p []byte) (int, error) {
	b, ok := <-f.out
	if !ok {
		return 0, io.EOF
	}
	return copy(p, b), nil
}
func (f *fakePeer) Write(p []byte) (int, error) { f.in <- append([]byte(nil), p...); return len(p), nil }
func (f *fakePeer) Close() error                { return nil }

func errRsp(op byte, h uint16, code byte) []byte {
	return []byte{attErrorRsp, op, byte(h), byte(h >> 8), code}
}

func (f *fakePeer) serve() {
	name := []byte("a fairly long device name that does not fit in one PDU")
	for q := range f.in {
		h := func(i int) uint16 { return binary.LittleEndian.Uint16(q[i:]) }
		switch q[0] {
		case attMTUReq:
			f.out <- []byte{attMTURsp, 23, 0}
		case attReadByGroupReq:
			switch h(1) {
			case 1:
				f.out <- []byte{attReadByGroupRsp, 6, 1, 0, 2, 0, 0x00, 0x18, 0x10, 0, 0x13, 0, 0x0f, 0x18}
			default:
				f.out <- errRsp(q[0], h(1), attErrAttrNotFound)
			}
		case attReadByTypeReq:
			switch h(1) {
			case 1:
				f.out <- []byte{attReadByTypeRsp, 7, 2, 0, 0x02, 3, 0, 0x00, 0x2a}
			case 0x10:
				f.out <- []byte{attReadByTypeRsp, 7, 0x11, 0, 0x12, 0x12, 0, 0x19, 0x2a}
			default:
				f.out <- errRsp(q[0], h(1), attErrAttrNotFound)
			}
		case attFindInfoReq:
			if h(1) == 0x13 {
				f.out <- []byte{attFindInfoRsp, 1, 0x13, 0, 0x02, 0x29}
			} else {
				f.out <- errRsp(q[0], h(1), attErrAttrNotFound)
			}
		case attReadReq:
			f.out <- append([]byte{attReadRsp}, name[:22]...)
		case attReadBlobReq:
			off := int(h(3))
			end := min(off+22, len(name))
			f.out <- append([]byte{attReadBlobRsp}, name[off:end]...)
		case attWriteReq:
			f.out <- []byte{attWriteRsp}
		default:
			f.other <- q
		}
	}
}

func TestATTDiscoverReadNotify(t *testing.T) {
	p := &fakePeer{in: make(chan []byte, 4), out: make(chan []byte, 4), other: make(chan []byte, 4)}
	go p.serve()
	a := newATT(p)
	notes := make(chan []byte, 1)
	a.Notify = func(h uint16, d []byte) {
		if h == 0x12 {
			notes <- d
		}
	}
	go a.run()
	if err := a.ExchangeMTU(); err != nil || a.MTU != 23 {
		t.Fatalf("mtu %d %v", a.MTU, err)
	}
	svcs, err := a.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(svcs) != 2 || svcs[1].UUID != uuid16(0x180f) || len(svcs[1].Characteristics) != 1 {
		t.Fatalf("services %+v", svcs)
	}
	bl := svcs[1].Characteristics[0]
	if bl.Handle != 0x12 || bl.Props != 0x12 || len(bl.Descriptors) != 1 || bl.Descriptors[0].Handle != 0x13 ||
		bl.Descriptors[0].UUID != uuid16(0x2902) {
		t.Fatalf("battery char %+v", bl)
	}
	if svcs[0].Characteristics[0].Descriptors != nil {
		t.Fatalf("device name has descriptors %+v", svcs[0].Characteristics[0])
	}
	v, err := a.Read(3)
	if err != nil || !bytes.Equal(v, []byte("a fairly long device name that does not fit in one PDU")) {
		t.Fatalf("read %q %v", v, err)
	}
	if err := a.Write(0x13, []byte{1, 0}, true); err != nil {
		t.Fatal(err)
	}
	p.out <- []byte{attNotify, 0x12, 0, 87}
	if d := <-notes; !bytes.Equal(d, []byte{87}) {
		t.Fatalf("notify %x", d)
	}
	// A request from the peer gets "request not supported".
	p.out <- []byte{attReadReq, 1, 0}
	if r := <-p.other; !bytes.Equal(r, errRsp(attReadReq, 1, attErrReqNotSupp)) {
		t.Fatalf("reply to peer request %x", r)
	}
}

func TestUUID16(t *testing.T) {
	u := uuid16(0x2902) // 00002902-0000-1000-8000-00805f9b34fb
	if u[0] != 0x0000290200001000 || u[1] != 0x800000805f9b34fb {
		t.Fatalf("%x", u)
	}
}
