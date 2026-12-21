// SPDX-License-Identifier: MIT

package fat

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/aoiflux/libfat"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// A 1.44 MB FAT12 floppy: one boot sector, two 9-sector FATs, a 14-sector root
// directory, then 2847 one-sector clusters.
const (
	floppySectorSize   = 512
	floppySectors      = 2880
	floppyFATSectors   = 9
	floppyRootEntries  = 224
	floppyRootSector   = 1 + 2*floppyFATSectors
	floppyDataSector   = floppyRootSector + floppyRootEntries*32/floppySectorSize
	floppyMaxCluster   = floppySectors - floppyDataSector + 1
	fat12EndOfChain    = 0xFFF
	fat12BadCluster    = 0xFF7
	fatAttrDirectory   = 0x10
	fatAttrArchive     = 0x20
	fatDirEntrySize    = 32
	floppyMediaByte    = 0xF8
	floppyBootJumpCode = "\xEB\x3C\x90"
)

// floppy is a FAT12 image under construction.
type floppy struct {
	t    *testing.T
	data []byte
	root int
}

func newFloppy(t *testing.T) *floppy {
	t.Helper()
	f := &floppy{t: t, data: make([]byte, floppySectors*floppySectorSize)}

	bs := f.data[:floppySectorSize]
	copy(bs[0:], floppyBootJumpCode)
	copy(bs[3:], "MSWIN4.1")
	binary.LittleEndian.PutUint16(bs[11:], floppySectorSize)
	bs[13] = 1 // sectors per cluster
	binary.LittleEndian.PutUint16(bs[14:], 1)
	bs[16] = 2 // FATs
	binary.LittleEndian.PutUint16(bs[17:], floppyRootEntries)
	binary.LittleEndian.PutUint16(bs[19:], floppySectors)
	bs[21] = floppyMediaByte
	binary.LittleEndian.PutUint16(bs[22:], floppyFATSectors)
	binary.LittleEndian.PutUint16(bs[24:], 18) // sectors per track
	binary.LittleEndian.PutUint16(bs[26:], 2)  // heads
	bs[38] = 0x29                              // extended boot signature
	binary.LittleEndian.PutUint32(bs[39:], 0x1BADB002)
	copy(bs[43:], "NO NAME    ")
	copy(bs[54:], "FAT12   ")
	bs[510], bs[511] = 0x55, 0xAA

	f.setFAT(0, 0xF00|floppyMediaByte)
	f.setFAT(1, fat12EndOfChain)
	return f
}

// setFAT writes one 12-bit entry into both FATs.
func (f *floppy) setFAT(cluster, value uint16) {
	for table := range 2 {
		at := (1+table*floppyFATSectors)*floppySectorSize + int(cluster) + int(cluster)/2
		word := binary.LittleEndian.Uint16(f.data[at:])
		if cluster%2 == 0 {
			word = word&0xF000 | value&0x0FFF
		} else {
			word = word&0x000F | value<<4
		}
		binary.LittleEndian.PutUint16(f.data[at:], word)
	}
}

func (f *floppy) cluster(n uint16) []byte {
	at := (floppyDataSector + int(n) - 2) * floppySectorSize
	return f.data[at : at+floppySectorSize]
}

// addRoot appends a record to the root directory.
func (f *floppy) addRoot(record []byte) {
	at := floppyRootSector*floppySectorSize + f.root
	copy(f.data[at:], record)
	f.root += fatDirEntrySize
}

// dir lays out a one-cluster directory holding "." and ".." and the records
// given, and terminates its chain.
func (f *floppy) dir(at, parent uint16, records ...[]byte) {
	f.setFAT(at, fat12EndOfChain)
	data := f.cluster(at)
	copy(data[0:], shortRecord(".", fatAttrDirectory, at))
	copy(data[fatDirEntrySize:], shortRecord("..", fatAttrDirectory, parent))
	for i, r := range records {
		copy(data[(i+2)*fatDirEntrySize:], r)
	}
}

