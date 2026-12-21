// SPDX-License-Identifier: MIT

package change_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// Directory numbers, as the fakes' entries name their parent.
const (
	rootDir  = 2
	dirOne   = 3
	dirTwo   = 4
	dirOther = 5
)

var partial = &change.DiffOptions{AllowPartialVolume: true}

// everything is a written range covering every file the fakes place, so each
// test decides what changed by what it puts in the two states alone.
var everything = []vhdimap.ByteRange{r(0, 10_000*blk)}

func uncompared(t *testing.T, d *change.VolumeDiff, path string) change.Uncompared {
	t.Helper()
	for _, u := range d.NotCompared {
		if u.Entry.Path == path || u.Previous.Path == path {
			return u
		}
	}
	t.Fatalf("%s is not listed as not compared; changes: %s, not compared: %v", path, summarise(d), d.NotCompared)
	return change.Uncompared{}
}

func requireNoChange(t *testing.T, d *change.VolumeDiff, path string) {
	t.Helper()
	for _, c := range d.Changes {
		if c.Entry.Path == path || c.Previous.Path == path {
			t.Fatalf("%s reported %s; what could not be read may hide it", path, c.Kind)
		}
	}
}

// TestPartialVolumeIsRefusedByDefault: comparing the readable part of a damaged
// volume is opt-in. A filesystem that can walk partially is still walked whole
// unless the caller asked, and the strict walk refuses the damage.
func TestPartialVolumeIsRefusedByDefault(t *testing.T) {
	from := newFake("ext4", vol).add(10, 1, "/a", rootDir, 10*blk, blk).skipDir(dirOne)
	to := newFake("ext4", vol).add(10, 1, "/a", rootDir, 10*blk, blk)

	_, err := change.Diff(context.Background(), from, to, everything, nil)
	if !errors.Is(err, errFakeWalkIncomplete) {
		t.Fatalf("err = %v, want the strict walk's refusal", err)
	}
}

// strictOnly hides a filesystem's PartialWalker.
type strictOnly struct{ vhdimap.Filesystem }

func TestPartialNeedsAFilesystemThatCanWalkPartially(t *testing.T) {
	from := strictOnly{newFake("ext4", vol).skipDir(dirOne)}
	to := newFake("ext4", vol)

	_, err := change.Diff(context.Background(), from, to, everything, partial)
	if !errors.Is(err, errFakeWalkIncomplete) {
		t.Fatalf("err = %v, want the strict walk's refusal", err)
	}
}

// TestPartialOnAWholeVolumeMatchesTheDefault: asking for a partial comparison
// of two volumes that read in full changes nothing in the result.
func TestPartialOnAWholeVolumeMatchesTheDefault(t *testing.T) {
	build := func() (*fakeFS, *fakeFS) {
		from := newFake("ext4", vol).
			add(10, 1, "/kept", rootDir, 10*blk, blk).
			add(11, 1, "/gone", rootDir, 11*blk, blk).
			add(12, 1, "/old-name", rootDir, 12*blk, blk)
		to := newFake("ext4", vol).
			add(10, 1, "/kept", rootDir, 10*blk, blk).
			add(12, 1, "/new-name", rootDir, 12*blk, blk).
			add(13, 1, "/new", rootDir, 13*blk, blk)
		return from, to
	}
	from, to := build()
	want := diff(t, from, to, everything, nil)
	from, to = build()
	got := diff(t, from, to, everything, partial)

	if got.Partial || len(got.Skipped) != 0 || len(got.NotCompared) != 0 {
		t.Errorf("Partial = %v, %d skipped, %d not compared; want a whole comparison",
			got.Partial, len(got.Skipped), len(got.NotCompared))
	}
	if summarise(got) != summarise(want) {
		t.Errorf("changes = %s, want %s", summarise(got), summarise(want))
	}
	if strings.Join(got.Notes, "|") != strings.Join(want.Notes, "|") {
		t.Errorf("notes = %q, want %q", got.Notes, want.Notes)
	}
}

// TestPartialSkipsAreListedWithTheirState: a reader of a partial result has to
// know which state lost what.
func TestPartialSkipsAreListedWithTheirState(t *testing.T) {
	from := newFake("ext4", vol).skipDir(dirOne)
	to := newFake("ext4", vol).skipRecords(40, 3)

	d := diff(t, from, to, everything, partial)

	if !d.Partial {
		t.Error("Partial = false with skips in both states")
	}
	if len(d.Skipped) != 2 {
		t.Fatalf("got %d skipped regions, want 2: %v", len(d.Skipped), d.Skipped)
	}
	byState := map[change.State]vhdimap.WalkSkip{}
	for _, s := range d.Skipped {
		byState[s.State] = s.WalkSkip
	}
	if s := byState[change.StateOlder]; s.ID.Number != dirOne || s.Records != 0 {
		t.Errorf("older skip = %+v, want directory %d", s, dirOne)
	}
	if s := byState[change.StateNewer]; s.ID.Number != 40 || s.Records != 3 {
		t.Errorf("newer skip = %+v, want records 40..42", s)
	}
	if len(d.Notes) == 0 {
		t.Error("no note says the comparison was partial")
	}
}

