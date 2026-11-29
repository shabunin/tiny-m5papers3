package main

import (
	"github.com/shabunin/tiny-m5papers3/ui"
	"math/rand"
	"strings"
	"testing"

	"github.com/shabunin/tiny-m5papers3/sdcard"
)

// testBook is a long text with headings, empty lines, CRLF line ends, tabs
// and a very long word.
func testBook(words int) string {
	rnd := rand.New(rand.NewSource(1))
	vocab := strings.Fields("the quick brown fox jumps over a lazy dog while paper thinks in sixteen grays " +
		"électricité naïve façade Война и мир — “quoted” words… ok")
	var b strings.Builder
	b.WriteString("# A heading long enough to wrap onto a second line of the page\n\n")
	for i := 0; i < words; i++ {
		switch r := rnd.Intn(60); {
		case r == 0:
			b.WriteString("\r\n\r\n")
		case r == 1:
			b.WriteString("\n# Chapter " + strings.Repeat("x", rnd.Intn(5)) + "\n")
		case r == 2:
			b.WriteString("\t")
		case r == 3:
			b.WriteString(strings.Repeat("W", 70) + " ")
		default:
			b.WriteString(vocab[rnd.Intn(len(vocab))] + " ")
		}
	}
	return b.String()
}

// pageWords returns the words on every laid out page.
func pageWords(t *testing.T, r *Reader) []string {
	t.Helper()
	var words []string
	for p, st := range r.starts {
		b, eof, err := r.text(st.off)
		if err != nil {
			t.Fatal(err)
		}
		lines, _ := layout(b, eof, st, r.nLines, r.width, nil)
		if len(lines) == 0 || len(lines) > r.nLines {
			t.Fatalf("page %d has %d lines", p, len(lines))
		}
		for _, l := range lines {
			words = append(words, strings.Fields(string(b[l.s:l.e]))...)
		}
	}
	return words
}

func bookWords(text string) []string {
	var words []string
	for _, para := range strings.Split(text, "\n") {
		words = append(words, strings.Fields(strings.TrimPrefix(para, "# "))...)
	}
	return words
}

func TestReaderLayout(t *testing.T) {
	h := newHarness(t)
	book := testBook(6000) // ~50 KB: the text buffer is refilled many times
	r := &Reader{Text: book}
	h.sys.Open(r)
	for i := 0; i < 1000 && r.Busy(); i++ {
		h.step()
	}
	if !r.done || r.err != "" {
		t.Fatalf("pages not counted: done %v, %q", r.done, r.err)
	}
	// Words longer than a line are cut: compare the text without spaces.
	if got, want := strings.Join(pageWords(t, r), ""), strings.Join(bookWords(book), ""); got != want {
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Fatalf("at %d: %q, want %q (%d pages)", i, got[i:i+20], want[i:i+20], len(r.starts))
			}
		}
		t.Fatalf("%d bytes, want %d", len(got), len(want))
	}
	if r.starts[1].cont != 0 && r.starts[1].cont != 1 && r.starts[1].cont != 2 {
		t.Fatal("bad page start")
	}

	// Lines are no wider than the page; headings use the heading font.
	b, eof, _ := r.text(0)
	lines, _ := layout(b, eof, r.starts[0], r.nLines, r.width, nil)
	n := 0
	for n < len(lines) && lines[n].head {
		n++
	}
	if n < 2 || lines[n].s != lines[n].e {
		t.Errorf("heading lines: %v", lines[:n+1])
	}

	// Paging: forward, back, the bar, to the end.
	h.tap(400, 500)
	if r.page != 1 {
		t.Fatalf("next page: %d", r.page)
	}
	h.tap(60, 500)
	h.tap(60, 500)
	if r.page != 0 {
		t.Fatalf("back: %d", r.page)
	}
	w, hh := h.sys.Size()
	h.tap(w-140, hh-34) // the right end of the bar
	if r.page != len(r.starts)-1 {
		t.Fatalf("jump to the end: page %d of %d", r.page, len(r.starts))
	}
	h.tap(400, 500)
	if r.page != len(r.starts)-1 {
		t.Fatal("went past the last page")
	}
	h.tap(readerBarX+(w-140-readerBarX)/2, hh-34)
	if mid := len(r.starts) / 2; r.page < mid-2 || r.page > mid+2 {
		t.Fatalf("jump to the middle: page %d of %d", r.page, len(r.starts))
	}
}

