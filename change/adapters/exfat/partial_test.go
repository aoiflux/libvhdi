// SPDX-License-Identifier: MIT

package exfat

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/aoiflux/libvhdi/vhdimap"
	"github.com/aoiflux/libxfat"
)

// The clusters of the two-state volume the partial tests compare.
const (
	clusterKeep = 5
	clusterLost = 6
	clusterA    = 10
	clusterDrop = 11
	clusterNew  = 12
	clusterGone = 13
)

// slotDrop is drop.txt's slot in keep: it follows a.txt's three records.
const slotDrop = 3

// partialStates builds the older and newer states of one volume, and the part
// of the newer state's disk that cannot be read. Between them new.txt is added
// to keep and a.txt rewritten. In the newer state drop.txt's set claims no
// secondary records, so it cannot be assembled, and lost's only cluster cannot
// be read, so gone.txt inside it cannot be reached.
func partialStates() (older, newer []byte, unreadable vhdimap.ByteRange) {
	build := func(newerState bool) []byte {
		x := newExfatImage()
		x.root.add(entrySet("keep", true, clusterKeep))
		x.root.add(entrySet("lost", true, clusterLost))

		keep := x.dir(clusterKeep)
		keep.add(entrySet("a.txt", false, clusterA))
		x.file(clusterA, 'a')
		drop := entrySet("drop.txt", false, clusterDrop)
		if newerState {
			drop[1] = 0
			x.cluster(clusterA)[0] = 'A'
		}
		keep.add(drop)
		x.file(clusterDrop, 'd')
		if newerState {
			keep.add(entrySet("new.txt", false, clusterNew))
			x.file(clusterNew, 'n')
		}

		x.dir(clusterLost).add(entrySet("gone.txt", false, clusterGone))
		x.file(clusterGone, 'g')
		return x.data
	}
	return build(false), build(true), clusterRange(clusterLost)
}

// ExFATPartialStates hands the two-state volume to the external tests, which
// can import package change where this package's tests cannot: change imports
// it. written holds the clusters the newer state rewrote: keep's listing,
// a.txt and new.txt.
func ExFATPartialStates() (older, newer io.ReaderAt, size int64, written []vhdimap.ByteRange) {
	o, n, bad := partialStates()
	written = []vhdimap.ByteRange{clusterRange(clusterKeep), clusterRange(clusterA), clusterRange(clusterNew)}
	return bytes.NewReader(o), failingReader{r: bytes.NewReader(n), bad: bad}, int64(len(o)), written
}

func openReader(t *testing.T, r io.ReaderAt, size int64) *Volume {
	t.Helper()
	vol, err := Open(r, 0, size)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

func entriesByName(t *testing.T, walk func(func(vhdimap.FileEntry) error) error) map[string]vhdimap.FileEntry {
	t.Helper()
	out := map[string]vhdimap.FileEntry{}
	if err := walk(func(e vhdimap.FileEntry) error {
		out[e.Name] = e
		return nil
	}); err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}

// TestPartialWalkReportsWhatTheStrictWalkRefuses: the damage that fails the
// default walk is listed instead, a dropped set as the record it would have
// been and an unreadable directory as the parent its entries would name. A
// strict walk afterwards still refuses the volume, while lookups of what the
// partial walk delivered work.
func TestPartialWalkReportsWhatTheStrictWalkRefuses(t *testing.T) {
	_, newer, bad := partialStates()
	vol := openReader(t, failingReader{r: bytes.NewReader(newer), bad: bad}, int64(len(newer)))
	ctx := context.Background()
	strictFails := func(when string) {
		t.Helper()
		if err := vol.WalkFiles(ctx, func(vhdimap.FileEntry) error { return nil }); err == nil {
			t.Fatalf("the strict walk %s accepted a damaged volume", when)
		}
	}

	strictFails("before a partial one")

	var skips []vhdimap.WalkSkip
	got := entriesByName(t, func(fn func(vhdimap.FileEntry) error) error {
		var err error
		skips, err = vol.WalkFilesPartial(ctx, fn)
		return err
	})

	want := []vhdimap.WalkSkip{
		{Path: "/keep", ID: pack(clusterKeep, slotDrop), Records: 1, Reason: string(libxfat.SkipEntrySetDropped)},
		{Path: "/lost", ID: vhdimap.FileID{Number: clusterLost << 32}, Reason: string(libxfat.SkipReadError)},
	}
	if len(skips) != len(want) {
		t.Fatalf("skips = %+v, want %+v", skips, want)
	}
	for i := range want {
		s := skips[i]
		s.Detail = ""
		if s != want[i] {
			t.Errorf("skip %d = %+v, want %+v", i, skips[i], want[i])
		}
		if skips[i].Detail == "" {
			t.Errorf("skip %d carries no detail", i)
		}
	}

	for _, name := range []string{"keep", "lost", "a.txt", "new.txt"} {
		if _, ok := got[name]; !ok {
			t.Errorf("%s was not delivered", name)
		}
	}
	for _, name := range []string{"drop.txt", "gone.txt"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s was delivered although it was skipped", name)
		}
	}
	if p := got["a.txt"].ParentID; p != (vhdimap.FileID{Number: clusterKeep << 32}) {
		t.Errorf("a.txt's parent = %+v, want keep named the way a skip of it would be", p)
	}

	if _, err := vol.ExtentsForFile(ctx, got["a.txt"].ID); err != nil {
		t.Errorf("ExtentsForFile after a partial walk: %v", err)
	}
	if _, err := vol.FileByID(ctx, pack(clusterLost, 0)); err == nil || !strings.Contains(err.Error(), "partial walk") {
		t.Errorf("a miss in a partial index: err = %v, want it to say the index is partial", err)
	}

	strictFails("after a partial one")

	again, err := vol.WalkFilesPartial(ctx, func(vhdimap.FileEntry) error { return nil })
	if err != nil || len(again) != len(want) {
		t.Errorf("a second partial walk = %+v, %v; want the same skips", again, err)
	}
}

