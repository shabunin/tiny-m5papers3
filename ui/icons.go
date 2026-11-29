package ui

import (
	"math"

	"github.com/shabunin/tiny-m5papers3/gfx"
)

// arc draws a circular arc of width t from angle a0 to a1 (radians, 0 =
// up, clockwise).
func arc(c gfx.Canvas, cx, cy, r, t, a0, a1 float32) {
	const steps = 16
	px, py := cx+r*float32(math.Sin(float64(a0))), cy-r*float32(math.Cos(float64(a0)))
	for i := 1; i <= steps; i++ {
		a := float64(a0 + (a1-a0)*float32(i)/steps)
		x, y := cx+r*float32(math.Sin(a)), cy-r*float32(math.Cos(a))
		gfx.Line(c, px, py, x, y, t, gfx.Black)
		px, py = x, y
	}
}

// WiFiIcon draws the WiFi symbol centered on (cx, cy), about size pixels
// (0.95 size wide).
func WiFiIcon(c gfx.Canvas, cx, cy, size int) {
	fx, fy := float32(cx), float32(cy)+float32(size)*0.32
	s := float32(size)
	for i := 1; i <= 3; i++ {
		arc(c, fx, fy, s*0.22*float32(i), s*0.09, -0.8, 0.8)
	}
	gfx.FillCircle(c, fx, fy, s*0.08, gfx.Black)
}

// BluetoothIcon draws the Bluetooth rune centered on (cx, cy), 0.72 size
// tall and 0.4 size wide.
func BluetoothIcon(c gfx.Canvas, cx, cy, size int) {
	s := float32(size)
	x, y := float32(cx), float32(cy)
	hw, hh := s*0.2, s*0.36
	t := s * 0.08
	pts := [][2]float32{
		{x - hw, y - hh/2}, {x + hw, y + hh/2}, {x, y + hh},
		{x, y - hh}, {x + hw, y - hh/2}, {x - hw, y + hh/2},
	}
	for i := 1; i < len(pts); i++ {
		gfx.Line(c, pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1], t, gfx.Black)
	}
}
