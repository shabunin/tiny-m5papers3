package main

import (
	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/radio"
	"github.com/shabunin/tiny-m5papers3/ui"
)

// LocalApps are added to the launcher's apps, before the System app (for
// private apps kept out of the repository, like the Card app).
var LocalApps []ui.App

// newLauncher returns a system with the home screen and all built-in apps.
func newLauncher(d *epd.Display) *ui.System {
	info := &SysInfo{}
	apps := []ui.App{
		&Paint{}, &Mandel{}, &Life{}, &Level{},
		&Grays{}, &Reader{Text: BookText}, &TouchTest{}, &Clock{},
		&WiFi{}, &Bluetooth{}, &Repeater{},
	}
	s := ui.New(d, &Home{}, append(append(apps, LocalApps...), info)...)
	// Back from a deep sleep (the System app's Deep sleep button): start in
	// the System app, which tells how long the board slept.
	if papers3.GetStatus().Wake == papers3.WakeTimer {
		s.First = info
	}
	return s
}

// findApp returns the app with the given title (case-insensitive), or nil.
func findApp(s *ui.System, title string) ui.App {
	for _, a := range append([]ui.App{s.Home}, s.Apps...) {
		if equalFold(a.Title(), title) {
			return a
		}
	}
	return nil
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// radioIcons tells which radio is on: bit 0 WiFi, bit 1 Bluetooth.
func radioIcons() int {
	n := 0
	if radio.WiFiOn() {
		n |= 1
	}
	if radio.BluetoothOn() {
		n |= 2
	}
	return n
}

// abs is |v|.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