// TestPartialWalkOfAWholeVolumeSkipsNothing: the older state is sound, so the
// partial walk delivers what the strict one does, whichever runs first.
func TestPartialWalkOfAWholeVolumeSkipsNothing(t *testing.T) {
	older, _, _ := partialStates()
	ctx := context.Background()

	for _, partialFirst := range []bool{true, false} {
		vol := openReader(t, bytes.NewReader(older), int64(len(older)))
		var partial, strict map[string]vhdimap.FileEntry
		walkPartial := func() {
			partial = entriesByName(t, func(fn func(vhdimap.FileEntry) error) error {
				skips, err := vol.WalkFilesPartial(ctx, fn)
				if len(skips) != 0 {
					t.Errorf("skips = %+v on a sound volume", skips)
				}
				return err
			})
		}
		walkStrict := func() {
			strict = entriesByName(t, func(fn func(vhdimap.FileEntry) error) error {
				return vol.WalkFiles(ctx, fn)
			})
		}
		if partialFirst {
			walkPartial()
			walkStrict()
		} else {
			walkStrict()
			walkPartial()
		}

		if len(partial) != len(strict) {
			t.Errorf("partial first %v: partial walk %d entries, strict %d", partialFirst, len(partial), len(strict))
		}
		for name, e := range strict {
			if partial[name] != e {
				t.Errorf("partial first %v: %s is %+v in the partial walk, %+v in the strict one",
					partialFirst, name, partial[name], e)
			}
		}
		if _, err := vol.FileByID(ctx, pack(clusterLost, 9)); err == nil || strings.Contains(err.Error(), "partial walk") {
			t.Errorf("a miss in a whole index: err = %v, want no claim that it is partial", err)
		}
	}
}

// TestSkipOf covers the mapping for the cases the image does not reach.
func TestSkipOf(t *testing.T) {
	cause := errors.New("bad sector")
	set := libxfat.FileID{ParentFirstCluster: 7, EntrySlotIndex: 12}
	for _, tc := range []struct {
		name       string
		cluster    uint32
		identified bool
		reason     libxfat.SkipReason
		err        error
		want       vhdimap.WalkSkip
		isSkip     bool
	}{
		{name: "revisit", cluster: 9, reason: libxfat.SkipRevisit},
		{
			name: "partial read", cluster: 9, reason: libxfat.SkipPartialRead, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", ID: vhdimap.FileID{Number: 9 << 32}, Reason: "partial-read", Detail: "bad sector"},
		},
		{
			name: "dropped set", cluster: 9, identified: true, reason: libxfat.SkipEntrySetDropped, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", ID: pack(7, 12), Records: 1, Reason: "entry-set-dropped", Detail: "bad sector"},
		},
		{
			name: "dropped set with no identity", cluster: 9, reason: libxfat.SkipEntrySetDropped, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", Reason: "entry-set-dropped"},
		},
		{
			name: "a later reason", cluster: 4, reason: libxfat.SkipReason("from-a-later-libxfat"), isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", Reason: "from-a-later-libxfat"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := skipOf("/d", tc.cluster, set, tc.identified, tc.reason, tc.err)
			if ok != tc.isSkip || got != tc.want {
				t.Errorf("skipOf = %+v, %v; want %+v, %v", got, ok, tc.want, tc.isSkip)
			}
		})
	}
}
