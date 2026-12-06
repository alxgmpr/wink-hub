// Package hci runs LE scanning on a Linux HCI device through a raw HCI
// socket (no bluetoothd). It reports every advertising and scan-response
// report the controller delivers.
package hci

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	afBluetooth    = 31
	btprotoHCI     = 1
	solHCI         = 0
	hciFilter      = 2
	hciDevUp       = 0x400448C9 // _IOW('H', 201, int)
	hciGetDevInfo  = 0x800448D3 // _IOR('H', 211, int)
	pktCommand     = 0x01
	pktEvent       = 0x04
	evtCmdComplete = 0x0E
	evtCmdStatus   = 0x0F
	evtLEMeta      = 0x3E
	leAdvReport    = 0x02

	opLESetScanParams = 0x200B
	opLESetScanEnable = 0x200C
)

// Report is one LE advertising report.
type Report struct {
	EventType byte // 0 ADV_IND .. 4 SCAN_RSP
	AddrType  byte // 0 public, 1 random
	Addr      uint64
	Data      []byte
	RSSI      int8
}

type Scanner struct {
	fd     int
	dev    int
	mu     sync.Mutex
	active bool
	cmd    chan []byte // command complete/status events
}

// Open brings hciN up and binds a raw socket to it.
func Open(dev int) (*Scanner, error) {
	fd, err := syscall.Socket(afBluetooth, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, btprotoHCI)
	if err != nil {
		return nil, fmt.Errorf("hci socket: %w", err)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), hciDevUp, uintptr(dev)); e != 0 && e != syscall.EALREADY {
		syscall.Close(fd)
		return nil, fmt.Errorf("HCIDEVUP hci%d: %v", dev, e)
	}
	sa := [6]byte{}
	binary.LittleEndian.PutUint16(sa[0:], afBluetooth)
	binary.LittleEndian.PutUint16(sa[2:], uint16(dev))
	// channel 0 = HCI_CHANNEL_RAW
	if _, _, e := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa[0])), 6); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("bind hci%d: %v", dev, e)
	}
	// struct hci_ufilter { u32 type_mask; u32 event_mask[2]; u16 opcode; } (16 bytes with padding)
	var flt [16]byte
	binary.LittleEndian.PutUint32(flt[0:], 1<<pktEvent)
	binary.LittleEndian.PutUint32(flt[4:], 1<<evtCmdComplete|1<<evtCmdStatus)
	binary.LittleEndian.PutUint32(flt[8:], 1<<(evtLEMeta-32))
	if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd), solHCI, hciFilter, uintptr(unsafe.Pointer(&flt[0])), 16, 0); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("HCI_FILTER: %v", e)
	}
	if err := enableLE(dev); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return &Scanner{fd: fd, dev: dev, cmd: make(chan []byte, 8)}, nil
}

// enableLE sets the kernel's LE-enabled flag through the management
// interface (what bluetoothd does at start). Without it the kernel refuses
// to create LE connections for L2CAP sockets (ECONNREFUSED).
func enableLE(dev int) error {
	fd, err := syscall.Socket(afBluetooth, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, btprotoHCI)
	if err != nil {
		return fmt.Errorf("mgmt socket: %w", err)
	}
	defer syscall.Close(fd)
	sa := [6]byte{}
	binary.LittleEndian.PutUint16(sa[0:], afBluetooth)
	binary.LittleEndian.PutUint16(sa[2:], 0xffff) // HCI_DEV_NONE
	binary.LittleEndian.PutUint16(sa[4:], 3)      // HCI_CHANNEL_CONTROL
	if _, _, e := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa[0])), 6); e != 0 {
		return fmt.Errorf("mgmt bind: %v", e)
	}
	const opSetLE = 0x000D
	cmd := []byte{opSetLE, 0, byte(dev), byte(dev >> 8), 1, 0, 1}
	if _, err := syscall.Write(fd, cmd); err != nil {
		return fmt.Errorf("mgmt set LE: %w", err)
	}
	tv := syscall.NsecToTimeval(int64(3 * time.Second))
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	buf := make([]byte, 64)
	for {
		n, err := syscall.Read(fd, buf)
		if err != nil {
			return fmt.Errorf("mgmt set LE: %w", err)
		}
		// event(2) index(2) len(2), then for Command Complete/Status: opcode(2) status(1)
		if n < 9 {
			continue
		}
		ev, op, st := binary.LittleEndian.Uint16(buf), binary.LittleEndian.Uint16(buf[6:]), buf[8]
		if (ev == 1 || ev == 2) && op == opSetLE {
			if st != 0 {
				return fmt.Errorf("mgmt set LE: status 0x%02x", st)
			}
			return nil
		}
	}
}

