// SPDX-License-Identifier: MIT

// Package fat adapts libfat to the vhdimap.Filesystem contract, covering
// FAT12, FAT16 and FAT32.
//
// # Identity on a format that has none
//
// FAT has no inode number and no reuse counter. What it has is a directory
// record at a position inside a parent directory, and libfat's FileID is that
// pair: the parent directory's first cluster, and the entry's 32-byte slot
// index within it. This package packs the pair into the single number
// vhdimap.FileID carries, and leaves the generation zero, because there is
// nothing on the volume that could fill it.
//
// The consequence is stated rather than hidden. Capabilities.StableIdentity is
// false, so a rename on FAT is reported as inference and never as proof. Two
// specific things can go wrong: a file deleted and a different one created in
// the same slot looks like a modification, and a file whose parent directory is
// rearranged looks like a delete plus an add. Neither is detectable from the
// volume, so the honest move is to say what the evidence supports and let the
// report carry the caveat.
//
// # Why this package holds an index
//
// vhdimap.ExtentsForFile is keyed on identity, and FAT cannot resolve an
// identity back to a directory record without reading the directory that holds
// it. There is no inode table to seek into. So the first call that needs one
// walks the tree and keeps the records, which is a real cost of the format
// rather than a shortcut taken here.
package fat

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/aoiflux/libfat"
	"github.com/aoiflux/libvhdi/change/internal/readonly"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// Volume is a FAT volume presented as a vhdimap.Filesystem.
type Volume struct {
	v    *libfat.Volume
	base int64

	mu      sync.Mutex
	index   map[vhdimap.FileID]libfat.DirEntry
	indexed bool
	// indexPartial is set when the walk behind index stepped over a directory,
	// so a lookup that misses can say the index is not the whole volume.
	indexPartial bool
}

var (
	_ vhdimap.Filesystem    = (*Volume)(nil)
	_ vhdimap.PartialWalker = (*Volume)(nil)
)

// Open reads the FAT volume that begins at base within r.
//
// r is the whole decoded disk and size is its length, so every offset this
// volume reports is disk-absolute, which is what vhdimap.ByteRange requires.
func Open(r io.ReaderAt, base, size int64) (*Volume, error) {
	if r == nil {
		return nil, fmt.Errorf("fat: nil reader")
	}
	v, err := libfat.OpenWithOptions(readonly.Wrap(r), libfat.OpenOptions{
		BaseOffset: base,
	})
	if err != nil {
		return nil, fmt.Errorf("fat: open at %d: %w", base, err)
	}
	return &Volume{v: v, base: base}, nil
}

// Close releases the volume.
func (vol *Volume) Close() error { return vol.v.Close() }

// Volume exposes the underlying libfat volume.
func (vol *Volume) Volume() *libfat.Volume { return vol.v }

