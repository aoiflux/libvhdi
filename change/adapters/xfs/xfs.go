// SPDX-License-Identifier: MIT

// Package xfs adapts libxfs to the vhdimap.Filesystem contract.
//
// XFS maintains di_gen precisely so that inode reuse is detectable -- it is
// what NFS file handles rely on -- so identity here is the same shape as ext's:
// an inode number paired with a real reuse counter the filesystem keeps. A file
// carries across two volume states by identity, and a rename is the same
// identity under a different name.
//
// XFS has a log, and libxfs can read it, but the log records block writes
// rather than rename events. That is jbd2's situation and it has jbd2's answer:
// this package does not implement vhdimap.Journal, and renames are reported at
// identity confidence, which is what the evidence supports.
package xfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aoiflux/libvhdi/change/internal/readonly"
	"github.com/aoiflux/libvhdi/vhdimap"
	"github.com/aoiflux/libxfs"
)

// Volume is an XFS volume presented as a vhdimap.Filesystem.
type Volume struct {
	v    *libxfs.Volume
	base int64
}

var (
	_ vhdimap.Filesystem    = (*Volume)(nil)
	_ vhdimap.PartialWalker = (*Volume)(nil)
)

// Open reads the XFS volume that begins at base within r.
//
// r is the whole decoded disk and size is its length, so every offset this
// volume reports is disk-absolute, which is what vhdimap.ByteRange requires.
func Open(r io.ReaderAt, base, size int64) (*Volume, error) {
	if r == nil {
		return nil, fmt.Errorf("xfs: nil reader")
	}
	v, err := libxfs.OpenWithOptions(readonly.Wrap(r), libxfs.Options{
		BaseOffset: base,
	})
	if err != nil {
		return nil, fmt.Errorf("xfs: open at %d: %w", base, err)
	}
	return &Volume{v: v, base: base}, nil
}

// Close releases the volume.
func (vol *Volume) Close() error { return vol.v.Close() }

// Volume exposes the underlying libxfs volume.
func (vol *Volume) Volume() *libxfs.Volume { return vol.v }

// Capabilities reports what this volume can answer.
func (vol *Volume) Capabilities() vhdimap.Capabilities {
	c := vol.v.Capabilities()
	return vhdimap.Capabilities{
		Name: "xfs",
		// XFS keeps di_gen for exactly this purpose, so identity is the
		// filesystem's own rather than something synthesised here.
		StableIdentity:  true,
		HasGeneration:   true,
		RecordsCreated:  c.CreationTimes,
		RecordsAccessed: c.AccessTimes,
		RecordsChanged:  c.MetadataChangeTimes,
		HasNamedStreams: false,
		HasJournal:      c.Journaled,
		// FileByID asks the inode B+tree, by number, whether the inode is
		// allocated.
		DirectLookup: true,
		BaseOffset:   vol.base,
	}
}

// VolumeIdentity returns the superblock UUID, which every v5 metadata checksum
// is computed against and is therefore the canonical identifier of the volume.
func (vol *Volume) VolumeIdentity(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	sb := vol.v.Superblock()
	return "xfs-uuid:" + strings.ToLower(sb.UUIDString()), nil
}

// strictWalkOptions makes a walk fail at the first inode that will not open or
// directory that will not list in full. Without it libxfs records an anomaly
// and carries on, and the subtree drops out of the diff in silence. No entry cap
// is set: a capped walk returns nil without what lies past the cap.
func strictWalkOptions() libxfs.WalkOptions {
	return libxfs.WalkOptions{Strict: true}
}

// WalkFiles calls fn for every entry reachable from the root directory, or
// fails; see strictWalkOptions.
//
// The "." and ".." records are skipped, for the reason they are on ext: they
// name directories reported in their own right, and letting them through would
// give every directory a second entry under its own identity.
func (vol *Volume) WalkFiles(ctx context.Context, fn func(vhdimap.FileEntry) error) error {
	return vol.walk(ctx, strictWalkOptions(), fn)
}

