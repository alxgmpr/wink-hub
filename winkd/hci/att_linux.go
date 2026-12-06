package hci

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

const (
	btprotoL2CAP   = 0
	attCID         = 4
	bdaddrLEPublic = 1
	bdaddrLERandom = 2
)

// l2fd is an L2CAP SEQPACKET socket: one ATT PDU per read/write.
type l2fd int

func (f l2fd) Read(p []byte) (int, error)  { return syscall.Read(int(f), p) }
func (f l2fd) Write(p []byte) (int, error) { return syscall.Write(int(f), p) }
func (f l2fd) Close() error {
	syscall.Shutdown(int(f), syscall.SHUT_RDWR)
	return syscall.Close(int(f))
}

// struct sockaddr_l2 { sa_family_t; __le16 psm; bdaddr_t; __le16 cid; __u8 bdaddr_type; }
func sockaddrL2(addr uint64, typ byte) [14]byte {
	var sa [14]byte
	binary.LittleEndian.PutUint16(sa[0:], afBluetooth)
	for i := 0; i < 6; i++ {
		sa[4+i] = byte(addr >> (8 * i)) // bdaddr_t is little endian
	}
	binary.LittleEndian.PutUint16(sa[10:], attCID)
	sa[12] = typ
	return sa
}

// DialATT opens an LE link to addr (ESPHome integer form, MSB first) and
// returns a GATT client on its ATT channel, with the MTU negotiated. The
// kernel creates the connection; cancel aborts the attempt.
func DialATT(addr uint64, random bool, timeout time.Duration, cancel <-chan struct{}) (*ATT, error) {
	fd, err := syscall.Socket(afBluetooth, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, btprotoL2CAP)
	if err != nil {
		return nil, fmt.Errorf("l2cap socket: %w", err)
	}
	local := sockaddrL2(0, bdaddrLEPublic)
	if _, _, e := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&local[0])), uintptr(len(local))); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("l2cap bind: %v", e)
	}
	tv := syscall.NsecToTimeval(timeout.Nanoseconds())
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_SNDTIMEO, &tv) // bounds connect()
	typ := byte(bdaddrLEPublic)
	if random {
		typ = bdaddrLERandom
	}
	remote := sockaddrL2(addr, typ)
	done := make(chan struct{})
	go func() {
		select {
		case <-cancel:
			syscall.Shutdown(fd, syscall.SHUT_RDWR)
		case <-done:
		}
	}()
	_, _, e := syscall.Syscall(syscall.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(&remote[0])), uintptr(len(remote)))
	close(done)
	if e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("l2cap connect: %v", e)
	}
	var zero syscall.Timeval
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_SNDTIMEO, &zero)
	a := newATT(l2fd(fd))
	go a.run()
	if err := a.ExchangeMTU(); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}