// Capabilities reports what this volume can answer.
func (vol *Volume) Capabilities() vhdimap.Capabilities {
	c := vol.v.Capabilities()
	return vhdimap.Capabilities{
		Name:            strings.ToLower(vol.v.FATType()),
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

// VolumeIdentity returns the boot sector's volume ID.
//
// It is 32 bits chosen at format time and nothing maintains it, so it confirms
// far less than an NTFS serial or an ext UUID does. It is still worth checking:
// two states that disagree on it are certainly different volumes, even though
// agreement is weak evidence that they are the same one.
func (vol *Volume) VolumeIdentity(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	bs := vol.v.GetBootSector()
	if bs == nil {
		return "", fmt.Errorf("fat: no boot sector")
	}
	return "fat-volumeid:" + strconv.FormatUint(uint64(bs.VolumeID), 16), nil
}

// walkOptions configures every walk of the volume, so WalkFiles and the index
// cannot disagree about what it holds.
func walkOptions() libfat.WalkOptions {
	return libfat.WalkOptions{OnSkip: refuseSkippedDirectory}
}

// refuseSkippedDirectory fails the walk on a directory libfat steps over.
//
// libfat skips such a directory and carries on, and WalkFiles has no channel
// to say so: the subtree would drop out of the diff in silence and its files
// read as created or deleted. WalkFilesPartial is the walk that reports it. A
// revisit is the one exception, because the directory was already walked
// under its first name. Any other reason, including one a later libfat adds,
// fails.
func refuseSkippedDirectory(path string, _ libfat.DirEntry, reason libfat.SkipReason, err error) error {
	if reason == libfat.SkipRevisit {
		return nil
	}
	if err != nil {
		return fmt.Errorf("directory %s not walked (%s): %w", path, reason, err)
	}
	return fmt.Errorf("directory %s not walked (%s)", path, reason)
}

// WalkFiles calls fn for every entry in the reachable directory tree. A
// directory that cannot be walked fails it; see refuseSkippedDirectory.
func (vol *Volume) WalkFiles(ctx context.Context, fn func(vhdimap.FileEntry) error) error {
	err := vol.v.WalkWithOptions(ctx, walkOptions(), func(path string, parentFirstCluster uint32, e libfat.DirEntry) error {
		entry, ok := vol.entryFrom(path, parentFirstCluster, e)
		if !ok {
			// No identity could be formed, so nothing downstream could refer to
			// this record. Skipping it is the only option that does not invent
			// one.
			return nil
		}
		return fn(entry)
	})
	if err != nil {
		return fmt.Errorf("fat: walk: %w", err)
	}
	return nil
}

// WalkFilesPartial is WalkFiles for a volume that may be damaged: a directory
// libfat cannot read in full is returned as a skip rather than failing the walk.
// The index FileByID and ExtentsForFile resolve through is rebuilt from this
// walk, so every file it delivered can be looked up.
func (vol *Volume) WalkFilesPartial(ctx context.Context, fn func(vhdimap.FileEntry) error) ([]vhdimap.WalkSkip, error) {
	var skips []vhdimap.WalkSkip
	opts := libfat.WalkOptions{OnSkip: func(path string, e libfat.DirEntry, reason libfat.SkipReason, err error) error {
		if s, ok := skipOf(path, e, reason, err); ok {
			skips = append(skips, s)
		}
		return nil
	}}

	index := make(map[vhdimap.FileID]libfat.DirEntry)
	err := vol.v.WalkWithOptions(ctx, opts, func(path string, parentFirstCluster uint32, e libfat.DirEntry) error {
		entry, ok := vol.entryFrom(path, parentFirstCluster, e)
		if !ok {
			return nil
		}
		e.Path = path
		index[entry.ID] = e
		return fn(entry)
	})
	if err != nil {
		return nil, fmt.Errorf("fat: walk: %w", err)
	}

	vol.mu.Lock()
	vol.index, vol.indexed, vol.indexPartial = index, true, len(skips) > 0
	vol.mu.Unlock()
	return skips, nil
}

// skipOf turns an omission libfat reports into a vhdimap.WalkSkip. A revisit
// is not one: the directory was read under the name that reached it first.
//
// The reasons libfat defines each concern the directory e, and name it by its
// first cluster, which is what its entries carry as their parent; see
// entryFrom. A reason this adapter does not know names nothing, so it reads as
// a directory the walk cannot say.
func skipOf(path string, e libfat.DirEntry, reason libfat.SkipReason, err error) (vhdimap.WalkSkip, bool) {
	s := vhdimap.WalkSkip{Path: path, Reason: string(reason)}
	if err != nil {
		s.Detail = err.Error()
	}
	switch reason {
	case libfat.SkipRevisit:
		return vhdimap.WalkSkip{}, false
	case libfat.SkipReadError, libfat.SkipDepthLimit, libfat.SkipInvalidCluster,
		libfat.SkipDeletedUnrecoverable, libfat.SkipTruncatedListing:
		// The root is reported without a record, so it keeps the zero ID.
		// dirNumber would not do here: it would name the FAT12 and FAT16 root,
		// and on FAT32 the root has a cluster of its own, so the skip would
		// point at a directory that does not exist.
		s.ID = vhdimap.FileID{Number: uint64(e.FirstCluster) << 32}
	}
	return s, true
}

// FileByID returns one directory record by identity, from the index.
func (vol *Volume) FileByID(ctx context.Context, id vhdimap.FileID) (vhdimap.FileEntry, error) {
	e, err := vol.lookup(ctx, id)
	if err != nil {
		return vhdimap.FileEntry{}, err
	}
	entry, _ := vol.entryFrom(e.Path, e.ParentFirstCluster, e)
	return entry, nil
}

// ExtentsForFile returns the disk ranges backing a file.
//
// FAT has no sparse allocation: every run is backed by real clusters, so
// nothing is dropped here beyond empty runs.
func (vol *Volume) ExtentsForFile(ctx context.Context, id vhdimap.FileID) ([]vhdimap.FileExtent, error) {
	e, err := vol.lookup(ctx, id)
	if err != nil {
		return nil, err
	}
	ranges, err := vol.v.FragmentOffsets(e)
	if err != nil {
		return nil, fmt.Errorf("fat: fragments for %s: %w", e.Path, err)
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

func (vol *Volume) entryFrom(path string, parentFirstCluster uint32, e libfat.DirEntry) (vhdimap.FileEntry, bool) {
	fid, ok := vol.v.FileID(e)
	if !ok {
		return vhdimap.FileEntry{}, false
	}
	return vhdimap.FileEntry{
		ID:       pack(fid.ParentFirstCluster, fid.EntrySlotIndex),
		ParentID: vhdimap.FileID{Number: dirNumber(parentFirstCluster)},
		Name:     e.Name,
		Path:     path,
		Size:     int64(e.Size),
		IsDir:    e.IsDirectory,
		Deleted:  e.Deleted,
		Times: vhdimap.Times{
			Created:  e.CreatedAt,
			Modified: e.ModifiedAt,
			Accessed: e.AccessedAt,
		},
	}, true
}

// lookup finds the directory record behind an identity, building the index on
// first use.
func (vol *Volume) lookup(ctx context.Context, id vhdimap.FileID) (libfat.DirEntry, error) {
	if err := vol.buildIndex(ctx); err != nil {
		return libfat.DirEntry{}, err
	}
	vol.mu.Lock()
	e, ok := vol.index[id]
	partial := vol.indexPartial
	vol.mu.Unlock()
	if !ok {
		parent, slot := unpack(id)
		err := fmt.Errorf("fat: no entry at slot %d of directory cluster %d", slot, parent)
		if partial {
			err = fmt.Errorf("%w; the index comes from a partial walk that could not read every directory", err)
		}
		return libfat.DirEntry{}, err
	}
	return e, nil
}

func (vol *Volume) buildIndex(ctx context.Context) error {
	vol.mu.Lock()
	if vol.indexed {
		vol.mu.Unlock()
		return nil
	}
	vol.mu.Unlock()

	// The walk runs outside the lock: it is the long operation, and holding the
	// lock across it would serialise every concurrent reader behind it for no
	// benefit. Two goroutines racing here both walk and the second overwrites
	// an identical map, which costs a duplicate pass and never a wrong answer.
	index := make(map[vhdimap.FileID]libfat.DirEntry)
	err := vol.v.WalkWithOptions(ctx, walkOptions(), func(path string, parentFirstCluster uint32, e libfat.DirEntry) error {
		fid, ok := vol.v.FileID(e)
		if !ok {
			return nil
		}
		e.Path = path
		index[pack(fid.ParentFirstCluster, fid.EntrySlotIndex)] = e
		return nil
	})
	if err != nil {
		// A cancelled or failed walk leaves indexed false, so the next call
		// retries rather than inheriting a half-built index as though it were
		// the whole volume.
		return fmt.Errorf("fat: index: %w", err)
	}

	vol.mu.Lock()
	vol.index, vol.indexed, vol.indexPartial = index, true, false
	vol.mu.Unlock()
	return nil
}

// fixedRootCluster stands in for the FAT12 and FAT16 root directory, which has
// no cluster and which libfat names 0. Left as 0, the root's first record would
// pack to the zero FileID, which vhdimap reserves for no identity at all. The
// format reserves cluster 1, so no directory begins there to collide with.
const fixedRootCluster = 1

// dirNumber is the high half of an identity: the directory's first cluster.
func dirNumber(firstCluster uint32) uint64 {
	if firstCluster == 0 {
		firstCluster = fixedRootCluster
	}
	return uint64(firstCluster) << 32
}

// pack folds FAT's composite identity into the single number vhdimap.FileID
// carries. The parent's first cluster takes the high 32 bits and the slot index
// the low 32, which are the natural widths of both.
func pack(parentFirstCluster, entrySlotIndex uint32) vhdimap.FileID {
	return vhdimap.FileID{Number: dirNumber(parentFirstCluster) | uint64(entrySlotIndex)}
}

// unpack reverses pack, naming the fixed root 0 again as libfat does.
func unpack(id vhdimap.FileID) (parentFirstCluster, entrySlotIndex uint32) {
	parentFirstCluster = uint32(id.Number >> 32)
	if parentFirstCluster == fixedRootCluster {
		parentFirstCluster = 0
	}
	return parentFirstCluster, uint32(id.Number)
}
