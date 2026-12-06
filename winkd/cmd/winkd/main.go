// winkd: Wink Hub v1 radio daemons.
//
//	winkd zigbee [-tty /dev/ttyAPP4]            run the EM357 as a Zigbee router
//	winkd zigbee-commission -pan .. -extpan .. -channel .. -tc ..   (network key hex on stdin)
//	winkd zigbee-info                           print what the NCP holds (no key material)
//	winkd btproxy [-listen :6053] [-hci 0] [-key file] [-connect=true]
//	                                            ESPHome-API device for Home Assistant: Bluetooth
//	                                            proxy, status LED, hub health sensors
package main

import (
	"bufio"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"log/syslog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"winkhub/winkd/ash"
	"winkhub/winkd/espapi"
	"winkhub/winkd/ezsp"
	"winkhub/winkd/hci"
	"winkhub/winkd/lutron"
	"winkhub/winkd/zigbee"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: winkd zigbee|zigbee-commission|zigbee-info|btproxy|lutron-relay [flags]")
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	tty := fs.String("tty", "/dev/ttyAPP4", "EM357 NCP serial port")
	useSyslog := fs.Bool("syslog", false, "log to syslog instead of stderr")
	switch cmd {
	case "zigbee":
		fs.Parse(args)
		setupLog(*useSyslog, "winkd-zigbee")
		runZigbee(*tty)
	case "zigbee-commission":
		pan := fs.String("pan", "", "PAN ID, hex (e.g. 0xEEEC)")
		ext := fs.String("extpan", "", "extended PAN ID, hex, big-endian as Z2M/zigpy print it")
		ch := fs.Int("channel", 0, "channel 11-26")
		tc := fs.String("tc", "", "trust center (coordinator) IEEE, hex big-endian")
		txp := fs.Int("txpower", 8, "radio TX power dBm")
		fs.Parse(args)
		setupLog(false, "")
		commission(*tty, *pan, *ext, *ch, *tc, *txp)
	case "btproxy":
		listen := fs.String("listen", ":6053", "ESPHome API listen address")
		dev := fs.Int("hci", 0, "HCI device index")
		key := fs.String("key", "", "Noise API key file (base64, created if missing); empty serves plaintext")
		conns := fs.Bool("connect", true, "proxy GATT connections, not just advertisements")
		lut := fs.Bool("lutron", true, "bridge Lutron Picos through lutron-core")
		fs.Parse(args)
		setupLog(*useSyslog, "winkd-btproxy")
		runBTProxy(*listen, *dev, *key, *conns, *lut)
	case "lutron-relay":
		uart := fs.String("uart", "/dev/ttyAPP2", "Lutron coprocessor UART")
		link := fs.String("link", "/dev/ttyLUTRON", "pty symlink for lutron-core")
		events := fs.String("events", lutronReports, "socket to send button reports to")
		trace := fs.String("trace", "", "append every link frame to this file")
		fs.Parse(args)
		setupLog(*useSyslog, "winkd-lutron-relay")
		r := &lutron.Relay{UART: *uart, Link: *link, Events: *events, Trace: *trace, Log: log.Printf}
		log.Fatal(r.Run())
	case "zigbee-info":
		fs.Parse(args)
		setupLog(false, "")
		info(*tty)
	default:
		usage()
	}
}

func setupLog(sys bool, tag string) {
	log.SetFlags(0)
	if sys {
		if w, err := syslog.New(syslog.LOG_INFO|syslog.LOG_DAEMON, tag); err == nil {
			log.SetOutput(w)
			return
		}
	}
	log.SetFlags(log.LstdFlags)
}

func connect(tty string) (*os.File, *ezsp.Client, error) {
	f, err := openTTY(tty, 57600, true)
	if err != nil {
		return nil, nil, err
	}
	link := ash.New(f, log.Printf)
	c := ezsp.New(link, log.Printf)
	sv, err := c.Start()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	log.Printf("zigbee: NCP EmberZNet %d.%d.%d (EZSP v4) on %s", sv>>12, sv>>8&0xF, sv>>4&0xF, tty)
	return f, c, nil
}

func runZigbee(tty string) {
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-sig; close(stop) }()
	backoff := 2 * time.Second
	for {
		f, c, err := connect(tty)
		if err == nil {
			r := &zigbee.Router{C: c, Log: log.Printf}
			if err = r.Setup(); err == nil {
				err = r.Run(stop)
			}
			f.Close()
		}
		select {
		case <-stop:
			log.Printf("zigbee: stopping")
			return
		default:
		}
		if err == zigbee.ErrNotCommissioned {
			log.Printf("%v; retrying in 5 min", err)
			backoff = 5 * time.Minute
		} else {
			log.Printf("zigbee: %v; restarting in %v", err, backoff)
		}
		select {
		case <-stop:
			return
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}

func hexBytes(s string, n int, reverse bool) []byte {
	b, err := hex.DecodeString(strings.TrimPrefix(strings.ToLower(s), "0x"))
	if err != nil || len(b) != n {
		log.Fatalf("bad hex %q (want %d bytes)", s, n)
	}
	if reverse {
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
	}
	return b
}

func commission(tty, pan, ext string, ch int, tc string, txp int) {
	if pan == "" || ext == "" || ch < 11 || ch > 26 || tc == "" {
		log.Fatal("need -pan, -extpan, -channel and -tc")
	}
	pv, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(pan), "0x"), 16, 16)
	if err != nil {
		log.Fatalf("bad -pan: %v", err)
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	fields := strings.Fields(line)
	if len(fields) < 1 {
		log.Fatal("expected network key (32 hex) [sequence] on stdin")
	}
	var key [16]byte
	copy(key[:], hexBytes(fields[0], 16, false))
	seq := 0
	if len(fields) > 1 {
		seq, _ = strconv.Atoi(fields[1])
	}
	f, c, err := connect(tty)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	r := &zigbee.Router{C: c, Log: log.Printf}
	if err := r.Setup(); err != nil {
		log.Fatal(err)
	}
	var n ezsp.NetworkParameters
	copy(n.ExtPAN[:], hexBytes(ext, 8, true))
	n.PAN, n.TxPower, n.Channel, n.Channels = uint16(pv), int8(txp), byte(ch), 1<<uint(ch)
	var tcEUI [8]byte
	copy(tcEUI[:], hexBytes(tc, 8, true))
	nid, err := r.Commission(n, key, byte(seq), tcEUI)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("commissioned as router 0x%04x; device announce sent. Start the zigbee daemon to serve the interview.", nid)
}

