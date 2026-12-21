// SPDX-License-Identifier: MIT

package xfs

import "testing"

// TestDefaultWalkIsStrict pins the option that makes an inode that will not
// open, or a directory that will not list in full, fail the walk. Without it
// libxfs records an anomaly and carries on, and the subtree drops out of a diff
// in silence. libxfs's own tests cover what the option does; this one covers
// that the adapter asks for it.
func TestDefaultWalkIsStrict(t *testing.T) {
	opts := strictWalkOptions()
	if !opts.Strict {
		t.Error("Strict is off, so an unreadable subtree would be stepped over in silence")
	}
	if opts.MaxEntries != 0 {
		t.Errorf("MaxEntries = %d: a capped walk returns nil without the entries past the cap", opts.MaxEntries)
	}
}
