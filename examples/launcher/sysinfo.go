package main

import (
	"github.com/shabunin/tiny-m5papers3/ui"
	"math"
	"runtime"
	"strconv"
	"time"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/psram"
	"github.com/shabunin/tiny-m5papers3/radio"
	"github.com/shabunin/tiny-m5papers3/sdcard"
)

// SysInfo shows the board status and a few settings.
type SysInfo struct {
	buttons []*ui.Button
	updated time.Time
	armed   time.Time // a button that needs a second tap was tapped once
	armedBy int       // which one
	i2c     string
	sd      string
	slept   string // what the last Sleep did
	job     radioJob
	radio   string // what the last Radio tap did, if it failed
}

const (
	sysTop = ui.HeaderH + 14
	sysRow = 42
)

// The System app's buttons: four on the first row, three on the second.
const (
	btnSound = iota
	btnFlip
	btnRefresh
	btnRadio
	btnSleep
	btnDeepSleep
	btnPowerOff
)

// Sound and Radio show whether they are on by being filled.
var sysButtons = [...]string{"Sound", "Flip", "Refresh", "Radio", "Sleep", "Deep sleep", "Power off"}

var (
	// SleepMax is how long the Sleep button sleeps at most when nothing
	// touches the screen.
	SleepMax = time.Minute
	// DeepSleepFor is how long the Deep sleep button sleeps before the board
	// starts again.
	DeepSleepFor = 20 * time.Second
	// OffScreen draws what the panel keeps showing while the board is in
	// deep sleep or switched off, on a white screen: a title and a note.
	OffScreen = func(c gfx.Canvas, w, h int, title, note string) {
		gfx.DrawTextCentered(c, fonts.SerifBold36, w/2, h/2-40, title, gfx.Black)
		gfx.DrawTextCentered(c, fonts.Sans22, w/2, h/2+10, note, gfx.Dark)
	}
)

// Title implements App.
func (si *SysInfo) Title() string { return "System" }

// Icon implements App: a gear.
func (si *SysInfo) Icon(c gfx.Canvas, cx, cy, size int) {
	fx, fy := float32(cx), float32(cy)
	r := float32(size) * 0.3
	for i := 0; i < 8; i++ {
		a := float64(i) * math.Pi / 4
		sx, sy := float32(math.Sin(a)), float32(math.Cos(a))
		gfx.Line(c, fx+sx*r*0.8, fy+sy*r*0.8, fx+sx*r*1.45, fy+sy*r*1.45, r*0.42, gfx.Black)
	}
	gfx.FillCircle(c, fx, fy, r*1.15, gfx.Black)
	gfx.FillCircle(c, fx, fy, r*0.5, gfx.White)
}

// Start implements App.
func (si *SysInfo) Start(s *ui.System) {
	w, h := s.Size()
	si.buttons = append(ui.Row(16, w-16, h-136, 54, 10, sysButtons[:btnSleep]...),
		ui.Row(16, w-16, h-70, 54, 14, sysButtons[btnSleep:]...)...)
	si.labels(s)
	if si.i2c == "" {
		for _, a := range papers3.ScanI2C() {
			si.i2c += " 0x" + strconv.FormatUint(uint64(a), 16)
		}
	}
	si.sd = sdInfo()
	si.draw(s)
}

func (si *SysInfo) labels(s *ui.System) {
	for i, b := range si.buttons {
		b.Label, b.On = sysButtons[i], false
	}
	si.buttons[btnSound].On = s.Sound
	r := si.buttons[btnRadio]
	r.On = radioIcons() != 0
	if si.job.busy() {
		r.Label = "Wait…"
	}
	if !si.armed.IsZero() {
		b := si.buttons[si.armedBy]
		b.Label, b.On = "Tap again", true
	}
	ui.DrawAll(s.D, si.buttons)
}

