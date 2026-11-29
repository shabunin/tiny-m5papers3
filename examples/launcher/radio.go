package main

import (
	"github.com/shabunin/tiny-m5papers3/ui"
	"strconv"
	"strings"
	"time"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/radio"
)

// WiFi network for "Set clock" in the WiFi app, set at build time:
// tinygo build -ldflags "-X main.wifiSSID=... -X main.wifiPassword=...".
var (
	wifiSSID     string
	wifiPassword string
)

// Zone converts network time (UTC) to the local time the RTC keeps.
var Zone = TimeZone{Offset: 2 * time.Hour, EUSummer: true}

// Once the radio is on, setting the time (after NTP, for example) must not
// move time.Now, which the radio drivers use as their clock: see
// papers3.SteadyClock.
func init() { papers3.SteadyClock = radio.Active }

// TimeZone is a fixed offset from UTC, optionally with EU summer time.
type TimeZone struct {
	Offset time.Duration // standard time, east of UTC
	// EUSummer adds an hour from the last Sunday in March to the last
	// Sunday in October (01:00 UTC both), as in the European Union.
	EUSummer bool
}

// Local converts t to local wall-clock time, labelled UTC like the RTC.
func (z TimeZone) Local(t time.Time) time.Time {
	t = t.UTC()
	l := t.Add(z.Offset)
	if z.EUSummer && euSummer(t) {
		l = l.Add(time.Hour)
	}
	return l
}

func euSummer(utc time.Time) bool {
	y := utc.Year()
	start := lastSunday(y, time.March).Add(time.Hour)
	end := lastSunday(y, time.October).Add(time.Hour)
	return !utc.Before(start) && utc.Before(end)
}

func lastSunday(y int, m time.Month) time.Time {
	last := time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	return last.AddDate(0, 0, -int(last.Weekday()))
}

// Layout of the radio apps.
const (
	radioMsgY = ui.HeaderH + 44
	radioTop  = ui.HeaderH + 72
	radioRow  = 54
	radioBtnH = 54
	radioBtnY = 70 // from the bottom
	radioPadX = 16
)

// radioJob runs a slow radio call in the background; the app polls it in
// Tick.
type radioJob struct {
	what string // shown while it runs, "" when idle
	done chan func()
}

// radioWork runs all radio jobs, one after the other, on one goroutine that
// lives on. The radio drivers leave pointers into the stack of the goroutine
// that called them in their memory arena, which TinyGo's conservative GC
// scans: with a new goroutine per job, the dead goroutines' stacks stayed
// allocated (measured: 12 KB more heap in use after each scan, out of memory
// after a few).
var radioWork chan func()

func (j *radioJob) start(what string, work func() func()) {
	if radioWork == nil {
		radioWork = make(chan func(), 4)
		go func() {
			for w := range radioWork {
				w()
			}
		}()
	}
	j.what = what
	done := make(chan func(), 1)
	j.done = done
	radioWork <- func() { done <- work() }
}

// poll runs the job's result function once it is done; it reports whether
// that happened.
func (j *radioJob) poll() bool {
	if j.done == nil {
		return false
	}
	select {
	case apply := <-j.done:
		j.done = nil
		j.what = ""
		apply()
		return true
	default:
		return false
	}
}

func (j *radioJob) busy() bool { return j.done != nil }

// drawBars draws a 4-bar signal meter with its bottom left corner at (x, y).
func drawBars(c gfx.Canvas, x, y, bars int) {
	for i := range 4 {
		h := 8 + 6*i
		level := gfx.Light
		if i < bars {
			level = gfx.Black
		}
		gfx.Rect(c, x+i*10, y-h, 7, h, level)
	}
}

// radioMessage draws the status line of a radio app.
func radioMessage(s *ui.System, msg string) {
	w, _ := s.Size()
	gfx.Rect(s.D, 0, radioMsgY-30, w, 40, gfx.White)
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, radioMsgY, msg, gfx.Dark)
}

// drawRadioRow draws the name and signal strength of a list row with its
// baseline at y (the area is white).
func drawRadioRow(s *ui.System, y int, name string, level uint8, rssi int) {
	w, _ := s.Size()
	dbm := strconv.Itoa(rssi) + " dBm"
	x := radioPadX + 56
	right := w - radioPadX - fonts.Sans22.Width(dbm) - 12
	gfx.DrawText(s.D, fonts.Sans28, x, y, ui.Fit(fonts.Sans28, name, right-x), level)
	gfx.DrawTextRight(s.D, fonts.Sans22, w-radioPadX, y, dbm, gfx.Mid)
}

// radioRows returns how many list rows fit above the buttons.
func radioRows(s *ui.System) int {
	_, h := s.Size()
	return (h - radioBtnY - 16 - radioTop) / radioRow
}

