// SPDX-License-Identifier: MIT

package change_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"strings"
	"testing"

	"github.com/aoiflux/libtable"
	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/change/adapters/exfat"
	"github.com/aoiflux/libvhdi/change/adapters/ext"
	"github.com/aoiflux/libvhdi/change/adapters/fat"
	"github.com/aoiflux/libvhdi/change/adapters/hfs"
	"github.com/aoiflux/libvhdi/change/adapters/ntfs"
	"github.com/aoiflux/libvhdi/change/adapters/xfs"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// Every adapter must satisfy the contract. These are compile-time facts, and
// asserting them here as well means the module's own tests fail rather than a
// consumer's build.
var (
	_ vhdimap.Filesystem = (*ntfs.Volume)(nil)
	_ vhdimap.Filesystem = (*ext.Volume)(nil)
	_ vhdimap.Filesystem = (*fat.Volume)(nil)
	_ vhdimap.Filesystem = (*exfat.Volume)(nil)
	_ vhdimap.Filesystem = (*hfs.Volume)(nil)
	_ vhdimap.Filesystem = (*xfs.Volume)(nil)
	_ vhdimap.Journal    = (*ntfs.Volume)(nil)
)

// signatureDisk builds a 4 KiB region carrying one filesystem's signature and
// nothing else. It is enough to exercise detection, which is deliberately a
// signature check rather than "open each parser and see which one does not
// error" -- a parser handed a structure it does not understand can succeed on
// plausible rubbish, and the first one to do so would win.
func signatureDisk(place func([]byte)) []byte {
	buf := make([]byte, 4096)
	place(buf)
	return buf
}

func TestUnknownFilesystemIsDistinctFromADamagedOne(t *testing.T) {
	blank := bytes.NewReader(make([]byte, 4096))

	_, err := change.OpenVolumeAt(context.Background(), blank, 0, 4096, 4096)
	if !errors.Is(err, change.ErrUnknownFilesystem) {
		t.Fatalf("err = %v, want ErrUnknownFilesystem", err)
	}
}

// TestDetectionRejectsWhatItCannotRead pins that each signature is required in
// full. A near miss must not be accepted, because handing the wrong parser a
// volume is how a confident wrong answer is produced.
func TestDetectionRejectsWhatItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		place func([]byte)
	}{
		{"NTFS signature one byte short", func(b []byte) { copy(b[3:], "NTFS   ") }},
		{"NTFS signature at the wrong offset", func(b []byte) { copy(b[0:], "NTFS    ") }},
		{"ext magic byte-swapped", func(b []byte) { b[1080], b[1081] = 0xEF, 0x53 }},
		{"HFS signature at the wrong offset", func(b []byte) { copy(b[512:], "H+") }},
		{"XFS magic at the wrong offset", func(b []byte) { copy(b[512:], "XFSB") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := bytes.NewReader(signatureDisk(tc.place))
			_, err := change.OpenVolumeAt(context.Background(), r, 0, 4096, 4096)
			if !errors.Is(err, change.ErrUnknownFilesystem) {
				t.Errorf("err = %v, want ErrUnknownFilesystem", err)
			}
		})
	}
}

// TestDetectionReachesTheRightParser checks that a recognised signature stops
// being "unknown". The parsers then fail on the rest of the structure, which is
// the correct outcome for four kilobytes of zeroes -- what matters is that the
// failure is a parse failure and not ErrUnknownFilesystem, since the two mean
// opposite things to an examiner.
func TestDetectionReachesTheRightParser(t *testing.T) {
	for _, tc := range []struct {
		name  string
		place func([]byte)
	}{
		{"ntfs", func(b []byte) { copy(b[3:], "NTFS    ") }},
		{"exfat", func(b []byte) { copy(b[3:], "EXFAT   ") }},
		{"xfs", func(b []byte) { copy(b[0:], "XFSB") }},
		{"fat32", func(b []byte) { copy(b[82:], "FAT32   ") }},
		{"fat16", func(b []byte) { copy(b[54:], "FAT16   ") }},
		{"fat12", func(b []byte) { copy(b[54:], "FAT12   ") }},
		{"hfs+", func(b []byte) { copy(b[1024:], "H+") }},
		{"hfsx", func(b []byte) { copy(b[1024:], "HX") }},
		{"ext", func(b []byte) { b[1080], b[1081] = 0x53, 0xEF }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := bytes.NewReader(signatureDisk(tc.place))
			_, err := change.OpenVolumeAt(context.Background(), r, 0, 4096, 4096)
			if errors.Is(err, change.ErrUnknownFilesystem) {
				t.Errorf("signature not recognised: %v", err)
			}
		})
	}
}