// WalkFilesPartial is WalkFiles for a volume that may be damaged: what libxfs
// cannot read is returned as skips rather than failing the walk.
func (vol *Volume) WalkFilesPartial(ctx context.Context, fn func(vhdimap.FileEntry) error) ([]vhdimap.WalkSkip, error) {
	var skips []vhdimap.WalkSkip
	opts := libxfs.WalkOptions{OnSkip: func(path string, e libxfs.DirectoryEntry, reason libxfs.SkipReason, err error) error {
		if s, ok := skipOf(path, e.InodeNumber, reason, err); ok {
			skips = append(skips, s)
		}
		return nil
	}}
	if err := vol.walk(ctx, opts, fn); err != nil {
		return nil, err
	}
	return skips, nil
}

// skipOf turns an omission libxfs reports into a vhdimap.WalkSkip. A revisit
// is not one: the inode was delivered, or reported, under the name that
// reached it first.
//
// An inode that would not open is a record, which libxfs leaves out of the
// walk. A directory that would not list is named by its inode number, which is
// what its entries carry as their parent. SkipEntryLimit leaves out every
// entry still pending, wherever it sits, so like a reason this adapter does
// not know it names no directory.
func skipOf(path string, inode uint64, reason libxfs.SkipReason, err error) (vhdimap.WalkSkip, bool) {
	s := vhdimap.WalkSkip{Path: path, Reason: string(reason)}
	if err != nil {
		s.Detail = err.Error()
	}
	switch reason {
	case libxfs.SkipRevisit:
		return vhdimap.WalkSkip{}, false
	case libxfs.SkipInodeUnreadable:
		s.ID, s.Records = vhdimap.FileID{Number: inode}, 1
	case libxfs.SkipReadError:
		s.ID = vhdimap.FileID{Number: inode}
	}
	return s, true
}

func (vol *Volume) walk(ctx context.Context, opts libxfs.WalkOptions, fn func(vhdimap.FileEntry) error) error {
	root := vol.v.Superblock().RootDirectoryInodeNumber
	_, err := vol.v.WalkWithOptions(ctx, root, opts, func(path string, parentInode uint64, e libxfs.DirectoryEntry) error {
		if e.Name == "." || e.Name == ".." {
			return nil
		}
		return fn(vhdimap.FileEntry{
			ID: vhdimap.FileID{
				Number:     e.InodeNumber,
				Generation: uint64(e.Generation),
			},
			ParentID: vhdimap.FileID{Number: parentInode},
			Name:     e.Name,
			Path:     path,
			// A volume formatted without the ftype feature records no type in
			// its directory entries, so this reads false for every entry
			// there. It qualifies a report rather than driving the diff, which
			// keys on identity.
			IsDir: e.FileType == libxfs.DirEntryFileTypeDirectory,
		})
	})
	if err != nil {
		return fmt.Errorf("xfs: walk: %w", err)
	}
	return nil
}

// FileByID returns one inode by identity.
//
// XFS records a file's name in its parent directory rather than in the inode,
// and libxfs offers no inode-to-path resolver, so the entry returned here
// carries size and timestamps but no name or path. The engine prefers what a
// walk delivered for precisely that reason; this is the fallback for an
// identity a walk did not reach.
//
// A file that is gone is told from one that cannot be read; see inodeVerdict.
func (vol *Volume) FileByID(ctx context.Context, id vhdimap.FileID) (vhdimap.FileEntry, error) {
	if err := ctx.Err(); err != nil {
		return vhdimap.FileEntry{}, err
	}
	ino, err := vol.v.OpenInode(id.Number)
	deleted, err := inodeVerdict(id, ino, err)
	if err != nil {
		return vhdimap.FileEntry{}, err
	}

	return vhdimap.FileEntry{
		ID:      id,
		Size:    int64(ino.Size),
		IsDir:   ino.FileMode&modeFormatMask == modeDirectory,
		Deleted: deleted,
		Times: vhdimap.Times{
			Created:  nanosToTime(ino.CreationTimeNS),
			Modified: nanosToTime(ino.ModificationTimeNS),
			Accessed: nanosToTime(ino.AccessTimeNS),
			Changed:  nanosToTime(ino.InodeChangeTimeNS),
		},
	}, nil
}

