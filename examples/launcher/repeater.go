package main

import (
	"net/netip"
	"strconv"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/radio"
	"github.com/shabunin/tiny-m5papers3/ui"
)

// Repeater settings are injected with -ldflags alongside wifiSSID.
var (
	repeaterSSID         = "PaperS3"
	repeaterPassword     = "papers3dns"
	repeaterDNS          = "1.1.1.1"
	repeaterLAN          = "192.168.77.1/24"
	repeaterDNSOverrides string
)

// Repeater shares upstream WiFi with hotspot clients and resolves local DNS overrides.
type Repeater struct {
	buttons          []*ui.Button
	job              radioJob
	nets             []radio.Network
	selected         int
	upstreamSSID     string
	upstreamPassword string
	upstreamBSSID    [6]byte
	upstreamChannel  uint8
	msg              string

	keys            []*ui.Button
	keyLabels       []string
	actions         []*ui.Button
	passwordEntry   string
	passwordMode    bool
	passwordUpper   bool
	passwordSymbols bool
}

func (r *Repeater) Title() string { return "Repeater" }

func (r *Repeater) Icon(c gfx.Canvas, cx, cy, size int) {
	ui.WiFiIcon(c, cx, cy, size)
}

func (r *Repeater) Start(s *ui.System) {
	if r.passwordMode {
		r.makePasswordButtons(s)
		r.draw(s)
		return
	}
	w, h := s.Size()
	r.buttons = ui.Row(radioPadX, w-radioPadX, h-radioBtnY, radioBtnH, 14, "Scan", "Connect")
	if r.nets == nil && r.upstreamSSID == "" {
		r.selected = -1
		if wifiSSID != "" {
			r.upstreamSSID = wifiSSID
			r.upstreamPassword = wifiPassword
			r.nets = []radio.Network{}
		}
	}
	if !radio.RepeaterStatus().Running && r.nets == nil && !r.job.busy() {
		r.scan()
	}
	r.draw(s)
}

func (r *Repeater) config() (radio.RepeaterConfig, error) {
	dns, err := netip.ParseAddr(repeaterDNS)
	if err != nil {
		return radio.RepeaterConfig{}, err
	}
	lan, err := netip.ParsePrefix(repeaterLAN)
	if err != nil {
		return radio.RepeaterConfig{}, err
	}
	overrides, err := radio.ParseDNSOverrides(repeaterDNSOverrides)
	if err != nil {
		return radio.RepeaterConfig{}, err
	}
	return radio.RepeaterConfig{
		UpstreamSSID:     r.upstreamSSID,
		UpstreamPassword: r.upstreamPassword,
		UpstreamBSSID:    r.upstreamBSSID,
		UpstreamChannel:  r.upstreamChannel,
		SSID:             repeaterSSID,
		Password:         repeaterPassword,
		UpstreamDNS:      dns,
		LAN:              lan,
		Overrides:        overrides,
	}, nil
}

func (r *Repeater) scan() {
	r.passwordMode = false
	r.passwordEntry = ""
	r.msg = "Scanning for upstream WiFi…"
	r.job.start(r.msg, func() func() {
		nets, err := radio.ScanUpstreamWiFi()
		return func() {
			if err != nil {
				r.msg = "Scan failed: " + err.Error()
				return
			}
			r.nets = nets
			r.selected = -1
			r.upstreamSSID = ""
			r.upstreamPassword = ""
			r.upstreamBSSID = [6]byte{}
			r.upstreamChannel = 0
			for i, n := range nets {
				if n.Open && n.SSID != "" {
					r.selected = i
					r.upstreamSSID = n.SSID
					r.upstreamBSSID = n.BSSID
					r.upstreamChannel = n.Channel
					break
				}
			}
			if len(nets) == 0 {
				r.msg = "No networks found"
			} else {
				r.msg = strconv.Itoa(len(nets)) + " networks · tap to select"
			}
		}
	})
}

func (r *Repeater) toggle(s *ui.System) {
	if radio.RepeaterStatus().Running {
		r.msg = "Stopping repeater…"
		r.job.start(r.msg, func() func() {
			err := radio.StopRepeater()
			return func() {
				if err != nil {
					r.msg = "Stop failed: " + err.Error()
				} else {
					r.msg = ""
				}
			}
		})
		return
	}
	if r.selected >= 0 && r.selected < len(r.nets) && !r.nets[r.selected].Open && r.upstreamPassword == "" {
		r.beginPassword(s, r.selected)
		return
	}
	config, err := r.config()
	if err != nil {
		r.msg = "Configuration: " + err.Error()
		return
	}
	if config.UpstreamSSID == "" {
		r.msg = "Scan and select a network first"
		return
	}
	r.msg = "Connecting to " + config.UpstreamSSID + "…"
	r.job.start(r.msg, func() func() {
		err := radio.StartRepeater(config)
		return func() {
			r.upstreamPassword = ""
			if err != nil {
				r.msg = "Start failed: " + err.Error()
			} else {
				r.msg = ""
			}
		}
	})
}

func repeaterRowY(i int) int { return radioTop + i*radioRow + 36 }