// TestPartialFileOnlyInTheNewerStateIsNotAddedWhenTheOlderCannotProveAbsence:
// the file may have sat in the directory the older state could not read, so
// "added" would be a claim the evidence does not support.
func TestPartialFileOnlyInTheNewerStateIsNotAddedWhenTheOlderCannotProveAbsence(t *testing.T) {
	from := newFake("vfat", vol).add(20, 0, "/one/f", dirOne, 20*blk, blk).hide(20, 0).skipDir(dirOne)
	to := newFake("vfat", vol).add(20, 0, "/one/f", dirOne, 20*blk, blk)

	d := diff(t, from, to, everything, partial)

	requireNoChange(t, d, "/one/f")
	if u := uncompared(t, d, "/one/f"); u.Reason != change.UncomparedAbsenceUnproven {
		t.Errorf("reason = %s, want %s", u.Reason, change.UncomparedAbsenceUnproven)
	}
}

func TestPartialFileOnlyInTheOlderStateIsNotDeletedWhenTheNewerCannotProveAbsence(t *testing.T) {
	from := newFake("vfat", vol).add(20, 0, "/one/f", dirOne, 20*blk, blk)
	to := newFake("vfat", vol).add(20, 0, "/one/f", dirOne, 20*blk, blk).hide(20, 0).skipDir(dirOne)

	d := diff(t, from, to, everything, partial)

	requireNoChange(t, d, "/one/f")
	u := uncompared(t, d, "/one/f")
	if u.Reason != change.UncomparedAbsenceUnproven {
		t.Errorf("reason = %s, want %s", u.Reason, change.UncomparedAbsenceUnproven)
	}
	if u.Previous.Path != "/one/f" || !u.Entry.ID.IsZero() {
		t.Errorf("entry %+v, previous %+v; want it found in the older state only", u.Entry, u.Previous)
	}
}

// TestPartialUncomparedSharingAPathAreOrderedByIdentity is the NotCompared
// counterpart of TestChangesSharingAPathAreOrderedByIdentity.
func TestPartialUncomparedSharingAPathAreOrderedByIdentity(t *testing.T) {
	from := newFake("vfat", vol).skipDir(dirOne)
	to := newFake("vfat", vol)
	for i := range int64(sharedPathFiles) {
		to.add(uint64(100+i), 0, "/one/same", dirOne, (10+i)*blk, blk)
	}

	for run := range 5 {
		d := diff(t, from, to, everything, partial)
		if len(d.NotCompared) != sharedPathFiles {
			t.Fatalf("got %d not compared, want %d", len(d.NotCompared), sharedPathFiles)
		}
		for i, u := range d.NotCompared {
			if want := uint64(100 + i); u.Entry.ID.Number != want {
				t.Fatalf("run %d: not compared %d is file %d, want %d", run, i, u.Entry.ID.Number, want)
			}
		}
	}
}

// TestPartialOneSidedFileStandsWhenTheOtherStateIsWhole: only the state that
// has to prove absence matters. Damage in the state the file was found in does
// not make its absence from a whole state any less certain.
func TestPartialOneSidedFileStandsWhenTheOtherStateIsWhole(t *testing.T) {
	from := newFake("ext4", vol).add(30, 1, "/gone", rootDir, 30*blk, blk)
	to := newFake("ext4", vol).add(31, 1, "/new", rootDir, 31*blk, blk).skipDir(dirOther)

	d := diff(t, from, to, everything, partial)

	if c := find(t, d, "/new"); c.Kind != change.KindAdded {
		t.Errorf("/new: kind = %s, want added", c.Kind)
	}
	if len(d.NotCompared) != 1 {
		t.Fatalf("not compared = %v, want only /gone", d.NotCompared)
	}
	if u := uncompared(t, d, "/gone"); u.Reason != change.UncomparedAbsenceUnproven {
		t.Errorf("/gone: reason = %s, want %s", u.Reason, change.UncomparedAbsenceUnproven)
	}
}