// WiFi switches WiFi on and off, lists the networks around and sets the
// clock from the internet (NTP) if wifiSSID is set.
type WiFi struct {
	buttons []*ui.Button
	job     radioJob
	nets    []radio.Network
	msg     string
}

// Title implements App.
func (wf *WiFi) Title() string { return "WiFi" }

// Icon implements App: the usual three arcs and a dot.
func (wf *WiFi) Icon(c gfx.Canvas, cx, cy, size int) { ui.WiFiIcon(c, cx, cy, size) }

// Start implements App.
func (wf *WiFi) Start(s *ui.System) {
	w, h := s.Size()
	wf.buttons = ui.Row(radioPadX, w-radioPadX, h-radioBtnY, radioBtnH, 14, "WiFi", "Scan", "Set clock")
	if !wf.job.busy() {
		if !radio.WiFiOn() {
			wf.nets, wf.msg = nil, "WiFi is off"
		} else if wf.nets == nil {
			wf.scan(s)
		}
	}
	wf.draw(s)
}

// toggle switches WiFi on (and scans) or off.
func (wf *WiFi) toggle(s *ui.System) {
	on := !radio.WiFiOn()
	wf.msg = "Switching WiFi off…"
	if on {
		wf.msg = "Switching WiFi on…"
	}
	wf.job.start(wf.msg, func() func() {
		err := radio.SetWiFi(on)
		return func() {
			switch {
			case err != nil:
				wf.msg = "WiFi did not start: " + err.Error()
			case on:
				wf.scan(s)
			default:
				wf.nets, wf.msg = nil, "WiFi is off"
			}
		}
	})
}

func (wf *WiFi) scan(s *ui.System) {
	wf.msg = "Scanning…"
	wf.job.start(wf.msg, func() func() {
		nets, err := radio.ScanWiFi()
		return func() {
			if err != nil {
				wf.msg = "Scan failed: " + err.Error()
				return
			}
			wf.nets = nets
			wf.msg = strconv.Itoa(len(nets)) + " networks · " + ui.HHMM(papers3.Now())
		}
	})
}

func (wf *WiFi) setClock(s *ui.System) {
	if wifiSSID == "" {
		wf.msg = "No network: build with -ldflags \"-X main.wifiSSID=…\""
		return
	}
	if !radio.WiFiOn() {
		wf.msg = "WiFi is off: switch it on first"
		return
	}
	wf.msg = "Connecting to " + wifiSSID + "…"
	wf.job.start(wf.msg, func() func() {
		utc, err := radio.NetworkTime(wifiSSID, wifiPassword)
		got := time.Now()
		return func() {
			if err != nil {
				wf.msg = "No network time: " + err.Error()
				return
			}
			// This runs a little later, after a display update maybe.
			local := Zone.Local(utc.Add(time.Since(got)))
			if err := papers3.SetTime(local); err != nil {
				wf.msg = "Clock not set: " + err.Error()
				return
			}
			wf.msg = "Clock set to " + local.Format("15:04:05") + " · " + radio.Address()
		}
	})
}

func (wf *WiFi) draw(s *ui.System) {
	w, h := s.Size()
	d := s.D
	gfx.Rect(d, 0, radioTop-30, w, h-radioBtnY-radioTop+14, gfx.White)
	radioMessage(s, wf.msg)
	for i, n := range wf.nets {
		if i >= radioRows(s) {
			break
		}
		y := radioTop + i*radioRow + 36
		drawBars(d, radioPadX, y, radio.Bars(n.RSSI))
		name, level := n.SSID, gfx.Black
		if name == "" {
			name, level = "(hidden network)", gfx.Mid
		}
		drawRadioRow(s, y, name, level, n.RSSI)
		gfx.Rect(d, radioPadX, y+12, w-2*radioPadX, 1, gfx.Light)
	}
	toggle, scan, clock := wf.buttons[0], wf.buttons[1], wf.buttons[2]
	toggle.Label, toggle.On = "WiFi: off", false
	if radio.WiFiOn() {
		toggle.Label, toggle.On = "WiFi: on", true
	}
	scan.On = wf.job.busy() && wf.job.what == "Scanning…"
	clock.On = wf.job.busy() && strings.HasPrefix(wf.job.what, "Connecting")
	ui.DrawAll(d, wf.buttons)
}

// Event implements App.
func (wf *WiFi) Event(s *ui.System, e ui.Event) {
	if e.Kind != ui.Tap || wf.job.busy() {
		return
	}
	switch ui.Hit(wf.buttons, e.X, e.Y) {
	case 0:
		wf.toggle(s)
	case 1:
		if !radio.WiFiOn() {
			wf.msg = "WiFi is off: switch it on first"
		} else {
			wf.scan(s)
		}
	case 2:
		wf.setClock(s)
	default:
		return
	}
	wf.draw(s)
	s.Refresh(epd.ModeFast)
}