func (f *floppy) open(t *testing.T) *Volume {
	t.Helper()
	vol, err := Open(bytes.NewReader(f.data), 0, int64(len(f.data)))
	if err != nil {
		t.Fatalf("open the floppy: %v", err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

// shortRecord builds an 8.3 directory record. name is "BASE" or "BASE.EXT".
func shortRecord(name string, attrs byte, firstCluster uint16) []byte {
	r := make([]byte, fatDirEntrySize)
	copy(r[0:11], "           ")
	base, ext, _ := strings.Cut(name, ".")
	if name == "." || name == ".." {
		base, ext = name, ""
	}
	copy(r[0:8], base)
	copy(r[8:11], ext)
	r[11] = attrs
	binary.LittleEndian.PutUint16(r[24:], 0x5A90) // 2025-04-16
	binary.LittleEndian.PutUint16(r[26:], firstCluster)
	return r
}

// walkPaths runs WalkFiles and returns every path it reported.
func walkPaths(t *testing.T, vol *Volume) ([]string, error) {
	t.Helper()
	var paths []string
	err := vol.WalkFiles(context.Background(), func(e vhdimap.FileEntry) error {
		paths = append(paths, e.Path)
		return nil
	})
	return paths, err
}

// TestWalkFailsOnUnreadableDirectory: libfat steps over a directory it cannot
// read and returns nil. A change report built on that walk would show the
// directory's files as deleted, so the walk must fail instead -- in WalkFiles
// and in the index FileByID resolves through.
func TestWalkFailsOnUnreadableDirectory(t *testing.T) {
	f := newFloppy(t)
	f.dir(2, 0, shortRecord("A.TXT", fatAttrArchive, 0))
	f.addRoot(shortRecord("GOOD", fatAttrDirectory, 2))
	f.dir(3, 0, shortRecord("LOST.TXT", fatAttrArchive, 0))
	f.setFAT(3, fat12BadCluster)
	f.addRoot(shortRecord("BADDIR", fatAttrDirectory, 3))
	vol := f.open(t)

	_, err := walkPaths(t, vol)
	if err == nil {
		t.Fatal("WalkFiles returned nil over a directory it could not read")
	}
	for _, want := range []string{"/BADDIR", string(libfat.SkipReadError)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}

	if _, err := vol.FileByID(context.Background(), vhdimap.FileID{Number: 1}); err == nil ||
		!strings.Contains(err.Error(), "/BADDIR") {
		t.Errorf("FileByID err = %v, want the index build to fail on /BADDIR", err)
	}
}

func TestWalkFailsOnDirectoryOutsideTheDataArea(t *testing.T) {
	f := newFloppy(t)
	f.addRoot(shortRecord("FARDIR", fatAttrDirectory, floppyMaxCluster+1))
	vol := f.open(t)

	_, err := walkPaths(t, vol)
	if err == nil {
		t.Fatal("WalkFiles returned nil over a directory naming no data-area cluster")
	}
	for _, want := range []string{"/FARDIR", string(libfat.SkipInvalidCluster)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
}

// TestWalkToleratesACrossLinkedDirectory: a directory named twice is read
// once, under its first name, so nothing is missing from the walk and failing
// it would refuse a readable volume.
func TestWalkToleratesACrossLinkedDirectory(t *testing.T) {
	f := newFloppy(t)
	f.dir(2, 0, shortRecord("INNER", fatAttrDirectory, 3))
	f.dir(3, 2, shortRecord("LOOP", fatAttrDirectory, 2), shortRecord("B.TXT", fatAttrArchive, 0))
	f.addRoot(shortRecord("OUTER", fatAttrDirectory, 2))
	vol := f.open(t)

	paths, err := walkPaths(t, vol)
	if err != nil {
		t.Fatalf("WalkFiles failed on a cross-linked directory: %v", err)
	}
	for _, want := range []string{"/OUTER", "/OUTER/INNER", "/OUTER/INNER/LOOP", "/OUTER/INNER/B.TXT"} {
		if !slices.Contains(paths, want) {
			t.Errorf("%s missing from the walk; walked %v", want, paths)
		}
	}
}

// TestFirstRootRecordHasAnIdentity: the FAT12 and FAT16 root has no cluster,
// and libfat names it 0. Packed as it was, the root's first record became the
// zero FileID, which the comparison drops as carrying no identity, so that
// file was never reported however it changed.
func TestFirstRootRecordHasAnIdentity(t *testing.T) {
	f := newFloppy(t)
	f.addRoot(shortRecord("FIRST.TXT", fatAttrArchive, 0))
	f.dir(2, 0, shortRecord("INNER.TXT", fatAttrArchive, 0))
	f.addRoot(shortRecord("SUB", fatAttrDirectory, 2))
	vol := f.open(t)

	byPath := map[string]vhdimap.FileEntry{}
	if err := vol.WalkFiles(context.Background(), func(e vhdimap.FileEntry) error {
		byPath[e.Path] = e
		return nil
	}); err != nil {
		t.Fatalf("WalkFiles: %v", err)
	}

	first, ok := byPath["/FIRST.TXT"]
	if !ok {
		t.Fatal("/FIRST.TXT was not delivered")
	}
	if first.ID.IsZero() {
		t.Fatal("the root's first record has the zero identity")
	}
	if first.ParentID.IsZero() || first.ParentID != byPath["/SUB"].ParentID {
		t.Errorf("root entries name their directory as %+v and %+v; want one nonzero identity",
			first.ParentID, byPath["/SUB"].ParentID)
	}
	if got, err := vol.FileByID(context.Background(), first.ID); err != nil || got.Path != "/FIRST.TXT" {
		t.Errorf("FileByID = %q, %v; want /FIRST.TXT", got.Path, err)
	}
	if got := byPath["/SUB/INNER.TXT"].ParentID; got != (vhdimap.FileID{Number: 2 << 32}) {
		t.Errorf("a subdirectory's entries name it as %+v, want its first cluster", got)
	}
}

// TestSkipPolicy covers the reasons no small image reaches. Every reason but a
// revisit fails the walk, including one libfat has yet to define.
func TestSkipPolicy(t *testing.T) {
	cause := io.ErrUnexpectedEOF
	for _, tc := range []struct {
		reason libfat.SkipReason
		fails  bool
	}{
		{libfat.SkipRevisit, false},
		{libfat.SkipReadError, true},
		{libfat.SkipDepthLimit, true},
		{libfat.SkipInvalidCluster, true},
		{libfat.SkipDeletedUnrecoverable, true},
		{libfat.SkipTruncatedListing, true},
		{libfat.SkipReason("from-a-later-libfat"), true},
	} {
		err := walkOptions().OnSkip("/D", libfat.DirEntry{}, tc.reason, cause)
		if (err != nil) != tc.fails {
			t.Errorf("%s: err = %v, want failure %v", tc.reason, err, tc.fails)
		}
		if err != nil && !errors.Is(err, cause) {
			t.Errorf("%s: err = %v does not wrap the read error", tc.reason, err)
		}
	}
}
