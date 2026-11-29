package papers3

import (
	"math"
	"math/bits"
	"strconv"
	"time"
)

const (
	defaultSlowHz = 150_000
	minSleepTicks = 20
	// Stay below half the 48-bit RTC counter span so rtcTicks()+ticks
	// cannot wrap behind rtcTicks().
	maxSleepTicks = 1<<47 - 1
)

// sleepSlowTicks converts a sleep duration to calibrated RTC slow-clock ticks,
// avoiding uint64 overflow for arbitrary int64 durations and clamping to
// [minSleepTicks, maxSleepTicks].
func sleepSlowTicks(d time.Duration, slowPeriod, xtalHz uint32) uint64 {
	if d <= 0 {
		return minSleepTicks
	}
	ud := uint64(d)
	nominal := (ud/1e9)*defaultSlowHz + (ud%1e9)*defaultSlowHz/1e9
	ticks := nominal
	if slowPeriod > 0 && xtalHz > 0 {
		xtalNs := uint64(1e9 / xtalHz)
		xtal := ud / xtalNs
		hi, lo := bits.Mul64(xtal, 1<<16)
		if hi < uint64(slowPeriod) {
			ticks, _ = bits.Div64(hi, lo, uint64(slowPeriod))
		}
	}
	// Never trust a conversion far from the nominal 150 kHz: a wrong wake-up
	// time could leave the chip asleep for days.
	if ticks < nominal*2/3 || ticks > nominal*3/2 {
		ticks = nominal
	}
	return min(max(ticks, minSleepTicks), maxSleepTicks)
}

func slowTicksToDuration(ticks uint64, slowPeriod, xtalHz uint32) time.Duration {
	if ticks == 0 || slowPeriod == 0 || xtalHz == 0 {
		return 0
	}
	hi, lo := bits.Mul64(ticks, uint64(slowPeriod))
	if hi >= 1<<16 {
		return math.MaxInt64
	}
	xtal := hi<<(64-16) | lo>>16
	nsPerXtal := uint64(1e9 / xtalHz)
	if xtal > math.MaxInt64/nsPerXtal {
		return math.MaxInt64
	}
	return time.Duration(xtal * nsPerXtal)
}

// Wake tells what ended a sleep (LightSleep) or why the program started
// (Status.Wake).
type Wake uint8

const (
	// WakeNone: a normal start (power button, reset, flashing, crash), or a
	// LightSleep that the hardware refused because a wake source was already
	// active.
	WakeNone Wake = iota
	// WakeTimer: the sleep time was over (LightSleep, or the restart after
	// DeepSleep).
	WakeTimer
	// WakeTouch: the touch panel was touched during LightSleep.
	WakeTouch
	// WakeAlarm: the board was switched off by PowerOffFor and the RTC timer
	// switched it on again.
	WakeAlarm
	// WakePower: the charger started during LightSleep (a USB cable was
	// plugged in).
	WakePower
)

func (w Wake) String() string {
	switch w {
	case WakeTimer:
		return "timer"
	case WakeTouch:
		return "touch"
	case WakeAlarm:
		return "alarm"
	case WakePower:
		return "power"
	}
	return "none"
}

// Retained words survive DeepSleep (they live in the RTC domain, which keeps
// running), but not PowerOff or a power cut. They read 0 after power-on.
const RetainedWords = 2

// ResetName describes a reset cause code as returned by ResetCause (ESP-IDF
// soc/reset_reasons.h for the ESP32-S3).
func ResetName(code int) string {
	switch code {
	case 1:
		return "power on"
	case 3, 12:
		return "software reset"
	case 5:
		return "deep sleep"
	case 7, 8, 11, 17:
		return "watchdog"
	case 9, 13, 16:
		return "RTC watchdog" // also the safety net of a sleep that did not end
	case 15:
		return "brown-out"
	case 18:
		return "super watchdog"
	case 21, 22:
		return "USB reset"
	}
	return "reset cause " + strconv.Itoa(code)
}
