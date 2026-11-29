// Package qr encodes bytes as a QR code: Model 2, byte mode, versions 1 to
// 40, error correction levels L, M, Q and H.
//
// Ported from Project Nayuki's QR Code generator library
// (https://www.nayuki.io/page/qr-code-generator-library),
// Copyright (c) Project Nayuki, MIT License (see LICENSE-Nayuki).
package qr

import "errors"

// Level is the error correction level.
type Level int

// Error correction levels: about 7, 15, 25 and 30% of the codewords can be
// restored.
const (
	L Level = iota
	M
	Q
	H
)

// formatBits are the levels' 2-bit codes in the format information.
var formatBits = [4]int{1, 0, 3, 2}

// Code is a QR code of Size×Size modules.
type Code struct {
	Version int // 1 to 40
	Level   Level
	Mask    int // 0 to 7
	Size    int // 4*Version + 17
	dark    []bool
	fn      []bool // function modules: finders, timing, alignment, format, version
}

// ErrTooLong is returned when the data does not fit in a version 40 code.
var ErrTooLong = errors.New("qr: data too long")

// Encode returns the smallest QR code with error correction level lvl that
// holds data in byte mode. The level is raised when the data still fits in
// the same version.
func Encode(data []byte, lvl Level) (*Code, error) { return encode(data, lvl, -1) }

// Dark reports whether module (x, y) is dark. Outside the code (the quiet
// zone) it is light.
func (c *Code) Dark(x, y int) bool {
	return 0 <= x && x < c.Size && 0 <= y && y < c.Size && c.dark[y*c.Size+x]
}

// encode makes the code; mask < 0 picks the mask with the lowest penalty.
func encode(data []byte, lvl Level, mask int) (*Code, error) {
	ver := 1
	for ; bitsUsed(data, ver) > dataCodewords(ver, lvl)*8; ver++ {
		if ver == 40 {
			return nil, ErrTooLong
		}
	}
	for l := lvl + 1; l <= H; l++ {
		if bitsUsed(data, ver) <= dataCodewords(ver, l)*8 {
			lvl = l
		}
	}

	// Segment: mode, length, data; then terminator and padding.
	capBits := dataCodewords(ver, lvl) * 8
	var bb bitBuf
	bb.add(4, 4) // byte mode
	bb.add(len(data), countBits(ver))
	for _, b := range data {
		bb.add(int(b), 8)
	}
	bb.add(0, min(4, capBits-bb.n))
	bb.add(0, (8-bb.n%8)%8)
	for pad := 0xEC; bb.n < capBits; pad ^= 0xEC ^ 0x11 {
		bb.add(pad, 8)
	}

	c := &Code{Version: ver, Level: lvl, Size: ver*4 + 17}
	c.dark = make([]bool, c.Size*c.Size)
	c.fn = make([]bool, c.Size*c.Size)
	c.drawFunctionPatterns()
	c.drawCodewords(addECC(bb.b, ver, lvl))
	if mask < 0 {
		best := 1 << 30
		for m := 0; m < 8; m++ {
			c.applyMask(m)
			c.drawFormat(m)
			if p := c.penalty(); p < best {
				best, mask = p, m
			}
			c.applyMask(m) // XOR: undoes it
		}
	}
	c.Mask = mask
	c.applyMask(mask)
	c.drawFormat(mask)
	return c, nil
}

// countBits is the size of the byte mode's character count field.
func countBits(ver int) int {
	if ver <= 9 {
		return 8
	}
	return 16
}

func bitsUsed(data []byte, ver int) int {
	if len(data) >= 1<<countBits(ver) {
		return 1 << 30
	}
	return 4 + countBits(ver) + 8*len(data)
}

type bitBuf struct {
	b []byte
	n int
}

// add appends the n low bits of v, most significant first.
func (bb *bitBuf) add(v, n int) {
	for i := n - 1; i >= 0; i-- {
		if bb.n%8 == 0 {
			bb.b = append(bb.b, 0)
		}
		if v>>i&1 != 0 {
			bb.b[bb.n/8] |= 0x80 >> (bb.n % 8)
		}
		bb.n++
	}
}

// rawDataModules is the number of modules left for data and error
// correction after the function patterns (the remainder bits included).
func rawDataModules(ver int) int {
	n := (16*ver+128)*ver + 64
	if ver >= 2 {
		na := ver/7 + 2
		n -= (25*na-10)*na - 55
		if ver >= 7 {
			n -= 36
		}
	}
	return n
}

func dataCodewords(ver int, lvl Level) int {
	return rawDataModules(ver)/8 - int(eccPerBlock[lvl][ver])*int(numBlocks[lvl][ver])
}