// TestPartialDirectLookupSettlesAOneSidedFile covers every answer a direct
// lookup can give about a file the newer walk found and the older did not.
func TestPartialDirectLookupSettlesAOneSidedFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		older   func(f *fakeFS)
		added   bool
		reason  change.UncomparedReason
		hasText string
	}{
		{
			name:  "record free",
			older: func(f *fakeFS) {},
			added: true,
		},
		{
			name:  "record reused by another file",
			older: func(f *fakeFS) { f.add(50, 1, "/one/older-file", dirOne, 60*blk, blk).hide(50, 1) },
			added: true,
		},
		{
			name: "record holds the file, deleted",
			older: func(f *fakeFS) {
				f.add(50, 2, "/one/f", dirOne, 50*blk, blk).hide(50, 2)
				gone := f.unwalked[vhdimap.FileID{Number: 50, Generation: 2}]
				gone.entry.Deleted = true
				f.unwalked[vhdimap.FileID{Number: 50, Generation: 2}] = gone
			},
			added: true,
		},
		{
			name:   "file live where the walk did not reach",
			older:  func(f *fakeFS) { f.add(50, 2, "/one/f", dirOne, 50*blk, blk).hide(50, 2) },
			reason: change.UncomparedUnreached,
		},
		{
			name:    "record unreadable",
			older:   func(f *fakeFS) { f.unreadable[50] = true },
			reason:  change.UncomparedLookupFailed,
			hasText: "does not read",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from := newFake("ext4", vol).lookups().skipDir(dirOne)
			tc.older(from)
			to := newFake("ext4", vol).lookups().add(50, 2, "/one/f", dirOne, 50*blk, blk)

			d := diff(t, from, to, everything, partial)

			if tc.added {
				if c := find(t, d, "/one/f"); c.Kind != change.KindAdded {
					t.Errorf("kind = %s, want added", c.Kind)
				}
				return
			}
			requireNoChange(t, d, "/one/f")
			u := uncompared(t, d, "/one/f")
			if u.Reason != tc.reason {
				t.Errorf("reason = %s, want %s", u.Reason, tc.reason)
			}
			if !strings.Contains(u.Detail, tc.hasText) {
				t.Errorf("detail = %q, want it to contain %q", u.Detail, tc.hasText)
			}
		})
	}
}

// TestPartialDirectLookupProvesADeletion is the same rule from the other side.
func TestPartialDirectLookupProvesADeletion(t *testing.T) {
	from := newFake("ext4", vol).lookups().add(60, 1, "/one/f", dirOne, 60*blk, blk)
	to := newFake("ext4", vol).lookups().skipDir(dirOne)

	d := diff(t, from, to, everything, partial)

	if c := find(t, d, "/one/f"); c.Kind != change.KindDeleted {
		t.Errorf("kind = %s, want deleted", c.Kind)
	}
}

// TestPartialRecordInAnUnreadRunIsNotCompared: a record the state could not
// read says nothing reliable about the file, whether the walk delivered part of
// it or nothing, and a lookup of it would read the same damage.
func TestPartialRecordInAnUnreadRunIsNotCompared(t *testing.T) {
	from := newFake("ntfs", vol).lookups().
		add(70, 1, "/gone", rootDir, 70*blk, blk).
		add(71, 1, "/torn", rootDir, 71*blk, blk)
	to := newFake("ntfs", vol).lookups().
		add(71, 1, "/torn", rootDir, 71*blk, blk).
		skipRecords(70, 2)

	d := diff(t, from, to, everything, partial)

	for _, path := range []string{"/gone", "/torn"} {
		requireNoChange(t, d, path)
		if u := uncompared(t, d, path); u.Reason != change.UncomparedRecordUnread {
			t.Errorf("%s: reason = %s, want %s", path, u.Reason, change.UncomparedRecordUnread)
		}
	}
}

