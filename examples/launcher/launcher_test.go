package main

import (
	"strings"
	"testing"
	"time"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/radio"
	"github.com/shabunin/tiny-m5papers3/ui"
)

type harness struct {
	t   *testing.T
	sys *ui.System
}

func newHarness(t *testing.T) *harness {
	_ = radio.StopRepeater()
	radio.SetWiFi(false)
	radio.SetBluetooth(false)
	papers3.Configure()
	papers3.SimTouches = nil
	papers3.SimTime = time.Date(2026, 11, 13, 9, 41, 0, 0, time.UTC)
	h := &harness{t: t, sys: newLauncher(papers3.Display)}
	h.step()
	return h
}

// step runs one iteration and checks the invariants: every change in the
// frame buffer was sent to the panel, and no update failed.
func (h *harness) step() {
	h.t.Helper()
	h.sys.Step(papers3.Now(), papers3.ReadTouches(nil))
	papers3.SimTime = papers3.SimTime.Add(30 * time.Millisecond)
	if h.sys.D.Dirty() {
		h.t.Fatalf("%s: frame buffer changes not refreshed", h.sys.Current().Title())
	}
	if strings.Contains(h.sys.LastUpdate, "ERROR") {
		h.t.Fatalf("%s: %s", h.sys.Current().Title(), h.sys.LastUpdate)
	}
}

func (h *harness) tap(x, y int) {
	h.t.Helper()
	papers3.SimTouches = []papers3.Touch{{X: int16(x), Y: int16(y)}}
	h.step()
	h.step()
	papers3.SimTouches = nil
	h.step()
}

// wait steps until the radio job is done.
func (h *harness) wait(j *radioJob) {
	h.t.Helper()
	for i := 0; i < 200 && j.busy(); i++ {
		time.Sleep(time.Millisecond)
		h.step()
	}
	if j.busy() {
		h.t.Fatal("radio job still busy")
	}
}

func (h *harness) drag(x0, y0, x1, y1 int) {
	h.t.Helper()
	for k := 0; k <= 10; k++ {
		papers3.SimTouches = []papers3.Touch{{X: int16(x0 + (x1-x0)*k/10), Y: int16(y0 + (y1-y0)*k/10)}}
		h.step()
	}
	papers3.SimTouches = nil
	h.step()
}

// Every app opens from its tile, survives some interaction, and Home leads
// back to the launcher.
func TestAllApps(t *testing.T) {
	h := newHarness(t)
	if h.sys.Current() != h.sys.Home {
		t.Fatal("not on home")
	}
	for i, a := range h.sys.Apps {
		x, y := tileRect(i, len(h.sys.Apps))
		h.tap(x+tileW(len(h.sys.Apps))/2, y+tileH/2)
		if h.sys.Current() != a {
			t.Fatalf("tile %d opened %v, want %s", i, h.sys.Current().Title(), a.Title())
		}
		// Poke around: taps all over the screen and a swipe.
		for _, p := range [][2]int{{270, 480}, {100, 900}, {450, 900}, {270, 150}, {450, 160}} {
			h.tap(p[0], p[1])
		}
		h.drag(60, 300, 480, 800)
		for range 20 {
			h.step()
		}
		h.tap(60, 30) // Home
		if h.sys.Current() != h.sys.Home {
			// Some apps leave a mode where Home is still the header button.
			t.Fatalf("%s: Home button did not return (now %s)", a.Title(), h.sys.Current().Title())
		}
	}
}

// The clock on the home screen changes with the minute, with a partial
// refresh of only the changed pixels.
func TestHomeClockTick(t *testing.T) {
	h := newHarness(t)
	papers3.SimTime = time.Date(2026, 11, 13, 9, 42, 0, 0, time.UTC)
	h.sys.D.ResetStats()
	h.step()
	if !strings.HasPrefix(h.sys.LastUpdate, "refresh text") {
		t.Errorf("minute tick: %s", h.sys.LastUpdate)
	}
	// Few pixels changed: the "1" became a "2" (and the header).
	n := 0
	for _, v := range h.sys.D.Driven {
		if v != 0 {
			n++
		}
	}
	if n == 0 || n > 540*960/10 {
		t.Errorf("%d pixels driven for a minute change", n)
	}
}

