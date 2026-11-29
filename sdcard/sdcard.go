// Package sdcard reads files from the PaperS3's microSD card. It mounts FAT12,
// FAT16, FAT32 and exFAT volumes, on the whole card or in an MBR partition,
// read-only, with the pure Go FAT library github.com/soypat/fat.
//
// On the ESP32-S3 the card is on SPI (see card_esp32s3.go). Elsewhere a disk
// image stands in for it (SimCard), so apps can be tested on a PC.
//
// The card can be taken out at any time: an error while reading it unmounts
// it, and the next Mount looks for a card again.
package sdcard

import (
	"errors"
	"io"
	"strings"

	"github.com/shabunin/tiny-m5papers3/third_party/fat"
)

const blockSize = 512

// ErrNoCard is returned by Mount when no card answers.
var ErrNoCard = errors.New("no card")

// Info describes the mounted card.
type Info struct {
	Size   int64  // bytes
	Format string // FAT12, FAT16, FAT32 or exFAT
	Label  string // volume label, may be empty
	Name   string // product name from the card, empty in the simulator
}

var (
	fsys    fat.FS
	mounted bool
	info    Info
	dev     guard
)

// guard notices when the card stops answering (taken out).
type guard struct {
	bd   fat.BlockDevice
	lost bool
}

func (g *guard) ReadBlocks(dst []byte, start int64) (int, error) {
	n, err := g.bd.ReadBlocks(dst, start)
	if err != nil {
		g.lost = true
	}
	return n, err
}

func (g *guard) WriteBlocks(data []byte, start int64) (int, error) {
	return 0, errors.New("sdcard: read-only")
}

func (g *guard) EraseBlocks(start, n int64) error {
	return errors.New("sdcard: read-only")
}

// Mount looks for a card and mounts its file system. It does nothing if a
// card is mounted already.
func Mount() error {
	if mounted {
		return nil
	}
	bd, blocks, name, err := open()
	if err != nil {
		return err
	}
	dev = guard{bd: bd}
	if err := fsys.Mount(&dev, blockSize, fat.ModeRead); err != nil {
		return errors.New("no FAT or exFAT file system")
	}
	info = Info{Size: blocks * blockSize, Name: name}
	if p, err := fsys.FormatParams(); err == nil {
		info.Label = strings.TrimRight(p.Label, " ")
		info.Format = formatName(p.Format)
	}
	mounted = true
	return nil
}

func formatName(f fat.Format) string {
	switch f {
	case fat.FormatFAT12:
		return "FAT12"
	case fat.FormatFAT16:
		return "FAT16"
	case fat.FormatFAT32:
		return "FAT32"
	case fat.FormatExFAT:
		return "exFAT"
	}
	return "FAT"
}

// Unmount forgets the card (open files stop working).
func Unmount() {
	if mounted {
		fsys.Unmount()
		mounted = false
	}
}

// Mounted reports whether a card is mounted.
func Mounted() bool { return mounted }

// CardInfo describes the mounted card.
func CardInfo() Info { return info }

// check unmounts the card if it stopped answering.
func check(err error) error {
	if dev.lost {
		dev.lost = false
		Unmount()
		return ErrNoCard
	}
	return err
}

// Entry is a file or folder.
type Entry struct {
	Name string
	Size int64
	Dir  bool
}

// MaxEntries is the most entries ReadDir returns.
const MaxEntries = 1000

// ReadDir lists the folder at path ("/" or "/books/fantasy"), in the order
// of the folder on the card, without "." and "..".
func ReadDir(path string) ([]Entry, error) {
	if !mounted {
		return nil, ErrNoCard
	}
	var d fat.Dir
	if err := fsys.OpenDir(&d, path); err != nil {
		return nil, check(err)
	}
	defer d.Close()
	var list []Entry
	err := d.ForEachFile(func(fi *fat.FileInfo) error {
		name := fi.Name()
		if name == "." || name == ".." || name == "" {
			return nil
		}
		list = append(list, Entry{Name: name, Size: fi.Size(), Dir: fi.IsDir()})
		if len(list) == MaxEntries {
			return io.EOF
		}
		return nil
	})
	if err == io.EOF {
		err = nil
	}
	return list, check(err)
}

// File is a file open for reading.
type File struct {
	f fat.File
}

// Open opens the file at path for reading.
func Open(path string) (*File, error) {
	if !mounted {
		return nil, ErrNoCard
	}
	f := new(File)
	if err := fsys.OpenFile(&f.f, path, fat.ModeRead); err != nil {
		return nil, check(err)
	}
	return f, nil
}

// ReadAt reads len(p) bytes from offset off (io.ReaderAt).
func (f *File) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.f.ReadAt(p, off)
	if err == io.EOF {
		return n, err
	}
	return n, check(err)
}

// Size returns the size of the file in bytes.
func (f *File) Size() int64 { return f.f.Size() }

// Close closes the file.
func (f *File) Close() error { return f.f.Close() }
