// SPDX-License-Identifier: MIT

package exfat_test

import (
	"context"
	"io"
	"testing"

	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/change/adapters/exfat"
)

func open(t *testing.T, r io.ReaderAt, size int64) *exfat.Volume {
	t.Helper()
	vol, err := exfat.Open(r, 0, size)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

// TestPartialComparisonOfADamagedVolume runs the whole path on an exFAT
// image: the default refuses the damaged state, and the opt-in compares the
// rest. exFAT cannot look a file up without walking to it, so a file the
// damaged state did not deliver is never called deleted. exFAT entries carry
// no path, so files are named here as the report would name them.
func TestPartialComparisonOfADamagedVolume(t *testing.T) {
	olderR, newerR, size, written := exfat.ExFATPartialStates()
	older, newer := open(t, olderR, size), open(t, newerR, size)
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
		name := c.Entry.Name
		if name == "" {
			name = c.Previous.Name
		}
		got[name] = c.Kind
	}
	want := map[string]change.Kind{
		"keep":    change.KindModified, // its listing gained new.txt
		"a.txt":   change.KindModified,
		"new.txt": change.KindAdded, // the older state was read in full
	}
	if len(got) != len(want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	for name, kind := range want {
		if got[name] != kind {
			t.Errorf("%s: %q, want %q", name, got[name], kind)
		}
	}

	notCompared := map[string]change.UncomparedReason{}
	for _, u := range d.NotCompared {
		notCompared[u.Previous.Name] = u.Reason
	}
	wantNotCompared := map[string]change.UncomparedReason{
		"drop.txt": change.UncomparedRecordUnread,    // its set did not assemble in the newer state
		"gone.txt": change.UncomparedAbsenceUnproven, // its directory did not read
	}
	if len(notCompared) != len(wantNotCompared) {
		t.Errorf("not compared = %v, want %v", notCompared, wantNotCompared)
	}
	for name, reason := range wantNotCompared {
		if notCompared[name] != reason {
			t.Errorf("%s: not compared %q, want %q", name, notCompared[name], reason)
		}
	}

	if !d.Partial || len(d.Skipped) != 2 {
		t.Fatalf("Partial = %v, skipped %+v; want the newer state's two", d.Partial, d.Skipped)
	}
	for _, s := range d.Skipped {
		if s.State != change.StateNewer {
			t.Errorf("skip %+v is attributed to the %s state", s, s.State)
		}
	}
}
