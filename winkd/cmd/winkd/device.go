package main

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"winkhub/winkd/espapi"
)

const (
	ledDir   = "/sys/class/leds/rgb:status"
	ledState = "/var/lib/winkd/led" // "R G B BRIGHTNESS", restored at start
	iioDir   = "/sys/bus/iio/devices/iio:device0"
)

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readFloat(path string) (float64, bool) {
	v, err := strconv.ParseFloat(readTrim(path), 64)
	return v, err == nil
}

// statusLED exposes the multicolor PWM LED as an RGB light. The kernel
// brightness (0-255) is the light's brightness; multi_intensity is its color.
// The last state is saved to ledState and restored at start, so
// S99wink-led only sets its default when no saved state exists.
func statusLED() *espapi.Light {
	var mu sync.Mutex
	lastOn := 4 // brightness to use for "on" without a level
	read := func() (r, g, b, br int) {
		fmt.Sscan(readTrim(ledDir+"/multi_intensity"), &r, &g, &b)
		br, _ = strconv.Atoi(readTrim(ledDir + "/brightness"))
		return
	}
	write := func(r, g, b, br int) {
		os.WriteFile(ledDir+"/multi_intensity", fmt.Appendf(nil, "%d %d %d", r, g, b), 0)
		os.WriteFile(ledDir+"/brightness", fmt.Appendf(nil, "%d", br), 0)
		os.MkdirAll(filepath.Dir(ledState), 0o755)
		if err := os.WriteFile(ledState, fmt.Appendf(nil, "%d %d %d %d\n", r, g, b, br), 0o644); err != nil {
			log.Printf("led: save: %v", err)
		}
	}
	var r, g, b, br int
	if n, _ := fmt.Sscan(readTrim(ledState), &r, &g, &b, &br); n == 4 {
		write(r, g, b, br)
	}
	return &espapi.Light{
		ObjectID: "status_led",
		Name:     "Status LED",
		Get: func() espapi.LightState {
			mu.Lock()
			defer mu.Unlock()
			r, g, b, br := read()
			mx := max(r, g, b, 1)
			lvl := br
			if lvl == 0 {
				lvl = lastOn
			}
			return espapi.LightState{On: br > 0, Brightness: float32(lvl) / 255,
				Red: float32(r) / float32(mx), Green: float32(g) / float32(mx), Blue: float32(b) / float32(mx)}
		},
		Set: func(st espapi.LightState) {
			mu.Lock()
			defer mu.Unlock()
			mx := max(st.Red, st.Green, st.Blue)
			if mx <= 0 {
				st.Red, st.Green, st.Blue, mx = 1, 1, 1, 1
			}
			c := func(v float32) int { return int(math.Round(float64(v / mx * 255))) }
			br := 0
			if st.On {
				br = int(math.Round(float64(st.Brightness * 255)))
				if br < 1 {
					br = 1
				}
				lastOn = br
			}
			write(c(st.Red), c(st.Green), c(st.Blue), br)
		},
	}
}

func hubSensors() []*espapi.Sensor {
	return []*espapi.Sensor{
		{ObjectID: "cpu_temperature", Name: "CPU temperature", Unit: "°C", DeviceClass: "temperature",
			StateClass: 1, Accuracy: 1, Diagnostic: true, Read: func() (float32, bool) {
				raw, ok1 := readFloat(iioDir + "/in_temp8_raw")
				off, ok2 := readFloat(iioDir + "/in_temp8_offset")
				sc, ok3 := readFloat(iioDir + "/in_temp8_scale")
				// (raw + offset) * scale; mxs-lradc's scale already gives °C
				return float32((raw + off) * sc), ok1 && ok2 && ok3
			}},
		{ObjectID: "uptime", Name: "Uptime", Unit: "s", DeviceClass: "duration", Icon: "mdi:timer-outline",
			StateClass: 2, Diagnostic: true, Read: func() (float32, bool) {
				f := strings.Fields(readTrim("/proc/uptime"))
				if len(f) == 0 {
					return 0, false
				}
				v, err := strconv.ParseFloat(f[0], 64)
				return float32(math.Floor(v)), err == nil
			}},
		{ObjectID: "memory_available", Name: "Memory available", Unit: "MiB", DeviceClass: "data_size",
			StateClass: 1, Accuracy: 1, Diagnostic: true, Icon: "mdi:memory", Read: func() (float32, bool) {
				for _, l := range strings.Split(readTrim("/proc/meminfo"), "\n") {
					if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemAvailable:" {
						kb, err := strconv.ParseFloat(f[1], 64)
						return float32(kb / 1024), err == nil
					}
				}
				return 0, false
			}},
		{ObjectID: "load_1m", Name: "Load (1m)", StateClass: 1, Accuracy: 2, Diagnostic: true,
			Icon: "mdi:cpu-32-bit", Read: func() (float32, bool) {
				f := strings.Fields(readTrim("/proc/loadavg"))
				if len(f) == 0 {
					return 0, false
				}
				v, err := strconv.ParseFloat(f[0], 64)
				return float32(v), err == nil
			}},
	}
}