// A flip upside down mirrors the drawing coordinates: the finger on the
// mirrored tile opens the same app.
func TestFlip(t *testing.T) {
	h := newHarness(t)
	h.sys.SetFlipped(true)
	if h.sys.D.Rotation() != epd.PortraitFlipped {
		t.Fatal("not flipped")
	}
	h.step()
	// Physical top-left is now the bottom-right of the drawing: the Home
	// screen's System tile (bottom right) is under the finger at the
	// physical top-left area.
	x, y := tileRect(len(h.sys.Apps)-1, len(h.sys.Apps))
	h.tap(539-(x+tileW(len(h.sys.Apps))/2), 959-(y+tileH/2))
	if h.sys.Current().Title() != "System" {
		t.Errorf("flipped tap opened %s", h.sys.Current().Title())
	}
	h.sys.SetFlipped(false)
}

// Local time from network time: EET with EU summer time.
func TestTimeZone(t *testing.T) {
	z := TimeZone{Offset: 2 * time.Hour, EUSummer: true}
	for _, c := range []struct{ utc, local string }{
		{"2026-11-14T10:30:00Z", "2026-11-14T12:30:00Z"},
		{"2026-07-01T12:00:00Z", "2026-07-01T15:00:00Z"},
		{"2026-03-29T00:59:59Z", "2026-03-29T02:59:59Z"}, // last Sunday in March
		{"2026-03-29T01:00:00Z", "2026-03-29T04:00:00Z"},
		{"2026-10-25T00:59:59Z", "2026-10-25T03:59:59Z"}, // last Sunday in October
		{"2026-10-25T01:00:00Z", "2026-10-25T03:00:00Z"},
	} {
		utc, _ := time.Parse(time.RFC3339, c.utc)
		if got := z.Local(utc).Format(time.RFC3339); got != c.local {
			t.Errorf("Local(%s) = %s, want %s", c.utc, got, c.local)
		}
	}
}

// The WiFi app scans when it opens and lists the networks; Set clock sets
// the RTC from network time in local time.
func TestWiFiApp(t *testing.T) {
	h := newHarness(t)
	wf := findApp(h.sys, "WiFi").(*WiFi)
	h.sys.Open(wf)
	if wf.job.busy() || wf.nets != nil || wf.msg != "WiFi is off" {
		t.Fatalf("WiFi off at start: busy %v, %d networks, %q", wf.job.busy(), len(wf.nets), wf.msg)
	}
	press := func(i int) {
		t.Helper()
		b := wf.buttons[i]
		h.tap(b.X+b.W/2, b.Y+b.H/2)
		h.wait(&wf.job)
	}
	press(1) // Scan while off
	if !strings.Contains(wf.msg, "switch it on") {
		t.Errorf("Scan while off: %q", wf.msg)
	}
	press(0) // WiFi on: it scans
	if !radio.WiFiOn() || wf.buttons[0].Label != "WiFi: on" || radioIcons() != 1 {
		t.Fatalf("WiFi on: %v, %q, header %d", radio.WiFiOn(), wf.buttons[0].Label, radioIcons())
	}
	if len(wf.nets) == 0 || !strings.Contains(wf.msg, "networks") {
		t.Fatalf("after scan: %d networks, message %q", len(wf.nets), wf.msg)
	}
	for i := 1; i < len(wf.nets); i++ {
		if wf.nets[i].RSSI > wf.nets[i-1].RSSI || (wf.nets[i].SSID != "" && wf.nets[i].SSID == wf.nets[i-1].SSID) {
			t.Fatalf("networks not sorted/deduplicated: %v", wf.nets)
		}
	}
	wifiSSID = "Home"
	defer func() { wifiSSID = "" }()
	press(2) // Set clock
	if got := papers3.Now().Format("15:04"); got != "12:30" || !strings.HasPrefix(wf.msg, "Clock set") {
		t.Fatalf("after Set clock: time %s, message %q", got, wf.msg)
	}
	press(0) // WiFi off
	if radio.WiFiOn() || wf.nets != nil || wf.msg != "WiFi is off" || radioIcons() != 0 {
		t.Fatalf("WiFi off: %v, %d networks, %q, header %d", radio.WiFiOn(), len(wf.nets), wf.msg, radioIcons())
	}
}