// TestTruncatedRegionFailsRatherThanGuessing: fewer than 1024 bytes cannot
// carry the superblock signatures, so detection must refuse rather than decide
// on the boot sector alone.
func TestTruncatedRegionFailsRatherThanGuessing(t *testing.T) {
	r := bytes.NewReader(make([]byte, 512))

	_, err := change.OpenVolumeAt(context.Background(), r, 0, 512, 512)
	if err == nil {
		t.Fatal("a 512-byte region was accepted")
	}
}

// TestSpanCoversToTheEndOfTheDiskWhenLengthIsUnknown. Guessing a shorter span
// would silently drop every changed range past the guess, which reads as "those
// files did not change".
func TestSpanCoversToTheEndOfTheDiskWhenLengthIsUnknown(t *testing.T) {
	v := &change.Volume{Base: 1 << 20}

	got := v.Span(4 << 20)
	if got.Offset != 1<<20 {
		t.Errorf("offset = %d, want %d", got.Offset, 1<<20)
	}
	if want := int64(3 << 20); got.Length != want {
		t.Errorf("length = %d, want %d", got.Length, want)
	}
}

func TestSpanUsesTheRecordedLengthWhenThereIsOne(t *testing.T) {
	v := &change.Volume{Base: 1 << 20, Length: 1 << 20}

	if got := v.Span(4 << 20); got.Length != 1<<20 {
		t.Errorf("length = %d, want %d", got.Length, 1<<20)
	}
}

func TestNilReaderIsRejected(t *testing.T) {
	if _, errs := change.OpenVolumes(context.Background(), nil, 0); len(errs) == 0 {
		t.Fatal("a nil reader was accepted")
	}
}

// TestUnaddressablePartitionIsRefused gives OpenVolumes a GPT whose only entry
// starts at LBA 2^55+1. libtable keeps such an entry and warns about it. The
// unchecked multiplication OpenVolumes used to do wrapped it to byte offset 512,
// which passes every bounds check, so a volume was looked for where the table
// records none. It must be refused instead, with an error that says why.
//
// libtable also returns rows for the GPT structures and the free space between
// them, and OpenVolumes reports each of those as holding no filesystem. Only
// the error for the partition entry is examined here.
func TestUnaddressablePartitionIsRefused(t *testing.T) {
	const start = 1<<55 + 1
	disk := gptDisk(t, 128, gptPart{start, start + 99})

	vols, errs := change.OpenVolumes(context.Background(), bytes.NewReader(disk), int64(len(disk)))
	if len(vols) != 0 {
		t.Errorf("opened %d volume(s), want none; first at base %d", len(vols), vols[0].Base)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errors, want 1: %v", len(errs), errs)
	}
	if !errors.Is(errs[0], libtable.ErrOverflow) {
		t.Errorf("err = %v, want one wrapping libtable.ErrOverflow", errs[0])
	}
	if want := "start LBA 36028797018963969"; !strings.Contains(errs[0].Error(), want) {
		t.Errorf("err = %v, want it to name the entry (%q)", errs[0], want)
	}
}

// TestOnlyRealPartitionsAreOpened: libtable describes the whole disk, so its
// rows include the GPT headers, the entry arrays and the free space between
// partitions. None of those is a volume. Free space can still carry the boot
// sector of a partition deleted since, and opening it would compare a stale
// filesystem as if it were live.
func TestOnlyRealPartitionsAreOpened(t *testing.T) {
	disk := gptDisk(t, 128, gptPart{34, 63})
	copy(disk[64*512+54:], "FAT16   ")

	vols, errs := change.OpenVolumes(context.Background(), bytes.NewReader(disk), int64(len(disk)))
	if len(vols) != 0 {
		t.Errorf("opened %d volume(s), want none; first at base %d", len(vols), vols[0].Base)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errors, want 1 for the one partition: %v", len(errs), errs)
	}
	if !errors.Is(errs[0], change.ErrUnknownFilesystem) {
		t.Errorf("err = %v, want ErrUnknownFilesystem for the blank partition", errs[0])
	}
	if want := "at 17408"; !strings.Contains(errs[0].Error(), want) {
		t.Errorf("err = %v, want it to name the partition's offset (%q)", errs[0], want)
	}
}

