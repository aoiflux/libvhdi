// SPDX-License-Identifier: MIT

package ext

import "testing"

// TestOpenOptionsStopOnReadError pins the option that keeps an unreadable
// directory from dropping out of a diff in silence. Without it, libext from
// v0.4.2 skips the directory and records a warning this adapter never reads.
// libext's own tests cover what the option does; this one covers that the
// adapter asks for it.
func TestOpenOptionsStopOnReadError(t *testing.T) {
	opts := openOptions(1<<20, 64<<20)

	if !opts.StopOnReadError {
		t.Error("StopOnReadError is off, so an unreadable directory would be skipped silently")
	}
	if opts.BaseOffset != 1<<20 {
		t.Errorf("BaseOffset = %d, want %d", opts.BaseOffset, 1<<20)
	}
	if opts.ImageSize != 64<<20 {
		t.Errorf("ImageSize = %d, want %d", opts.ImageSize, 64<<20)
	}
}
