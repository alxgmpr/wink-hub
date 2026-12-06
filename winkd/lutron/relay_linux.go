package lutron

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Relay sits between lutron-core and the coprocessor UART: lutron-core opens
// a pty (Link, a symlink) instead of the UART, and every byte is passed
// through unchanged. Frames from the coprocessor are decoded on the side;
// REPORT_EVENTs (button presses) go as JSON datagrams to Events, which
// lutron-core itself never forwards to its clients.
type Relay struct {
	UART   string // e.g. /dev/ttyAPP2
	Link   string // symlink to the pty slave, opened by lutron-core
	Events string // unixgram socket of the consumer (winkd btproxy)
	Trace  string // optional file: every frame, both directions
	Log    func(string, ...any)
}

// Linux termios bits the syscall package lacks.
const (
	cRTSCTS = 0x80000000
	cBAUD   = 0x100f
)

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// makeRaw sets 8N1 raw mode, at baud if non-zero.
func makeRaw(f *os.File, baud uint32) error {
	var t syscall.Termios
	if err := ioctl(f.Fd(), syscall.TCGETS, unsafe.Pointer(&t)); err != nil {
		return fmt.Errorf("TCGETS %s: %w", f.Name(), err)
	}
	t.Iflag, t.Oflag, t.Lflag = 0, 0, 0
	t.Cflag = t.Cflag&^(syscall.CSIZE|syscall.PARENB|syscall.CSTOPB|cRTSCTS) | syscall.CS8 | syscall.CREAD | syscall.CLOCAL
	if baud != 0 {
		t.Cflag = t.Cflag&^cBAUD | baud
		t.Ispeed, t.Ospeed = baud, baud
	}
	t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 1, 0
	if err := ioctl(f.Fd(), syscall.TCSETS, unsafe.Pointer(&t)); err != nil {
		return fmt.Errorf("TCSETS %s: %w", f.Name(), err)
	}
	return nil
}

func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock int32
	if err := ioctl(master.Fd(), syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("TIOCSPTLCK: %w", err)
	}
	var n uint32
	if err := ioctl(master.Fd(), syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("TIOCGPTN: %w", err)
	}
	// Held open so the master never sees a hangup while lutron-core
	// (re)opens the slave.
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	if err := makeRaw(slave, 0); err != nil {
		master.Close()
		slave.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// Run relays until either side fails.
func (r *Relay) Run() error {
	uart, err := os.OpenFile(r.UART, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return err
	}
	defer uart.Close()
	if err := makeRaw(uart, syscall.B115200); err != nil {
		return err
	}
	master, slave, err := openPTY()
	if err != nil {
		return err
	}
	defer master.Close()
	defer slave.Close()
	os.Remove(r.Link)
	if err := os.Symlink(slave.Name(), r.Link); err != nil {
		return err
	}
	defer os.Remove(r.Link)
	r.Log("lutron-relay: %s <-> %s (%s)", r.UART, r.Link, slave.Name())

	var trace *os.File
	if r.Trace != "" {
		if trace, err = os.OpenFile(r.Trace, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644); err != nil {
			return err
		}
		defer trace.Close()
	}
	frames := make(chan tagged, 64)
	errc := make(chan error, 2)
	go pump(master, uart, "tx", frames, errc) // lutron-core -> coprocessor
	go pump(uart, master, "rx", frames, errc) // coprocessor -> lutron-core
	var last map[string]string = map[string]string{}
	for {
		select {
		case err := <-errc:
			return err
		case t := <-frames:
			if trace != nil {
				fmt.Fprintf(trace, "%s %s %02X %02X %s\n", time.Now().Format("15:04:05.000"), t.dir,
					t.f.Addr, t.f.Ctrl, hex.EncodeToString(t.f.Payload))
			}
			if t.dir != "rx" {
				continue
			}
			// A retransmitted I-frame repeats control byte and payload.
			key := fmt.Sprintf("%02X%x", t.f.Ctrl, t.f.Payload)
			if last[t.dir] == key {
				continue
			}
			last[t.dir] = key
			if rep, ok := ParseReport(t.f); ok {
				r.Log("lutron-relay: report %v", rep)
				r.send(rep)
			}
		}
	}
}

type tagged struct {
	dir string
	f   Frame
}

func pump(src, dst *os.File, dir string, frames chan<- tagged, errc chan<- error) {
	var d Deframer
	buf := make([]byte, 512)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				errc <- fmt.Errorf("%s write: %w", dir, werr)
				return
			}
			for _, f := range d.Feed(buf[:n]) {
				select {
				case frames <- tagged{dir, f}:
				default: // never block the byte path
				}
			}
		}
		if err != nil {
			errc <- fmt.Errorf("%s read: %w", dir, err)
			return
		}
	}
}

// ReportMsg is the datagram sent to Events.
type ReportMsg struct {
	Serial    uint32 `json:"serial"`
	Component uint16 `json:"component"`
	Action    byte   `json:"action"` // 0 press, 1 release
	Data      string `json:"data"`
}

func (r *Relay) send(rep Report) {
	if r.Events == "" {
		return
	}
	b, _ := json.Marshal(ReportMsg{rep.Serial, rep.Component, rep.Action, hex.EncodeToString(rep.Data)})
	c, err := net.Dial("unixgram", r.Events)
	if err != nil {
		return // consumer not running
	}
	c.Write(b)
	c.Close()
}

// ListenReports receives the relay's datagrams on path.
func ListenReports(path string, fn func(ReportMsg)) error {
	os.Remove(path)
	c, err := net.ListenPacket("unixgram", path)
	if err != nil {
		return err
	}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			var m ReportMsg
			if json.Unmarshal(buf[:n], &m) == nil {
				fn(m)
			}
		}
	}()
	return nil
}
