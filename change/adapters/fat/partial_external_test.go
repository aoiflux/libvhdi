// SPDX-License-Identifier: MIT

package fat_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/change/adapters/fat"
)

func open(t *testing.T, img []byte) *fat.Volume {
	t.Helper()
	vol, err := fat.Open(bytes.NewReader(img), 0, int64(len(img)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

// TestPartialComparisonOfADamagedFloppy runs the whole path on a FAT12 image:
// the default refuses the damaged state, and the opt-in compares the rest. FAT
// cannot look a file up without walking to it, so a file the damaged state did
// not deliver is never called deleted.
func TestPartialComparisonOfADamagedFloppy(t *testing.T) {
	olderImg, newerImg, written := fat.FATPartialStates(t)
	older, newer := open(t, olderImg), open(t, newerImg)
	ctx := context.Background()

	if _, err := change.Diff(ctx, older, newer, written, nil); err == nil {
		t.Fatal("the default comparison accepted a state with an unreadable directory")
	}

	d, err := change.Diff(ctx, older, newer, written, &change.DiffOptions{AllowPartialVolume: true})
	if err != nil {
		t.Fatalf("partial Diff: %v", err)
	}

	got := map[string]change.Kind{}
	for _, c := range d.Changes {
		p := c.Entry.Path
		if p == "" {
			p = c.Previous.Path
		}
		got[p] = c.Kind
	}
	want := map[string]change.Kind{
		"/GOOD":         change.KindModified, // its listing gained NEW.TXT
		"/GOOD/A.TXT":   change.KindModified,
		"/GOOD/NEW.TXT": change.KindAdded, // the older state was read in full
	}
	if len(got) != len(want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	for p, kind := range want {
		if got[p] != kind {
			t.Errorf("%s: %q, want %q", p, got[p], kind)
		}
	}

	if len(d.NotCompared) != 1 {
		t.Fatalf("not compared = %+v, want LOST.TXT alone", d.NotCompared)
	}
	if u := d.NotCompared[0]; u.Previous.Path != "/BADDIR/LOST.TXT" || u.Reason != change.UncomparedAbsenceUnproven {
		t.Errorf("not compared = %s (%s), want /BADDIR/LOST.TXT (%s)",
			u.Previous.Path, u.Reason, change.UncomparedAbsenceUnproven)
	}

	if !d.Partial || len(d.Skipped) != 1 {
		t.Fatalf("Partial = %v, skipped %+v; want BADDIR in the newer state", d.Partial, d.Skipped)
	}
	if s := d.Skipped[0]; s.State != change.StateNewer || s.Path != "/BADDIR" {
		t.Errorf("skip = %+v, want /BADDIR in the newer state", s)
	}
}
