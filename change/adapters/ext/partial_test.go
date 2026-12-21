// SPDX-License-Identifier: MIT

package ext

import (
	"errors"
	"testing"

	"github.com/aoiflux/libext"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// TestSkipOf covers the mapping from libext's omissions. libext's own tests
// cover when each is raised.
func TestSkipOf(t *testing.T) {
	cause := errors.New("bad sector")
	for _, tc := range []struct {
		reason libext.SkipReason
		err    error
		want   vhdimap.WalkSkip
		isSkip bool
	}{
		{reason: libext.SkipRevisit},
		{
			reason: libext.SkipInodeUnreadable, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d/f", ID: vhdimap.FileID{Number: 12}, Records: 1, Reason: "inode-unreadable", Detail: "bad sector"},
		},
		{
			reason: libext.SkipReadError, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d/f", ID: vhdimap.FileID{Number: 12}, Reason: "read-error", Detail: "bad sector"},
		},
		{
			reason: libext.SkipPartialRead, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d/f", ID: vhdimap.FileID{Number: 12}, Reason: "partial-read", Detail: "bad sector"},
		},
		{
			reason: libext.SkipDepthLimit, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d/f", ID: vhdimap.FileID{Number: 12}, Reason: "depth-limit", Detail: "bad sector"},
		},
		{
			reason: libext.SkipReason("from-a-later-libext"), err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d/f", Reason: "from-a-later-libext", Detail: "bad sector"},
		},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			got, ok := skipOf("/d/f", 12, tc.reason, tc.err)
			if ok != tc.isSkip || got != tc.want {
				t.Errorf("skipOf = %+v, %v; want %+v, %v", got, ok, tc.want, tc.isSkip)
			}
		})
	}
}

// TestUnreadInodesAreWithheld: libext delivers an entry whose inode it could
// not read with the zero Inode, so its generation is missing. Passed on, the
// entry would carry an identity no state has, and read as one file deleted and
// another added.
func TestUnreadInodesAreWithheld(t *testing.T) {
	if inodeRead(libext.Inode{}) {
		t.Error("an entry with the zero Inode was delivered")
	}
	if !inodeRead(libext.Inode{Number: 12}) {
		t.Error("an entry whose inode was read was withheld")
	}
}

// TestInodeVerdict is the decision a partial comparison leans on to call a
// file deleted or added: only a slot proven not to hold the file may say so.
func TestInodeVerdict(t *testing.T) {
	id := vhdimap.FileID{Number: 12, Generation: 7}
	for _, tc := range []struct {
		name    string
		ino     libext.Inode
		state   libext.InodeState
		deleted bool
		want    error
	}{
		{"live", libext.Inode{Number: 12, Generation: 7}, libext.InodeStateInUse, false, nil},
		{"live, another file", libext.Inode{Number: 12, Generation: 8}, libext.InodeStateInUse, false, vhdimap.ErrIdentityReused},
		{"freed, still this file", libext.Inode{Number: 12, Generation: 7}, libext.InodeStateFree, true, nil},
		{"freed, another file", libext.Inode{Number: 12, Generation: 8}, libext.InodeStateFree, false, vhdimap.ErrIdentityReused},
		{"never written", libext.Inode{}, libext.InodeStateFree, false, vhdimap.ErrFileNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deleted, err := inodeVerdict(id, tc.ino, tc.state)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if deleted != tc.deleted {
				t.Errorf("deleted = %v, want %v", deleted, tc.deleted)
			}
		})
	}

	_, err := inodeVerdict(id, libext.Inode{}, libext.InodeStateUnreadable)
	if err == nil || errors.Is(err, vhdimap.ErrFileNotFound) || errors.Is(err, vhdimap.ErrIdentityReused) {
		t.Errorf("an unreadable slot: err = %v, want an error that proves nothing", err)
	}
}
