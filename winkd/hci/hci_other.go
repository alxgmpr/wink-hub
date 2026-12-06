//go:build !linux

package hci

import (
	"errors"
	"time"
)

type Report struct {
	EventType, AddrType byte
	Addr                uint64
	Data                []byte
	RSSI                int8
}

type Scanner struct{}

func Open(int) (*Scanner, error)        { return nil, errors.New("hci: linux only") }
func (*Scanner) Run(func(Report)) error { return errors.New("hci: linux only") }
func (*Scanner) SetActive(bool) error   { return errors.New("hci: linux only") }
func (*Scanner) Active() bool           { return false }
func (*Scanner) Addr() (string, error)  { return "", errors.New("hci: linux only") }
func (*Scanner) Close() error           { return nil }
func (*Scanner) Pause() error           { return nil }
func (*Scanner) Resume() error          { return nil }

func DialATT(uint64, bool, time.Duration, <-chan struct{}) (*ATT, error) {
	return nil, errors.New("hci: linux only")
}
