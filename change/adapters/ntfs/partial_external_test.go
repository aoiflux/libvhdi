// SPDX-License-Identifier: MIT

package ntfs_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/change/adapters/ntfs"
)

func open(t *testing.T, img []byte) *ntfs.Volume {
	t.Helper()
	vol, err := ntfs.Open(bytes.NewReader(img), 0, int64(len(img)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

// TestPartialComparisonOfADamagedVolume runs the whole path on a real record
// table: the default refuses the damaged state, and the opt-in compares the
// rest, reporting only what the damage cannot have caused. Record numbers are
// those partialStates lays out.
func TestPartialComparisonOfADamagedVolume(t *testing.T) {
	olderImg, newerImg, written := ntfs.NTFSPartialStates(t)
	older, newer := open(t, olderImg), open(t, newerImg)
	ctx := context.Background()

	if _, err := change.Diff(ctx, older, newer, written, nil); err == nil {
		t.Fatal("the default comparison accepted a state with a torn live record")
	}

	d, err := change.Diff(ctx, older, newer, written, &change.DiffOptions{AllowPartialVolume: true})
	if err != nil {
		t.Fatalf("partial Diff: %v", err)
	}

	got := map[uint64]change.Kind{}
	for _, c := range d.Changes {
		id := c.Entry.ID
		if id.IsZero() {
			id = c.Previous.ID
		}
		got[id.Number] = c.Kind
	}
	want := map[uint64]change.Kind{
		11: change.KindDeleted,  // old.txt: its record is free and reused, which the lookup proves
		13: change.KindModified, // DOCS/a.txt: delivered under /$ORPHAN, still itself
		15: change.KindAdded,    // new.txt: the older state was read in full
	}
	if len(got) != len(want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	for n, kind := range want {
		if got[n] != kind {
			t.Errorf("record %d: %q, want %q", n, got[n], kind)
		}
	}

	notCompared := map[uint64]change.UncomparedReason{}
	for _, u := range d.NotCompared {
		notCompared[u.Previous.ID.Number] = u.Reason
	}
	for _, n := range []uint64{12, 14} { // DOCS and lost.txt: their records did not read
		if notCompared[n] != change.UncomparedRecordUnread {
			t.Errorf("record %d: not compared %q, want %q", n, notCompared[n], change.UncomparedRecordUnread)
		}
	}
	if len(d.NotCompared) != 2 {
		t.Errorf("not compared = %+v, want records 12 and 14 only", d.NotCompared)
	}

	if !d.Partial || len(d.Skipped) != 2 {
		t.Fatalf("Partial = %v, skipped %+v; want the newer state's two records", d.Partial, d.Skipped)
	}
	for _, s := range d.Skipped {
		if s.State != change.StateNewer {
			t.Errorf("skip %+v is attributed to the %s state", s, s.State)
		}
	}
}
