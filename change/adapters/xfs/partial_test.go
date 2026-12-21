// SPDX-License-Identifier: MIT

package xfs

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aoiflux/libvhdi/vhdimap"
	"github.com/aoiflux/libxfs"
)

// TestSkipOf covers the mapping from libxfs's omissions. libxfs's own tests
// cover when each is raised.
func TestSkipOf(t *testing.T) {
	cause := errors.New("bad sector")
	for _, tc := range []struct {
		reason libxfs.SkipReason
		err    error
		want   vhdimap.WalkSkip
		isSkip bool
	}{
		{reason: libxfs.SkipRevisit},
		{
			reason: libxfs.SkipInodeUnreadable, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", ID: vhdimap.FileID{Number: 131}, Records: 1, Reason: "inode-unreadable", Detail: "bad sector"},
		},
		{
			reason: libxfs.SkipReadError, err: cause, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", ID: vhdimap.FileID{Number: 131}, Reason: "read-error", Detail: "bad sector"},
		},
		{
			reason: libxfs.SkipEntryLimit, isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", Reason: "entry-limit"},
		},
		{
			reason: libxfs.SkipReason("from-a-later-libxfs"), isSkip: true,
			want: vhdimap.WalkSkip{Path: "/d", Reason: "from-a-later-libxfs"},
		},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			got, ok := skipOf("/d", 131, tc.reason, tc.err)
			if ok != tc.isSkip || got != tc.want {
				t.Errorf("skipOf = %+v, %v; want %+v, %v", got, ok, tc.want, tc.isSkip)
			}
		})
	}
}

// TestInodeVerdict is the decision a partial comparison leans on to call a
// file deleted or added: only an inode proven not to hold the file may say so.
func TestInodeVerdict(t *testing.T) {
	id := vhdimap.FileID{Number: 131, Generation: 7}
	ioErr := errors.New("io read offset=4096: bad sector")
	for _, tc := range []struct {
		name    string
		ino     *libxfs.Inode
		openErr error
		deleted bool
		want    error
	}{
		{"live", &libxfs.Inode{Generation: 7, NumberOfLinks: 1}, nil, false, nil},
		{"open but unlinked", &libxfs.Inode{Generation: 7}, nil, true, nil},
		{"another file", &libxfs.Inode{Generation: 8, NumberOfLinks: 1}, nil, false, vhdimap.ErrIdentityReused},
		{"free", nil, libxfs.ErrInodeNotFound, false, vhdimap.ErrFileNotFound},
		{"no such inode", nil, fmt.Errorf("%w: allocation group index out of bounds", libxfs.ErrInvalidInodeNumber), false, vhdimap.ErrFileNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deleted, err := inodeVerdict(id, tc.ino, tc.openErr)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if deleted != tc.deleted {
				t.Errorf("deleted = %v, want %v", deleted, tc.deleted)
			}
			if tc.openErr != nil && !errors.Is(err, tc.openErr) {
				t.Errorf("err = %v does not keep libxfs's own error", err)
			}
		})
	}

	_, err := inodeVerdict(id, nil, ioErr)
	if err == nil || errors.Is(err, vhdimap.ErrFileNotFound) || errors.Is(err, vhdimap.ErrIdentityReused) {
		t.Errorf("an unreadable inode: err = %v, want an error that proves nothing", err)
	}
}
