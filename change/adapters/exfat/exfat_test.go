// SPDX-License-Identifier: MIT

package exfat

import (
	"errors"
	"io"
	"testing"

	"github.com/aoiflux/libxfat"
)

// TestSkipPolicy checks the rule every walk of the volume runs under: a
// directory libxfat steps over, or reads only in part, fails the walk, except
// one already walked under another name. libxfat's own tests cover when each
// reason is raised; building an exFAT image here would re-test that.
func TestSkipPolicy(t *testing.T) {
	cause := io.ErrUnexpectedEOF
	for _, tc := range []struct {
		reason libxfat.SkipReason
		fails  bool
	}{
		{libxfat.SkipRevisit, false},
		{libxfat.SkipReadError, true},
		{libxfat.SkipPartialRead, true},
		{libxfat.SkipDepthLimit, true},
		{libxfat.SkipInvalidCluster, true},
		{libxfat.SkipDeletedUnrecoverable, true},
		{libxfat.SkipEntrySetDropped, true},
		{libxfat.SkipReason("from-a-later-libxfat"), true},
	} {
		onSkip := walkOptions().OnSkip
		if onSkip == nil {
			t.Fatal("walkOptions sets no OnSkip, so skipped directories pass in silence")
		}
		err := onSkip("/d", libxfat.Entry{}, tc.reason, cause)
		if (err != nil) != tc.fails {
			t.Errorf("%s: err = %v, want failure %v", tc.reason, err, tc.fails)
		}
		if err != nil && !errors.Is(err, cause) {
			t.Errorf("%s: err = %v does not wrap the read error", tc.reason, err)
		}
	}

	if err := walkOptions().OnSkip("/d", libxfat.Entry{}, libxfat.SkipDepthLimit, nil); err == nil {
		t.Error("a skip with no read error passed")
	}
}
