// SPDX-License-Identifier: MIT

package block_test

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/aoiflux/libvhdi/block"
	"github.com/aoiflux/libvhdi/types"
)

// A read that starts partway into a sector of a PARTIALLY_PRESENT block must
// return the bytes at the requested offset (PAR-31). The per-sector loop placed
// the first sector's bytes at the clamped start of the destination but still
// read them from the start of the sector, so an unaligned read came back shifted
// by its offset within the sector. Sector-aligned reads were unaffected, which
// is why a test reading whole sectors could not see it.

// partialBlockSectors is how many sectors of the block the fixture populates.
const partialBlockSectors = 8

// partialBlockPresent reports whether a sector of the fixture block is present.
// Alternating sectors make every read longer than a sector cross a boundary
// between present and absent.
func partialBlockPresent(sector int) bool {
	return sector%2 == 0 && sector < partialBlockSectors
}

// partialBlockImage lays out one state-7 block: its chunk's sector bitmap at
// file offset 0, then the block data at 4096. Present sectors hold a pattern
// that differs at every byte offset; absent sectors hold junk the reader must
// never return. It also returns the bytes ReadAt must produce for the populated
// sectors: the pattern where present, zero where absent.
func partialBlockImage(sectorSize int) (img []byte, b *types.VHDXBlockAllocationTable, want []byte) {
	const (
		blockSize = 1 << 20
		dataOff   = 4096
	)

	img = make([]byte, dataOff+partialBlockSectors*sectorSize)
	want = make([]byte, partialBlockSectors*sectorSize)
	for s := range partialBlockSectors {
		if partialBlockPresent(s) {
			img[s/8] |= 1 << uint(s%8) // VHDX sector bitmaps are LSB-first
		}
	}
	for i := range want {
		if partialBlockPresent(i / sectorSize) {
			img[dataOff+i] = byte(i%251 + 1)
			want[i] = img[dataOff+i]
		} else {
			img[dataOff+i] = 0xEE
		}
	}

	b = &types.VHDXBlockAllocationTable{
		NumberOfEntries:     1,
		BlockSize:           blockSize,
		ChunkRatio:          uint32((uint64(1) << 23) * uint64(sectorSize) / blockSize),
		SectorSize:          uint32(sectorSize),
		SectorBitmapOffsets: []int64{0},
		Entries: []types.BlockAllocationEntry{{
			IsAllocated: true,
			FileOffset:  dataOff,
			BlockState:  types.BlockStatePartiallyAllocated,
		}},
	}
	return img, b, want
}

func TestVHDXPartialBlockUnalignedReads(t *testing.T) {
	for _, sectorSize := range []int{512, 4096} {
		t.Run(fmt.Sprintf("sector%d", sectorSize), func(t *testing.T) {
			img, b, want := partialBlockImage(sectorSize)
			br := block.NewVHDXBlockReader(bytes.NewReader(img), b, uint32(sectorSize))

			// Every start in the first two sectors, so starts in a present and
			// in an absent sector are both covered, at lengths that stay inside
			// a sector, end exactly on a boundary, and span several.
			for off := 0; off < 2*sectorSize; off++ {
				for _, n := range []int{1, sectorSize - 1, sectorSize, 2*sectorSize + 3} {
					got := make([]byte, n)
					if _, err := br.ReadAt(got, int64(off)); err != nil {
						t.Fatalf("ReadAt(len %d, off %d): %v", n, off, err)
					}
					if k := firstDifference(got, want[off:off+n]); k >= 0 {
						t.Fatalf("ReadAt(len %d, off %d): byte %d = %#02x, want %#02x",
							n, off, k, got[k], want[off+k])
					}
				}
			}
		})
	}
}

// ============================================================================
// Runs of sectors in PARTIALLY_PRESENT blocks
//
// A state-7 block used to cost one ReadAt per present sector, so a fully written
// 2 MiB stretch took 4096 reads. Hyper-V checkpoints are mostly state-7 blocks,
// and a consumer hashing them spent most of its time in those reads. Neighbouring
// sectors that share a bitmap state are now served together. The tests below
// hold the bytes to a model and the read count to one per run.
// ============================================================================

