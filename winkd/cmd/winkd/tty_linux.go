package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// openTTY opens a serial port raw 8N1 at the given baud, optionally with
// XON/XOFF software flow control (the EM357 NCP image uses it).
func openTTY(path string, baud uint32, xonxoff bool) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	var t syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&t))); e != 0 {
		f.Close()
		return nil, fmt.Errorf("TCGETS %s: %v", path, e)
	}
	speeds := map[uint32]uint32{9600: syscall.B9600, 57600: syscall.B57600, 115200: syscall.B115200}
	sp, ok := speeds[baud]
	if !ok {
		f.Close()
		return nil, fmt.Errorf("unsupported baud %d", baud)
	}
	t.Iflag = 0
	if xonxoff {
		t.Iflag = syscall.IXON | syscall.IXOFF
	}
	t.Oflag, t.Lflag = 0, 0
	t.Cflag = sp | syscall.CS8 | syscall.CREAD | syscall.CLOCAL
	t.Ispeed, t.Ospeed = sp, sp
	t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 1, 0
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TCSETS, uintptr(unsafe.Pointer(&t))); e != 0 {
		f.Close()
		return nil, fmt.Errorf("TCSETS %s: %v", path, e)
	}
	syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x540B, 2) // TCFLSH TCIOFLUSH
	return f, nil
}