func info(tty string) {
	f, c, err := connect(tty)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	r := &zigbee.Router{C: c, Log: log.Printf}
	if err := r.Setup(); err != nil {
		log.Fatal(err)
	}
	st, err := c.Status(ezsp.NetworkInit, nil)
	if err != nil {
		log.Fatal(err)
	}
	if st == ezsp.StatusNotJoined {
		fmt.Println("not commissioned")
		return
	}
	deadline := time.After(10 * time.Second)
	for up := false; !up; {
		select {
		case cb := <-c.Callbacks():
			up = cb.ID == ezsp.StackStatusHandler && len(cb.Params) > 0 && cb.Params[0] == ezsp.StatusNetworkUp
		case <-deadline:
			log.Fatal("network did not come up")
		}
	}
	eui, _ := c.Command(ezsp.GetEui64, nil)
	id, _ := c.Command(ezsp.GetNodeID, nil)
	p, _ := c.Command(ezsp.GetNetworkParameters, nil)
	n := ezsp.ParseNetworkParameters(p[2:])
	e := make([]byte, 8)
	for i := range e {
		e[i] = eui[7-i]
	}
	ep := make([]byte, 8)
	for i := range ep {
		ep[i] = n.ExtPAN[7-i]
	}
	fmt.Printf("eui64 %x node 0x%04x type %d channel %d pan 0x%04x extpan %x txpower %d\n",
		e, uint16(id[0])|uint16(id[1])<<8, p[1], n.Channel, n.PAN, ep, n.TxPower)
}

const version = "2026.12.0"

func runBTProxy(listen string, dev int, keyFile string, conns, lut bool) {
	sc, err := hci.Open(dev)
	if err != nil {
		log.Fatal(err)
	}
	btmac, err := sc.Addr()
	if err != nil {
		log.Fatal(err)
	}
	// HA keys the ESPHome device on its MAC: use eth0's (set in the DT).
	mac := btmac
	if ifc, err := net.InterfaceByName("eth0"); err == nil && len(ifc.HardwareAddr) == 6 {
		mac = strings.ToUpper(ifc.HardwareAddr.String())
	}
	srv := &espapi.Server{
		Info: espapi.Info{Name: "wink-hub", FriendlyName: "Wink Hub", MAC: mac,
			BTMAC: btmac, Model: "Wink Hub v1 (BCM4334)", Manufacturer: "Wink", Version: version},
		Scanner: sc, Log: log.Printf,
		Lights:  []*espapi.Light{statusLED()},
		Sensors: hubSensors(),
	}
	if keyFile != "" {
		if srv.Key, err = espapi.LoadOrCreateKey(keyFile); err != nil {
			log.Fatal(err)
		}
	}
	if conns {
		srv.Dial = hci.DialATT
	}
	if lut {
		lutronBridge(srv)
	}
	go func() {
		for {
			srv.UpdateSensors()
			time.Sleep(time.Minute)
		}
	}()
	l, err := net.Listen("tcp", listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("btproxy: ESPHome API on %s (encrypted %v), scanning on hci%d (%s), mac %s, connections %v",
		listen, srv.Key != nil, dev, btmac, mac, conns)
	go func() { log.Fatal(srv.Serve(l)) }()

	// Batch reports like ESPHome does: flush every 100 ms or at 16 entries.
	reports := make(chan hci.Report, 256)
	go func() {
		var batch []espapi.Advertisement
		t := time.NewTicker(100 * time.Millisecond)
		for {
			select {
			case r := <-reports:
				batch = append(batch, espapi.Advertisement{Address: r.Addr, AddressType: uint32(r.AddrType & 1), RSSI: r.RSSI, Data: r.Data})
				if len(batch) < 16 {
					continue
				}
			case <-t.C:
			}
			srv.Publish(batch)
			batch = batch[:0]
		}
	}()
	// The kernel's own connection scan can leave scanning off; restart it
	// if reports stop.
	var last atomic.Int64
	last.Store(time.Now().Unix())
	go func() {
		for range time.Tick(5 * time.Second) {
			if time.Since(time.Unix(last.Load(), 0)) > 15*time.Second {
				if err := sc.Resume(); err != nil {
					log.Printf("btproxy: restart scan: %v", err)
				}
				last.Store(time.Now().Unix())
			}
		}
	}()
	err = sc.Run(func(r hci.Report) {
		last.Store(time.Now().Unix())
		select {
		case reports <- r:
		default:
		}
	})
	log.Fatalf("btproxy: scanner stopped: %v", err)
}