// A jump before the pages are counted lands on the page holding that place.
func TestReaderEarlyJump(t *testing.T) {
	h := newHarness(t)
	r := &Reader{Text: testBook(6000)}
	h.sys.Open(r)
	w, hh := h.sys.Size()
	r.Event(h.sys, ui.Event{Kind: ui.Tap, X: readerBarX + (w-140-readerBarX)*3/4, Y: hh - 34})
	h.step()
	at := r.starts[r.page].off
	if f := float64(at) / float64(r.size); f < 0.7 || f > 0.8 {
		t.Errorf("jumped to %.2f of the book", f)
	}
	for i := 0; i < 1000 && r.Busy(); i++ {
		h.step()
	}
	if r.starts[r.page].off != at {
		t.Error("the page moved when the counting finished")
	}
}

func TestReaderLibrary(t *testing.T) {
	big := testBook(3000)
	img, err := sdcard.Image(8<<20, map[string]string{
		"/Zebra.txt":                     "z",
		"/alpha.TXT":                     "# Alpha\n\nThe first book.",
		"/notes.md":                      "notes",
		"/photo.jpg":                     "not a book",
		"/.hidden.txt":                   "hidden",
		"/Classics/Big book, vol. 1.txt": big,
		"/Classics/Война и мир.txt":      "Глава 1",
		"/Empty/readme.bin":              "",
	})
	if err != nil {
		t.Fatal(err)
	}
	sdcard.Unmount()
	sdcard.SimCard = img
	defer func() { sdcard.Unmount(); sdcard.SimCard = nil }()

	h := newHarness(t)
	r := findApp(h.sys, "Reader").(*Reader)
	h.sys.Open(r)
	if r.lib || r.src == nil {
		t.Fatal("the guide is not open")
	}
	b := r.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2) // Books
	if !r.lib {
		t.Fatal("Books did not open the library")
	}
	if got := strings.Join(r.rows(), "|"); got != "The guide to this device|Classics|Empty|alpha.TXT|notes.md|Zebra.txt" {
		t.Fatalf("library: %s", got)
	}
	row := func(i int) {
		t.Helper()
		w, _ := h.sys.Size()
		h.tap(w/2, libTop+(i-r.first)*libRow+libRow/2)
	}
	row(1) // Classics
	if r.dir != "/Classics" || strings.Join(r.rows(), "|") != "Up to the card|Big book, vol. 1.txt|Война и мир.txt" {
		t.Fatalf("in %s: %v", r.dir, r.rows())
	}
	row(1) // the big book
	if r.lib || r.size != int64(len(big)) {
		t.Fatalf("book not open: lib %v, %d bytes", r.lib, r.size)
	}
	for i := 0; i < 1000 && r.Busy(); i++ {
		h.step()
	}
	if got, want := strings.Join(pageWords(t, r), ""), strings.Join(bookWords(big), ""); got != want {
		t.Fatalf("the book from the card differs: %d bytes, want %d", len(got), len(want))
	}
	for range 3 {
		h.tap(400, 500)
	}
	b = r.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2) // Books
	row(1)                      // the same book again: on page 4
	if r.page != 3 {
		t.Fatalf("book reopened on page %d", r.page+1)
	}

	b = r.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	row(2) // Война и мир
	if r.err != "" || r.size != int64(len("Глава 1")) {
		t.Fatalf("Cyrillic name: %q", r.err)
	}
	b = r.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	row(0) // up
	if r.dir != "/" {
		t.Fatalf("up went to %s", r.dir)
	}

	row(3) // alpha.TXT
	if r.lib || r.size != int64(len("# Alpha\n\nThe first book.")) {
		t.Fatalf("alpha not open: lib %v, %d bytes, %q", r.lib, r.size, r.err)
	}

	// The card is taken out while a book is open.
	b = r.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	row(1)
	row(1) // the big book
	sdcard.SimCard = nil
	r.buf = r.buf[:0] // nothing cached
	w, hh := h.sys.Size()
	h.tap(w-140, hh-34) // to the end
	if r.err != "The card was taken out." {
		t.Errorf("without the card: %q", r.err)
	}
	h.tap(400, 500)
	h.tap(60, 500)
	b = r.buttons[0]
	h.tap(b.X+b.W/2, b.Y+b.H/2)
	if !r.lib || r.msg == "" || len(r.rows()) != 1 {
		t.Fatalf("library without the card: %q %v", r.msg, r.rows())
	}
	row(0) // the guide still opens
	if r.lib || r.err != "" || r.title != "" {
		t.Fatalf("guide: %q", r.err)
	}
}
