// SPDX-License-Identifier: MIT

package reader

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/aoiflux/libvhdi/types"
)

// Chains that mix the two formats.
//
// Neither specification forbids a VHDX child over a VHD parent or the reverse.
// A VHDX child names its parent by the parent's DataWriteGuid when the parent
// is a VHDX, and libvhdi reads that same locator entry as the VHD's unique
// identifier when the parent is a VHD. These tests pin that the chain resolves,
// reads, maps and reports change across the format boundary exactly as a
// single-format chain does. The byte order of the identity is libvhdi's own
// reading: no third-party producer's mixed chain has been checked against it.

const (
	mixedVirtual       = 2 * mb
	mixedVHDBlockSize  = 2 * mb
	mixedVHDXBlockSize = 1 * mb
)

var (
	mixedVHDParentID = [16]byte{0x4D, 0x49, 0x58, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D}
	mixedVHDChildID  = [16]byte{0x4D, 0x49, 0x58, 0xC1, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D}

	// mixedChildSectors are the child's written sectors, in its own sector
	// size: three runs, so the changed-range check sees runs merged and kept
	// apart.
	mixedChildSectors = []int{0, 3, 4, 5, 100}
)

// sectorPattern fills n bytes, sector by sector, with the sector's index in the
// first four bytes and tag after it, so a sector read from the wrong place or
// the wrong disk is recognisable.
func sectorPattern(n, sectorSize int, tag byte) []byte {
	b := repeatByte(tag, n)
	for s := 0; s*sectorSize < n; s++ {
		binary.BigEndian.PutUint32(b[s*sectorSize:], uint32(s))
	}
	return b
}

// overlay is the per-sector model of a chain: the parent's bytes, with the
// child's written sectors laid over them.
func overlay(parent, child []byte, sectorSize int, written []int) []byte {
	want := bytes.Clone(parent)
	for _, s := range written {
		lo, hi := s*sectorSize, (s+1)*sectorSize
		copy(want[lo:hi], child[lo:hi])
	}
	return want
}

// runsOf merges sector indices into the byte ranges a changed-range query
// should return.
func runsOf(sectors []int, sectorSize int) [][2]int64 {
	var out [][2]int64
	for _, s := range sectors {
		lo, hi := int64(s*sectorSize), int64((s+1)*sectorSize)
		if n := len(out); n > 0 && out[n-1][1] == lo {
			out[n-1][1] = hi
			continue
		}
		out = append(out, [2]int64{lo, hi})
	}
	return out
}

func mixedVHDParent() (img, data []byte) {
	data = sectorPattern(mixedVirtual, types.DefaultSectorSize, 0xA5)
	img = buildVHD(vhdImageParams{
		diskType:  types.DiskTypeDynamic,
		mediaSize: mixedVirtual,
		blockSize: mixedVHDBlockSize,
		blocks:    []vhdBlock{{allocated: true, presentSectors: allSectors(mixedVHDBlockSize / 512), data: data}},
		selfID:    mixedVHDParentID,
	})
	return img, data
}

func mixedVHDXChild(sectorSize uint32, linkage string) (img, payload []byte) {
	payload = sectorPattern(mixedVHDXBlockSize, int(sectorSize), 0xC3)
	img = buildVHDX(vhdxParams{
		blockSize:       mixedVHDXBlockSize,
		sectorSize:      sectorSize,
		virtualDiskSize: mixedVirtual,
		hasParent:       true,
		blockState:      types.BlockStatePartiallyAllocated,
		presentSectors:  mixedChildSectors,
		payload:         payload,
		parentLinkage:   linkage,
		parentPath:      "parent.vhd",
		virtualDiskID:   idTop,
	})
	return img, payload
}

