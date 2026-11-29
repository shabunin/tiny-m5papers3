package ui

import (
	"time"

	"github.com/shabunin/tiny-m5papers3/papers3"
)

// BatterySample is one reading of the battery log.
type BatterySample struct {
	T       time.Time
	MV      int // millivolts
	Percent int
	// Powered: charging or a computer on the USB port, not draining.
	Powered bool
	// Dozed is System.Dozed at the time: the time spent in light sleep.
	Dozed time.Duration
}

// BatteryLog keeps a battery reading every BatteryLogEvery, to measure how
// fast the battery drains. It lives in RAM: a restart starts it again.
type BatteryLog struct {
	Samples []BatterySample
}

var (
	// BatteryLogEvery is the time between two readings.
	BatteryLogEvery = 10 * time.Minute
	// BatteryLogMin is how long Drain must measure before it tells a rate.
	BatteryLogMin = time.Hour
	// BatteryWindow is the time Drain measures: the latest readings.
	BatteryWindow = 2 * time.Hour
	// BatteryRest is left out at the start of a stretch on battery: after
	// the charger lets go, the voltage falls 50-90 mV in the first hour
	// without much charge used.
	BatteryRest = time.Hour
	// BatterySettle: the voltage keeps falling faster than the charge used
	// for hours after a charge (on the board, 2026-11-15: the rate over
	// BatteryWindow went 4.1, 2.9, 1.8, 1.0 %/h at 2, 3, 4, 5 h on
	// battery, then stayed at 1.0). Until a stretch is BatterySettle old,
	// Drain's rate is too high.
	BatterySettle = 5 * time.Hour
)

// batteryLogMax is the most readings kept: 3 days.
const batteryLogMax = 3 * 24 * 6

// sample adds a reading if the last one is BatteryLogEvery old. (USBHost
// takes up to 3 ms: not for every step.)
func (l *BatteryLog) sample(now time.Time, dozed time.Duration) {
	if n := len(l.Samples); n > 0 {
		last := l.Samples[n-1].T
		if now.Before(last) { // the clock was set back: start again
			l.Samples = l.Samples[:0]
		} else if now.Sub(last) < BatteryLogEvery {
			return
		}
	}
	usb := papers3.USBHost()
	b := papers3.ReadBattery()
	if len(l.Samples) == batteryLogMax {
		l.Samples = append(l.Samples[:0], l.Samples[1:]...)
	}
	l.Samples = append(l.Samples, BatterySample{
		T: now, MV: int(b.Volts*1000 + 0.5), Percent: b.Percent,
		Powered: b.Charging || usb, Dozed: dozed,
	})
}

// Stretch returns the index of the first reading of the last stretch on
// battery (len(Samples) if the board is powered now).
func (l *BatteryLog) Stretch() int {
	i := len(l.Samples)
	for i > 0 && !l.Samples[i-1].Powered {
		i--
	}
	return i
}

// Drain measures the last stretch on battery over its latest
// BatteryWindow, leaving out its first BatteryRest: the charge used
// (percent per hour, from the voltages, fitted to all readings in the
// window) and the share of the time spent dozing. ok is false while the
// board is powered or the measured time is shorter than BatteryLogMin;
// span is the time measured, or the time on battery so far. See also
// Settled.
func (l *BatteryLog) Drain() (perHour float32, dozed float32, span time.Duration, ok bool) {
	n := len(l.Samples)
	i := l.Stretch()
	if i >= n {
		return 0, 0, 0, false
	}
	first, b := l.Samples[i], l.Samples[n-1]
	for i < n && (l.Samples[i].T.Sub(first.T) < BatteryRest || b.T.Sub(l.Samples[i].T) > BatteryWindow) {
		i++
	}
	if i == n {
		return 0, 0, b.T.Sub(first.T), false
	}
	a := l.Samples[i]
	span = b.T.Sub(a.T)
	if span < BatteryLogMin {
		return 0, 0, b.T.Sub(first.T), false
	}
	// Least squares: the voltage moves in 2 mV steps and a few mV of noise.
	var st, sc, stt, stc float64
	m := float64(n - i)
	for _, s := range l.Samples[i:] {
		t := s.T.Sub(a.T).Hours()
		c := float64(papers3.Charge(float32(s.MV) / 1000))
		st, sc, stt, stc = st+t, sc+c, stt+t*t, stc+t*c
	}
	perHour = float32(-(m*stc - st*sc) / (m*stt - st*st))
	dozed = float32(b.Dozed-a.Dozed) / float32(span)
	return perHour, dozed, span, true
}

// Settled returns when the last stretch on battery is BatterySettle old
// (zero while the board is powered): until then Drain's rate is too high.
func (l *BatteryLog) Settled() time.Time {
	i := l.Stretch()
	if i >= len(l.Samples) {
		return time.Time{}
	}
	return l.Samples[i].T.Add(BatterySettle)
}