// inodeVerdict says what OpenInode's answer means for id: whether the file is
// there and deleted, or an error when the inode holds a different file, holds
// none, or could not be read.
//
// An inode the B+tree marks free, and a number no inode of this volume can
// have, are vhdimap.ErrFileNotFound. libxfs reads every allocation group's
// header when it opens a volume, so neither stands in for a group it could not
// read. An allocated inode with no links left is a file deleted while something
// held it open: gone from every directory.
func inodeVerdict(id vhdimap.FileID, ino *libxfs.Inode, openErr error) (deleted bool, err error) {
	switch {
	case errors.Is(openErr, libxfs.ErrInodeNotFound), errors.Is(openErr, libxfs.ErrInvalidInodeNumber):
		return false, fmt.Errorf("xfs: inode %d: %w: %w", id.Number, vhdimap.ErrFileNotFound, openErr)
	case openErr != nil:
		return false, fmt.Errorf("xfs: inode %d: %w", id.Number, openErr)
	case uint64(ino.Generation) != id.Generation:
		return false, fmt.Errorf("xfs: inode %d has generation %d, want %d: %w",
			id.Number, ino.Generation, id.Generation, vhdimap.ErrIdentityReused)
	}
	return ino.NumberOfLinks == 0, nil
}

// ExtentsForFile returns the disk ranges backing a file's data and attribute
// forks.
//
// The attribute fork is included because extended attributes are part of the
// file: a change confined to one is a change to the file, and an SELinux label
// or a macOS quarantine flag is exactly the kind of change an examiner wants
// reported rather than silently dropped.
func (vol *Volume) ExtentsForFile(ctx context.Context, id vhdimap.FileID) ([]vhdimap.FileExtent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, err := vol.v.DataRuns(ctx, id.Number)
	if err != nil {
		return nil, fmt.Errorf("xfs: inode %d data runs: %w", id.Number, err)
	}
	out := convert(data)

	// An inode with no attribute fork is ordinary. Losing the data fork's map
	// because of it would be the wrong trade, so the error is tolerated.
	// The attribute fork's runs carry their own offsets, which restart at zero,
	// and are appended rather than rebased onto the data fork, because a rebased
	// offset would name a position in a file that does not exist.
	if attrs, err := vol.v.AttributeRuns(ctx, id.Number); err == nil {
		out = append(out, convert(attrs)...)
	}
	return out, nil
}

func convert(rs []libxfs.ByteRange) []vhdimap.FileExtent {
	out := make([]vhdimap.FileExtent, 0, len(rs))
	for _, r := range rs {
		if r.LengthBytes == 0 {
			continue
		}
		ext := vhdimap.FileExtent{FileOffset: int64(r.FileOffset)}
		// A hole has no location. A range that is neither sparse nor located
		// failed to resolve against the volume's geometry, and libxfs reports
		// both as a zero offset -- treating that as offset zero would attribute
		// the file to the superblock. Both keep their file position and lose
		// their disk range, so the runs after them stay correctly placed.
		if !r.IsSparse && r.StartOffset != 0 {
			ext.ByteRange = vhdimap.ByteRange{
				Offset: int64(r.StartOffset),
				Length: int64(r.LengthBytes),
			}
		}
		out = append(out, ext)
	}
	return out
}

const (
	modeFormatMask = 0xF000
	modeDirectory  = 0x4000
)

func nanosToTime(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}