func TestRepeaterApp(t *testing.T) {
	h := newHarness(t)
	r := findApp(h.sys, "Repeater").(*Repeater)
	h.sys.Open(r)
	h.wait(&r.job)
	if len(r.nets) == 0 || radio.WiFiOn() {
		t.Fatalf("upstream scan: %d networks, WiFi on %v", len(r.nets), radio.WiFiOn())
	}
	secured := -1
	open := -1
	for i, n := range r.nets {
		if !n.Open && secured < 0 {
			secured = i
		}
		if n.Open && n.SSID != "" && open < 0 {
			open = i
		}
	}
	if secured < 0 || open < 0 {
		t.Fatalf("need secured and open networks: %#v", r.nets)
	}
	h.tap(270, repeaterRowY(secured)-10)
	if !r.passwordMode {
		t.Fatal("secured network did not open password screen")
	}
	cancel := r.actions[0]
	h.tap(cancel.X+cancel.W/2, cancel.Y+cancel.H/2)
	if r.passwordMode {
		t.Fatal("password cancel did not return to networks")
	}
	h.tap(270, repeaterRowY(open)-10)
	if r.selected != open || r.upstreamSSID != r.nets[open].SSID || r.upstreamBSSID != r.nets[open].BSSID || r.upstreamChannel != r.nets[open].Channel {
		t.Fatalf("open selection: %d, %q, bssid %x ch %d", r.selected, r.upstreamSSID, r.upstreamBSSID, r.upstreamChannel)
	}
	repeaterDNSOverrides = "nas.home=192.168.1.20"
	defer func() {
		repeaterDNSOverrides = ""
		_ = radio.StopRepeater()
	}()
	b := r.buttons[1]
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	h.wait(&r.job)
	state := radio.RepeaterStatus()
	if !state.Running || state.Overrides != 1 || !b.On {
		t.Fatalf("repeater did not start: %#v, button %v, message %q", state, b.On, r.msg)
	}
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	h.wait(&r.job)
	if radio.RepeaterStatus().Running || b.On {
		t.Fatal("repeater did not stop")
	}
}

func TestRepeaterPasswordApp(t *testing.T) {
	h := newHarness(t)
	r := findApp(h.sys, "Repeater").(*Repeater)
	h.sys.Open(r)
	h.wait(&r.job)
	secured := -1
	for i, n := range r.nets {
		if !n.Open && n.SSID == "Home" {
			secured = i
		}
	}
	if secured < 0 {
		t.Fatal("secured Home network not found")
	}
	h.tap(270, repeaterRowY(secured)-10)
	for _, want := range "password" {
		label := string(want)
		i := -1
		for j, got := range r.keyLabels {
			if got == label {
				i = j
				break
			}
		}
		if i < 0 {
			t.Fatalf("key %q not found", label)
		}
		b := r.keys[i]
		h.tap(b.X+b.W/2, b.Y+b.H/2)
	}
	if len(r.passwordEntry) != 8 {
		t.Fatalf("password length %d", len(r.passwordEntry))
	}
	connect := r.actions[1]
	h.tap(connect.X+connect.W/2, connect.Y+connect.H/2)
	h.wait(&r.job)
	if !radio.RepeaterStatus().Running || r.upstreamSSID != "Home" || r.upstreamBSSID != r.nets[secured].BSSID || r.upstreamChannel != r.nets[secured].Channel || r.upstreamPassword != "" {
		t.Fatalf("secured connect: %#v, SSID %q, bssid %x ch %d, password retained %v", radio.RepeaterStatus(), r.upstreamSSID, r.upstreamBSSID, r.upstreamChannel, r.upstreamPassword != "")
	}
	_ = radio.StopRepeater()
}

