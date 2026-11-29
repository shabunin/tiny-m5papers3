package main

import (
	"testing"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/papers3"
	"github.com/shabunin/tiny-m5papers3/qr"
)

// The drawn code matches the encoder's modules, with a white quiet zone.
// Runs on the host against the simulated board.
func TestQRViewer(t *testing.T) {
	papers3.Configure()
	d := papers3.Display
	show(d, content)
	if err := d.Update(epd.ModeQuality); err != nil {
		t.Fatal(err)
	}
	q, err := qr.Encode([]byte(content), qr.M)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := d.Size()
	x, y, m := layout(int(w), q)
	img := d.FrameBufferImage()
	for j := 0; j < q.Size; j++ {
		for i := 0; i < q.Size; i++ {
			want := uint8(255)
			if q.Dark(i, j) {
				want = 0
			}
			if got := img.GrayAt(x+i*m+m/2, y+j*m+m/2).Y; got != want {
				t.Fatalf("module %d,%d: pixel %d, want %d", i, j, got, want)
			}
		}
	}
	// The quiet zone: one module left of and above the code's top-left
	// corner, and one module past its bottom-right corner.
	for _, p := range [][2]int{
		{x - m, y - m}, {x - m, y + q.Size*m + m},
		{x + q.Size*m + m, y - m}, {x + q.Size*m + m, y + q.Size*m + m},
	} {
		if got := img.GrayAt(p[0], p[1]).Y; got != 255 {
			t.Errorf("quiet zone at %d,%d is %d, not white", p[0], p[1], got)
		}
	}
}
