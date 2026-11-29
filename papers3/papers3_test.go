package papers3

import (
	"math"
	"testing"
	"time"
)

func TestRTCRoundTrip(t *testing.T) {
	for _, want := range []time.Time{
		time.Date(2026, 11, 13, 22, 31, 14, 0, time.UTC),
		time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2099, 12, 31, 23, 59, 59, 0, time.UTC),
		time.Date(2100, 3, 1, 12, 0, 0, 0, time.UTC),
	} {
		r := encodeRTC(want)
		got, valid := decodeRTC(r[:])
		if !valid || !got.Equal(want) {
			t.Errorf("%v: got %v valid=%v (regs % x)", want, got, valid, r)
		}
	}
	// VL flag set: time not valid.
	r := encodeRTC(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	r[0] |= 0x80
	if _, valid := decodeRTC(r[:]); valid {
		t.Error("VL flag ignored")
	}
	// Years outside BM8563 range [2000, 2199] clamp instead of wrapping.
	rLow := encodeRTC(time.Date(1999, 6, 15, 1, 2, 3, 0, time.UTC))
	if got, valid := decodeRTC(rLow[:]); !valid || got.Year() != 2000 {
		t.Errorf("1999 clamped to %v (valid=%v)", got, valid)
	}
	rHigh := encodeRTC(time.Date(2250, 6, 15, 1, 2, 3, 0, time.UTC))
	if got, valid := decodeRTC(rHigh[:]); !valid || got.Year() != 2199 {
		t.Errorf("2250 clamped to %v (valid=%v)", got, valid)
	}
}

func TestSleepSlowTicks(t *testing.T) {
	const xtalHz = 40_000_000
	nominalPeriod := uint32(uint64(xtalHz) << 16 / defaultSlowHz)

	for _, d := range []time.Duration{0, -time.Second, time.Duration(math.MinInt64)} {
		if got := sleepSlowTicks(d, nominalPeriod, xtalHz); got != minSleepTicks {
			t.Errorf("sleepSlowTicks(%v) = %d, want %d", d, got, minSleepTicks)
		}
	}
	// Durations >= 34.16h previously overflowed uint64(d)*150_000.
	const wantNominal = uint64(48 * 3600 * defaultSlowHz)
	if got := sleepSlowTicks(48*time.Hour, 0, xtalHz); got != wantNominal {
		t.Errorf("48h nominal ticks = %d, want %d", got, wantNominal)
	}
	got48h := sleepSlowTicks(48*time.Hour, nominalPeriod, xtalHz)
	if back := slowTicksToDuration(got48h, nominalPeriod, xtalHz); back < 48*time.Hour-time.Millisecond || back > 48*time.Hour+time.Millisecond {
		t.Errorf("48h ticks = %d, round trip = %v", got48h, back)
	}
	if got := sleepSlowTicks(time.Duration(math.MaxInt64), nominalPeriod, xtalHz); got != maxSleepTicks {
		t.Errorf("MaxInt64 ticks = %d, want %d", got, maxSleepTicks)
	}
	// Outlier slowPeriod falls back to nominal without overflow.
	if got := sleepSlowTicks(48*time.Hour, 1000, xtalHz); got != wantNominal {
		t.Errorf("48h bad period ticks = %d, want %d", got, wantNominal)
	}
	if got := slowTicksToDuration(10*defaultSlowHz, nominalPeriod, xtalHz); got < 9999*time.Millisecond || got > 10*time.Second {
		t.Errorf("10s round trip = %v", got)
	}
	if got := slowTicksToDuration(math.MaxUint64, nominalPeriod, xtalHz); got != math.MaxInt64 {
		t.Errorf("overflow slowTicksToDuration = %v", got)
	}
}

func TestPercent(t *testing.T) {
	prev := -1
	for mv := 3000; mv <= 4400; mv += 10 {
		p := percent(float32(mv) / 1000)
		if p < prev || p < 0 || p > 100 {
			t.Fatalf("percent(%d mV) = %d after %d", mv, p, prev)
		}
		prev = p
	}
	if percent(3.0) != 0 || percent(4.3) != 100 {
		t.Error("ends")
	}
}

func TestRTCTimer(t *testing.T) {
	for _, c := range []struct {
		d             time.Duration
		source, count byte
	}{
		{0, 2, 1},
		{1400 * time.Millisecond, 2, 1},
		{60 * time.Second, 2, 60},
		{255 * time.Second, 2, 255},
		{256 * time.Second, 3, 4},
		{time.Hour, 3, 60},
		{10 * time.Hour, 3, 255},
	} {
		s, n := rtcTimer(c.d)
		if s != c.source || n != c.count {
			t.Errorf("rtcTimer(%v) = %d, %d; want %d, %d", c.d, s, n, c.source, c.count)
		}
	}
}

// adcMillivolts gives what ESP-IDF's curve fitting calibration gives (the
// C code compiled on the PC, for the same reading and calibration point).
func TestADCMillivolts(t *testing.T) {
	for _, c := range [][3]int{
		{900, 1, 0}, {900, 500, 481}, {900, 1000, 938}, {900, 2000, 1852}, {900, 2353, 2172}, {900, 2500, 2302}, {900, 3000, 2713},
		{1000, 1, 0}, {1000, 500, 433}, {1000, 1000, 846}, {1000, 2000, 1669}, {1000, 2353, 1959}, {1000, 2500, 2078}, {1000, 3000, 2472},
		{1100, 1, 0}, {1100, 500, 395}, {1100, 1000, 772}, {1100, 2000, 1518}, {1100, 2353, 1785}, {1100, 2500, 1894}, {1100, 3000, 2261},
		{1155, 1, 0}, {1155, 500, 376}, {1155, 1000, 737}, {1155, 2000, 1447}, {1155, 2353, 1700}, {1155, 2500, 1805}, {1155, 3000, 2157},
	} {
		if got := adcMillivolts(uint32(c[1]), uint32(c[0])); got != c[2] {
			t.Errorf("reading %d, calibration point %d: %d mV, want %d", c[1], c[0], got, c[2])
		}
	}
	if got := adcMillivolts(4095, 0); got != 3300 {
		t.Errorf("uncalibrated full scale: %d mV", got)
	}
}
