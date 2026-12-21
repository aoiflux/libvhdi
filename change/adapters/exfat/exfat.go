// SPDX-License-Identifier: MIT

// Package exfat adapts libxfat to the vhdimap.Filesystem contract.
//
// exFAT shares FAT's identity problem and this package shares the fat package's
// answer to it: identity is the pair of the parent directory's first cluster
// and the entry set's slot index within that directory, packed into one number,
// with the generation left zero because exFAT records no reuse counter.
// Capabilities.StableIdentity is false in consequence, so renames here are
// inference and are reported as such.
//
// An index is built on first use for the same reason it is in the fat package:
// exFAT has no inode table, so resolving an identity back to a directory record
// means having read the directory that holds it.
//
// # Concurrency
//
// libxfat documents its ExFAT value as unsafe for concurrent use, keeping
// parser state on it. This adapter therefore serialises every call that reaches
// the library. vhdimap.Filesystem requires an implementation to be safe on one
// value or to say that it is not, and taking a lock is the way to satisfy that
// rather than push the problem onto the caller.
package exfat

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"

	"github.com/aoiflux/libvhdi/change/internal/readonly"
	"github.com/aoiflux/libvhdi/vhdimap"
	"github.com/aoiflux/libxfat"
)

// Volume is an exFAT volume presented as a vhdimap.Filesystem.
type Volume struct {
	base int64

	// mu guards e as well as the index: libxfat keeps parser state on the
	// ExFAT value, so two concurrent directory reads corrupt each other.
	mu      sync.Mutex
	e       *libxfat.ExFAT
	index   map[vhdimap.FileID]libxfat.Entry
	indexed bool
	// skips is what the walk behind index stepped over. An index with skips
	// answers lookups, where a miss is an error, but never a strict walk,
	// which has to fail on the damage rather than deliver part of the volume.
	skips []vhdimap.WalkSkip
}

var (
	_ vhdimap.Filesystem    = (*Volume)(nil)
	_ vhdimap.PartialWalker = (*Volume)(nil)
)

// Open reads the exFAT volume that begins at base within r.
//
// r is the whole decoded disk and size is its length. Base makes every offset
// libxfat reports disk-absolute, and IgnorePartitionOffset is set because a
// volume inside a virtual disk routinely records a zero PartitionOffset in its
// boot sector: trusting that field would relocate every offset to the start of
// the disk, and the base passed here is the fact that matters.
func Open(r io.ReaderAt, base, size int64) (*Volume, error) {
	if r == nil {
		return nil, fmt.Errorf("exfat: nil reader")
	}
	e, err := libxfat.Open(libxfat.Source{
		Reader:                readonly.Wrap(r),
		Size:                  size,
		Base:                  base,
		IgnorePartitionOffset: true,
	})
	if err != nil {
		return nil, fmt.Errorf("exfat: open at %d: %w", base, err)
	}
	return &Volume{e: e, base: base}, nil
}

// Close releases the volume. libxfat holds no handle of its own, so this is
// here for symmetry with the other adapters.
func (vol *Volume) Close() error { return nil }

// Capabilities reports what this volume can answer.
func (vol *Volume) Capabilities() vhdimap.Capabilities {
	vol.mu.Lock()
	defer vol.mu.Unlock()

	c := vol.e.Capabilities()
	return vhdimap.Capabilities{
		Name:            "exfat",
		StableIdentity:  c.StableFileIdentity,
		HasGeneration:   c.IdentityReuseCounter,
		RecordsCreated:  c.CreationTimes,
		RecordsAccessed: c.AccessTimes,
		RecordsChanged:  c.MetadataChangeTimes,
		HasNamedStreams: false,
		HasJournal:      false,
		BaseOffset:      vol.base,
	}
}

// VolumeIdentity returns the boot sector's volume serial number, which carries
// the same weak guarantee as FAT's: disagreement proves two different volumes,
// agreement is only consistent with one.
func (vol *Volume) VolumeIdentity(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	vol.mu.Lock()
	defer vol.mu.Unlock()
	return "exfat-serial:" + strconv.FormatUint(uint64(vol.e.VolumeSerialNumber()), 16), nil
}

// walkOptions configures every walk of the volume.
func walkOptions() libxfat.WalkOptions {
	return libxfat.WalkOptions{OnSkip: refuseSkippedDirectory}
}