// sectorRuns returns a sector map of n sectors with the [first, end) ranges
// present.
func sectorRuns(n int, ranges ...[2]int) []bool {
	present := make([]bool, n)
	for _, r := range ranges {
		for s := r[0]; s < r[1]; s++ {
			present[s] = true
		}
	}
	return present
}

// sectorMap returns a sector map of n sectors with present deciding each one.
func sectorMap(n int, present func(s int) bool) []bool {
	out := make([]bool, n)
	for s := range out {
		out[s] = present(s)
	}
	return out
}

// partialChunkImage lays out len(present) consecutive state-7 blocks, starting
// at block firstBlock of chunk 0; present[i][s] says whether sector s of the
// i-th of them is written. Blocks before firstBlock are not allocated, so the
// first state-7 block's bits sit partway into the chunk bitmap. The bitmap is at
// file offset 0, and block firstBlock+i holds its data at dataOff + i*blockSize.
//
// Present sectors hold a pattern that differs at every byte and between blocks;
// absent ones hold junk the reader must never return. want models the virtual
// range [0, (firstBlock+len(present))*blockSize): the pattern where a sector is
// present, zero everywhere else.
func partialChunkImage(sectorSize, blockSize, firstBlock int, present [][]bool) (img []byte, b *types.VHDXBlockAllocationTable, want []byte, dataOff int64) {
	sectorsPerBlock := blockSize / sectorSize
	blocks := firstBlock + len(present)

	bitmapBytes := blocks * sectorsPerBlock / 8
	dataOff = int64((bitmapBytes/4096 + 1) * 4096)

	img = make([]byte, int(dataOff)+len(present)*blockSize)
	want = make([]byte, blocks*blockSize)
	b = &types.VHDXBlockAllocationTable{
		NumberOfEntries:     uint32(blocks),
		BlockSize:           uint32(blockSize),
		ChunkRatio:          uint32((uint64(1) << 23) * uint64(sectorSize) / uint64(blockSize)),
		SectorSize:          uint32(sectorSize),
		SectorBitmapOffsets: []int64{0},
		Entries:             make([]types.BlockAllocationEntry, blocks),
	}

	for i, sectors := range present {
		blockIndex := firstBlock + i
		blockData := int(dataOff) + i*blockSize
		b.Entries[blockIndex] = types.BlockAllocationEntry{
			IsAllocated: true,
			FileOffset:  int64(blockData),
			BlockState:  types.BlockStatePartiallyAllocated,
		}
		for s, ok := range sectors {
			bit := blockIndex*sectorsPerBlock + s
			if ok {
				img[bit/8] |= 1 << uint(bit%8) // VHDX sector bitmaps are LSB-first
			}
			for k := s * sectorSize; k < (s+1)*sectorSize; k++ {
				v := blockIndex*blockSize + k
				if !ok {
					img[blockData+k] = 0xEE
					continue
				}
				img[blockData+k] = byte(v%251 + 1)
				want[v] = img[blockData+k]
			}
		}
	}
	return img, b, want, dataOff
}

// countingReaderAt counts the reads that reach a fixture image, split at dataOff
// into sector bitmap reads and payload reads.
type countingReaderAt struct {
	r       io.ReaderAt
	dataOff int64
	bitmap  int
	data    int
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < c.dataOff {
		c.bitmap++
	} else {
		c.data++
	}
	return c.r.ReadAt(p, off)
}

// readOffsets returns read starts around every sector edge of n sectors: on the
// edge, one byte either side, and mid-sector.
func readOffsets(n, sectorSize int) []int {
	var out []int
	for s := 0; s <= n; s++ {
		edge := s * sectorSize
		for _, off := range []int{edge - 1, edge, edge + 1, edge + sectorSize/2} {
			if off >= 0 && off < n*sectorSize {
				out = append(out, off)
			}
		}
	}
	return out
}

