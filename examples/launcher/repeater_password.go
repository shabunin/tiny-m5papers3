package main

import (
	"strings"

	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/ui"
)

func passwordKeys(text string) []string {
	keys := make([]string, 0, len(text))
	for _, r := range text {
		keys = append(keys, string(r))
	}
	return keys
}

func passwordRows(upper, symbols bool) [][]string {
	if symbols {
		return [][]string{
			passwordKeys("!@#$%^&*()"),
			passwordKeys("-_=+[]{};:"),
			{"\"", "\\", "|", ",", ".", "/", "<", ">", "?", "`"},
			{"Letters", "Space", "'", "~", "Del"},
		}
	}
	qwerty, home, bottom := "qwertyuiop", "asdfghjkl", "zxcvbnm"
	shiftLabel := "Shift"
	if upper {
		qwerty, home, bottom = strings.ToUpper(qwerty), strings.ToUpper(home), strings.ToUpper(bottom)
		shiftLabel = "shift"
	}
	keys := [][]string{
		passwordKeys("1234567890"),
		passwordKeys(qwerty),
		passwordKeys(home),
		{shiftLabel},
	}
	keys[3] = append(keys[3], passwordKeys(bottom)...)
	keys[3] = append(keys[3], "Del")
	return append(keys, []string{"Symbols", "Space", "-", "."})
}

func (r *Repeater) beginPassword(s *ui.System, index int) {
	n := r.nets[index]
	r.selected = index
	r.upstreamSSID = n.SSID
	r.upstreamPassword = ""
	r.upstreamBSSID = n.BSSID
	r.upstreamChannel = n.Channel
	r.passwordEntry = ""
	r.passwordUpper = false
	r.passwordSymbols = false
	r.passwordMode = true
	r.msg = "Password for " + n.SSID
	r.makePasswordButtons(s)
}

func (r *Repeater) makePasswordButtons(s *ui.System) {
	w, h := s.Size()
	r.keys = nil
	r.keyLabels = nil
	for row, labels := range passwordRows(r.passwordUpper, r.passwordSymbols) {
		const gap = 8
		y := 290 + row*92
		keyW := (w - 2*radioPadX - gap*(len(labels)-1)) / len(labels)
		for col, label := range labels {
			x := radioPadX + col*(keyW+gap)
			r.keys = append(r.keys, &ui.Button{X: x, Y: y, W: keyW, H: 82, Label: label})
			r.keyLabels = append(r.keyLabels, label)
		}
	}
	r.actions = ui.Row(radioPadX, w-radioPadX, h-radioBtnY, radioBtnH, 14, "Cancel", "Connect")
}

func (r *Repeater) drawPassword(s *ui.System) {
	w, h := s.Size()
	gfx.Rect(s.D, 0, radioMsgY-30, w, h-radioMsgY+30, gfx.White)
	radioMessage(s, r.msg)
	gfx.RoundRect(s.D, radioPadX, 148, w-2*radioPadX, 72, 12, 3, gfx.Black)
	shown := passwordTail(fonts.Sans28, r.passwordEntry, w-2*radioPadX-32)
	gfx.DrawText(s.D, fonts.Sans28, radioPadX+16, 194, shown, gfx.Black)
	gfx.DrawText(s.D, fonts.Sans22, radioPadX, 258, "8-63 characters", gfx.Mid)
	r.actions[1].On = len(r.passwordEntry) >= 8
	ui.DrawAll(s.D, r.keys)
	ui.DrawAll(s.D, r.actions)
}

func (r *Repeater) passwordEvent(s *ui.System, e ui.Event) {
	if i := ui.Hit(r.keys, e.X, e.Y); i >= 0 {
		label := r.keyLabels[i]
		switch label {
		case "Shift", "shift":
			r.passwordUpper = !r.passwordUpper
		case "Symbols":
			r.passwordSymbols = true
		case "Letters":
			r.passwordSymbols = false
		case "Del":
			if len(r.passwordEntry) > 0 {
				r.passwordEntry = r.passwordEntry[:len(r.passwordEntry)-1]
			}
		case "Space":
			r.addPasswordChar(' ')
		default:
			if len(label) == 1 {
				r.addPasswordChar(label[0])
			}
		}
		r.makePasswordButtons(s)
		return
	}
	switch ui.Hit(r.actions, e.X, e.Y) {
	case 0:
		r.passwordMode = false
		r.passwordEntry = ""
		r.upstreamPassword = ""
		r.msg = "Password cancelled"
	case 1:
		if len(r.passwordEntry) < 8 {
			r.msg = "Password needs at least 8 characters"
			return
		}
		r.upstreamPassword = r.passwordEntry
		r.passwordEntry = ""
		r.passwordMode = false
		r.toggle(s)
	}
}

func (r *Repeater) addPasswordChar(c byte) {
	if len(r.passwordEntry) < 63 {
		r.passwordEntry += string(c)
	}
}

// passwordTail shows s in cleartext, keeping the trailing characters visible
// with a leading ellipsis if s is wider than maxW.
func passwordTail(f *gfx.Font, s string, maxW int) string {
	if f.Width(s) <= maxW {
		return s
	}
	rs := []rune(s)
	for i := 1; i < len(rs); i++ {
		tail := "…" + string(rs[i:])
		if f.Width(tail) <= maxW {
			return tail
		}
	}
	return "…"
}