func (si *SysInfo) rows(s *ui.System) [][2]string {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	b := papers3.ReadBattery()
	st := papers3.GetStatus()
	charge := "discharging"
	if b.Charging {
		charge = "charging"
	}
	rtc := "not found"
	if st.RTC {
		rtc = "ok"
		if !st.RTCValid {
			rtc = "lost power, not set"
		}
	}
	motion := "not found"
	if x, y, z, ok := papers3.ReadAccel(); ok {
		motion = "x " + ftoa(x, 2) + "  y " + ftoa(y, 2) + "  z " + ftoa(z, 2) + " g"
	}
	touch := "not found"
	if st.Touch {
		touch = "GT911, fw 0x" + strconv.FormatUint(uint64(st.TouchFirmware), 16) +
			", config " + strconv.Itoa(int(st.TouchConfig))
	}
	up := s.Now.Sub(s.Started)
	return [][2]string{
		{"Software", "TinyGo " + runtime.Version() + ", " + strconv.Itoa(len(s.Apps)) + " apps"},
		{"Chip", "ESP32-S3, " + strconv.Itoa(papers3.CPUMHz()) + " MHz, " + ftoa(papers3.ChipTemperature(), 1) + " °C"},
		{"Memory", "heap " + strconv.Itoa(int(ms.HeapInuse/1024)) + " of " + strconv.Itoa(int(ms.HeapSys/1024)) + " KB in use"},
		{"PSRAM", psramInfo()},
		{"Uptime", strconv.Itoa(int(up.Hours())) + " h " + strconv.Itoa(int(up.Minutes())%60) + " min" + dozed(s, up)},
		{"Start", startInfo(s)},
		{"Sleep", si.sleepInfo()},
		{"Battery", ftoa(b.Volts, 2) + " V, about " + strconv.Itoa(b.Percent) + "%, " + charge},
		{"Drain", drainInfo(s)},
		{"Clock", rtc + ", " + s.Now.Format("2006-01-02 15:04")},
		{"Touch", touch},
		{"Motion", motion},
		{"I2C", si.i2c},
		{"SD card", si.sd},
		{"Radio", si.radioInfo()},
		{"Last", s.LastUpdate},
	}
}

// dozed describes the time spent dozing (see System.Doze).
func dozed(s *ui.System, up time.Duration) string {
	if s.Dozed == 0 || up <= 0 {
		return ", no dozing yet"
	}
	return ", dozed " + strconv.Itoa(int(100*s.Dozed/up)) + "%, " + strconv.Itoa(s.TouchWakes) + " touch wakes"
}

// sdInfo describes the microSD card (looking for one if none is mounted).
func sdInfo() string {
	if err := sdcard.Mount(); err != nil {
		return err.Error()
	}
	i := sdcard.CardInfo()
	info := sizeText(i.Size) + ", " + i.Format
	if i.Label != "" {
		info += ", " + i.Label
	}
	if i.Name != "" {
		info += " (" + i.Name + ")"
	}
	return info
}

// psramInfo describes the PSRAM: size, clock and how much of it is in use
// (the display's frame buffer and change map).
func psramInfo() string {
	if !psram.Ready() {
		return "not found"
	}
	return strconv.Itoa(psram.Size>>20) + " MB, " + strconv.Itoa(int(psram.ClockMHz)) + " MHz, " +
		strconv.Itoa(psram.Used()/1024) + " KB in use"
}

// startInfo tells why the program started. After a deep sleep it also tells
// how long the board slept: retained word 0 holds the time it went to sleep
// (see deepSleep).
func startInfo(s *ui.System) string {
	switch papers3.GetStatus().Wake {
	case papers3.WakeTimer:
		info := "deep sleep"
		if t := int64(papers3.Retained(0)); t > 0 {
			if d := time.Duration(s.Started.Unix()-t) * time.Second; d >= 0 && d < 24*time.Hour {
				info += ", slept " + span(d)
			}
		}
		return info
	case papers3.WakeAlarm:
		return "RTC alarm after power off"
	}
	return papers3.ResetName(papers3.ResetCause())
}

