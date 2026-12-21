// SPDX-License-Identifier: MIT

package hfs

import (
	"errors"
	"testing"

	"github.com/aoiflux/libhfs"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// TestSkipOf covers the mapping from libhfs's omissions. libhfs's own tests
// cover when each is raised.
func TestSkipOf(t *testing.T) {
	cause := errors.New("bad sector")
	for _, tc := range []struct {
		name   string
		path   string
		at     libhfs.SkipLocation
		reason libhfs.SkipReason
		want   vhdimap.WalkSkip
		isSkip bool
	}{
		{name: "revisit", reason: libhfs.SkipRevisit},
		{name: "broken link", reason: libhfs.SkipBrokenLink},
		{name: "orphan", at: libhfs.SkipLocation{CNID: 40, ParentLow: 17, ParentHigh: 17}, reason: libhfs.SkipOrphan},
		{
			name: "a record that did not decode", path: "/docs/a.txt",
			at:     libhfs.SkipLocation{Node: 5, Record: 3, ParentLow: 17, ParentHigh: 17},
			reason: libhfs.SkipDecodeError, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/docs/a.txt", ID: vhdimap.FileID{Number: 17}, Reason: "decode-error",
				Detail: "catalog node 5 record 3: bad sector"},
		},
		{
			name:   "a leaf spanning parents",
			at:     libhfs.SkipLocation{Node: 9, Record: -1, ParentLow: 17, ParentHigh: 20},
			reason: libhfs.SkipReadError, isSkip: true,
			want: vhdimap.WalkSkip{Reason: "read-error", Detail: "catalog node 9: bad sector"},
		},
		{
			name:   "a count short with no bound",
			at:     libhfs.SkipLocation{Record: -1},
			reason: libhfs.SkipRecordCount, isSkip: true,
			want: vhdimap.WalkSkip{Reason: "record-count", Detail: "catalog node 0: bad sector"},
		},
		{
			name:   "the catalog's own extents",
			at:     libhfs.SkipLocation{Tree: libhfs.ExtentsBTree, Node: 2, Record: -1, ParentLow: 4, ParentHigh: 4},
			reason: libhfs.SkipBadNode, isSkip: true,
			want: vhdimap.WalkSkip{Reason: "bad-node", Detail: "extents node 2: bad sector"},
		},
		{
			name:   "a later reason",
			at:     libhfs.SkipLocation{Node: 5, Record: 1, ParentLow: 17, ParentHigh: 17},
			reason: libhfs.SkipReason("from-a-later-libhfs"), isSkip: true,
			want: vhdimap.WalkSkip{ID: vhdimap.FileID{Number: 17}, Reason: "from-a-later-libhfs",
				Detail: "catalog node 5 record 1: bad sector"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := skipOf(tc.path, tc.at, tc.reason, cause)
			if ok != tc.isSkip || got != tc.want {
				t.Errorf("skipOf = %+v, %v; want %+v, %v", got, ok, tc.want, tc.isSkip)
			}
		})
	}
}
