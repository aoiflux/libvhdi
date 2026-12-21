// SPDX-License-Identifier: MIT

package reader

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/aoiflux/libvhdi/types"
)

// shortReaderAt serves data, except that a read touching [lo, hi) delivers half
// of what was asked and reports no error. io.ReaderAt forbids that, and the
// bytes past the count are left as the caller's buffer held them, which is what
// a reader breaking the contract hands its caller.
type shortReaderAt struct {
	data   []byte
	lo, hi int64
}

func (s shortReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("shortReaderAt: negative offset")
	}
	if off >= int64(len(s.data)) {
		return 0, io.EOF
	}
	want := len(p)
	if off < s.hi && off+int64(len(p)) > s.lo {
		want = len(p) / 2
	}
	n := copy(p[:want], s.data[off:])
	if n < len(p) && off+int64(n) >= int64(len(s.data)) {
		return n, io.EOF
	}
	return n, nil
}

func requireShortReadError(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%s: err = %v, want an error matching io.ErrUnexpectedEOF", what, err)
	}
}

// shortVHDBlockSize is the block and media size of the one-block dynamic VHD
// below. Its bitmap and data start at 2048: the footer copy, the dynamic header
// and one sector of BAT come first.
const (
	shortVHDBlockSize = 2 * mb
	shortVHDDataStart = 2048
)

func shortReadDynamicVHD() []byte {
	return buildDynamicVHD(types.DiskTypeDynamic, shortVHDBlockSize, shortVHDBlockSize, []vhdBlock{
		{allocated: true, presentSectors: allSectors(shortVHDBlockSize / 512), data: repeatByte(0x11, shortVHDBlockSize)},
	}, "", [16]byte{})
}

func shortReadFullyPresentVHDX() []byte {
	return buildVHDX(vhdxParams{
		blockSize:       vhdxDiffBlockSize,
		sectorSize:      vhdxDiffSectorSize,
		virtualDiskSize: vhdxDiffVirtual,
		blockState:      types.BlockStateFullyAllocated,
		payload:         repeatByte(0xA0, vhdxDiffBlockSize),
	})
}

func TestShortReadDynamicVHDPayload(t *testing.T) {
	img := shortReadDynamicVHD()
	d, err := OpenVHD(shortReaderAt{data: img, lo: shortVHDDataStart, hi: int64(len(img)) - vhdFooterLen}, int64(len(img)))
	if err != nil {
		t.Fatalf("OpenVHD: %v", err)
	}
	defer d.Close()

	_, err = d.ReadAt(make([]byte, 4096), 0)
	requireShortReadError(t, "ReadAt", err)
}

func TestShortReadVHDXFullyPresentBlock(t *testing.T) {
	img := shortReadFullyPresentVHDX()
	d, err := OpenVHDX(shortReaderAt{data: img, lo: vhdxPayloadBlockOff, hi: vhdxPayloadBlockOff + vhdxDiffBlockSize}, int64(len(img)))
	if err != nil {
		t.Fatalf("OpenVHDX: %v", err)
	}
	defer d.Close()

	_, err = d.ReadAt(make([]byte, 4096), 0)
	requireShortReadError(t, "ReadAt", err)
}

func TestShortReadVHDXPartialBlockRun(t *testing.T) {
	parentImg, childImg := vhdxDiffFixtures(t, []int{0, 1, 2, 3})
	parent, err := OpenVHDX(bytes.NewReader(parentImg), int64(len(parentImg)))
	if err != nil {
		t.Fatalf("OpenVHDX(parent): %v", err)
	}
	defer parent.Close()
	child, err := OpenVHDX(shortReaderAt{data: childImg, lo: vhdxPayloadBlockOff, hi: vhdxPayloadBlockOff + vhdxDiffBlockSize}, int64(len(childImg)))
	if err != nil {
		t.Fatalf("OpenVHDX(child): %v", err)
	}
	defer child.Close()
	if err := child.SetParent(parent); err != nil {
		t.Fatalf("SetParent: %v", err)
	}

	// Sectors 0 to 3 are one written run in the child, served by one read.
	_, err = child.ReadAt(make([]byte, 4*vhdxDiffSectorSize), 0)
	requireShortReadError(t, "ReadAt", err)
}

