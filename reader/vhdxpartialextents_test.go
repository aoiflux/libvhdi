// SPDX-License-Identifier: MIT

package reader

import (
	"bytes"
	"testing"

	"github.com/aoiflux/libvhdi/types"
)

// Extent mapping of PARTIALLY_PRESENT (state 7) blocks.
//
// A state-7 block is allocated but only partly written: the chunk's sector
// bitmap says which sectors actually carry data, and the rest read as zeroes.
// Extent mapping used to report the whole allocated block as ExtentMapped, so a
// sparse-aware imaging tool driven by Extents would seek to the reported file
// offset and copy whatever happened to be sitting there.
//
// The fixture below is what makes that visible: the block is filled with 0xEE on
// disk while only sectors 0, 2 and 4 are marked present. A test whose unwritten
// sectors were zero on disk would pass either way, because the wrong answer and
// the right answer produce identical bytes.
func TestVHDXPartialBlockExtentsExcludeUnwrittenSectors(t *testing.T) {
	const (
		blockSize  = vhdxDiffBlockSize
		sectorSize = vhdxDiffSectorSize
	)
	present := []int{0, 2, 4}

	payload := repeatByte(0xEE, blockSize)

	img := buildVHDX(vhdxParams{
		blockSize:       blockSize,
		sectorSize:      sectorSize,
		virtualDiskSize: vhdxDiffVirtual,
		blockState:      types.BlockStatePartiallyAllocated,
		presentSectors:  present,
		payload:         payload,
	})

	d, err := OpenVHDX(bytes.NewReader(img), int64(len(img)))
	if err != nil {
		t.Fatalf("OpenVHDX: %v", err)
	}
	defer d.Close()

	// Guard: reads must already be correct. If this fails, the extent
	// expectations below are meaningless.
	buf := make([]byte, sectorSize)
	if _, err := d.ReadAt(buf, 0); err != nil {
		t.Fatalf("ReadAt(sector 0): %v", err)
	}
	if !bytes.Equal(buf, repeatByte(0xEE, sectorSize)) {
		t.Fatalf("present sector 0 did not read its data")
	}
	if _, err := d.ReadAt(buf, sectorSize); err != nil {
		t.Fatalf("ReadAt(sector 1): %v", err)
	}
	if !bytes.Equal(buf, make([]byte, sectorSize)) {
		t.Fatalf("absent sector 1 read %#x..., want zeroes", buf[:8])
	}

	extents, err := d.Extents(0, 6*sectorSize)
	if err != nil {
		t.Fatalf("Extents: %v", err)
	}
	checkExtentsTile(t, extents, 0, 6*sectorSize)
	checkExtentsMatchReads(t, d, extents, map[string][]byte{"": img})

	// Every sector must be classified by its bitmap bit, not by the block's
	// allocation state.
	kindAt := func(off int64) ExtentKind {
		t.Helper()
		for _, e := range extents {
			if off >= e.VirtualOffset && off < e.End() {
				return e.Kind
			}
		}
		t.Fatalf("no extent covers offset %d", off)
		return ExtentZero
	}

	for s := 0; s < 6; s++ {
		off := int64(s) * sectorSize
		got := kindAt(off)
		want := ExtentZero
		for _, p := range present {
			if p == s {
				want = ExtentMapped
			}
		}
		if got != want {
			t.Errorf("sector %d: extent kind %v, want %v", s, got, want)
		}
	}
}