// refuseSkippedDirectory fails the walk on a directory libxfat steps over or
// reads only in part.
//
// libxfat skips such a directory and carries on, and WalkFiles has no channel
// to say so: the subtree would drop out of the diff in silence and its files
// read as created or deleted. WalkFilesPartial is the walk that reports it. A
// revisit is the one exception, because the directory was already walked
// under its first name. Any other reason, including one a later libxfat adds,
// fails.
func refuseSkippedDirectory(path string, _ libxfat.Entry, reason libxfat.SkipReason, err error) error {
	if reason == libxfat.SkipRevisit {
		return nil
	}
	if err != nil {
		return fmt.Errorf("directory %s not walked (%s): %w", path, reason, err)
	}
	return fmt.Errorf("directory %s not walked (%s)", path, reason)
}

// WalkFiles calls fn for every entry in the reachable directory tree. A
// directory that cannot be walked in full fails it; see refuseSkippedDirectory.
func (vol *Volume) WalkFiles(ctx context.Context, fn func(vhdimap.FileEntry) error) error {
	index, err := vol.buildIndex(ctx)
	if err != nil {
		return err
	}
	return deliver(ctx, index, fn)
}

// WalkFilesPartial is WalkFiles for a volume that may be damaged: a directory
// libxfat cannot read in full, or an entry set it cannot assemble, is returned
// as a skip rather than failing the walk. The index FileByID and
// ExtentsForFile resolve through is built from this walk, so every file it
// delivered can be looked up.
func (vol *Volume) WalkFilesPartial(ctx context.Context, fn func(vhdimap.FileEntry) error) ([]vhdimap.WalkSkip, error) {
	index, skips, err := vol.buildPartialIndex(ctx)
	if err != nil {
		return nil, err
	}
	if err := deliver(ctx, index, fn); err != nil {
		return nil, err
	}
	return skips, nil
}

// skipOf turns an omission libxfat reports into a vhdimap.WalkSkip. A revisit
// is not one: the directory was read under the name that reached it first.
//
// A dropped entry set is a record the walk could not deliver, named by the
// identity it would have carried; set and setIdentified are libxfat's FileID
// for it. The other reasons libxfat defines concern a directory, named by the
// first cluster its entries carry as their parent. A reason this adapter does
// not know names nothing, so it reads as a directory the walk cannot say.
func skipOf(path string, firstCluster uint32, set libxfat.FileID, setIdentified bool,
	reason libxfat.SkipReason, err error,
) (vhdimap.WalkSkip, bool) {
	s := vhdimap.WalkSkip{Path: path, Reason: string(reason)}
	if err != nil {
		s.Detail = err.Error()
	}
	switch reason {
	case libxfat.SkipRevisit:
		return vhdimap.WalkSkip{}, false
	case libxfat.SkipEntrySetDropped:
		// libxfat always places a dropped set; one it could not would keep the
		// zero ID, a directory that lost an entry without saying which.
		if setIdentified {
			s.ID, s.Records = pack(set.ParentFirstCluster, set.EntrySlotIndex), 1
		}
	case libxfat.SkipReadError, libxfat.SkipPartialRead, libxfat.SkipDepthLimit,
		libxfat.SkipInvalidCluster, libxfat.SkipDeletedUnrecoverable:
		s.ID = vhdimap.FileID{Number: uint64(firstCluster) << 32}
	}
	return s, true
}

// deliver hands every entry in index to fn.
//
// fn runs outside the library lock, so a callback that itself calls back into
// this volume does not deadlock. That is why the walk fills an index first; on
// a volume large enough for that to matter, exFAT's absence of an inode table
// means an index has to be held anyway. An index is never changed once built,
// only replaced, so reading it here needs no lock.
func deliver(ctx context.Context, index map[vhdimap.FileID]libxfat.Entry, fn func(vhdimap.FileEntry) error) error {
	for id, e := range index {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(entryFrom(id, e)); err != nil {
			return err
		}
	}
	return nil
}

// FileByID returns one directory record by identity, from the index.
func (vol *Volume) FileByID(ctx context.Context, id vhdimap.FileID) (vhdimap.FileEntry, error) {
	e, err := vol.lookup(ctx, id)
	if err != nil {
		return vhdimap.FileEntry{}, err
	}
	return entryFrom(id, e), nil
}

// ExtentsForFile returns the disk ranges backing a file.
func (vol *Volume) ExtentsForFile(ctx context.Context, id vhdimap.FileID) ([]vhdimap.FileExtent, error) {
	e, err := vol.lookup(ctx, id)
	if err != nil {
		return nil, err
	}

	vol.mu.Lock()
	ranges, err := vol.e.FragmentOffsets(e)
	vol.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("exfat: fragments for %q: %w", e.Name(), err)
	}

	out := make([]vhdimap.FileExtent, 0, len(ranges))
	for _, r := range ranges {
		if r.Length <= 0 {
			continue
		}
		out = append(out, vhdimap.FileExtent{
			ByteRange:  vhdimap.ByteRange{Offset: r.StartByte, Length: r.Length},
			FileOffset: r.FileOffset,
		})
	}
	return out, nil
}

