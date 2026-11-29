package main

import (
	"github.com/shabunin/tiny-m5papers3/ui"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/shabunin/tiny-m5papers3/epd"
	"github.com/shabunin/tiny-m5papers3/fonts"
	"github.com/shabunin/tiny-m5papers3/gfx"
	"github.com/shabunin/tiny-m5papers3/sdcard"
)

// Reader shows a text in pages: tap the right side for the next page, the
// left side for the previous one, the bar at the bottom to jump. Books opens
// the library: the built-in guide and the text files on the microSD card.
//
// A book is read from its file a page at a time, so it can be much bigger
// than the memory. Where each page starts is found from the beginning, in
// the background while the first pages are read; a line starting with "# "
// is a heading.
type Reader struct {
	Text string // the built-in book

	// The open book.
	title  string
	src    io.ReaderAt
	file   *sdcard.File
	size   int64
	starts []pageStart // starts[i]: where page i starts
	done   bool        // starts holds all pages
	page   int
	turns  int
	buf    []byte // text from bufOff on
	bufOff int64
	lines  []textLine
	err    string
	nLines int              // lines per page
	width  int              // of a line, pixels
	marks  map[string]int64 // where each book was left

	// The library.
	lib     bool
	dir     string
	items   []sdcard.Entry
	first   int // first item shown
	msg     string
	buttons []*ui.Button
}

// pageStart is where a page starts: the offset in the text and whether it
// continues a paragraph (cont 1) or a heading (cont 2).
type pageStart struct {
	off  int64
	cont uint8
}

// textLine is a line of a page: bytes s to e of the text buffer.
type textLine struct {
	s, e int
	head bool
}

const (
	readerMargin = 34
	readerTop    = ui.HeaderH + 28
	readerFooter = 64
	readerGap    = 6 // extra space between lines
	readerChunk  = 4096
	readerBarX   = 172
	libTop       = ui.HeaderH + 84
	libRow       = 66
)

// Title implements App.
func (r *Reader) Title() string { return "Reader" }

// Icon implements App: an open book.
func (r *Reader) Icon(c gfx.Canvas, cx, cy, size int) {
	w, h := size*42/100, size*60/100
	for _, x := range []int{cx - w - 2, cx + 2} {
		gfx.RoundRect(c, x, cy-h/2, w, h, 6, 3, gfx.Black)
		for i := 0; i < 5; i++ {
			gfx.Rect(c, x+8, cy-h/2+12+i*9, w-16, 3, gfx.Mid)
		}
	}
}

// Start implements App.
func (r *Reader) Start(s *ui.System) {
	if r.lib {
		sdcard.Unmount() // the card may have been changed meanwhile
		r.load()
	} else if r.src == nil {
		r.openText(s, "", strings.NewReader(r.Text), int64(len(r.Text)), nil)
	}
	r.draw(s)
}

// Busy implements Busy: the board stays awake while the pages are counted.
func (r *Reader) Busy() bool { return !r.lib && r.src != nil && !r.done }

func (r *Reader) draw(s *ui.System) {
	if r.lib {
		r.drawLibrary(s)
	} else {
		r.drawPage(s)
	}
}

// ---- Reading ----

func (r *Reader) openText(s *ui.System, title string, src io.ReaderAt, size int64, f *sdcard.File) {
	r.closeBook()
	w, h := s.Size()
	r.nLines = (h - readerTop - readerFooter) / (fonts.Serif30.LineHeight() + readerGap)
	r.width = w - 2*readerMargin
	r.title, r.src, r.size, r.file = title, src, size, f
	r.starts, r.done, r.page, r.err = r.starts[:0], false, 0, ""
	r.bufOff, r.buf = 0, r.buf[:0]
	start := pageStart{}
	if b, _, _ := r.text(0); len(b) >= 3 && string(b[:3]) == "\xEF\xBB\xBF" {
		start.off = 3 // UTF-8 byte order mark
	}
	r.starts = append(r.starts, start)
	// Back to where the book was left.
	if at, ok := r.marks[title]; ok {
		for !r.done && r.starts[len(r.starts)-1].off < at && r.err == "" {
			r.next()
		}
		r.page = r.pageAt(at)
	}
}

