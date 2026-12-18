// SPDX-License-Identifier: MIT

package reader

import (
	"bytes"
	"io"
	"testing"

	"github.com/aoiflux/libvhdi/types"
)

// Read counts in a PARTIALLY_PRESENT block of a differencing VHDX.
//
// The resolver merges a state-7 block's sectors into runs by their bitmap bit
// and reads each present run from the child in one call. The child's block
// reader then split every run back into one ReadAt per sector, so a Hyper-V
// checkpoint, made mostly of state-7 blocks, cost millions of 512-byte reads to
// hash. These tests count the reads that reach the child's file.

// regionCounter counts the reads that reach a buildVHDX image, by region: the
// chunk's sector bitmap block, payload block 0, and everything else.
type regionCounter struct {
	r                      io.ReaderAt
	bitmap, payload, other int
}

func (c *regionCounter) ReadAt(p []byte, off int64) (int, error) {
	switch {
	case off >= vhdxBitmapBlockOff && off < vhdxBitmapBlockOff+mb:
		c.bitmap++
	case off >= vhdxPayloadBlockOff && off < vhdxPayloadBlockOff+mb:
		c.payload++
	default:
		c.other++
	}
	return c.r.ReadAt(p, off)
}

func (c *regionCounter) reset() { c.bitmap, c.payload, c.other = 0, 0, 0 }

// presentRuns lists the sectors in the given [first, end) runs.
func presentRuns(runs ...[2]int) []int {
	var out []int
	for _, r := range runs {
		for s := r[0]; s < r[1]; s++ {
			out = append(out, s)
		}
	}
	return out
}

func TestDifferencingVHDXPartialBlockReadsEachChildRunOnce(t *testing.T) {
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

	parentPayload := make([]byte, blockSize)
	childPayload := bytes.Repeat([]byte{0xEE}, blockSize)
	want := make([]byte, blockSize)
	for i := range want {
		parentPayload[i] = byte(i%253) ^ 0x5A
		if inChild[i/sectorSize] {
			childPayload[i] = byte(i%251 + 1)
			want[i] = childPayload[i]
		} else {
			want[i] = parentPayload[i]
		}
	}

	parentImg := buildVHDX(vhdxParams{
		blockSize:       blockSize,
		sectorSize:      sectorSize,
		virtualDiskSize: vhdxDiffVirtual,
		blockState:      types.BlockStateFullyAllocated,
		payload:         parentPayload,
		dataWriteGUID:   guidRightParent,
		virtualDiskID:   idBase,
	})
	childImg := buildVHDX(vhdxParams{
		blockSize:       blockSize,
		sectorSize:      sectorSize,
		virtualDiskSize: vhdxDiffVirtual,
		hasParent:       true,
		blockState:      types.BlockStatePartiallyAllocated,
		presentSectors:  present,
		payload:         childPayload,
		parentLinkage:   linkageValue(guidRightParent),
		virtualDiskID:   idTop,
	})

	counter := &regionCounter{r: bytes.NewReader(childImg)}
	child, err := OpenVHDX(counter, int64(len(childImg)))
	if err != nil {
		t.Fatalf("opening child: %v", err)
	}
	defer child.Close()
	parent, err := OpenVHDX(bytes.NewReader(parentImg), int64(len(parentImg)))
	if err != nil {
		t.Fatalf("opening parent: %v", err)
	}
	defer parent.Close()
	if err := child.SetParent(parent); err != nil {
		t.Fatalf("SetParent: %v", err)
	}

	requests := []struct {
		name        string
		off, length int
		runs        int // present runs the request touches
	}{
		{"whole block", 0, blockSize, 3},
		{"partway into the first and last runs", 50*sectorSize + 17, (1500-50)*sectorSize + 3, 3},
		{"absent edges around the middle run", 150 * sectorSize, 200 * sectorSize, 1},
		{"absent only", 400 * sectorSize, 100 * sectorSize, 0},
	}
	for _, r := range requests {
		t.Run(r.name, func(t *testing.T) {
			counter.reset()

			got := make([]byte, r.length)
			if _, err := child.ReadAt(got, int64(r.off)); err != nil {
				t.Fatalf("ReadAt(len %d, off %d): %v", r.length, r.off, err)
			}
			if k := firstDifference(got, want[r.off:r.off+r.length]); k >= 0 {
				t.Fatalf("ReadAt(len %d, off %d): byte %d = %#02x, want %#02x",
					r.length, r.off, k, got[k], want[r.off+k])
			}

			if counter.payload != r.runs {
				t.Errorf("%d payload reads, want %d (one per present run)", counter.payload, r.runs)
			}
			// The resolver reads the bitmap once to find the runs, and the
			// block reader reads it again for each present run it is handed.
			// The second read is a known cost the OS cache absorbs; this pins
			// it so removing it is a deliberate change here.
			if want := 1 + r.runs; counter.bitmap != want {
				t.Errorf("%d bitmap reads, want %d", counter.bitmap, want)
			}
			if counter.other != 0 {
				t.Errorf("%d reads outside the bitmap and payload blocks, want 0", counter.other)
			}
		})
	}
}