// TestPartialRenameNeedsTheDirectoriesReadInFull. A file seen under different
// names in the two states is a rename only if the state that would still hold
// the other name read where that name lives. A hard-linked file whose other
// link sits in an unread directory otherwise reads as renamed.
func TestPartialRenameNeedsTheDirectoriesReadInFull(t *testing.T) {
	for _, tc := range []struct {
		name    string
		older   func(f *fakeFS)
		newer   func(f *fakeFS)
		renamed bool
	}{
		{
			name:  "old directory unread in the newer state",
			older: func(f *fakeFS) {},
			newer: func(f *fakeFS) { f.skipDir(dirOne) },
		},
		{
			name:  "old directory never reached in the newer state",
			older: func(f *fakeFS) {},
			newer: func(f *fakeFS) { f.skipDir(dirOther) },
		},
		{
			name:  "new directory unread in the older state",
			older: func(f *fakeFS) { f.skipDir(dirTwo) },
			newer: func(f *fakeFS) {},
		},
		{
			name:  "a directory the walk could not name",
			older: func(f *fakeFS) {},
			newer: func(f *fakeFS) { f.skip(vhdimap.WalkSkip{Reason: "record-count"}) },
		},
		{
			name: "both directories read in full",
			older: func(f *fakeFS) {
				f.add(81, 1, "/two/neighbour", dirTwo, 81*blk, blk).skipDir(dirOther)
			},
			newer: func(f *fakeFS) {
				f.add(82, 1, "/one/neighbour", dirOne, 82*blk, blk).skipDir(dirOther)
			},
			renamed: true,
		},
		{
			name:  "both directories read in full, one reached only as an entry",
			older: func(f *fakeFS) { f.add(dirTwo, 1, "/two", rootDir, 0, 0).markDir(dirTwo, 1).skipDir(dirOther) },
			newer: func(f *fakeFS) {
				f.add(dirOne, 1, "/one", rootDir, 0, 0).markDir(dirOne, 1).skipDir(dirOther)
			},
			renamed: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from := newFake("ext4", vol).add(80, 1, "/one/a", dirOne, 80*blk, blk)
			tc.older(from)
			to := newFake("ext4", vol).add(80, 1, "/two/b", dirTwo, 80*blk, blk)
			tc.newer(to)

			d := diff(t, from, to, everything, partial)

			if tc.renamed {
				if c := find(t, d, "/two/b"); c.Kind != change.KindRenamed {
					t.Errorf("kind = %s, want renamed", c.Kind)
				}
				return
			}
			requireNoChange(t, d, "/two/b")
			if u := uncompared(t, d, "/two/b"); u.Reason != change.UncomparedRenameUnproven {
				t.Errorf("reason = %s, want %s", u.Reason, change.UncomparedRenameUnproven)
			}
		})
	}
}

// TestPartialModificationIsStillReported: a file both walks delivered under the
// same name is compared as usual, whatever else could not be read.
func TestPartialModificationIsStillReported(t *testing.T) {
	from := newFake("ext4", vol).add(90, 1, "/f", rootDir, 90*blk, blk).skipDir(dirOne)
	to := newFake("ext4", vol).add(90, 1, "/f", rootDir, 90*blk, blk).skipDir(dirTwo)

	d := diff(t, from, to, []vhdimap.ByteRange{r(90*blk, blk)}, partial)

	if c := find(t, d, "/f"); c.Kind != change.KindModified {
		t.Errorf("kind = %s, want modified", c.Kind)
	}
}

// TestPartialDirectoriesCanBeLeftOut: SkipDirectories applies to the files
// that were not compared too.
func TestPartialDirectoriesCanBeLeftOut(t *testing.T) {
	from := newFake("vfat", vol).skipDir(dirOne)
	to := newFake("vfat", vol).add(dirTwo, 0, "/two", rootDir, 0, 0).markDir(dirTwo, 0)

	d := diff(t, from, to, everything, &change.DiffOptions{AllowPartialVolume: true, SkipDirectories: true})

	if len(d.NotCompared) != 0 {
		t.Errorf("not compared = %v, want the directory left out", d.NotCompared)
	}
}

func TestPartialMaxFilesCapsTheListsSeparately(t *testing.T) {
	from := newFake("vfat", vol).skipDir(dirOne)
	to := newFake("vfat", vol)
	for i := range uint64(5) {
		to.add(100+i, 0, "/one/f"+string(rune('a'+i)), dirOne, int64(100+i)*blk, blk)
	}
	to.add(200, 0, "/changed", rootDir, 200*blk, blk)
	from.add(200, 0, "/changed", rootDir, 200*blk, blk)

	d := diff(t, from, to, everything, &change.DiffOptions{AllowPartialVolume: true, MaxFiles: 2})

	if len(d.NotCompared) != 2 {
		t.Errorf("got %d not compared, want the cap of 2", len(d.NotCompared))
	}
	if len(d.Changes) != 1 {
		t.Errorf("got %d changes, want 1: the cap on one list must not take from the other", len(d.Changes))
	}
	var noted bool
	for _, n := range d.Notes {
		noted = noted || strings.Contains(n, "not compared")
	}
	if !noted {
		t.Errorf("notes = %q, want one saying the not-compared list was truncated", d.Notes)
	}
}

func TestPartialComparisonHonoursCancellation(t *testing.T) {
	from := newFake("ext4", vol).lookups().skipDir(dirOne)
	to := newFake("ext4", vol).lookups().add(10, 1, "/one/f", dirOne, 10*blk, blk)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := change.Diff(ctx, from, to, everything, partial); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