// TestEmptyPartitionTableIsReported: a table that lists no partitions leaves
// nothing to compare, and the report must say so rather than come back empty
// as though every volume had been compared and found unchanged.
func TestEmptyPartitionTableIsReported(t *testing.T) {
	disk := gptDisk(t, 128)

	vols, errs := change.OpenVolumes(context.Background(), bytes.NewReader(disk), int64(len(disk)))
	if len(vols) != 0 {
		t.Errorf("opened %d volume(s), want none", len(vols))
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "lists no partitions") {
		t.Fatalf("errs = %v, want one saying the table lists no partitions", errs)
	}
}

// gptPart is one partition entry's first and last LBA, inclusive.
type gptPart struct{ first, last uint64 }

// gptDisk builds a disk of the given number of 512-byte sectors carrying a
// protective MBR, a primary and a backup GPT, and the given partition entries.
// Entries are written as given, so they can lie anywhere.
func gptDisk(t *testing.T, sectors int, parts ...gptPart) []byte {
	t.Helper()

	const (
		ss         = 512
		numEntries = 128
		entrySize  = 128
		arrayLBAs  = numEntries * entrySize / ss
	)
	if sectors < 2*(arrayLBAs+1)+2 {
		t.Fatalf("a %d-sector disk cannot hold two GPTs", sectors)
	}
	disk := make([]byte, sectors*ss)
	last := uint64(sectors - 1)

	// Protective MBR: one entry of type 0xEE covering the disk.
	mbr := disk[:ss]
	mbr[446+4] = 0xEE
	binary.LittleEndian.PutUint32(mbr[446+8:], 1)
	binary.LittleEndian.PutUint32(mbr[446+12:], uint32(last))
	mbr[510], mbr[511] = 0x55, 0xAA

	if len(parts) > numEntries {
		t.Fatalf("%d partitions do not fit %d entries", len(parts), numEntries)
	}
	entries := make([]byte, numEntries*entrySize)
	for n, p := range parts {
		e := entries[n*entrySize : (n+1)*entrySize]
		for i := range 16 {
			e[i] = byte(i + 1)          // type GUID: any non-zero value
			e[16+i] = byte(i + 2 + n*3) // unique GUID, distinct per entry
		}
		binary.LittleEndian.PutUint64(e[32:], p.first)
		binary.LittleEndian.PutUint64(e[40:], p.last)
	}
	entriesCRC := crc32.ChecksumIEEE(entries)

	firstUsable := uint64(2 + arrayLBAs)
	lastUsable := last - 1 - arrayLBAs

	header := func(current, alternate, arrayLBA uint64) {
		h := disk[current*ss : current*ss+92]
		copy(h[0:], "EFI PART")
		binary.LittleEndian.PutUint32(h[8:], 0x00010000)
		binary.LittleEndian.PutUint32(h[12:], 92)
		binary.LittleEndian.PutUint64(h[24:], current)
		binary.LittleEndian.PutUint64(h[32:], alternate)
		binary.LittleEndian.PutUint64(h[40:], firstUsable)
		binary.LittleEndian.PutUint64(h[48:], lastUsable)
		for i := range 16 {
			h[56+i] = byte(0xA0 + i) // disk GUID
		}
		binary.LittleEndian.PutUint64(h[72:], arrayLBA)
		binary.LittleEndian.PutUint32(h[80:], numEntries)
		binary.LittleEndian.PutUint32(h[84:], entrySize)
		binary.LittleEndian.PutUint32(h[88:], entriesCRC)
		binary.LittleEndian.PutUint32(h[16:], crc32.ChecksumIEEE(h))

		copy(disk[arrayLBA*ss:], entries)
	}
	header(1, last, 2)
	header(last, 1, lastUsable+1)

	return disk
}