// radioInfo describes the radio: what is on, and whether its drivers keep
// the board from dozing.
func (si *SysInfo) radioInfo() string {
	if si.radio != "" {
		return si.radio
	}
	info := "off"
	switch radioIcons() {
	case 1:
		info = "WiFi on, Bluetooth off"
	case 2:
		info = "WiFi off, Bluetooth on"
	case 3:
		info = "WiFi and Bluetooth on"
	}
	if radio.Active() {
		info += "; no doze until restart"
	}
	return info
}

// toggleRadio switches WiFi and Bluetooth both off, or both on.
func (si *SysInfo) toggleRadio(s *ui.System) {
	on := radioIcons() == 0
	si.radio = ""
	si.job.start("radio", func() func() {
		err := radio.SetBluetooth(on) // Bluetooth first: see package radio
		if err == nil {
			err = radio.SetWiFi(on)
		}
		return func() {
			if err != nil {
				si.radio = "failed: " + err.Error()
			}
		}
	})
}

func (si *SysInfo) sleepInfo() string {
	if si.slept == "" {
		return "tap Sleep, then touch to wake it"
	}
	return si.slept
}

// span formats a duration: "8.2 s", "21 s", "3 min".
func span(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return ftoa(float32(d.Seconds()), 1) + " s"
	case d < 2*time.Minute:
		return strconv.Itoa(int(d.Round(time.Second)/time.Second)) + " s"
	}
	return strconv.Itoa(int(d.Round(time.Minute)/time.Minute)) + " min"
}

func (si *SysInfo) draw(s *ui.System) {
	w, h := s.Size()
	rows := si.rows(s)
	gfx.Rect(s.D, 0, sysTop, w, h-142-sysTop, gfx.White) // down to the buttons
	y := sysTop + 30
	for _, r := range rows {
		gfx.DrawText(s.D, fonts.Sans22, 16, y, r[0], gfx.Dark)
		gfx.DrawText(s.D, fonts.Sans22, 128, y, r[1], gfx.Black)
		y += sysRow
	}
	gfx.DrawText(s.D, fonts.Sans18, 16, y+4, "Set the clock over USB serial:  time 2026-11-13 09:41:00", gfx.Mid)
	si.updated = s.Now
}

// Event implements App.
func (si *SysInfo) Event(s *ui.System, e ui.Event) {
	if e.Kind != ui.Tap {
		return
	}
	switch i := ui.Hit(si.buttons, e.X, e.Y); i {
	case btnSound:
		s.Sound = !s.Sound
		si.labels(s)
		s.Refresh(epd.ModeFast)
		if s.Sound {
			papers3.Beep(2000, 60*time.Millisecond)
		}
	case btnFlip:
		s.SetFlipped(!s.Flipped())
	case btnRefresh:
		s.FullRefresh(epd.ModeQuality)
	case btnRadio:
		if si.job.busy() {
			return
		}
		si.toggleRadio(s)
		si.labels(s)
		s.Refresh(epd.ModeFast)
	case btnSleep:
		si.sleep(s)
	case btnDeepSleep, btnPowerOff:
		// These need a second tap within 4 s.
		if si.armed.IsZero() || si.armedBy != i || s.Now.Before(si.armed) || s.Now.Sub(si.armed) > 4*time.Second {
			si.armed, si.armedBy = s.Now, i
			si.labels(s)
			s.Refresh(epd.ModeFast)
			return
		}
		si.armed = time.Time{}
		if i == btnDeepSleep {
			si.deepSleep(s)
		} else {
			si.powerOff(s)
		}
	}
}