func (r *Repeater) draw(s *ui.System) {
	if r.passwordMode {
		r.drawPassword(s)
		return
	}
	w, h := s.Size()
	gfx.Rect(s.D, 0, radioMsgY-30, w, h-radioMsgY+30, gfx.White)
	state := radio.RepeaterStatus()
	message := r.msg
	if message == "" {
		message = state.Message
	}
	radioMessage(s, message)
	if state.Running {
		r.drawStatus(s, state)
	} else {
		r.drawNetworks(s)
	}
	r.buttons[0].On = r.job.busy() && r.job.what == "Scanning for upstream WiFi…"
	r.buttons[1].Label = "Connect"
	r.buttons[1].On = false
	if state.Running {
		r.buttons[1].Label = "Stop"
		r.buttons[1].On = true
	}
	ui.DrawAll(s.D, r.buttons)
}

func (r *Repeater) drawNetworks(s *ui.System) {
	w, _ := s.Size()
	for i, n := range r.nets {
		if i >= radioRows(s) {
			break
		}
		y := repeaterRowY(i)
		if i == r.selected {
			gfx.Rect(s.D, 0, y-34, w, 48, gfx.Light)
		}
		name := n.SSID
		level := gfx.Mid
		switch {
		case name == "":
			name = "(hidden network)"
		case n.Open:
			name += " · open"
			level = gfx.Black
		default:
			name += " · secured"
		}
		drawBars(s.D, radioPadX, y, radio.Bars(n.RSSI))
		drawRadioRow(s, y, name, level, n.RSSI)
		gfx.Rect(s.D, radioPadX, y+12, w-2*radioPadX, 1, gfx.Light)
	}
}

func (r *Repeater) drawStatus(s *ui.System, state radio.RepeaterState) {
	w, h := s.Size()
	clientDNS := repeaterLAN
	if lan, err := netip.ParsePrefix(repeaterLAN); err == nil {
		clientDNS = lan.Addr().String()
	}
	y := radioTop + 20
	gfx.DrawText(s.D, fonts.Sans28, radioPadX, y, "Hotspot: "+repeaterSSID, gfx.Black)
	y += 48
	if repeaterPassword == "" {
		gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, "Security: open", gfx.Dark)
	} else {
		gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, "Password: "+repeaterPassword, gfx.Dark)
	}
	y += 40
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, "Upstream IP: "+state.Address, gfx.Dark)
	y += 40
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, "Client DNS: "+clientDNS, gfx.Dark)
	y += 40
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, "Upstream DNS: "+state.DNS, gfx.Dark)
	y += 40
	stats := radio.RepeaterStats()
	statsLine := "Flows: " + strconv.Itoa(stats.ActiveFlows) +
		" · Fwd: " + strconv.FormatUint(stats.Forwarded, 10) +
		" · Drop: " + strconv.FormatUint(stats.Dropped, 10)
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, ui.Fit(fonts.Sans22, statsLine, w-2*radioPadX), gfx.Dark)
	y += 40
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, "DNS overrides: "+strconv.Itoa(state.Overrides), gfx.Black)
	if overrides, err := radio.ParseDNSOverrides(repeaterDNSOverrides); err == nil {
		limitY := h - radioBtnY - 24
		for _, o := range overrides {
			y += 34
			if y > limitY {
				break
			}
			line := ui.Fit(fonts.Sans22, o.Name+" -> "+o.Address.String(), w-2*radioPadX)
			gfx.DrawText(s.D, fonts.Sans22, radioPadX, y, line, gfx.Dark)
		}
	}
}

func (r *Repeater) selectNetwork(s *ui.System, _, y int) {
	for i, n := range r.nets {
		if i >= radioRows(s) {
			break
		}
		rowY := repeaterRowY(i)
		if y < rowY-34 || y >= rowY+14 {
			continue
		}
		if n.SSID == "" {
			r.msg = "Hidden networks are not supported"
			return
		}
		if !n.Open {
			r.beginPassword(s, i)
			return
		}
		r.selected = i
		r.upstreamSSID = n.SSID
		r.upstreamPassword = ""
		r.upstreamBSSID = n.BSSID
		r.upstreamChannel = n.Channel
		r.msg = "Selected " + n.SSID
		return
	}
}

func (r *Repeater) Event(s *ui.System, e ui.Event) {
	if e.Kind != ui.Tap || r.job.busy() {
		return
	}
	if r.passwordMode {
		r.passwordEvent(s, e)
		r.draw(s)
		s.Refresh(epd.ModeFast)
		return
	}
	switch ui.Hit(r.buttons, e.X, e.Y) {
	case 0:
		if !radio.RepeaterStatus().Running {
			r.scan()
		}
	case 1:
		r.toggle(s)
	default:
		if !radio.RepeaterStatus().Running {
			r.selectNetwork(s, e.X, e.Y)
		} else {
			return
		}
	}
	r.draw(s)
	s.Refresh(epd.ModeFast)
}

func (r *Repeater) Tick(s *ui.System) {
	if r.job.poll() {
		r.draw(s)
		s.Refresh(epd.ModeText)
	}
}
