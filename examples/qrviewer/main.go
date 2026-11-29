// qrviewer shows a QR code on the e-paper: the project's web address by
// default, or any text built in at flash time:
//
//	tinygo flash -target esp32s3-generic ./examples/qrviewer
//	tinygo flash -target esp32s3-generic -ldflags "-X 'main.content=Hello, PaperS3!'" ./examples/qrviewer
//
// Scan the code with a phone camera. Once drawn, the panel keeps the
// picture without any power.
package main

import (
	"time"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/qr"
)

// content is what the code encodes (overridable at build time, see above).
var content = "https://github.com/shabunin/tiny-m5papers3"

func main() {
	papers3.Configure()
	d := papers3.Display // 540x960 portrait, 0 = black ... 15 = white
	show(d, content)
	d.Update(epd.ModeQuality)
	// Nothing left to do: the e-paper keeps the picture by itself.
	for {
		time.Sleep(time.Hour)
	}
}

// show draws the title, the code and the encoded text on a white screen.
func show(d *epd.Display, text string) {
	w, _ := d.Size()
	gfx.DrawTextCentered(d, fonts.SansBold28, int(w)/2, 90, "Scan with a phone camera", gfx.Black)
	q, err := qr.Encode([]byte(text), qr.M)
	if err != nil {
		gfx.DrawTextCentered(d, fonts.Sans22, int(w)/2, 400, "does not fit in a QR code", gfx.Black)
		return
	}
	x, y, m := layout(int(w), q)
	side := (q.Size + 8) * m
	gfx.Rect(d, x-4*m, y-4*m, side, side, gfx.White) // the quiet zone
	drawQR(d, q, x, y, m)
	gfx.DrawTextCentered(d, fonts.Sans22, int(w)/2, y+(q.Size+4)*m+50, text, gfx.Dark)
}

// layout returns the top-left module's position and the module size m in
// pixels (about 1 mm on the panel at 12 px): the code with its 4-module
// quiet zone is centered horizontally, below the title at y 150.
func layout(w int, q *qr.Code) (x, y, m int) {
	m = min(12, (w-40)/(q.Size+8))
	side := (q.Size + 8) * m
	return (w-side)/2 + 4*m, 150 + 4*m, m
}

// drawQR draws the code's dark modules, m pixels each, from (x, y); runs
// of dark modules in a row are one rectangle.
func drawQR(d *epd.Display, q *qr.Code, x, y, m int) {
	for j := 0; j < q.Size; j++ {
		for i := 0; i < q.Size; {
			if !q.Dark(i, j) {
				i++
				continue
			}
			k := i + 1
			for k < q.Size && q.Dark(k, j) {
				k++
			}
			gfx.Rect(d, x+i*m, y+j*m, (k-i)*m, m, gfx.Black)
			i = k
		}
	}
}