func TestVHDXPartialBlockReadsMatchModel(t *testing.T) {
	for _, sectorSize := range []int{512, 4096} {
		// Small blocks keep the sweep cheap: the bitmap walk depends on sectors
		// per block and the block's place in its chunk, not on the block size.
		// At least 32 sectors, so every layout below fits.
		blockSize := max(64*1024, 32*sectorSize)
		n := blockSize / sectorSize
		layouts := []struct {
			name    string
			present []bool
		}{
			{"all", sectorMap(n, func(int) bool { return true })},
			{"none", sectorMap(n, func(int) bool { return false })},
			{"middle", sectorRuns(n, [2]int{n / 4, 3 * n / 4})},
			{"alternating", sectorMap(n, func(s int) bool { return s%2 == 0 })},
			// Runs that start and end on bitmap byte boundaries, and runs
			// that straddle them.
			{"byte-aligned", sectorRuns(n, [2]int{0, 8}, [2]int{16, 24})},
			{"byte-straddling", sectorRuns(n, [2]int{7, 9}, [2]int{15, 17})},
		}

		for _, layout := range layouts {
			// Block 0, and block 3 so the block's bits start partway into the
			// chunk bitmap. Two blocks each, so reads cross a block boundary.
			for _, firstBlock := range []int{0, 3} {
				name := fmt.Sprintf("sector%d/%s/block%d", sectorSize, layout.name, firstBlock)
				t.Run(name, func(t *testing.T) {
					img, b, want, _ := partialChunkImage(sectorSize, blockSize, firstBlock,
						[][]bool{layout.present, layout.present})
					br := block.NewVHDXBlockReader(bytes.NewReader(img), b, uint32(sectorSize))

					base := firstBlock * blockSize
					span := 2 * blockSize
					buf := make([]byte, span)
					for _, rel := range readOffsets(2*n, sectorSize) {
						off := base + rel
						for _, length := range []int{1, sectorSize - 1, sectorSize, sectorSize + 1, 3*sectorSize + 7, span - rel} {
							if length <= 0 || rel+length > span {
								continue
							}
							got := buf[:length]
							if _, err := br.ReadAt(got, int64(off)); err != nil {
								t.Fatalf("ReadAt(len %d, off %d): %v", length, off, err)
							}
							if k := firstDifference(got, want[off:off+length]); k >= 0 {
								t.Fatalf("ReadAt(len %d, off %d): byte %d = %#02x, want %#02x",
									length, off, k, got[k], want[off+k])
							}
						}
					}
				})
			}
		}
	}
}

func TestVHDXPartialBlockReadsEachRunOnce(t *testing.T) {
	// Hyper-V's default geometry: 2 MiB blocks.
	const blockSize = 2 * 1024 * 1024

	type request struct {
		off, length int
		data        int // payload reads: one per present run the request touches
	}
	cases := []struct {
		name       string
		sectorSize int
		present    func(n int) [][]bool // sector maps of consecutive blocks
		requests   []request
	}{
		{
			name:       "all present, 512",
			sectorSize: 512,
			present: func(n int) [][]bool {
				return [][]bool{sectorRuns(n, [2]int{0, n})}
			},
			// v0.4.3 took 4096 payload reads for this one.
			requests: []request{{0, blockSize, 1}},
		},
		{
			name:       "all present, 4096",
			sectorSize: 4096,
			present: func(n int) [][]bool {
				return [][]bool{sectorRuns(n, [2]int{0, n})}
			},
			requests: []request{{0, blockSize, 1}},
		},
		{
			name:       "three runs",
			sectorSize: 512,
			present: func(n int) [][]bool {
				return [][]bool{sectorRuns(n, [2]int{0, 100}, [2]int{300, 301}, [2]int{4000, 4096})}
			},
			requests: []request{
				{0, blockSize, 3},
				// Starts and ends partway into the first and last runs.
				{50*512 + 17, (4050-50)*512 + 3, 3},
				// Starts and ends in absent sectors around the middle run.
				{150 * 512, 200 * 512, 1},
				// Lies wholly in an absent stretch.
				{400 * 512, 100 * 512, 0},
			},
		},
		{
			name:       "none present",
			sectorSize: 512,
			present: func(n int) [][]bool {
				return [][]bool{sectorRuns(n)}
			},
			requests: []request{{0, blockSize, 0}},
		},
		{
			// Each block is a separate segment, so a run must not reach past
			// its block even when the next block starts with present sectors.
			name:       "two adjacent blocks",
			sectorSize: 512,
			present: func(n int) [][]bool {
				return [][]bool{sectorRuns(n, [2]int{0, n}), sectorRuns(n, [2]int{0, n})}
			},
			requests: []request{{0, 2 * blockSize, 2}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			present := c.present(blockSize / c.sectorSize)
			img, b, want, dataOff := partialChunkImage(c.sectorSize, blockSize, 0, present)
			counter := &countingReaderAt{r: bytes.NewReader(img), dataOff: dataOff}
			br := block.NewVHDXBlockReader(counter, b, uint32(c.sectorSize))

			for _, r := range c.requests {
				counter.bitmap, counter.data = 0, 0

				got := make([]byte, r.length)
				if _, err := br.ReadAt(got, int64(r.off)); err != nil {
					t.Fatalf("ReadAt(len %d, off %d): %v", r.length, r.off, err)
				}
				if k := firstDifference(got, want[r.off:r.off+r.length]); k >= 0 {
					t.Fatalf("ReadAt(len %d, off %d): byte %d = %#02x, want %#02x",
						r.length, r.off, k, got[k], want[r.off+k])
				}

				// One bitmap read per block the request touches.
				firstBlock := r.off / blockSize
				lastBlock := (r.off + r.length - 1) / blockSize
				if wantBitmap := lastBlock - firstBlock + 1; counter.bitmap != wantBitmap {
					t.Errorf("ReadAt(len %d, off %d): %d bitmap reads, want %d",
						r.length, r.off, counter.bitmap, wantBitmap)
				}
				if counter.data != r.data {
					t.Errorf("ReadAt(len %d, off %d): %d payload reads, want %d (one per present run)",
						r.length, r.off, counter.data, r.data)
				}
			}
		})
	}
}