func entryFrom(id vhdimap.FileID, e libxfat.Entry) vhdimap.FileEntry {
	return vhdimap.FileEntry{
		ID:       id,
		ParentID: vhdimap.FileID{Number: uint64(e.ParentFirstCluster()) << 32},
		Name:     e.Name(),
		Size:     int64(e.Size()),
		IsDir:    e.IsDir(),
		Deleted:  e.IsDeleted(),
		Times: vhdimap.Times{
			Created:  e.CreatedTime(),
			Modified: e.ModifiedTime(),
			Accessed: e.AccessedTime(),
		},
	}
}

// lookup finds the entry set behind an identity. Any index serves, including
// one a partial walk built: a hit is the record itself, and a miss says the
// index may not be the whole volume.
func (vol *Volume) lookup(ctx context.Context, id vhdimap.FileID) (libxfat.Entry, error) {
	vol.mu.Lock()
	indexed := vol.indexed
	vol.mu.Unlock()
	if !indexed {
		if _, err := vol.buildIndex(ctx); err != nil {
			return libxfat.Entry{}, err
		}
	}

	vol.mu.Lock()
	e, ok := vol.index[id]
	partial := len(vol.skips) > 0
	vol.mu.Unlock()
	if !ok {
		err := fmt.Errorf("exfat: no entry at slot %d of directory cluster %d",
			uint32(id.Number), uint32(id.Number>>32))
		if partial {
			err = fmt.Errorf("%w; the index comes from a partial walk that could not read every directory", err)
		}
		return libxfat.Entry{}, err
	}
	return e, nil
}

// buildIndex returns the index from a strict walk, building it unless a whole
// one exists. A partial index is walked again, and the walk fails on whatever
// it skipped.
func (vol *Volume) buildIndex(ctx context.Context) (map[vhdimap.FileID]libxfat.Entry, error) {
	vol.mu.Lock()
	defer vol.mu.Unlock()

	if vol.indexed && len(vol.skips) == 0 {
		return vol.index, nil
	}
	index, err := vol.walkIndex(ctx, walkOptions())
	if err != nil {
		// The index is left as it was, so a cancelled walk is retried rather
		// than leaving part of one to be mistaken for the whole volume.
		return nil, fmt.Errorf("exfat: index: %w", err)
	}
	vol.index, vol.indexed, vol.skips = index, true, nil
	return index, nil
}

// buildPartialIndex returns the index from a walk that steps over what it
// cannot read, with what it stepped over. An index already built serves as it
// is: a whole one is what this walk delivers with nothing skipped.
func (vol *Volume) buildPartialIndex(ctx context.Context) (map[vhdimap.FileID]libxfat.Entry, []vhdimap.WalkSkip, error) {
	vol.mu.Lock()
	defer vol.mu.Unlock()

	if vol.indexed {
		return vol.index, slices.Clone(vol.skips), nil
	}
	var skips []vhdimap.WalkSkip
	opts := libxfat.WalkOptions{OnSkip: func(path string, e libxfat.Entry, reason libxfat.SkipReason, err error) error {
		// The walk holds vol.mu, so the library is called directly.
		set, identified := vol.e.FileID(e)
		if s, ok := skipOf(path, e.FirstCluster(), set, identified, reason, err); ok {
			skips = append(skips, s)
		}
		return nil
	}}
	index, err := vol.walkIndex(ctx, opts)
	if err != nil {
		return nil, nil, fmt.Errorf("exfat: index: %w", err)
	}
	vol.index, vol.indexed, vol.skips = index, true, skips
	return index, slices.Clone(skips), nil
}

// walkIndex walks the volume and keys every entry set by identity. The caller
// holds vol.mu.
func (vol *Volume) walkIndex(ctx context.Context, opts libxfat.WalkOptions) (map[vhdimap.FileID]libxfat.Entry, error) {
	index := make(map[vhdimap.FileID]libxfat.Entry)
	err := vol.e.WalkWithOptions(ctx, opts, func(_ string, _ uint32, entry libxfat.Entry) error {
		fid, ok := vol.e.FileID(entry)
		if !ok {
			return nil
		}
		index[pack(fid.ParentFirstCluster, fid.EntrySlotIndex)] = entry
		return nil
	})
	return index, err
}

func pack(parentFirstCluster, entrySlotIndex uint32) vhdimap.FileID {
	return vhdimap.FileID{Number: uint64(parentFirstCluster)<<32 | uint64(entrySlotIndex)}
}