// sleep puts the chip into light sleep until the screen is touched (at most
// SleepMax) and then shows what woke it. The display keeps its picture, and
// the touch that wakes the board is not taken as a tap.
func (si *SysInfo) sleep(s *ui.System) {
	if radio.Active() { // its drivers need their timers and interrupts
		si.slept = "not while the radio is on"
		si.draw(s)
		s.Refresh(epd.ModeFast)
		return
	}
	b := si.buttons[btnSleep]
	b.Label, b.On = "Sleeping", true
	b.Draw(s.D)
	si.slept = "sleeping: touch the screen to wake"
	si.draw(s)
	s.Refresh(epd.ModeFast)
	s.Flush()
	papers3.ReadTouches(nil) // read pending touch data: only a new touch wakes it
	switch papers3.LightSleep(SleepMax) {
	case papers3.WakeTouch:
		s.HoldTouch()
		si.slept = "touch woke it after " + span(papers3.LastSleep())
	case papers3.WakeTimer:
		si.slept = "timer woke it after " + span(papers3.LastSleep())
	case papers3.WakePower:
		si.slept = "USB power woke it after " + span(papers3.LastSleep())
	default:
		si.slept = "the chip did not go to sleep"
	}
	b.Label, b.On = sysButtons[btnSleep], false
	b.Draw(s.D)
	si.draw(s)
	s.Refresh(epd.ModeFast)
}

// deepSleep shows a note and puts the chip into deep sleep for DeepSleepFor.
// Then the board starts again; the launcher opens this app, whose Start row
// tells how long it slept. Retained word 0 keeps the time it went to sleep.
func (si *SysInfo) deepSleep(s *ui.System) {
	w, h := s.Size()
	d := s.D
	d.FillScreen(gfx.White)
	OffScreen(d, w, h, "Deep sleep", "the board starts again in "+span(DeepSleepFor))
	s.FullRefresh(epd.ModeQuality)
	s.Flush()
	papers3.SetRetained(0, uint32(papers3.Now().Unix()))
	papers3.DeepSleep(DeepSleepFor)
	// Still here: the simulator.
	s.Redraw()
}

func (si *SysInfo) powerOff(s *ui.System) {
	w, h := s.Size()
	d := s.D
	d.FillScreen(gfx.White)
	OffScreen(d, w, h, "Switched off", "press the power button to start again")
	s.FullRefresh(epd.ModeQuality)
	s.Flush()
	papers3.PowerOff()
	// Still here: USB power keeps the board on.
	si.armed = time.Time{}
	s.Redraw()
	gfx.DrawTextCentered(d, fonts.SansBold28, w/2, h-160, "USB power keeps the board on", gfx.Black)
}

// drainInfo describes the battery drain (see ui.BatteryLog) for the Drain
// row.
func drainInfo(s *ui.System) string {
	n := len(s.Battery.Samples)
	if n == 0 {
		return "measuring"
	}
	last := s.Battery.Samples[n-1]
	if last.Powered {
		return "measured on battery only"
	}
	rate, _, span, ok := s.Battery.Drain()
	if !ok {
		first := s.Battery.Samples[s.Battery.Stretch()].T
		return "measuring, ready at " + ui.HHMM(first.Add(ui.BatteryRest+ui.BatteryLogMin))
	}
	if settled := s.Battery.Settled(); last.T.Before(settled) {
		return "under " + ftoa(rate, 1) + "%/h, settles by " + ui.HHMM(settled)
	}
	info := ftoa(rate, 1) + "%/h over " + ftoa(float32(span.Hours()), 1) + " h"
	if rate >= 0.05 {
		days := float32(last.Percent) / rate / 24
		if days < 2 {
			info += ", ~" + ftoa(days*24, 0) + " h left"
		} else {
			info += ", ~" + ftoa(days, 1) + " days left"
		}
	}
	return info
}

// Tick implements App: refresh the values every 5 s, or every minute when
// nobody has touched the screen for a while (spares the panel).
func (si *SysInfo) Tick(s *ui.System) {
	if si.job.poll() {
		si.labels(s)
		si.draw(s)
		s.Refresh(epd.ModeFast)
	}
	if !si.armed.IsZero() && (s.Now.Before(si.armed) || s.Now.Sub(si.armed) > 4*time.Second) {
		si.armed = time.Time{}
		si.labels(s)
		s.Refresh(epd.ModeFast)
	}
	every := 5 * time.Second
	if s.IdleFor() > 2*time.Minute {
		every = time.Minute
	}
	if si.updated.IsZero() || s.Now.Before(si.updated) || s.Now.Sub(si.updated) >= every {
		si.draw(s)
		s.Refresh(epd.ModeFast)
	}
}