// Tick implements App.
func (wf *WiFi) Tick(s *ui.System) {
	if wf.job.poll() {
		wf.draw(s)
		s.Refresh(epd.ModeText)
	}
}

// Bluetooth switches Bluetooth on and off and lists the Bluetooth LE devices
// that advertise nearby.
type Bluetooth struct {
	buttons []*ui.Button
	job     radioJob
	devs    []radio.Device
	msg     string
	scanned bool
}

// bleScanTime is how long one scan listens.
const bleScanTime = 8 * time.Second

// Title implements App.
func (bt *Bluetooth) Title() string { return "Bluetooth" }

// Icon implements App: the Bluetooth rune.
func (bt *Bluetooth) Icon(c gfx.Canvas, cx, cy, size int) { ui.BluetoothIcon(c, cx, cy, size) }

// Start implements App.
func (bt *Bluetooth) Start(s *ui.System) {
	w, h := s.Size()
	bt.buttons = ui.Row(radioPadX, w-radioPadX, h-radioBtnY, radioBtnH, 14, "Bluetooth", "Scan")
	if !bt.job.busy() {
		if !radio.BluetoothOn() {
			bt.devs, bt.msg = nil, "Bluetooth is off"
		} else if !bt.scanned {
			bt.scan(s)
		}
	}
	bt.draw(s)
}

// toggle switches Bluetooth on (and scans) or off.
func (bt *Bluetooth) toggle(s *ui.System) {
	on := !radio.BluetoothOn()
	bt.msg = "Switching Bluetooth off…"
	if on {
		bt.msg = "Switching Bluetooth on…"
	}
	bt.job.start(bt.msg, func() func() {
		err := radio.SetBluetooth(on)
		return func() {
			switch {
			case err != nil:
				bt.msg = "Bluetooth did not start: " + err.Error()
			case on:
				bt.scan(s)
			default:
				bt.devs, bt.msg = nil, "Bluetooth is off"
			}
		}
	})
}

func (bt *Bluetooth) scan(s *ui.System) {
	bt.scanned = true
	bt.msg = "Listening for " + strconv.Itoa(int(bleScanTime/time.Second)) + " s…"
	bt.job.start(bt.msg, func() func() {
		devs, err := radio.ScanBLE(bleScanTime)
		return func() {
			if err != nil {
				bt.msg = "Scan failed: " + err.Error()
				return
			}
			bt.devs = devs
			bt.msg = strconv.Itoa(len(devs)) + " devices · " + ui.HHMM(papers3.Now())
		}
	})
}

func (bt *Bluetooth) draw(s *ui.System) {
	w, h := s.Size()
	d := s.D
	gfx.Rect(d, 0, radioTop-30, w, h-radioBtnY-radioTop+14, gfx.White)
	radioMessage(s, bt.msg)
	for i, dev := range bt.devs {
		if i >= radioRows(s) {
			break
		}
		y := radioTop + i*radioRow + 36
		drawBars(d, radioPadX, y, radio.Bars(dev.RSSI))
		name, level := dev.Name, gfx.Black
		if name == "" {
			name, level = dev.Address, gfx.Mid
		}
		drawRadioRow(s, y, name, level, dev.RSSI)
		gfx.Rect(d, radioPadX, y+12, w-2*radioPadX, 1, gfx.Light)
	}
	toggle, scan := bt.buttons[0], bt.buttons[1]
	toggle.Label, toggle.On = "Bluetooth: off", false
	if radio.BluetoothOn() {
		toggle.Label, toggle.On = "Bluetooth: on", true
	}
	scan.On = bt.job.busy() && strings.HasPrefix(bt.job.what, "Listening")
	ui.DrawAll(d, bt.buttons)
}

// Event implements App.
func (bt *Bluetooth) Event(s *ui.System, e ui.Event) {
	if e.Kind != ui.Tap || bt.job.busy() {
		return
	}
	switch ui.Hit(bt.buttons, e.X, e.Y) {
	case 0:
		bt.toggle(s)
	case 1:
		if !radio.BluetoothOn() {
			bt.msg = "Bluetooth is off: switch it on first"
		} else {
			bt.scan(s)
		}
	default:
		return
	}
	bt.draw(s)
	s.Refresh(epd.ModeFast)
}

// Tick implements App.
func (bt *Bluetooth) Tick(s *ui.System) {
	if bt.job.poll() {
		bt.draw(s)
		s.Refresh(epd.ModeText)
	}
}
