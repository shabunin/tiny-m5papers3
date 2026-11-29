package sdcard

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func mount(t *testing.T, img []byte) {
	t.Helper()
	Unmount()
	SimCard = img
	t.Cleanup(func() { Unmount(); SimCard = nil })
	if err := Mount(); err != nil {
		t.Fatal("Mount:", err)
	}
}

func names(t *testing.T, dir string) string {
	t.Helper()
	list, err := ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	var s []string
	for _, e := range list {
		n := e.Name
		if e.Dir {
			n += "/"
		}
		s = append(s, n)
	}
	sort.Strings(s)
	return strings.Join(s, " ")
}

func readAll(t *testing.T, name string) string {
	t.Helper()
	f, err := Open(name)
	if err != nil {
		t.Fatalf("Open(%s): %v", name, err)
	}
	defer f.Close()
	b := make([]byte, f.Size())
	if n, err := f.ReadAt(b, 0); n != len(b) || (err != nil && err != io.EOF) {
		t.Fatalf("ReadAt(%s): %d bytes, %v", name, n, err)
	}
	return string(b)
}

func TestImage(t *testing.T) {
	long := strings.Repeat("All work and no play makes Jack a dull boy.\n", 2000)
	img, err := Image(8<<20, map[string]string{
		"/readme.txt":                        "hello",
		"/books/A rather long file name.txt": long,
		"/books/Война и мир.txt":             "Глава 1",
		"/books/old/short.TXT":               "",
	})
	if err != nil {
		t.Fatal(err)
	}
	mount(t, img)
	if i := CardInfo(); i.Format != "FAT12" || i.Size != 8<<20 {
		t.Errorf("info %+v", i)
	}
	if got := names(t, "/"); got != "books/ readme.txt" {
		t.Errorf("root: %s", got)
	}
	if got := names(t, "/books"); got != "A rather long file name.txt old/ Война и мир.txt" {
		t.Errorf("/books: %s", got)
	}
	if got := readAll(t, "/books/A rather long file name.txt"); got != long {
		t.Errorf("long file: %d bytes", len(got))
	}
	if got := readAll(t, "/books/Война и мир.txt"); got != "Глава 1" {
		t.Errorf("Cyrillic file: %q", got)
	}

	f, err := Open("/books/A rather long file name.txt")
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 10)
	if n, err := f.ReadAt(b, f.Size()-4); n != 4 || err != io.EOF || string(b[:4]) != "oy.\n" {
		t.Errorf("read over the end: %d, %v, %q", n, err, b[:n])
	}
	if _, err := Open("/nothing.txt"); err == nil {
		t.Error("opened a missing file")
	}

	// The card is taken out.
	SimCard = nil
	if _, err := f.ReadAt(b, 0); err != ErrNoCard || Mounted() {
		t.Errorf("read without a card: %v, mounted %v", err, Mounted())
	}
	if _, err := ReadDir("/"); err != ErrNoCard {
		t.Errorf("ReadDir without a card: %v", err)
	}
	if err := Mount(); err != ErrNoCard {
		t.Errorf("Mount without a card: %v", err)
	}
	SimCard = img
	if err := Mount(); err != nil || names(t, "/") != "books/ readme.txt" {
		t.Errorf("card back: %v", err)
	}
}

func TestNoFileSystem(t *testing.T) {
	Unmount()
	SimCard = make([]byte, 1<<20)
	defer func() { SimCard = nil }()
	if err := Mount(); err == nil || Mounted() {
		t.Fatal("mounted an empty card")
	}
}

// Cards as a computer formats them: an MBR partition table with one FAT32
// or exFAT partition at 1 MiB, made by dosfstools / exfatprogs and filled
// by mtools.
func TestCardsFromLinux(t *testing.T) {
	for _, tool := range []string{"sfdisk", "mkfs.fat", "mcopy", "mkfs.exfat"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool, "not installed")
		}
	}
	dir := t.TempDir()
	run := func(name string, stdin string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Stdin = strings.NewReader(stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// disk puts a partition image into a disk image after an MBR.
	disk := func(part string, typ string) []byte {
		t.Helper()
		pb, err := os.ReadFile(part)
		if err != nil {
			t.Fatal(err)
		}
		d := filepath.Join(dir, "disk.img")
		if err := os.WriteFile(d, make([]byte, 1<<20+len(pb)), 0o644); err != nil {
			t.Fatal(err)
		}
		run("sfdisk", "start=2048, type="+typ+"\n", "--quiet", d)
		img, err := os.ReadFile(d)
		if err != nil {
			t.Fatal(err)
		}
		copy(img[1<<20:], pb)
		return img
	}

	book := strings.Repeat("Call me Ishmael. ", 5000)
	part := filepath.Join(dir, "fat32.img")
	if err := os.WriteFile(part, make([]byte, 40<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	run("mkfs.fat", "", "-F", "32", "-n", "PAPERS3", part)
	run("mmd", "", "-i", part, "::Books")
	run("mcopy", "", "-i", part, write("Moby Dick.txt", book), "::Books/Moby Dick.txt")
	run("mcopy", "", "-i", part, write("Анна Каренина.txt", "Все счастливые семьи"), "::Books/Анна Каренина.txt")
	run("mcopy", "", "-i", part, write("hobbit.txt", "In a hole"), "::Books/Tolkien, J. [1937] - The Hobbit.txt")
	mount(t, disk(part, "c"))
	if i := CardInfo(); i.Format != "FAT32" || i.Label != "PAPERS3" {
		t.Errorf("FAT32 info %+v", i)
	}
	if got := names(t, "/Books"); got != "Moby Dick.txt Tolkien, J. [1937] - The Hobbit.txt Анна Каренина.txt" {
		t.Errorf("FAT32 /Books: %s", got)
	}
	if readAll(t, "/Books/Moby Dick.txt") != book || readAll(t, "/Books/Анна Каренина.txt") != "Все счастливые семьи" ||
		readAll(t, "/Books/Tolkien, J. [1937] - The Hobbit.txt") != "In a hole" {
		t.Error("FAT32 files differ")
	}

	part = filepath.Join(dir, "exfat.img")
	if err := os.WriteFile(part, make([]byte, 40<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	run("mkfs.exfat", "", "-L", "SDXC", part)
	mount(t, disk(part, "7"))
	if i := CardInfo(); i.Format != "exFAT" {
		t.Errorf("exFAT info %+v", i)
	}
	if got := names(t, "/"); got != "" {
		t.Errorf("exFAT root: %s", got)
	}
}
