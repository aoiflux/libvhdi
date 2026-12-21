// SPDX-License-Identifier: MIT

package ntfs_test

import (
	"context"
	"strings"
	"testing"

	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/change/adapters/ntfs"
)

// TestAGrownFileIsModifiedAndNothingElse: once a file outgrows its MFT record,
// NTFS moves its $DATA into an extension record. That record is part of the
// file, so the comparison must report the file modified and not the extension
// record added under /$ORPHAN, in either mode.
func TestAGrownFileIsModifiedAndNothingElse(t *testing.T) {
	olderImg, newerImg, written := ntfs.NTFSGrownStates(t)
	older, newer := open(t, olderImg), open(t, newerImg)

	for _, opts := range []*change.DiffOptions{nil, {AllowPartialVolume: true}} {
		d, err := change.Diff(context.Background(), older, newer, written, opts)
		if err != nil {
			t.Fatalf("Diff(%+v): %v", opts, err)
		}
		if len(d.Changes) != 1 {
			t.Fatalf("Diff(%+v) changes = %+v, want grown.bin modified only", opts, d.Changes)
		}
		if c := d.Changes[0]; c.Kind != change.KindModified || c.Entry.Path != "/grown.bin" {
			t.Errorf("Diff(%+v) change = %s %q, want modified /grown.bin", opts, c.Kind, c.Entry.Path)
		}
		if len(d.NotCompared) != 0 {
			t.Errorf("Diff(%+v) not compared %+v, want none", opts, d.NotCompared)
		}
		for _, n := range d.Notes {
			if strings.Contains(n, "extent map unreadable") {
				t.Errorf("Diff(%+v) note %q: grown.bin maps whole", opts, n)
			}
		}
	}
}
