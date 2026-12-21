// SPDX-License-Identifier: MIT

package fat

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aoiflux/libfat"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// The clusters of the two-state floppy the partial tests compare.
const (
	clusterGood   = 2
	clusterBadDir = 3
	clusterA      = 10
	clusterNew    = 11
	clusterLost   = 12
)

// fatRecordSizeOffset is where a directory record keeps the file's length.
const fatRecordSizeOffset = 28

// fileRecord is an 8.3 record for a one-cluster file.
func fileRecord(name string, firstCluster uint16) []byte {
	r := shortRecord(name, fatAttrArchive, firstCluster)
	binary.LittleEndian.PutUint32(r[fatRecordSizeOffset:], floppySectorSize)
	return r
}

// file fills a one-cluster file's data and ends its chain.
func (f *floppy) file(at uint16, fill byte) {
	f.setFAT(at, fat12EndOfChain)
	copy(f.cluster(at), bytes.Repeat([]byte{fill}, floppySectorSize))
}

// partialStates builds the older and newer states of one floppy. Between them
// NEW.TXT is added to GOOD and A.TXT is rewritten, and in the newer state
// BADDIR's only cluster is marked bad, so LOST.TXT inside it cannot be reached.
func partialStates(t *testing.T) (older, newer []byte) {
	t.Helper()
	build := func(newerState bool) []byte {
		f := newFloppy(t)
		good := [][]byte{fileRecord("A.TXT", clusterA)}
		f.file(clusterA, 'a')
		if newerState {
			good = append(good, fileRecord("NEW.TXT", clusterNew))
			f.file(clusterNew, 'n')
			f.cluster(clusterA)[0] = 'A'
		}
		f.dir(clusterGood, 0, good...)
		f.addRoot(shortRecord("GOOD", fatAttrDirectory, clusterGood))

		f.dir(clusterBadDir, 0, fileRecord("LOST.TXT", clusterLost))
		f.file(clusterLost, 'l')
		if newerState {
			f.setFAT(clusterBadDir, fat12BadCluster)
		}
		f.addRoot(shortRecord("BADDIR", fatAttrDirectory, clusterBadDir))
		return f.data
	}
	return build(false), build(true)
}

// FATPartialStates hands the two-state floppy to the external tests, which can
// import package change where this package's tests cannot: change imports it.
// written holds the clusters the newer state rewrote: GOOD's listing, A.TXT and
// NEW.TXT.
func FATPartialStates(t *testing.T) (older, newer []byte, written []vhdimap.ByteRange) {
	older, newer = partialStates(t)
	for _, c := range []int64{clusterGood, clusterA, clusterNew} {
		written = append(written, vhdimap.ByteRange{
			Offset: (floppyDataSector + c - 2) * floppySectorSize,
			Length: floppySectorSize,
		})
	}
	return older, newer, written
}

func openState(t *testing.T, img []byte) *Volume {
	t.Helper()
	f := &floppy{t: t, data: img}
	return f.open(t)
}

