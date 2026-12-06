// Package lutron drives the stock Wink lutron-core (Clear Connect coprocessor
// on ttyAPP2) through its JSON client, pairs Pico remotes, and turns their
// button presses into events.
package lutron

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Core is one persistent interactive lutron-core-client session: requests
// and unsolicited reports (pairing, button presses) arrive on it.
type Core struct {
	Client string // lutron-core-client wrapper
	Sock   string // lutron-core socket
	DB     string // lutron-core SQLite database (read-only use)
	Log    func(string, ...any)
	// OnEvent gets every message nobody is waiting for.
	OnEvent func(cmd string, args map[string]any)

	mu      sync.Mutex
	w       io.Writer
	waiters map[string][]chan map[string]any
	pairing bool
}

// Run keeps the client session up until stop is closed.
func (c *Core) Run(stop <-chan struct{}) {
	for {
		err := c.session(stop)
		select {
		case <-stop:
			return
		default:
		}
		c.Log("lutron: client session ended: %v; restarting", err)
		time.Sleep(5 * time.Second)
	}
}

func (c *Core) session(stop <-chan struct{}) error {
	cmd := exec.Command(c.Client, "-s", c.Sock, "-i")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	c.mu.Lock()
	c.w = in
	c.mu.Unlock()
	done := make(chan struct{})
	go func() {
		select {
		case <-stop:
			cmd.Process.Kill()
		case <-done:
		}
	}()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		i := strings.Index(line, "RX: ")
		if i < 0 {
			continue
		}
		var m struct {
			Cmd  string         `json:"cmd"`
			Args map[string]any `json:"args"`
		}
		if err := json.Unmarshal([]byte(line[i+4:]), &m); err != nil {
			c.Log("lutron: unparsed: %s", line[i+4:])
			continue
		}
		c.deliver(m.Cmd, m.Args)
	}
	close(done)
	c.mu.Lock()
	c.w = nil
	c.mu.Unlock()
	cmd.Wait()
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("client exited")
}

func (c *Core) deliver(cmd string, args map[string]any) {
	c.mu.Lock()
	if q := c.waiters[cmd]; len(q) > 0 {
		ch := q[0]
		c.waiters[cmd] = q[1:]
		c.mu.Unlock()
		ch <- args
		return
	}
	c.mu.Unlock()
	c.Log("lutron: event %s %v", cmd, args)
	if c.OnEvent != nil {
		c.OnEvent(cmd, args)
	}
}

func (c *Core) wait(cmd string) chan map[string]any {
	ch := make(chan map[string]any, 1)
	c.mu.Lock()
	if c.waiters == nil {
		c.waiters = map[string][]chan map[string]any{}
	}
	c.waiters[cmd] = append(c.waiters[cmd], ch)
	c.mu.Unlock()
	return ch
}

func (c *Core) unwait(cmd string, ch chan map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.waiters[cmd]
	for i := range q {
		if q[i] == ch {
			c.waiters[cmd] = append(q[:i:i], q[i+1:]...)
			return
		}
	}
}

func (c *Core) send(cmd string, args any) error {
	if args == nil {
		args = struct{}{}
	}
	b, err := json.Marshal(map[string]any{"cmd": cmd, "args": args})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w == nil {
		return errors.New("lutron: client not connected")
	}
	_, err = c.w.Write(append(b, '\n'))
	return err
}

// Request sends cmd and waits for a message named reply.
func (c *Core) Request(cmd string, args any, reply string, timeout time.Duration) (map[string]any, error) {
	ch := c.wait(reply)
	if err := c.send(cmd, args); err != nil {
		c.unwait(reply, ch)
		return nil, err
	}
	select {
	case a := <-ch:
		return a, nil
	case <-time.After(timeout):
		c.unwait(reply, ch)
		return nil, fmt.Errorf("lutron: no %s to %s", reply, cmd)
	}
}

func num(a map[string]any, k string) (int64, bool) {
	switch v := a[k].(type) {
	case float64:
		return int64(v), true
	case string:
		n, err := strconv.ParseInt(v, 0, 64)
		return n, err == nil
	}
	return 0, false
}

// statusUnsupported is the AddressDeviceResponse/DevicePresentResponse status
// for a device class that matches no supported DeviceInfo row.
const statusUnsupported = 12

// Pair enters addressing mode, waits for one device to report itself (the
// user holds a Pico button), addresses it, and leaves addressing mode.
func (c *Core) Pair(timeout time.Duration, status func(string)) (serial int64, err error) {
	c.mu.Lock()
	if c.pairing {
		c.mu.Unlock()
		return 0, errors.New("pairing already running")
	}
	c.pairing = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.pairing = false
		c.mu.Unlock()
	}()
	// This lutron-core reports the held device as DevicePresentResponse;
	// ReportDeviceOOB is the out-of-band variant.
	oob := c.wait("ReportDeviceOOB")
	defer c.unwait("ReportDeviceOOB", oob)
	present := c.wait("DevicePresentResponse")
	defer c.unwait("DevicePresentResponse", present)
	r, err := c.Request("RequestEnterAddressingMode", nil, "AddressingModeResponse", 20*time.Second)
	if err != nil {
		return 0, err
	}
	if st, _ := num(r, "Status"); st != 0 {
		return 0, fmt.Errorf("enter addressing: status %d", st)
	}
	defer c.Request("RequestExitAddressingMode", nil, "ExitAddressingModeResponse", 20*time.Second)
	status("pairing: hold the Pico's bottom (off) button until its LED flashes")
	var dev map[string]any
	select {
	case dev = <-oob:
	case dev = <-present:
	case <-time.After(timeout):
		return 0, errors.New("no device reported itself")
	}
	c.Log("lutron: device reported: %v", dev)
	serial, ok1 := num(dev, "SerialNumber")
	class, ok2 := num(dev, "DeviceClass")
	if !ok1 || !ok2 {
		return 0, fmt.Errorf("unexpected device report %v", dev)
	}
	status(fmt.Sprintf("pairing: addressing device %d", serial))
	r, err = c.Request("RequestAddressDevice", map[string]any{
		"Name": fmt.Sprintf("Pico %d", serial), "SerialNumber": serial, "DeviceClass": class,
	}, "AddressDeviceResponse", 60*time.Second)
	if err != nil {
		return 0, err
	}
	if st, _ := num(r, "Status"); st != 0 {
		if st == statusUnsupported {
			return 0, fmt.Errorf("device %d has class 0x%08X, which lutron-core's catalogue lacks (add it to catalog-extra.sql)", serial, class)
		}
		return 0, fmt.Errorf("address device %d: status %d (%v)", serial, st, r)
	}
	return serial, nil
}

