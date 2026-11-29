package qr

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// capacity is the most bytes a code of this version and level holds.
func capacity(ver int, lvl Level) int {
	return (dataCodewords(ver, lvl)*8 - 4 - countBits(ver)) / 8
}

// Byte mode capacities from ISO/IEC 18004, table 7.
func TestCapacity(t *testing.T) {
	for _, c := range []struct {
		ver  int
		lvl  Level
		want int
	}{
		{1, L, 17}, {1, M, 14}, {1, Q, 11}, {1, H, 7},
		{2, M, 26}, {5, Q, 60}, {7, H, 64}, {9, M, 180}, {10, M, 213},
		{10, L, 271}, {15, H, 220}, {20, Q, 482}, {27, M, 1125},
		{40, L, 2953}, {40, M, 2331}, {40, Q, 1663}, {40, H, 1273},
	} {
		if got := capacity(c.ver, c.lvl); got != c.want {
			t.Errorf("capacity(%d, %d) = %d, want %d", c.ver, c.lvl, got, c.want)
		}
	}
}

func payload(n, seed int) []byte {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 .,:;/-_@"
	b := make([]byte, n)
	x := uint32(seed)*2654435761 + 1
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = chars[(x>>16)%uint32(len(chars))]
	}
	return b
}

// The smallest version that fits is chosen; the level is raised when the
// data fits anyway.
func TestVersion(t *testing.T) {
	for lvl := L; lvl <= H; lvl++ {
		for ver := 1; ver <= 40; ver++ {
			n := capacity(ver, lvl)
			c, err := Encode(payload(n, ver), lvl)
			if err != nil || c.Version != ver || c.Level != lvl || c.Size != 4*ver+17 {
				t.Fatalf("level %d, %d bytes: %+v, %v; want version %d", lvl, n, c, err, ver)
			}
			if ver < 40 {
				if c, _ := Encode(payload(n+1, ver), lvl); c.Version != ver+1 {
					t.Fatalf("level %d, %d bytes: version %d, want %d", lvl, n+1, c.Version, ver+1)
				}
			}
		}
	}
	if c, _ := Encode([]byte("hi"), L); c.Version != 1 || c.Level != H {
		t.Errorf("short text: version %d level %d, want 1 and H", c.Version, c.Level)
	}
	if _, err := Encode(make([]byte, 2954), L); err != ErrTooLong {
		t.Errorf("too long: %v", err)
	}
}

// Every code has the finder patterns and timing patterns in place, and
// the format information's two copies agree.
func TestPatterns(t *testing.T) {
	c, _ := Encode(payload(100, 1), M)
	n := c.Size
	for _, o := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		for y := 0; y < 7; y++ {
			for x := 0; x < 7; x++ {
				d := max(abs(x-3), abs(y-3))
				if c.Dark(o[0]+x, o[1]+y) != (d != 2) {
					t.Fatalf("finder at %v wrong at %d,%d", o, x, y)
				}
			}
		}
	}
	for i := 8; i < n-8; i++ {
		if c.Dark(6, i) != (i%2 == 0) || c.Dark(i, 6) != (i%2 == 0) {
			t.Fatalf("timing wrong at %d", i)
		}
	}
	var a, b int
	for i := 0; i < 15; i++ {
		var x, y int // first copy, bit i
		switch {
		case i <= 5:
			x, y = 8, i
		case i == 6:
			x, y = 8, 7
		case i == 7:
			x, y = 8, 8
		case i == 8:
			x, y = 7, 8
		default:
			x, y = 14-i, 8
		}
		if c.Dark(x, y) {
			a |= 1 << i
		}
		if i < 8 && c.Dark(n-1-i, 8) || i >= 8 && c.Dark(8, n-15+i) {
			b |= 1 << i
		}
	}
	if a != b || (a^0x5412)>>10 != formatBits[c.Level]<<3|c.Mask {
		t.Errorf("format bits %015b and %015b, level %d mask %d", a, b, c.Level, c.Mask)
	}
	if !c.Dark(8, n-8) {
		t.Error("dark module missing")
	}
}

// With QR_SWEEP_DIR set, TestSweep saves one code per version and level
// (full to capacity) and every mask on a few versions, plus a list of what
// each holds, for checking with an independent decoder.
func TestSweep(t *testing.T) {
	dir := os.Getenv("QR_SWEEP_DIR")
	if dir == "" {
		t.Skip("QR_SWEEP_DIR not set")
	}
	list, err := os.Create(filepath.Join(dir, "list.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	save := func(name string, c *Code, data []byte) {
		writePNG(t, filepath.Join(dir, name+".png"), c, 3)
		fmt.Fprintf(list, "%s\t%d\t%c\t%d\t%s\n", name, c.Version, "LMQH"[c.Level], c.Mask, data)
	}
	for lvl := L; lvl <= H; lvl++ {
		for ver := 1; ver <= 40; ver++ {
			data := payload(capacity(ver, lvl), int(lvl)*100+ver)
			c, _ := Encode(data, lvl)
			save(fmt.Sprintf("%c%02d", "LMQH"[lvl], ver), c, data)
		}
	}
	for _, v := range []struct {
		ver int
		lvl Level
	}{{2, M}, {7, Q}, {9, M}, {21, H}} {
		data := payload(capacity(v.ver, v.lvl)-3, 7*v.ver)
		for m := 0; m < 8; m++ {
			c, _ := encode(data, v.lvl, m)
			save(fmt.Sprintf("mask%d-%c%02d", m, "LMQH"[v.lvl], v.ver), c, data)
		}
	}
}

func writePNG(t *testing.T, path string, c *Code, scale int) {
	q := 4 // quiet zone
	img := image.NewGray(image.Rect(0, 0, (c.Size+2*q)*scale, (c.Size+2*q)*scale))
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			v := uint8(255)
			if c.Dark(x/scale-q, y/scale-q) {
				v = 0
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