// checkMixedChain opens childName from dir and checks the chain against the
// model: its shape, its bytes, its extent map and the child's changed ranges.
func checkMixedChain(t *testing.T, dir, childName, parentName string, files map[string][]byte,
	wantFormats [2]types.FileFormat, want []byte, written [][2]int64) {
	t.Helper()

	childPath, parentPath := filepath.Join(dir, childName), filepath.Join(dir, parentName)
	d, err := OpenFileWith(childPath, &Options{RequireParentChain: true})
	if err != nil {
		t.Fatalf("OpenFileWith: %v", err)
	}
	defer d.Close()

	chain := d.Chain()
	if len(chain) != 2 || chain[0].Format != wantFormats[0] || chain[1].Format != wantFormats[1] {
		t.Fatalf("chain = %+v, want %v over %v", chain, wantFormats[0], wantFormats[1])
	}
	if !d.ChainComplete() {
		t.Fatal("ChainComplete() = false")
	}
	if w := d.Warnings(); len(w) != 0 {
		t.Errorf("Warnings() = %+v, want none", w)
	}

	got := make([]byte, mixedVirtual)
	if _, err := d.ReadAt(got, 0); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if i := firstDifference(got, want); i >= 0 {
		t.Fatalf("byte %d (sector %d) = %#x, want %#x", i, i/512, got[i], want[i])
	}

	all, err := d.AllExtents()
	if err != nil {
		t.Fatalf("AllExtents: %v", err)
	}
	checkExtentsTile(t, all, 0, mixedVirtual)
	checkExtentsMatchReads(t, d, all, map[string][]byte{
		childPath:  files[childName],
		parentPath: files[parentName],
	})
	for i, e := range all {
		if e.Kind == ExtentMapped && e.Path != []string{childPath, parentPath}[e.ChainIndex] {
			t.Errorf("extent %d: chain index %d names %s", i, e.ChainIndex, e.Path)
		}
	}

	changed, err := d.ChangedExtents(context.Background(), 1)
	if err != nil {
		t.Fatalf("ChangedExtents: %v", err)
	}
	if len(changed) != len(written) {
		t.Fatalf("ChangedExtents(1) = %d ranges %+v, want %d: %v", len(changed), changed, len(written), written)
	}
	for i, e := range changed {
		if e.Kind != ExtentMapped || e.VirtualOffset != written[i][0] || e.End() != written[i][1] {
			t.Errorf("changed range %d = %v [%d, %d), want mapped [%d, %d)",
				i, e.Kind, e.VirtualOffset, e.End(), written[i][0], written[i][1])
		}
	}
}

func TestMixedChainVHDXChildOverVHDParent(t *testing.T) {
	for _, sectorSize := range []uint32{512, 4096} {
		t.Run(fmt.Sprintf("%d-byte sectors", sectorSize), func(t *testing.T) {
			parent, parentData := mixedVHDParent()
			child, childPayload := mixedVHDXChild(sectorSize, linkageValue(mixedVHDParentID))
			files := map[string][]byte{"child.vhdx": child, "parent.vhd": parent}
			dir := writeChainDir(t, files)

			childData := make([]byte, mixedVirtual)
			copy(childData, childPayload)
			want := overlay(parentData, childData, int(sectorSize), mixedChildSectors)

			checkMixedChain(t, dir, "child.vhdx", "parent.vhd", files,
				[2]types.FileFormat{types.FileFormatVHDX, types.FileFormatVHD},
				want, runsOf(mixedChildSectors, int(sectorSize)))
		})
	}
}

func TestMixedChainVHDXChildRefusesWrongVHDParent(t *testing.T) {
	parent, _ := mixedVHDParent()
	child, _ := mixedVHDXChild(512, linkageValue(guidWrongParent))
	dir := writeChainDir(t, map[string][]byte{"child.vhdx": child, "parent.vhd": parent})

	d, err := OpenFileWith(filepath.Join(dir, "child.vhdx"), &Options{RequireParentChain: true})
	if err == nil {
		d.Close()
		t.Fatal("OpenFileWith succeeded with a parent the child does not name")
	}
	if !errors.Is(err, ErrParentMismatch) {
		t.Fatalf("err = %v, want ErrParentMismatch", err)
	}
}

func TestMixedChainVHDChildOverVHDXParent(t *testing.T) {
	// The parent's second block is never written, so it reads as zeros.
	parentData := make([]byte, mixedVirtual)
	copy(parentData, sectorPattern(mixedVHDXBlockSize, 512, 0xA5))
	parent := buildVHDX(vhdxParams{
		blockSize:       mixedVHDXBlockSize,
		sectorSize:      512,
		virtualDiskSize: mixedVirtual,
		blockState:      types.BlockStateFullyAllocated,
		payload:         parentData[:mixedVHDXBlockSize],
		dataWriteGUID:   guidRightParent,
		virtualDiskID:   idBase,
	})

	// Sector 3000 lies in the parent's unwritten second block.
	childSectors := append(append([]int(nil), mixedChildSectors...), 3000)
	childData := sectorPattern(mixedVirtual, 512, 0xC3)
	child := buildVHD(vhdImageParams{
		diskType:   types.DiskTypeDifferential,
		mediaSize:  mixedVirtual,
		blockSize:  mixedVHDBlockSize,
		blocks:     []vhdBlock{{allocated: true, presentSectors: childSectors, data: childData}},
		parentName: "parent.vhdx",
		parentID:   guidRightParent,
		selfID:     mixedVHDChildID,
	})
	files := map[string][]byte{"child.vhd": child, "parent.vhdx": parent}
	dir := writeChainDir(t, files)

	checkMixedChain(t, dir, "child.vhd", "parent.vhdx", files,
		[2]types.FileFormat{types.FileFormatVHD, types.FileFormatVHDX},
		overlay(parentData, childData, 512, childSectors), runsOf(childSectors, 512))
}