func TestBluetoothApp(t *testing.T) {
	h := newHarness(t)
	bt := findApp(h.sys, "Bluetooth").(*Bluetooth)
	h.sys.Open(bt)
	if bt.job.busy() || bt.msg != "Bluetooth is off" {
		t.Fatalf("Bluetooth off at start: %q", bt.msg)
	}
	b := bt.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	h.wait(&bt.job)
	if !radio.BluetoothOn() || len(bt.devs) == 0 || !strings.Contains(bt.msg, "devices") || radioIcons() != 2 {
		t.Fatalf("Bluetooth on: %v, %d devices, %q, header %d", radio.BluetoothOn(), len(bt.devs), bt.msg, radioIcons())
	}
	if bt.buttons[0].Label != "Bluetooth: on" {
		t.Errorf("button %q", bt.buttons[0].Label)
	}
}

// The System app's Radio button switches WiFi and Bluetooth together.
func TestSystemRadio(t *testing.T) {
	h := newHarness(t)
	si := findApp(h.sys, "System").(*SysInfo)
	h.sys.Open(si)
	b := si.buttons[btnRadio]
	if b.On || si.radioInfo() != "off" {
		t.Fatalf("at start: %q, %q", b.Label, si.radioInfo())
	}
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	h.wait(&si.job)
	if !radio.WiFiOn() || !radio.BluetoothOn() || !b.On || b.Label != "Radio" || si.radioInfo() != "WiFi and Bluetooth on" || radioIcons() != 3 {
		t.Fatalf("on: %q, %q, header %d", b.Label, si.radioInfo(), radioIcons())
	}
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	h.wait(&si.job)
	if radio.WiFiOn() || radio.BluetoothOn() || b.On || radioIcons() != 0 {
		t.Fatalf("off: %q, header %d", b.Label, radioIcons())
	}
}

// The System app: its rows fit the screen; Sleep ends by timer or touch, and
// the waking finger is not a tap; Deep sleep needs a second tap, and after
// it the board starts in the System app, which tells how long it slept.
func TestSysInfo(t *testing.T) {
	var logs []string
	papers3.SimLog = func(s string) { logs = append(logs, s) }
	defer func() { papers3.SimLog, papers3.SimTouchAfter, papers3.SimWake = nil, 0, papers3.WakeNone }()
	h := newHarness(t)
	si := findApp(h.sys, "System").(*SysInfo)
	h.sys.Open(si)
	h.step()
	row := func(label string) string {
		t.Helper()
		for _, r := range si.rows(h.sys) {
			if r[0] == label {
				return r[1]
			}
		}
		t.Fatalf("no %s row", label)
		return ""
	}
	press := func(i int) {
		t.Helper()
		b := si.buttons[i]
		h.tap(b.X+b.W/2, b.Y+b.H/2)
	}

	w, _ := h.sys.Size()
	for _, r := range si.rows(h.sys) {
		if fonts.Sans22.Width(r[1]) > w-128-16 {
			t.Errorf("%s row too wide: %q", r[0], r[1])
		}
	}
	for _, b := range si.buttons {
		if fonts.SansBold28.Width(b.Label) > b.W-16 {
			t.Errorf("button %q too wide for its font", b.Label)
		}
	}
	// The rows and the hint under them end above the buttons.
	if hint := sysTop + 30 + len(si.rows(h.sys))*sysRow + 4; hint+6 > si.buttons[0].Y-6 {
		t.Errorf("the hint line (baseline %d) runs into the buttons (top %d)", hint, si.buttons[0].Y)
	}
	if got := row("PSRAM"); got != "8 MB, 40 MHz, 316 KB in use" {
		t.Errorf("PSRAM row %q", got)
	}
	if got := row("Start"); got != "power on" {
		t.Errorf("Start row %q", got)
	}

	t0 := papers3.Now()
	press(btnSleep)
	if got := row("Sleep"); got != "timer woke it after 60 s" {
		t.Errorf("after an untouched Sleep: %q", got)
	}
	if d := papers3.Now().Sub(t0); d < SleepMax {
		t.Errorf("slept %v", d)
	}

	papers3.SimTouchAfter = 5 * time.Second
	press(btnSleep)
	if got := row("Sleep"); got != "touch woke it after 5.0 s" {
		t.Errorf("after a touched Sleep: %q", got)
	}
	off := si.buttons[btnPowerOff]
	papers3.SimTouches = []papers3.Touch{{X: int16(off.X + off.W/2), Y: int16(off.Y + off.H/2)}}
	h.step()
	h.step()
	papers3.SimTouches = nil
	h.step()
	if off.Label != "Power off" {
		t.Errorf("the waking touch pressed Power off (%q)", off.Label)
	}
	press(btnPowerOff)
	if off.Label != "Tap again" {
		t.Errorf("Power off after the wake: %q", off.Label)
	}

	press(btnDeepSleep)
	if si.buttons[btnDeepSleep].Label != "Tap again" || off.Label != "Power off" {
		t.Errorf("arming Deep sleep: %q, %q", si.buttons[btnDeepSleep].Label, off.Label)
	}
	slept := papers3.Now()
	press(btnDeepSleep)
	if len(logs) == 0 || logs[len(logs)-1] != "deep sleep "+DeepSleepFor.String() {
		t.Fatalf("Deep sleep did not sleep: %q", logs)
	}
	r := int64(papers3.Retained(0))
	if r < slept.Unix() || r > slept.Unix()+1 {
		t.Errorf("retained %d, want %d", r, slept.Unix())
	}

	papers3.SimWake = papers3.WakeTimer
	papers3.SimTime = time.Unix(r, 0).UTC().Add(DeepSleepFor + time.Second)
	papers3.Configure()
	h.sys = newLauncher(papers3.Display)
	h.step()
	si, ok := h.sys.Current().(*SysInfo)
	if !ok {
		t.Fatalf("started in %s", h.sys.Current().Title())
	}
	if got := si.rows(h.sys); got[5][0] != "Start" || got[5][1] != "deep sleep, slept 21 s" {
		t.Errorf("Start row after the deep sleep: %q", got[5])
	}
}