func (r *Reader) closeBook() {
	if r.src != nil && len(r.starts) > 0 {
		if r.marks == nil {
			r.marks = map[string]int64{}
		}
		r.marks[r.title] = r.starts[r.page].off
	}
	if r.file != nil {
		r.file.Close()
	}
	r.src, r.file = nil, nil
}

// text returns the text from off on, at least readerChunk bytes unless the
// text ends (eof).
func (r *Reader) text(off int64) (b []byte, eof bool, err error) {
	end := min(off+readerChunk, r.size)
	if off < r.bufOff || end > r.bufOff+int64(len(r.buf)) {
		n := min(2*readerChunk, r.size-off)
		if cap(r.buf) < 2*readerChunk {
			r.buf = make([]byte, 2*readerChunk)
		}
		r.buf = r.buf[:n]
		m, err := r.src.ReadAt(r.buf, off)
		if m < len(r.buf) {
			r.buf = r.buf[:0]
			if err == nil || err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, false, err
		}
		r.bufOff = off
	}
	return r.buf[off-r.bufOff : end-r.bufOff], end == r.size, nil
}

// next lays out the last known page to find where the next one starts.
func (r *Reader) next() {
	if r.done || r.err != "" {
		return
	}
	st := r.starts[len(r.starts)-1]
	b, eof, err := r.text(st.off)
	if err != nil {
		r.fail(err)
		return
	}
	var nx pageStart
	r.lines, nx = layout(b, eof, st, r.nLines, r.width, r.lines[:0])
	if nx.off == 0 || st.off+nx.off >= r.size {
		r.done = true
		return
	}
	nx.off += st.off
	r.starts = append(r.starts, nx)
}

func (r *Reader) fail(err error) {
	r.err = err.Error()
	if err == sdcard.ErrNoCard {
		r.err = "The card was taken out."
	}
	r.done = true
}

// pageAt returns the page holding offset off of the laid out pages.
func (r *Reader) pageAt(off int64) int {
	i := sort.Search(len(r.starts), func(i int) bool { return r.starts[i].off > off })
	return max(i-1, 0)
}

// pages returns the number of pages, estimated while they are counted.
func (r *Reader) pages() (n int, exact bool) {
	n = len(r.starts)
	if r.done {
		return n, true
	}
	if last := r.starts[n-1].off; last > 0 {
		n = max(n, int(int64(n)*r.size/last))
	}
	return n, false
}

// layout lays out up to n lines of text from b, which starts a page at st.
// It returns the lines and the offset in b where the next page starts (0 if
// b holds less than a line and more text follows).
func layout(b []byte, eof bool, st pageStart, n, width int, lines []textLine) ([]textLine, pageStart) {
	i, cont := 0, st.cont
	for len(lines) < n && i < len(b) {
		at, head := i, cont == 2
		if cont == 0 && len(b)-i >= 2 && b[i] == '#' && b[i+1] == ' ' {
			head = true
			i += 2
		}
		f := fonts.Serif30
		if head {
			f = fonts.SerifBold36
		}
		start, pen, space := i, 0, -1
		end, nx, para := -1, -1, false
		for j := i; j < len(b); {
			c, size := rune(b[j]), 1
			if c >= utf8.RuneSelf {
				c, size = utf8.DecodeRune(b[j:])
			}
			if c == '\n' {
				end, nx, para = j, j+1, true
				break
			}
			if c == '\t' {
				c = ' '
			}
			if c != '\r' {
				pen += f.Advance(c)
			}
			if (pen+8)>>4 > width && j > start {
				if space > start {
					end, nx = space, space
				} else {
					end, nx = j, j
				}
				break
			}
			if c == ' ' {
				space = j + 1
			}
			j += size
		}
		if end < 0 { // the text in b ends inside this line
			if !eof && len(lines) > 0 {
				i = at
				break
			}
			end, nx, para = len(b), len(b), eof
		}
		for !para && nx < len(b) && (b[nx] == ' ' || b[nx] == '\r') {
			nx++
		}
		for end > start && (b[end-1] == ' ' || b[end-1] == '\r') {
			end--
		}
		lines = append(lines, textLine{start, end, head})
		i = nx
		cont = 1
		if para {
			cont = 0
		} else if head {
			cont = 2
		}
	}
	if len(lines) == 0 && !eof {
		return lines, pageStart{}
	}
	return lines, pageStart{off: int64(i), cont: cont}
}