// TestPartialWalkListsTheUnreadableDirectory: the directory the default walk
// refuses is named instead, under the identity its entries would carry as
// their parent, and everything readable is delivered and can be looked up.
func TestPartialWalkListsTheUnreadableDirectory(t *testing.T) {
	_, newer := partialStates(t)
	vol := openState(t, newer)
	ctx := context.Background()

	byPath := map[string]vhdimap.FileEntry{}
	skips, err := vol.WalkFilesPartial(ctx, func(e vhdimap.FileEntry) error {
		byPath[e.Path] = e
		return nil
	})
	if err != nil {
		t.Fatalf("WalkFilesPartial: %v", err)
	}

	if len(skips) != 1 {
		t.Fatalf("skips = %+v, want BADDIR alone", skips)
	}
	s := skips[0]
	want := vhdimap.WalkSkip{
		Path:   "/BADDIR",
		ID:     vhdimap.FileID{Number: clusterBadDir << 32},
		Reason: string(libfat.SkipReadError),
	}
	if s.Path != want.Path || s.ID != want.ID || s.Records != 0 || s.Reason != want.Reason {
		t.Errorf("skip = %+v, want %+v", s, want)
	}
	if s.Detail == "" {
		t.Error("the skip carries no detail")
	}

	for _, p := range []string{"/GOOD", "/GOOD/A.TXT", "/GOOD/NEW.TXT", "/BADDIR"} {
		if _, ok := byPath[p]; !ok {
			t.Errorf("%s was not delivered", p)
		}
	}
	if _, ok := byPath["/BADDIR/LOST.TXT"]; ok {
		t.Error("LOST.TXT was delivered from a directory that could not be read")
	}
	if got := byPath["/GOOD/A.TXT"].ParentID; got != (vhdimap.FileID{Number: clusterGood << 32}) {
		t.Errorf("A.TXT's parent = %+v, want GOOD named the way a skip of it would be", got)
	}

	// The strict index would refuse this volume, so the lookups the comparison
	// makes after the walk must come from the walk's own index.
	if _, err := vol.ExtentsForFile(ctx, byPath["/GOOD/A.TXT"].ID); err != nil {
		t.Errorf("ExtentsForFile after a partial walk: %v", err)
	}
	_, err = vol.FileByID(ctx, pack(clusterBadDir, 2))
	if err == nil || !strings.Contains(err.Error(), "partial walk") {
		t.Errorf("a miss in a partial index: err = %v, want it to say the index is partial", err)
	}
}

// TestPartialWalkOfAWholeVolumeSkipsNothing: the older state is sound, so the
// partial walk is the strict one.
func TestPartialWalkOfAWholeVolumeSkipsNothing(t *testing.T) {
	older, _ := partialStates(t)
	vol := openState(t, older)

	var partial, strict []string
	skips, err := vol.WalkFilesPartial(context.Background(), func(e vhdimap.FileEntry) error {
		partial = append(partial, e.Path)
		return nil
	})
	if err != nil || len(skips) != 0 {
		t.Fatalf("WalkFilesPartial = %+v, %v; want no skips", skips, err)
	}
	strict, err = walkPaths(t, vol)
	if err != nil {
		t.Fatalf("WalkFiles: %v", err)
	}
	if !slices.Equal(partial, strict) {
		t.Errorf("partial walk %v, strict walk %v", partial, strict)
	}

	_, err = vol.FileByID(context.Background(), pack(clusterBadDir, 9))
	if err == nil || strings.Contains(err.Error(), "partial walk") {
		t.Errorf("a miss in a whole index: err = %v, want no claim that it is partial", err)
	}
}

// TestSkipOf covers the mapping for reasons no small image reaches.
func TestSkipOf(t *testing.T) {
	cause := errors.New("bad sector")
	for _, tc := range []struct {
		name   string
		path   string
		e      libfat.DirEntry
		reason libfat.SkipReason
		err    error
		want   vhdimap.WalkSkip
		isSkip bool
	}{
		{
			name: "revisit", path: "/A/LOOP", e: libfat.DirEntry{FirstCluster: 7},
			reason: libfat.SkipRevisit,
		},
		{
			name: "read error", path: "/D", e: libfat.DirEntry{FirstCluster: 7},
			reason: libfat.SkipReadError, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/D", ID: vhdimap.FileID{Number: 7 << 32}, Reason: "read-error", Detail: "bad sector"},
		},
		{
			name: "truncated root", path: "/", reason: libfat.SkipTruncatedListing, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/", Reason: "truncated-listing", Detail: "bad sector"},
		},
		{
			name: "depth limit", path: "/deep", e: libfat.DirEntry{FirstCluster: 9},
			reason: libfat.SkipDepthLimit, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/deep", ID: vhdimap.FileID{Number: 9 << 32}, Reason: "depth-limit"},
		},
		{
			name: "a later reason", path: "/x", e: libfat.DirEntry{FirstCluster: 4},
			reason: libfat.SkipReason("from-a-later-libfat"), isSkip: true,
			want: vhdimap.WalkSkip{Path: "/x", Reason: "from-a-later-libfat"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := skipOf(tc.path, tc.e, tc.reason, tc.err)
			if ok != tc.isSkip || got != tc.want {
				t.Errorf("skipOf = %+v, %v; want %+v, %v", got, ok, tc.want, tc.isSkip)
			}
		})
	}
}
