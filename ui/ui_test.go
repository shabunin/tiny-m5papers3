package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/radio"
)

// stub is a minimal app for framework tests: it records its events and
// can draw, be busy and report a title of any length.
type stub struct {
	title string
	busy  bool
	fill  bool // draw a black box in Start
	evt   []Event
}

func (a *stub) Title() string                       { return a.title }
func (a *stub) Icon(c gfx.Canvas, cx, cy, size int) {}

func (a *stub) Start(s *System) {
	if a.fill {
		gfx.Rect(s.D, 8, HeaderH+8, 60, 60, gfx.Black)
	}
}

func (a *stub) Event(s *System, e Event) { a.evt = append(a.evt, e) }
func (a *stub) Tick(s *System)           {}
func (a *stub) Busy() bool               { return a.busy }

type harness struct {
	t   *testing.T
	sys *System
}

func newHarness(t *testing.T, apps ...App) *harness {
	radio.SetWiFi(false)
	radio.SetBluetooth(false)
	papers3.Configure()
	papers3.SimTouches = nil
	papers3.SimTime = time.Date(2026, 11, 13, 9, 41, 0, 0, time.UTC)
	h := &harness{t: t}
	h.sys = New(papers3.Display, &stub{title: "Home"}, apps...)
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

func (h *harness) drag(x0, y0, x1, y1 int) {
	h.t.Helper()
	for k := 0; k <= 10; k++ {
		papers3.SimTouches = []papers3.Touch{{X: int16(x0 + (x1-x0)*k/10), Y: int16(y0 + (y1-y0)*k/10)}}
		h.step()
	}
	papers3.SimTouches = nil
	h.step()
}

// Gestures: a tap is Down, Up and Tap; a drag is Down, Moves and Up; a tap
// on the header's Home button leaves the app.
func TestGestures(t *testing.T) {
	app := &stub{title: "App"}
	h := newHarness(t, app)
	h.sys.Open(app)
	app.evt = nil
	h.tap(270, 480)
	kinds := make([]string, len(app.evt))
	for i, e := range app.evt {
		kinds[i] = e.Kind.String()
	}
	if strings.Join(kinds, ",") != "down,up,tap" {
		t.Errorf("tap events: %v", kinds)
	}
	app.evt = nil
	h.drag(60, 300, 480, 800)
	if len(app.evt) < 3 || app.evt[0].Kind != Down || app.evt[len(app.evt)-1].Kind != Up {
		t.Errorf("drag events: %v", app.evt)
	}
	for _, e := range app.evt[1 : len(app.evt)-1] {
		if e.Kind != Move {
			t.Errorf("drag middle events: %v", app.evt)
		}
	}
	h.tap(60, 30) // the Home button
	if h.sys.Current() != h.sys.Home {
		t.Errorf("Home button: now in %s", h.sys.Current().Title())
	}
}

// After a full quality update the simulated ink matches the frame buffer for
// pure black and white pixels.
func TestInkMatches(t *testing.T) {
	h := newHarness(t, &stub{title: "Ink", fill: true})
	d := h.sys.D
	fbImg, ink := d.FrameBufferImage(), d.InkImage()
	b := fbImg.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			v := fbImg.GrayAt(x, y).Y
			if (v == 0 || v == 255) && ink.GrayAt(x, y).Y != v {
				t.Fatalf("pixel %d,%d: frame buffer %d, ink %d", x, y, v, ink.GrayAt(x, y).Y)
			}
		}
	}
}

