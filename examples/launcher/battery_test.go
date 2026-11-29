package main

import (
	"github.com/shabunin/tiny-m5papers3/ui"
	"testing"
	"time"

	"github.com/shabunin/tiny-m5papers3/papers3"
)

// A night on battery: the log measures the drain; on USB it does not.
func TestBatteryLog(t *testing.T) {
	defer func() {
		papers3.SimUSBHost = true
		papers3.SimBattery = papers3.Battery{Volts: 4.02, Percent: 94}
	}()
	h := newHarness(t)
	si := findApp(h.sys, "System").(*SysInfo)
	h.sys.Open(si)
	row := func() string {
		for _, r := range si.rows(h.sys) {
			if r[0] == "Drain" {
				return r[1]
			}
		}
		t.Fatal("no Drain row")
		return ""
	}
	if got := row(); got != "measured on battery only" {
		t.Errorf("on USB: %q", got)
	}

	papers3.SimUSBHost = false
	start := papers3.Now()
	for i := 0; i <= 8*6; i++ { // 8 hours, a reading every 10 min
		// 1%/h between 4.0 and 4.1 V (12% per 100 mV); the first 30 min
		// fall faster, as after the charger lets go (and on the board for
		// hours: see ui.BatterySettle).
		v := 4.09 - float32(i)*0.0125/9
		if i < 4 {
			v += float32(4-i) * 0.01
		}
		papers3.SimBattery = papers3.Battery{Volts: v, Percent: int(papers3.Charge(v) + 0.5)}
		papers3.SimTime = start.Add(time.Duration(i) * ui.BatteryLogEvery)
		h.step()
		if i == 3 {
			// The first reading on battery is 10 min after the one on USB.
			want := "measuring, ready at " + ui.HHMM(start.Add(ui.BatteryLogEvery+ui.BatteryRest+ui.BatteryLogMin))
			if got := row(); got != want {
				t.Errorf("after 30 min: %q, want %q", got, want)
			}
		}
		if i == 18 {
			// 2 h 50 min on battery, from ui.BatteryRest on.
			rate, _, span, ok := h.sys.Battery.Drain()
			if !ok || span.Round(time.Second) != time.Hour+50*time.Minute || rate < 0.99 || rate > 1.01 {
				t.Errorf("drain after 3 h: %v %%/h over %v (%v)", rate, span, ok)
			}
			want := "under 1.0%/h, settles by " + ui.HHMM(start.Add(ui.BatteryLogEvery+ui.BatterySettle))
			if got := row(); got != want {
				t.Errorf("after 3 h: %q, want %q", got, want)
			}
		}
	}
	// Measured over the last ui.BatteryWindow.
	rate, _, span, ok := h.sys.Battery.Drain()
	if !ok || span.Round(time.Second) != ui.BatteryWindow || rate < 0.99 || rate > 1.01 {
		t.Fatalf("drain %v %%/h over %v (%v)", rate, span, ok)
	}
	got := row()
	if got != "1.0%/h over 2.0 h, ~3.4 days left" {
		t.Errorf("Drain row %q", got)
	}

	// Plugged in: the stretch ends; unplugged again: a new one starts.
	papers3.SimUSBHost = true
	papers3.SimTime = papers3.SimTime.Add(ui.BatteryLogEvery)
	h.step()
	if _, _, _, ok := h.sys.Battery.Drain(); ok {
		t.Error("drain measured on USB")
	}
	papers3.SimUSBHost = false
	papers3.SimTime = papers3.SimTime.Add(ui.BatteryLogEvery)
	h.step()
	papers3.SimTime = papers3.SimTime.Add(ui.BatteryLogEvery)
	h.step()
	if _, _, span, ok := h.sys.Battery.Drain(); ok || span.Round(time.Second) != ui.BatteryLogEvery {
		t.Errorf("new stretch: %v, %v", span, ok)
	}

	// The clock is set back: the log starts again.
	papers3.SimTime = start.Add(-time.Hour)
	h.step()
	if n := len(h.sys.Battery.Samples); n != 1 {
		t.Errorf("%d readings after the clock was set back", n)
	}
}