// Addr returns the controller's public address, e.g. "00:21:CC:xx:xx:xx".
func (s *Scanner) Addr() (string, error) {
	// struct hci_dev_info starts with u16 dev_id, char name[8], bdaddr_t bdaddr
	// (little endian); the rest is not needed but must fit.
	var di [128]byte
	binary.LittleEndian.PutUint16(di[0:], uint16(s.dev))
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(s.fd), hciGetDevInfo, uintptr(unsafe.Pointer(&di[0]))); e != 0 {
		return "", fmt.Errorf("HCIGETDEVINFO hci%d: %v", s.dev, e)
	}
	a := di[10:16]
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", a[5], a[4], a[3], a[2], a[1], a[0]), nil
}

func (s *Scanner) command(op uint16, params []byte) error {
	for len(s.cmd) > 0 {
		<-s.cmd
	}
	pkt := append([]byte{pktCommand, byte(op), byte(op >> 8), byte(len(params))}, params...)
	if _, err := syscall.Write(s.fd, pkt); err != nil {
		return fmt.Errorf("hci write 0x%04x: %w", op, err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-s.cmd:
			// ev: event code, then params
			switch ev[0] {
			case evtCmdComplete: // ncmd, opcode(2), status
				if len(ev) >= 5 && binary.LittleEndian.Uint16(ev[2:]) == op {
					if ev[4] != 0 {
						return fmt.Errorf("hci 0x%04x: status 0x%02x", op, ev[4])
					}
					return nil
				}
			case evtCmdStatus: // status, ncmd, opcode(2)
				if len(ev) >= 5 && binary.LittleEndian.Uint16(ev[3:]) == op && ev[1] != 0 {
					return fmt.Errorf("hci 0x%04x: status 0x%02x", op, ev[1])
				}
			}
		case <-deadline:
			return fmt.Errorf("hci 0x%04x: no command complete", op)
		}
	}
}

// Start configures and enables LE scanning (continuous, no duplicate filter).
func (s *Scanner) start(active bool) error {
	s.command(opLESetScanEnable, []byte{0, 0}) // may fail if not scanning
	typ := byte(0)
	if active {
		typ = 1
	}
	// interval = window = 0x0060 (60 ms): continuous; Wi-Fi on this combo chip is unused
	if err := s.command(opLESetScanParams, []byte{typ, 0x60, 0x00, 0x60, 0x00, 0x00, 0x00}); err != nil {
		return err
	}
	if err := s.command(opLESetScanEnable, []byte{1, 0}); err != nil {
		return err
	}
	s.active = active
	return nil
}

func (s *Scanner) SetActive(active bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.start(active)
}

// Pause stops scanning so the kernel can initiate an LE connection;
// Resume restarts it in the current mode. The kernel's own connection
// scan leaves scanning disabled afterwards, so call Resume when done.
func (s *Scanner) Pause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.command(opLESetScanEnable, []byte{0, 0})
}

func (s *Scanner) Resume() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.start(s.active)
}

func (s *Scanner) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

var ErrClosed = errors.New("hci: socket closed")

// Run starts a passive scan and calls fn for every report until the socket fails.
func (s *Scanner) Run(fn func(Report)) error {
	errc := make(chan error, 1)
	go func() { errc <- s.read(fn) }()
	if err := s.SetActive(false); err != nil {
		syscall.Close(s.fd)
		<-errc
		return err
	}
	return <-errc
}

func (s *Scanner) Close() error { return syscall.Close(s.fd) }

func (s *Scanner) read(fn func(Report)) error {
	buf := make([]byte, 1024)
	for {
		n, err := syscall.Read(s.fd, buf)
		if err != nil {
			return err
		}
		if n < 3 || buf[0] != pktEvent {
			continue
		}
		code, plen := buf[1], int(buf[2])
		p := buf[3:n]
		if len(p) < plen {
			continue
		}
		p = p[:plen]
		switch code {
		case evtCmdComplete, evtCmdStatus:
			ev := append([]byte{code}, p...)
			select {
			case s.cmd <- ev:
			default:
			}
		case evtLEMeta:
			if len(p) < 2 || p[0] != leAdvReport {
				continue
			}
			parseReports(p[1:], fn)
		}
	}
}

// parseReports walks num_reports sequential reports (the layout Linux and
// real controllers use).
func parseReports(p []byte, fn func(Report)) {
	num := int(p[0])
	p = p[1:]
	for i := 0; i < num && len(p) >= 9; i++ {
		r := Report{EventType: p[0], AddrType: p[1]}
		for j := 7; j >= 2; j-- {
			r.Addr = r.Addr<<8 | uint64(p[j])
		}
		dl := int(p[8])
		if len(p) < 9+dl+1 {
			return
		}
		r.Data = append([]byte(nil), p[9:9+dl]...)
		r.RSSI = int8(p[9+dl])
		p = p[9+dl+1:]
		fn(r)
	}
}