// addECC splits the data into blocks, appends each block's Reed-Solomon
// codewords and interleaves the blocks.
func addECC(data []byte, ver int, lvl Level) []byte {
	nb := int(numBlocks[lvl][ver])
	eccLen := int(eccPerBlock[lvl][ver])
	raw := rawDataModules(ver) / 8
	nShort := nb - raw%nb
	shortLen := raw / nb
	div := rsDivisor(eccLen)
	blocks := make([][]byte, nb)
	k := 0
	for i := range blocks {
		n := shortLen - eccLen
		if i >= nShort {
			n++
		}
		blk := make([]byte, 0, shortLen+1)
		blk = append(blk, data[k:k+n]...)
		ecc := rsRemainder(data[k:k+n], div)
		k += n
		if i < nShort {
			blk = append(blk, 0) // placeholder, skipped below
		}
		blocks[i] = append(blk, ecc...)
	}
	out := make([]byte, 0, raw)
	for i := 0; i <= shortLen; i++ {
		for j, blk := range blocks {
			if i != shortLen-eccLen || j >= nShort {
				out = append(out, blk[i])
			}
		}
	}
	return out
}

// rsDivisor is the Reed-Solomon generator polynomial of the given degree,
// highest coefficient (always 1) left out.
func rsDivisor(degree int) []byte {
	res := make([]byte, degree)
	res[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := range res {
			res[j] = gfMul(res[j], root)
			if j+1 < degree {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return res
}

func rsRemainder(data, div []byte) []byte {
	res := make([]byte, len(div))
	for _, b := range data {
		f := b ^ res[0]
		copy(res, res[1:])
		res[len(res)-1] = 0
		for i, d := range div {
			res[i] ^= gfMul(d, f)
		}
	}
	return res
}

// gfMul multiplies in GF(2^8) modulo x^8 + x^4 + x^3 + x^2 + 1.
func gfMul(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ (z>>7)*0x11D
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func (c *Code) set(x, y int, dark bool) {
	c.dark[y*c.Size+x] = dark
	c.fn[y*c.Size+x] = true
}

func (c *Code) drawFunctionPatterns() {
	n := c.Size
	for i := 0; i < n; i++ {
		c.set(6, i, i%2 == 0)
		c.set(i, 6, i%2 == 0)
	}
	c.finder(3, 3)
	c.finder(n-4, 3)
	c.finder(3, n-4)
	pos := alignmentPositions(c.Version)
	na := len(pos)
	for i := 0; i < na; i++ {
		for j := 0; j < na; j++ {
			if i == 0 && j == 0 || i == 0 && j == na-1 || i == na-1 && j == 0 {
				continue // the finders' corners
			}
			c.alignment(pos[i], pos[j])
		}
	}
	c.drawFormat(0) // reserves the area; drawn for real after masking
	c.drawVersion()
}

// finder draws a finder pattern and its separator, centered on (x, y).
func (c *Code) finder(x, y int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			d := max(abs(dx), abs(dy))
			xx, yy := x+dx, y+dy
			if 0 <= xx && xx < c.Size && 0 <= yy && yy < c.Size {
				c.set(xx, yy, d != 2 && d != 4)
			}
		}
	}
}

func (c *Code) alignment(x, y int) {
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			c.set(x+dx, y+dy, max(abs(dx), abs(dy)) != 1)
		}
	}
}

// alignmentPositions are the centers' coordinates (the same for x and y).
func alignmentPositions(ver int) []int {
	if ver == 1 {
		return nil
	}
	n := ver/7 + 2
	step := (ver*8 + n*3 + 5) / (n*4 - 4) * 2
	pos := make([]int, n)
	pos[0] = 6
	for i, p := n-1, ver*4+17-7; i >= 1; i, p = i-1, p-step {
		pos[i] = p
	}
	return pos
}

// drawFormat draws both copies of the format information: level and mask,
// with a BCH(15,5) code.
func (c *Code) drawFormat(mask int) {
	data := formatBits[c.Level]<<3 | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 != 0 }
	n := c.Size
	for i := 0; i <= 5; i++ {
		c.set(8, i, bit(i))
	}
	c.set(8, 7, bit(6))
	c.set(8, 8, bit(7))
	c.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		c.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		c.set(n-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		c.set(8, n-15+i, bit(i))
	}
	c.set(8, n-8, true) // always dark
}

// drawVersion draws both copies of the version information (version 7 and
// up), with a BCH(18,6) code.
func (c *Code) drawVersion() {
	if c.Version < 7 {
		return
	}
	rem := c.Version
	for i := 0; i < 12; i++ {
		rem = rem<<1 ^ (rem>>11)*0x1F25
	}
	bits := c.Version<<12 | rem
	for i := 0; i < 18; i++ {
		dark := bits>>i&1 != 0
		a, b := c.Size-11+i%3, i/3
		c.set(a, b, dark)
		c.set(b, a, dark)
	}
}

