// SPDX-License-Identifier: MIT

package change

import (
	"testing"

	"github.com/aoiflux/libtable"
)

// TestPartitionSpanRefusesWrappingRanges pins the cases where multiplying the
// LBA by the block size wraps. Unchecked, the first wraps to offset 512 and the
// second to offset 4096, both small enough to pass every later bounds check.
func TestPartitionSpanRefusesWrappingRanges(t *testing.T) {
	for _, tc := range []struct {
		name      string
		blockSize uint32
		start     uint64
		length    uint64
	}{
		{"start wraps at 512-byte blocks", 512, 1<<55 + 1, 100},
		{"start wraps at 4096-byte blocks", 4096, 1<<52 + 1, 100},
		{"length wraps", 512, 2048, 1<<55 + 1},
		{"range ends past MaxInt64", 512, 1<<54 - 1, 1 << 54},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl := &libtable.Table{BlockSize: tc.blockSize}
			p := libtable.Partition{StartLBA: tc.start, LengthLBA: tc.length}

			base, length, ok := partitionSpan(tbl, p)
			if ok {
				t.Fatalf("accepted as base %d, length %d", base, length)
			}
		})
	}
}

func TestPartitionSpanOrdinaryEntry(t *testing.T) {
	tbl := &libtable.Table{BlockSize: 512}
	p := libtable.Partition{StartLBA: 2048, LengthLBA: 1000}

	base, length, ok := partitionSpan(tbl, p)
	if !ok {
		t.Fatal("an ordinary entry was refused")
	}
	if base != 1048576 || length != 512000 {
		t.Errorf("span = (%d, %d), want (1048576, 512000)", base, length)
	}
}

// TestPartitionSpanDefaultsBlockSize keeps the behaviour OpenVolumes had before
// it used ByteRange: a table that reports no block size is read as 512-byte
// blocks, not as a table of empty partitions.
func TestPartitionSpanDefaultsBlockSize(t *testing.T) {
	tbl := &libtable.Table{}
	p := libtable.Partition{StartLBA: 2048, LengthLBA: 1000}

	base, length, ok := partitionSpan(tbl, p)
	if !ok || base != 1048576 || length != 512000 {
		t.Errorf("span = (%d, %d, %v), want (1048576, 512000, true)", base, length, ok)
	}
	if tbl.BlockSize != 0 {
		t.Errorf("the caller's table was modified: BlockSize = %d", tbl.BlockSize)
	}
}