func (r *Reader) drawPage(s *ui.System) {
	d := s.D
	w, h := s.Size()
	gfx.Rect(d, 0, ui.HeaderH, w, h-ui.HeaderH, gfx.White)
	step := fonts.Serif30.LineHeight() + readerGap
	y := readerTop + fonts.Serif30.Ascent()
	if r.err != "" {
		gfx.DrawText(d, fonts.Sans28, readerMargin, y, r.err, gfx.Black)
	} else if b, eof, err := r.text(r.starts[r.page].off); err != nil {
		r.fail(err)
		gfx.DrawText(d, fonts.Sans28, readerMargin, y, r.err, gfx.Black)
	} else {
		var nx pageStart
		r.lines, nx = layout(b, eof, r.starts[r.page], r.nLines, r.width, r.lines[:0])
		if r.page == len(r.starts)-1 && !r.done {
			if nx.off == 0 || r.starts[r.page].off+nx.off >= r.size {
				r.done = true
			} else {
				nx.off += r.starts[r.page].off
				r.starts = append(r.starts, nx)
			}
		}
		for _, l := range r.lines {
			f := fonts.Serif30
			if l.head {
				f = fonts.SerifBold36
			}
			gfx.DrawText(d, f, readerMargin, y, strings.ReplaceAll(string(b[l.s:l.e]), "\t", " "), gfx.Black)
			y += step
		}
	}
	r.drawFooter(s)
}

// drawFooter draws the Books button, the progress bar and the page number.
func (r *Reader) drawFooter(s *ui.System) {
	d := s.D
	w, h := s.Size()
	gfx.Rect(d, 0, h-readerFooter, w, readerFooter, gfx.White)
	r.buttons = []*ui.Button{{X: 16, Y: h - 56, W: 132, H: 46, Label: "Books"}}
	r.buttons[0].Draw(d)
	n, exact := r.pages()
	total := strconv.Itoa(n)
	if !exact {
		total = "~" + total
	}
	gfx.DrawTextRight(d, fonts.Sans22, w-16, h-26, strconv.Itoa(r.page+1)+" / "+total, gfx.Dark)
	bw := w - 140 - readerBarX
	gfx.Rect(d, readerBarX, h-36, bw, 4, gfx.Light)
	done := bw
	if r.size > 0 && r.page < n-1 {
		done = int(int64(bw) * r.starts[r.page].off / r.size)
		if exact {
			done = bw * r.page / max(n-1, 1)
		}
	}
	gfx.Rect(d, readerBarX, h-36, done, 4, gfx.Black)
	gfx.FillCircle(d, float32(readerBarX+done), float32(h-34), 7, gfx.Black)
}

// turn shows page p.
func (r *Reader) turn(s *ui.System, p int) {
	r.page = p
	r.drawPage(s)
	r.turns++
	if r.turns%6 == 0 {
		s.FullRefresh(epd.ModeText) // clean page every few turns
	} else {
		s.Refresh(epd.ModeText)
	}
}

// jump goes to the place a fraction f into the book.
func (r *Reader) jump(s *ui.System, f float32) {
	f = min(max(f, 0), 1)
	if r.done {
		r.turn(s, int(f*float32(len(r.starts)-1)+0.5))
		return
	}
	at := int64(f * float32(r.size))
	for !r.done && r.starts[len(r.starts)-1].off < at {
		r.next()
	}
	r.turn(s, r.pageAt(at))
}

// Event implements App.
func (r *Reader) Event(s *ui.System, e ui.Event) {
	if e.Kind != ui.Tap {
		return
	}
	if r.lib {
		r.libraryTap(s, e.X, e.Y)
		return
	}
	w, h := s.Size()
	if e.Y >= h-readerFooter {
		switch {
		case ui.Hit(r.buttons, e.X, e.Y) == 0:
			r.openLibrary(s)
		case e.X >= readerBarX-20 && e.X < w-120:
			r.jump(s, float32(e.X-readerBarX)/float32(w-140-readerBarX))
		}
		return
	}
	p := r.page
	if e.X > w/3 {
		p++
		if p == len(r.starts) && !r.done {
			r.next()
		}
	} else {
		p--
	}
	if p < 0 || p >= len(r.starts) || r.err != "" {
		return
	}
	r.turn(s, p)
}