// On battery, after a while without touches, the board dozes until the next
// minute (at most DozeMax); not while touched or with a busy app, nor with a
// computer on the USB port.
func TestDoze(t *testing.T) {
	busy := &stub{title: "Busy", busy: true}
	h := newHarness(t, busy)
	defer func() { papers3.SimUSBHost = true }()
	papers3.SimUSBHost = false
	if h.sys.Doze() {
		t.Fatal("dozed right after start")
	}
	papers3.SimTime = papers3.SimTime.Add(DozeAfter)
	h.step()
	t0 := papers3.Now()
	if !h.sys.Doze() {
		t.Fatal("no doze when idle on battery")
	}
	if d := papers3.Now().Sub(t0); d <= 0 || d > DozeMax {
		t.Fatalf("dozed %v", d)
	}
	// It sleeps until just after the next minute (the harness's clock runs
	// a step ahead of System.Now).
	if d := papers3.Now().Sub(t0.Truncate(time.Minute).Add(time.Minute)); d < 0 || d > 100*time.Millisecond {
		t.Fatalf("dozed from %v until %v", t0, papers3.Now())
	}
	if h.sys.Dozed <= 0 {
		t.Fatal("Dozed not counted")
	}
	// Up to the minute: the clock gets its update.
	papers3.SimTime = time.Date(2026, 11, 13, 9, 59, 59, 500e6, time.UTC)
	h.step()
	if !h.sys.Doze() || papers3.Now().Minute() != 0 || papers3.Now().Second() != 0 {
		t.Fatalf("dozed until %v, want just after 10:00", papers3.Now())
	}
	h.step()
	if !strings.HasPrefix(h.sys.LastUpdate, "refresh text") {
		t.Errorf("no clock update after dozing: %s", h.sys.LastUpdate)
	}
	// A USB cable plugged in during a doze: awake for DozeAfter, time for
	// a computer to connect.
	papers3.SimTime = papers3.SimTime.Add(DozeAfter)
	h.step()
	papers3.SimPowerAfter = 10 * time.Second
	if !h.sys.Doze() || papers3.LastSleep() != 10*time.Second {
		t.Fatalf("doze not ended by power: slept %v", papers3.LastSleep())
	}
	if h.sys.PowerWakes != 1 {
		t.Errorf("power wakes %d", h.sys.PowerWakes)
	}
	papers3.SimPowerAfter = 0
	h.step()
	if h.sys.Doze() {
		t.Error("dozed right after a USB cable was plugged in")
	}
	papers3.SimTime = papers3.SimTime.Add(DozeAfter)
	h.step()
	if !h.sys.Doze() {
		t.Error("no doze DozeAfter after the USB cable")
	}
	papers3.SimUSBHost = true
	if h.sys.Doze() {
		t.Error("dozed with a USB host")
	}
	papers3.SimUSBHost = false
	h.sys.Open(busy)
	papers3.SimTime = papers3.SimTime.Add(DozeAfter)
	h.step()
	if h.sys.Doze() {
		t.Error("dozed with a busy app open")
	}
	h.sys.Open(h.sys.Home)
	papers3.SimTouches = []papers3.Touch{{X: 270, Y: 600}}
	h.step()
	if h.sys.Doze() {
		t.Error("dozed while touched")
	}
	papers3.SimTouches = nil

	// Touch INT held without sleeping: Doze returns false instead of spinning.
	papers3.SimTime = papers3.SimTime.Add(DozeAfter)
	h.step()
	dozes, touchWakes := h.sys.Dozes, h.sys.TouchWakes
	papers3.SimTouchHeld = true
	defer func() { papers3.SimTouchHeld = false }()
	if h.sys.Doze() {
		t.Error("Doze reported true when LightSleep did not sleep")
	}
	if h.sys.Dozes != dozes || h.sys.TouchWakes != touchWakes {
		t.Errorf("aborted sleep counted: dozes %d->%d, touchWakes %d->%d",
			dozes, h.sys.Dozes, touchWakes, h.sys.TouchWakes)
	}
}

// The wall clock jumping backward does not reset the launcher's own times:
// idleness and uptime only grow.
func TestClockJumpBackward(t *testing.T) {
	h := newHarness(t, &stub{title: "App"})
	papers3.SimTime = papers3.SimTime.Add(DozeAfter)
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
}

// With WiFi and Bluetooth on, the header icons stay clear of the app
// title, whatever its length.
func TestHeaderIcons(t *testing.T) {
	h := newHarness(t,
		&stub{title: "A"}, &stub{title: "Bluetooth"}, &stub{title: "Paint"})
	radio.SetWiFi(true)
	radio.SetBluetooth(true)
	defer radio.SetWiFi(false)
	defer radio.SetBluetooth(false)
	for _, a := range h.sys.Apps {
		h.sys.Open(a)
		h.step()
		if h.sys.hdrRadio != 3 {
			t.Fatalf("%s: header radio state %d", a.Title(), h.sys.hdrRadio)
		}
		end := homeButtonW + 26 + fonts.SansBold28.Width(a.Title())
		w, _ := h.sys.Size()
		if h.sys.hdrLeft < end+8 || h.sys.hdrLeft < w-statusW {
			t.Errorf("%s: icons start at x %d, the title ends at %d", a.Title(), h.sys.hdrLeft, end)
		}
	}
}

// A flip upside down turns the drawing coordinates with it: taps at the
// mirrored place arrive at the same app.
func TestFlip(t *testing.T) {
	app := &stub{title: "App"}
	h := newHarness(t, app)
	h.sys.Open(app)
	h.sys.SetFlipped(true)
	if h.sys.D.Rotation() != epd.PortraitFlipped {
		t.Fatal("not flipped")
	}
	h.step()
	app.evt = nil
	h.tap(539-270, 959-480)
	if h.sys.Current() != app || len(app.evt) != 3 {
		t.Fatalf("flipped tap: now in %s, %d events", h.sys.Current().Title(), len(app.evt))
	}
	h.sys.SetFlipped(false)
	if h.sys.D.Rotation() != epd.Portrait {
		t.Fatal("not flipped back")
	}
}

func TestFit(t *testing.T) {
	f := fonts.Sans28
	if got := Fit(f, "Home", 200); got != "Home" {
		t.Errorf("short text changed: %q", got)
	}
	long := "A very long network name that does not fit"
	got := Fit(f, long, 200)
	if !strings.HasSuffix(got, "…") || f.Width(got) > 200 || len(got) < 5 {
		t.Errorf("Fit(long) = %q, %d px", got, f.Width(got))
	}
	if got := Fit(f, "東京 5G", 300); got != "東京 5G" || f.Width(got) != f.Width("?? 5G") {
		t.Errorf("missing glyphs: %q, %d px", got, f.Width(got))
	}
}
