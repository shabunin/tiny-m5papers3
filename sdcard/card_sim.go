//go:build !esp32s3

package sdcard

import (
	"errors"
	"path"
	"sort"

	"github.com/shabunin/tiny-m5papers3/third_party/fat"
)

// SimCard is the card in the simulated slot: a disk image (see Image), or
// nil for an empty slot. Setting it to nil takes the card out.
var SimCard []byte

func open() (fat.BlockDevice, int64, string, error) {
	if len(SimCard) < blockSize {
		return nil, 0, "", ErrNoCard
	}
	return simSlot{}, int64(len(SimCard) / blockSize), "", nil
}

// simSlot reads whatever card is in the slot.
type simSlot struct{}

func (simSlot) ReadBlocks(dst []byte, start int64) (int, error) {
	return memDisk(SimCard).ReadBlocks(dst, start)
}

func (simSlot) WriteBlocks(data []byte, start int64) (int, error) {
	return memDisk(SimCard).WriteBlocks(data, start)
}

func (simSlot) EraseBlocks(start, n int64) error {
	return memDisk(SimCard).EraseBlocks(start, n)
}

// memDisk is a disk image in memory.
type memDisk []byte

func (m memDisk) ReadBlocks(dst []byte, start int64) (int, error) {
	off := start * blockSize
	if off < 0 || off+int64(len(dst)) > int64(len(m)) {
		return 0, errors.New("sdcard: read past the end of the image")
	}
	return copy(dst, m[off:]), nil
}

func (m memDisk) WriteBlocks(data []byte, start int64) (int, error) {
	off := start * blockSize
	if off < 0 || off+int64(len(data)) > int64(len(m)) {
		return 0, errors.New("sdcard: write past the end of the image")
	}
	return copy(m[off:], data), nil
}

func (m memDisk) EraseBlocks(start, n int64) error {
	clear(m[start*blockSize : (start+n)*blockSize])
	return nil
}

// Image returns a disk image of size bytes with a FAT file system (FAT32 from
// 64 MiB, else FAT12 or FAT16, by size) holding files: path ("/books/a.txt")
// to content. Folders are made as needed.
func Image(size int, files map[string]string) ([]byte, error) {
	img := make([]byte, size&^(blockSize-1))
	params := fat.FormatParams{Format: fat.FormatFAT16}
	if size >= 64<<20 {
		params.Format = fat.FormatFAT32
	}
	var f fat.Formatter
	if err := f.Format(memDisk(img), blockSize, len(img)/blockSize, params); err != nil {
		return nil, err
	}
	var fs fat.FS
	if err := fs.Mount(memDisk(img), blockSize, fat.ModeRW); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	dirs := map[string]bool{"/": true}
	var mkdir func(string) error
	mkdir = func(dir string) error {
		if dirs[dir] {
			return nil
		}
		if err := mkdir(path.Dir(dir)); err != nil {
			return err
		}
		dirs[dir] = true
		return fs.Mkdir(dir)
	}
	for _, name := range names {
		if err := mkdir(path.Dir(name)); err != nil {
			return nil, err
		}
		var fp fat.File
		if err := fs.OpenFile(&fp, name, fat.ModeCreateAlways|fat.ModeWrite); err != nil {
			return nil, err
		}
		if _, err := fp.WriteString(files[name]); err != nil {
			return nil, err
		}
		if err := fp.Close(); err != nil {
			return nil, err
		}
	}
	return img, fs.Unmount()
}