// Unpair removes a device from the system.
func (c *Core) Unpair(serial int64) error {
	r, err := c.Request("RequestUnaddressDevice", map[string]any{"SerialNumber": serial}, "UnaddressDeviceResponse", 60*time.Second)
	if err != nil {
		return err
	}
	if st, _ := num(r, "Status"); st != 0 {
		return fmt.Errorf("unaddress %d: status %d", serial, st)
	}
	return nil
}

// Button is one physical Pico button.
type Button struct {
	Component int // Lutron component number (2 = top/on ... 6 = lower)
	Type      int // 5 preset, 6 raise, 7 lower
	PresetIDs []int64
	Event     string // event type name, e.g. "on", "favorite", "raise"
}

type Pico struct {
	Serial  int64
	Name    string
	Model   string
	Buttons []Button
}

// buttonName names Pico buttons the way the Lutron Caséta integration does.
func buttonName(model string, comp, typ int) string {
	switch typ {
	case 6:
		return "raise"
	case 7:
		return "lower"
	}
	switch {
	case strings.HasPrefix(model, "1 Button"):
		return "button"
	case comp == 2:
		return "on"
	case comp == 3:
		return "favorite"
	case comp == 4:
		return "off"
	}
	return fmt.Sprintf("button_%d", comp)
}

// Picos lists paired Pico remotes with their buttons and preset IDs.
func (c *Core) Picos() ([]Pico, error) {
	q := `SELECT d.SerialNumber, d.Name, di.ModelNumber, bi.ComponentNumber, bi.ButtonTypeID, IFNULL(p.PresetID, -1)
FROM Device d JOIN DeviceInfo di USING(DeviceInfoID)
JOIN Button b ON b.DeviceID = d.DeviceID JOIN ButtonInfo bi ON bi.ButtonInfoID = b.ButtonInfoID
LEFT JOIN Preset p ON p.ProgrammingModelID = b.ProgrammingModelID
WHERE di.XMLDescription LIKE 'PICO%' ORDER BY d.SerialNumber, bi.ComponentNumber;`
	out, err := exec.Command("sqlite3", "-readonly", "-separator", "\t", c.DB, q).Output()
	if err != nil {
		return nil, fmt.Errorf("sqlite3: %w", err)
	}
	var picos []Pico
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 6 {
			continue
		}
		serial, _ := strconv.ParseInt(f[0], 10, 64)
		comp, _ := strconv.Atoi(f[3])
		typ, _ := strconv.Atoi(f[4])
		preset, _ := strconv.ParseInt(f[5], 10, 64)
		if len(picos) == 0 || picos[len(picos)-1].Serial != serial {
			picos = append(picos, Pico{Serial: serial, Name: f[1], Model: f[2]})
		}
		p := &picos[len(picos)-1]
		if n := len(p.Buttons); n == 0 || p.Buttons[n-1].Component != comp {
			p.Buttons = append(p.Buttons, Button{Component: comp, Type: typ, Event: buttonName(p.Model, comp, typ)})
		}
		if preset >= 0 {
			b := &p.Buttons[len(p.Buttons)-1]
			b.PresetIDs = append(b.PresetIDs, preset)
		}
	}
	return picos, nil
}

// Resolve maps an incoming report to (pico serial, event type). lutron-core
// reports Pico presses by preset (PresetActivate) or as raise/lower/stop.
func Resolve(picos []Pico, cmd string, args map[string]any) (int64, string, bool) {
	ids := []int64{}
	for _, k := range []string{"PresetID", "ObjectId", "ObjectID"} {
		if v, ok := num(args, k); ok {
			ids = append(ids, v)
		}
	}
	for _, p := range picos {
		for _, b := range p.Buttons {
			for _, pid := range b.PresetIDs {
				for _, id := range ids {
					if id != pid {
						continue
					}
					switch cmd {
					case "PresetActivate":
						return p.Serial, b.Event, true
					case "Raise", "Lower":
						return p.Serial, b.Event, true
					case "RaiseLowerStop":
						return p.Serial, b.Event + "_release", true
					}
				}
			}
		}
	}
	return 0, "", false
}

// EventTypes lists the event types a Pico's entity can fire.
func (p Pico) EventTypes() []string {
	var t []string
	for _, b := range p.Buttons {
		t = append(t, b.Event)
		if b.Type == 6 || b.Type == 7 {
			t = append(t, b.Event+"_release")
		}
	}
	return t
}