// TestShortReadVHDXSectorBitmap shortens the read of the child's sector bitmap.
// The bits past the count stay zero, which marks written sectors as absent, so
// without the guard their bytes come from the parent: wrong data, no error.
func TestShortReadVHDXSectorBitmap(t *testing.T) {
	const sectors = 16
	parentImg, childImg := vhdxDiffFixtures(t, allSectors(sectors))
	parent, err := OpenVHDX(bytes.NewReader(parentImg), int64(len(parentImg)))
	if err != nil {
		t.Fatalf("OpenVHDX(parent): %v", err)
	}
	defer parent.Close()
	child, err := OpenVHDX(shortReaderAt{data: childImg, lo: vhdxBitmapBlockOff, hi: vhdxBitmapBlockOff + mb}, int64(len(childImg)))
	if err != nil {
		t.Fatalf("OpenVHDX(child): %v", err)
	}
	defer child.Close()
	if err := child.SetParent(parent); err != nil {
		t.Fatalf("SetParent: %v", err)
	}

	buf := make([]byte, sectors*vhdxDiffSectorSize)
	_, err = child.ReadAt(buf, 0)
	requireShortReadError(t, "ReadAt", err)
}

// TestShortReadParent attaches the parent through Open's resolver, so the
// parent is opened by the same path automatic chain resolution takes.
func TestShortReadParent(t *testing.T) {
	parentImg, childImg := vhdxDiffFixtures(t, []int{0})
	shortParent := shortReaderAt{data: parentImg, lo: vhdxPayloadBlockOff, hi: vhdxPayloadBlockOff + vhdxDiffBlockSize}
	child, err := Open(bytes.NewReader(childImg), &Options{
		RequireParentChain: true,
		ParentResolver: ParentResolverFunc(func(ParentRequest) (ParentSource, error) {
			return ParentSource{ReaderAt: shortParent, Size: int64(len(parentImg)), Name: "parent.vhdx"}, nil
		}),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer child.Close()

	// Sector 8 is not written in the child, so it is read from the parent.
	_, err = child.ReadAt(make([]byte, vhdxDiffSectorSize), 8*vhdxDiffSectorSize)
	requireShortReadError(t, "ReadAt", err)
}

func TestShortReadFailsOpen(t *testing.T) {
	t.Run("vhdx metadata region", func(t *testing.T) {
		img := shortReadFullyPresentVHDX()
		_, err := OpenVHDX(shortReaderAt{data: img, lo: vhdxMetaRegionOff, hi: vhdxMetaRegionOff + 64*1024}, int64(len(img)))
		requireShortReadError(t, "OpenVHDX", err)
	})
	t.Run("vhd dynamic header", func(t *testing.T) {
		img := shortReadDynamicVHD()
		_, err := OpenVHD(shortReaderAt{data: img, lo: vhdFooterLen, hi: vhdFooterLen + vhdDynHeaderLen}, int64(len(img)))
		requireShortReadError(t, "OpenVHD", err)
	})
	t.Run("format signature", func(t *testing.T) {
		img := shortReadFullyPresentVHDX()
		_, err := Open(shortReaderAt{data: img, lo: 0, hi: 8}, nil)
		requireShortReadError(t, "Open", err)
	})
}

func TestFullReadsKeepsRealErrorsAndWrapsOnce(t *testing.T) {
	r := requireFullReads(bytes.NewReader([]byte("abc")))
	if again := requireFullReads(r); again != r {
		t.Error("wrapping a wrapped reader made a second wrapper")
	}

	// A short read that says why is within the contract and passes unchanged.
	buf := make([]byte, 5)
	n, err := r.ReadAt(buf, 0)
	if n != 3 || err != io.EOF {
		t.Errorf("ReadAt past the end = (%d, %v), want (3, io.EOF)", n, err)
	}
}
