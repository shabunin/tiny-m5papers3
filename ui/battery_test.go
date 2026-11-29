package ui

import (
	"testing"
	"time"

	"github.com/shabunin/tiny-m5papers3/papers3"
)

// A night on battery: the log measures the drain; on USB it does not.
// (The System app that shows it is an example, in examples/launcher.)
func TestBatteryLog(t *testing.T) {
	defer func() {
		papers3.SimUSBHost = true
		papers3.SimBattery = papers3.Battery{Volts: 4.02, Percent: 94}
	}()
	papers3.Configure()
	papers3.SimUSBHost = true
	papers3.SimBattery = papers3.Battery{Volts: 4.09, Percent: 97}
	var l BatteryLog
	sample := func(t time.Time, dozed time.Duration) { l.sample(t, dozed) }

	start := time.Date(2026, 11, 13, 20, 0, 0, 0, time.UTC)
	sample(start, 0) // on USB
	if !l.Samples[0].Powered {
		t.Fatal("the first reading should be powered")
	}
	if _, _, _, ok := l.Drain(); ok {
		t.Fatal("drain measured on USB")
	}

	papers3.SimUSBHost = false
	for i := 1; i <= 8*6; i++ { // 8 hours, a reading every 10 min
		// 1%/h between 4.0 and 4.1 V (12% per 100 mV); the first 30 min
		// fall faster, as after the charger lets go.
		v := 4.09 - float32(i)*0.0125/9
		if i < 4 {
			v += float32(4-i) * 0.01
		}
		papers3.SimBattery = papers3.Battery{Volts: v, Percent: int(papers3.Charge(v) + 0.5)}
		doze := time.Duration(i) * time.Minute // pretend it dozed a lot
		sample(start.Add(time.Duration(i)*BatteryLogEvery), doze)
		if i == 18 { // 2 h 50 min on battery, from BatteryRest on
			rate, _, span, ok := l.Drain()
			if !ok || span.Round(time.Second) != time.Hour+50*time.Minute || rate < 0.99 || rate > 1.01 {
				t.Errorf("drain after 3 h: %v %%/h over %v (%v)", rate, span, ok)
			}
			if !l.Settled().After(start.Add(time.Duration(i) * BatteryLogEvery)) {
				t.Errorf("settled too early: %v", l.Settled())
			}
		}
	}
	// Measured over the latest BatteryWindow only; dozed is the share of
	// the time spent in light sleep over the window.
	rate, dozed, span, ok := l.Drain()
	if !ok || span.Round(time.Second) != BatteryWindow || rate < 0.99 || rate > 1.01 {
		t.Fatalf("drain %v %%/h over %v (%v)", rate, span, ok)
	}
	if dozed < 0.09 || dozed > 0.11 {
		t.Errorf("dozing not measured: %v", dozed)
	}

	// Plugged in: the stretch ends; unplugged again: a new one starts.
	papers3.SimUSBHost = true
	sample(start.Add(time.Duration(8*6+1)*BatteryLogEvery), 0)
	if _, _, _, ok := l.Drain(); ok {
		t.Error("drain measured on USB")
	}
	papers3.SimUSBHost = false
	sample(start.Add(time.Duration(8*6+2)*BatteryLogEvery), 0)
	sample(start.Add(time.Duration(8*6+3)*BatteryLogEvery), 0)
	if _, _, span, ok := l.Drain(); ok || span.Round(time.Second) != BatteryLogEvery {
		t.Errorf("new stretch: %v, %v", span, ok)
	}

	// The clock is set back: the log starts again.
	sample(start.Add(-time.Hour), 0)
	if n := len(l.Samples); n != 1 {
		t.Errorf("%d readings after the clock was set back", n)
	}
}