// TestVHDXPartialBlockExtentsReadTheBitmapOnce maps a state-7 block of a
// non-differencing disk. Extent mapping used to classify it one sector at a
// time, each with its own one-byte read of the sector bitmap: 2048 reads for a
// 1 MiB block. The bitmap bytes covering the range are now read once, and the
// extents must still be exactly the runs the bitmap describes.
func TestVHDXPartialBlockExtentsReadTheBitmapOnce(t *testing.T) {
	const (
		blockSize  = vhdxDiffBlockSize
		sectorSize = vhdxDiffSectorSize
		sectors    = blockSize / sectorSize
	)
	present := presentRuns([2]int{0, 100}, [2]int{300, 301}, [2]int{1000, sectors})
	inChild := make([]bool, sectors)
	for _, s := range present {
		inChild[s] = true
	}

	img := buildVHDX(vhdxParams{
		blockSize:       blockSize,
		sectorSize:      sectorSize,
		virtualDiskSize: vhdxDiffVirtual,
		blockState:      types.BlockStatePartiallyAllocated,
		presentSectors:  present,
		payload:         repeatByte(0xEE, blockSize),
	})
	counter := &regionCounter{r: bytes.NewReader(img)}
	d, err := OpenVHDX(counter, int64(len(img)))
	if err != nil {
		t.Fatalf("OpenVHDX: %v", err)
	}
	defer d.Close()

	// sectorAt reports whether the byte at a virtual offset is written. Block
	// 0 is the only allocated block; the rest of the disk is not present.
	sectorAt := func(off int64) bool {
		return off < blockSize && inChild[off/sectorSize]
	}

	// modelExtents walks the range a sector at a time and joins neighbours of
	// the same kind, which is what the merged extent list must equal.
	modelExtents := func(at, length int64) []Extent {
		var out []Extent
		for pos := at; pos < at+length; {
			step := min(sectorSize-pos%sectorSize, at+length-pos)
			e := Extent{VirtualOffset: pos, Length: step, Kind: ExtentZero}
			if sectorAt(pos) {
				e.Kind = ExtentMapped
				e.FileOffset = vhdxPayloadBlockOff + pos
				e.Path = d.path
			}
			if n := len(out); n > 0 && out[n-1].End() == pos && out[n-1].Kind == e.Kind {
				out[n-1].Length += step
			} else {
				out = append(out, e)
			}
			pos += step
		}
		return out
	}

	ranges := []struct {
		name       string
		at, length int64
	}{
		{"whole block", 0, blockSize},
		{"mid-sector start", 100, 3*sectorSize + 50},
		{"run edges", 99 * sectorSize, 203 * sectorSize},
		{"into the next block", 900 * sectorSize, blockSize},
	}
	for _, r := range ranges {
		t.Run(r.name, func(t *testing.T) {
			counter.reset()
			got, err := d.Extents(r.at, r.length)
			if err != nil {
				t.Fatalf("Extents: %v", err)
			}
			if counter.bitmap != 1 || counter.payload != 0 || counter.other != 0 {
				t.Errorf("Extents read the image %d times in the bitmap, %d in the payload, %d elsewhere; want 1, 0, 0",
					counter.bitmap, counter.payload, counter.other)
			}

			want := modelExtents(r.at, r.length)
			if len(got) != len(want) {
				t.Fatalf("Extents returned %d extents, want %d:\n got %+v\nwant %+v", len(got), len(want), got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("extent %d = %+v, want %+v", i, got[i], want[i])
				}
			}
		})
	}

	// VirtualToFileOffset shares the bitmap rule, so it must agree at the
	// edges of every run.
	for _, s := range []int64{0, 99, 100, 299, 300, 301, 999, 1000, sectors - 1} {
		for _, off := range []int64{s * sectorSize, s*sectorSize + sectorSize - 1} {
			fileOffset, mapped, err := d.VirtualToFileOffset(off)
			if err != nil {
				t.Fatalf("VirtualToFileOffset(%d): %v", off, err)
			}
			if mapped != sectorAt(off) {
				t.Errorf("VirtualToFileOffset(%d): mapped = %v, want %v", off, mapped, sectorAt(off))
			}
			if mapped && fileOffset != vhdxPayloadBlockOff+off {
				t.Errorf("VirtualToFileOffset(%d) = %d, want %d", off, fileOffset, vhdxPayloadBlockOff+off)
			}
		}
	}
}

// TestVHDXPartialBlockMappedBytesCountsOnlyWrittenSectors pins the accounting
// that a sparse-aware acquisition uses to size its work.
func TestVHDXPartialBlockMappedBytesCountsOnlyWrittenSectors(t *testing.T) {
	const (
		blockSize  = vhdxDiffBlockSize
		sectorSize = vhdxDiffSectorSize
	)
	present := []int{0, 2, 4}

	img := buildVHDX(vhdxParams{
		blockSize:       blockSize,
		sectorSize:      sectorSize,
		virtualDiskSize: vhdxDiffVirtual,
		blockState:      types.BlockStatePartiallyAllocated,
		presentSectors:  present,
		payload:         repeatByte(0xEE, blockSize),
	})

	d, err := OpenVHDX(bytes.NewReader(img), int64(len(img)))
	if err != nil {
		t.Fatalf("OpenVHDX: %v", err)
	}
	defer d.Close()

	got, err := d.MappedBytes()
	if err != nil {
		t.Fatalf("MappedBytes: %v", err)
	}
	want := int64(len(present)) * sectorSize
	if got != want {
		t.Errorf("MappedBytes() = %d, want %d (only the %d written sectors)",
			got, want, len(present))
	}
}