// drawCodewords places the bits in the zigzag order: column pairs from the
// right, alternately upward and downward, skipping function modules.
func (c *Code) drawCodewords(data []byte) {
	n := c.Size
	i := 0
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5 // skip the vertical timing pattern
		}
		upward := (right+1)&2 == 0
		for vert := 0; vert < n; vert++ {
			y := vert
			if upward {
				y = n - 1 - vert
			}
			for j := 0; j < 2; j++ {
				x := right - j
				if !c.fn[y*n+x] && i < len(data)*8 {
					c.dark[y*n+x] = data[i>>3]>>(7-(i&7))&1 != 0
					i++
				}
			}
		}
	}
}

// applyMask flips the data modules selected by mask m (applying it twice
// undoes it).
func (c *Code) applyMask(m int) {
	n := c.Size
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var flip bool
			switch m {
			case 0:
				flip = (x+y)%2 == 0
			case 1:
				flip = y%2 == 0
			case 2:
				flip = x%3 == 0
			case 3:
				flip = (x+y)%3 == 0
			case 4:
				flip = (x/3+y/2)%2 == 0
			case 5:
				flip = x*y%2+x*y%3 == 0
			case 6:
				flip = (x*y%2+x*y%3)%2 == 0
			case 7:
				flip = ((x+y)%2+x*y%3)%2 == 0
			}
			if flip && !c.fn[y*n+x] {
				c.dark[y*n+x] = !c.dark[y*n+x]
			}
		}
	}
}

// Penalty weights (ISO/IEC 18004, 7.8.3).
const (
	penaltyN1 = 3
	penaltyN2 = 3
	penaltyN3 = 40
	penaltyN4 = 10
)

// penalty rates the masked code: long runs, 2×2 blocks, finder-like
// patterns and dark/light imbalance all count against it.
func (c *Code) penalty() int {
	n := c.Size
	res := 0
	for pass := 0; pass < 2; pass++ { // rows, then columns
		for a := 0; a < n; a++ {
			color, run := false, 0
			var hist [7]int
			for b := 0; b < n; b++ {
				d := c.dark[a*n+b]
				if pass == 1 {
					d = c.dark[b*n+a]
				}
				if d == color {
					run++
					if run == 5 {
						res += penaltyN1
					} else if run > 5 {
						res++
					}
				} else {
					c.addHistory(run, &hist)
					if !color {
						res += c.finderLike(&hist) * penaltyN3
					}
					color, run = d, 1
				}
			}
			res += c.endHistory(color, run, &hist) * penaltyN3
		}
	}
	for y := 0; y < n-1; y++ {
		for x := 0; x < n-1; x++ {
			d := c.dark[y*n+x]
			if d == c.dark[y*n+x+1] && d == c.dark[(y+1)*n+x] && d == c.dark[(y+1)*n+x+1] {
				res += penaltyN2
			}
		}
	}
	dark := 0
	for _, d := range c.dark {
		if d {
			dark++
		}
	}
	total := n * n
	k := (abs(dark*20-total*10)+total-1)/total - 1
	return res + k*penaltyN4
}

// addHistory pushes a run length; the first run gets the light border
// before the code added.
func (c *Code) addHistory(run int, hist *[7]int) {
	if hist[0] == 0 {
		run += c.Size
	}
	copy(hist[1:], hist[:6])
	hist[0] = run
}

// finderLike counts 1:1:3:1:1 patterns with 4 light modules on a side.
func (c *Code) finderLike(hist *[7]int) int {
	n := hist[1]
	core := n > 0 && hist[2] == n && hist[3] == n*3 && hist[4] == n && hist[5] == n
	k := 0
	if core && hist[0] >= n*4 && hist[6] >= n {
		k++
	}
	if core && hist[6] >= n*4 && hist[0] >= n {
		k++
	}
	return k
}

// endHistory ends a line: the last run, then the light border after it.
func (c *Code) endHistory(dark bool, run int, hist *[7]int) int {
	if dark {
		c.addHistory(run, hist)
		run = 0
	}
	c.addHistory(run+c.Size, hist)
	return c.finderLike(hist)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// eccPerBlock is the number of error correction codewords per block, by
// level and version.
var eccPerBlock = [4][41]int8{
	{-1, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	{-1, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26, 26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28},
	{-1, 13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30, 28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	{-1, 17, 28, 22, 16, 22, 28, 26, 26, 24, 28, 24, 28, 22, 24, 24, 30, 28, 28, 26, 28, 30, 24, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
}

// numBlocks is the number of error correction blocks, by level and version.
var numBlocks = [4][41]int8{
	{-1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25},
	{-1, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16, 17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49},
	{-1, 1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20, 23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68},
	{-1, 1, 1, 2, 4, 4, 4, 5, 6, 8, 8, 11, 11, 16, 16, 18, 16, 19, 21, 25, 25, 25, 34, 30, 32, 35, 37, 40, 42, 45, 48, 51, 54, 57, 60, 63, 66, 70, 74, 77, 81},
}