// FuzzVHDXPartialBlockRead holds reads of two state-7 blocks to the model for
// any bitmap, read range, sector size and position in the chunk.
func FuzzVHDXPartialBlockRead(f *testing.F) {
	f.Add([]byte{0xFF}, uint32(0), uint32(512), false, uint8(0))
	f.Add([]byte{0x55, 0xAA}, uint32(100), uint32(3*512+50), false, uint8(1))
	f.Add([]byte{0x80, 0x01, 0xF0, 0x0F}, uint32(7*512+3), uint32(9*512), false, uint8(3))
	f.Add([]byte{0x01, 0x80}, uint32(4095), uint32(4098), true, uint8(2))

	f.Fuzz(func(t *testing.T, bitmap []byte, off, length uint32, bigSectors bool, firstBlock uint8) {
		const blockSize = 64 * 1024
		sectorSize := 512
		if bigSectors {
			sectorSize = 4096
		}
		n := blockSize / sectorSize

		// The fuzzed bytes are the two blocks' bitmap, LSB-first; missing
		// bytes leave their sectors absent.
		present := make([][]bool, 2)
		for i := range present {
			present[i] = sectorMap(n, func(s int) bool {
				bit := i*n + s
				return bit/8 < len(bitmap) && (bitmap[bit/8]>>(bit%8))&1 == 1
			})
		}

		first := int(firstBlock % 4)
		img, b, want, _ := partialChunkImage(sectorSize, blockSize, first, present)

		base := first * blockSize
		span := 2 * blockSize
		start := base + int(off%uint32(span))
		size := int(length % uint32(base+span-start+1))

		br := block.NewVHDXBlockReader(bytes.NewReader(img), b, uint32(sectorSize))
		got := make([]byte, size)
		read, err := br.ReadAt(got, int64(start))
		if err != nil {
			t.Fatalf("ReadAt(len %d, off %d): %v", size, start, err)
		}
		if read != size {
			t.Fatalf("ReadAt(len %d, off %d) = %d bytes", size, start, read)
		}
		if k := firstDifference(got, want[start:start+size]); k >= 0 {
			t.Fatalf("ReadAt(len %d, off %d): byte %d = %#02x, want %#02x",
				size, start, k, got[k], want[start+k])
		}
	})
}

// firstDifference returns the index of the first byte where a and b differ, or
// -1 if they are equal.
func firstDifference(a, b []byte) int {
	if bytes.Equal(a, b) {
		return -1
	}
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return len(a)
}