// Tick implements App: count the pages, a few per tick.
func (r *Reader) Tick(s *ui.System) {
	if r.lib || r.src == nil || r.done {
		return
	}
	for range 8 {
		r.next()
	}
	if r.done && r.err == "" {
		// The page count is exact now.
		r.drawFooter(s)
		s.Refresh(epd.ModeText)
	}
}

// ---- The library ----

// bookFile reports whether the library lists a file.
func bookFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".txt" || ext == ".md" || ext == ".text"
}

func (r *Reader) openLibrary(s *ui.System) {
	r.closeBook()
	r.lib, r.first = true, 0
	if r.dir == "" {
		r.dir = "/"
	}
	// Look at the card again: it may have been taken out or changed, which
	// only shows when something is read that is not cached.
	sdcard.Unmount()
	r.load()
	r.drawLibrary(s)
	s.FullRefresh(epd.ModeQuality)
}

// load lists the folder dir: folders first, then books, by name.
func (r *Reader) load() {
	r.items, r.msg = r.items[:0], ""
	err := sdcard.Mount()
	var list []sdcard.Entry
	if err == nil {
		list, err = sdcard.ReadDir(r.dir)
		if err != nil && r.dir != "/" && sdcard.Mounted() {
			r.dir = "/"
			list, err = sdcard.ReadDir(r.dir)
		}
	}
	if err != nil {
		r.dir = "/"
		r.msg = "No microSD card. "
		if err != sdcard.ErrNoCard {
			r.msg = "Cannot read the card: " + err.Error() + ". "
		}
		r.msg += "Put .txt books on a FAT32 or exFAT card and tap Reload."
		return
	}
	for _, e := range list {
		hidden := strings.HasPrefix(e.Name, ".") || e.Name == "System Volume Information"
		if !hidden && (e.Dir || bookFile(e.Name)) {
			r.items = append(r.items, e)
		}
	}
	sort.Slice(r.items, func(i, j int) bool {
		a, b := r.items[i], r.items[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	if len(r.items) == 0 && r.dir == "/" {
		r.msg = "No books on the card: copy .txt files onto it."
	}
}

// rows returns the library rows: the built-in guide or the way up, then the
// folder's items.
func (r *Reader) rows() []string {
	first := "The guide to this device"
	if r.dir != "/" {
		first = "Up to " + path.Base(path.Dir(r.dir))
		if path.Dir(r.dir) == "/" {
			first = "Up to the card"
		}
	}
	rows := []string{first}
	for _, e := range r.items {
		rows = append(rows, e.Name)
	}
	return rows
}

func (r *Reader) rowsPerPage(s *ui.System) int {
	_, h := s.Size()
	return (h - 90 - libTop) / libRow
}

func (r *Reader) drawLibrary(s *ui.System) {
	d := s.D
	w, h := s.Size()
	gfx.Rect(d, 0, ui.HeaderH, w, h-ui.HeaderH, gfx.White)
	where := "microSD card"
	if r.dir != "/" {
		where = path.Base(r.dir)
	}
	info := ""
	if sdcard.Mounted() {
		ci := sdcard.CardInfo()
		info = ci.Format + ", " + sizeText(ci.Size)
	}
	gfx.DrawText(d, fonts.SansBold28, 16, ui.HeaderH+52, ui.Fit(fonts.SansBold28, where, w-220), gfx.Black)
	gfx.DrawTextRight(d, fonts.Sans22, w-16, ui.HeaderH+50, info, gfx.Dark)
	gfx.Rect(d, 16, libTop-6, w-32, 2, gfx.Black)

	rows := r.rows()
	n := r.rowsPerPage(s)
	y := libTop
	for i := r.first; i < min(r.first+n, len(rows)); i++ {
		r.drawRow(s, i, y, rows[i])
		y += libRow
	}
	if r.msg != "" {
		for _, l := range gfx.Wrap(fonts.Sans22, r.msg, w-48) {
			y += 34
			gfx.DrawText(d, fonts.Sans22, 24, y, l, gfx.Dark)
		}
	}
	labels := []string{"Reload", "Previous", "Next"}
	r.buttons = ui.Row(16, w-16, h-70, 54, 14, labels...)
	ui.DrawAll(d, r.buttons)
	if len(rows) > n {
		page := strconv.Itoa(r.first/n+1) + " of " + strconv.Itoa((len(rows)+n-1)/n)
		gfx.DrawTextCentered(d, fonts.Sans18, w/2, h-80, page, gfx.Mid)
	}
}

func (r *Reader) drawRow(s *ui.System, i, y int, name string) {
	d := s.D
	w, _ := s.Size()
	cy := y + libRow/2
	switch {
	case i == 0 && r.dir != "/": // up: an arrow
		gfx.Line(d, 26, float32(cy), 50, float32(cy), 4, gfx.Black)
		gfx.Line(d, 26, float32(cy), 36, float32(cy-10), 4, gfx.Black)
		gfx.Line(d, 26, float32(cy), 36, float32(cy+10), 4, gfx.Black)
	case i > 0 && r.items[i-1].Dir: // a folder
		gfx.FillRoundRect(d, 24, cy-12, 14, 8, 2, gfx.Dark)
		gfx.RoundRect(d, 24, cy-8, 30, 22, 3, 3, gfx.Black)
	default: // a book
		gfx.RoundRect(d, 28, cy-16, 22, 30, 3, 3, gfx.Black)
		gfx.Rect(d, 33, cy-8, 12, 2, gfx.Mid)
		gfx.Rect(d, 33, cy-2, 12, 2, gfx.Mid)
	}
	if i > 0 {
		if e := r.items[i-1]; e.Dir {
			x := float32(w - 30)
			gfx.Line(d, x-9, float32(cy-11), x+2, float32(cy), 3, gfx.Dark)
			gfx.Line(d, x+2, float32(cy), x-9, float32(cy+11), 3, gfx.Dark)
		} else {
			gfx.DrawTextRight(d, fonts.Sans22, w-20, cy+8, sizeText(e.Size), gfx.Dark)
		}
	}
	gfx.DrawText(d, fonts.Sans28, 72, cy+10, ui.Fit(fonts.Sans28, name, w-72-130), gfx.Black)
	gfx.Rect(d, 72, y+libRow-1, w-88, 1, gfx.Light)
}

// sizeText formats a size in bytes: "812 B", "34 KB", "2.4 MB", "29.7 GB".
func sizeText(n int64) string {
	switch {
	case n < 1000:
		return strconv.Itoa(int(n)) + " B"
	case n < 1000<<10:
		return strconv.Itoa(int((n+512)>>10)) + " KB"
	case n < 1000<<20:
		return ftoa(float32(n)/(1<<20), 1) + " MB"
	}
	return ftoa(float32(n)/(1<<30), 1) + " GB"
}

func (r *Reader) libraryTap(s *ui.System, x, y int) {
	switch ui.Hit(r.buttons, x, y) {
	case 0: // Reload
		sdcard.Unmount()
		r.first = 0
		r.load()
		r.drawLibrary(s)
		s.FullRefresh(epd.ModeText)
		return
	case 1, 2: // Previous, Next
		n := r.rowsPerPage(s)
		f := r.first - n
		if ui.Hit(r.buttons, x, y) == 2 {
			f = r.first + n
		}
		if f < 0 || f >= len(r.rows()) {
			return
		}
		r.first = f
		r.drawLibrary(s)
		s.Refresh(epd.ModeText)
		return
	}
	if y < libTop {
		return
	}
	i := r.first + (y-libTop)/libRow
	if i >= min(r.first+r.rowsPerPage(s), len(r.rows())) {
		return
	}
	switch {
	case i == 0 && r.dir == "/":
		r.lib = false
		r.openText(s, "", strings.NewReader(r.Text), int64(len(r.Text)), nil)
	case i == 0:
		r.dir = path.Dir(r.dir)
		r.first = 0
		r.load()
		r.drawLibrary(s)
		s.FullRefresh(epd.ModeText)
		return
	case r.items[i-1].Dir:
		r.dir = path.Join(r.dir, r.items[i-1].Name)
		r.first = 0
		r.load()
		r.drawLibrary(s)
		s.FullRefresh(epd.ModeText)
		return
	default:
		e := r.items[i-1]
		name := path.Join(r.dir, e.Name)
		f, err := sdcard.Open(name)
		if err != nil {
			r.msg = "Cannot open " + e.Name + ": " + err.Error()
			r.drawLibrary(s)
			s.Refresh(epd.ModeText)
			return
		}
		r.lib = false
		r.openText(s, name, f, f.Size(), f)
	}
	r.drawPage(s)
	s.FullRefresh(epd.ModeQuality)
}