// Apps that measure time still run after the wall clock jumps backward:
// the System app keeps refreshing, the spirit level keeps sampling and
// sharpening.
func TestClockJumpBackward(t *testing.T) {
	h := newHarness(t)
	papers3.SimTime = papers3.SimTime.Add(ui.DozeAfter)
	h.step()
	idleBefore := h.sys.IdleFor()
	upBefore := h.sys.Now.Sub(h.sys.Started)

	// Jump wall clock backward by 2 hours.
	papers3.SimTime = papers3.SimTime.Add(-2 * time.Hour)
	h.step()
	if got := h.sys.IdleFor(); got < idleBefore {
		t.Errorf("IdleFor dropped across backward clock jump: %v < %v", got, idleBefore)
	}
	if got := h.sys.Now.Sub(h.sys.Started); got < upBefore {
		t.Errorf("uptime dropped across backward clock jump: %v < %v", got, upBefore)
	}

	// SysInfo periodic refresh still triggers after a backward clock jump
	// (even within the same minute, so header clock does not mask it).
	si := findApp(h.sys, "System").(*SysInfo)
	papers3.SimTime = papers3.SimTime.Truncate(time.Minute).Add(20 * time.Second)
	h.sys.Open(si)
	h.step()
	papers3.SimTime = papers3.SimTime.Add(-15 * time.Second)
	h.step()
	if !strings.HasPrefix(h.sys.LastUpdate, "refresh fast") || !si.updated.Equal(h.sys.Now) {
		t.Errorf("SysInfo did not refresh after backward clock jump: %q (updated=%v now=%v)", h.sys.LastUpdate, si.updated, h.sys.Now)
	}

	// Level sampling and 2s sharpen pass still run after a backward clock jump.
	lvl := findApp(h.sys, "Level").(*Level)
	h.sys.Open(lvl)
	h.step()
	papers3.SimAccel = [3]float32{0.2, 0, 0.98}
	for range 30 {
		papers3.SimTime = papers3.SimTime.Add(60 * time.Millisecond)
		h.step()
	}
	if lvl.movedAt.IsZero() {
		t.Fatal("Level did not record movement")
	}
	papers3.SimTime = papers3.SimTime.Add(-10 * time.Minute)
	h.step()
	papers3.SimTime = papers3.SimTime.Add(2500 * time.Millisecond)
	h.step()
	if !strings.HasPrefix(h.sys.LastUpdate, "refresh text") {
		t.Errorf("Level sharpen pass stalled after backward clock jump: %q", h.sys.LastUpdate)
	}
}
