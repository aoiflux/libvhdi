// SPDX-License-Identifier: MIT

// Package ntfs adapts libntfs to the vhdimap.Filesystem contract.
//
// NTFS is the only filesystem in the set with a change journal, so it is the
// only one where a rename is read from a record of the rename having happened
// rather than inferred from a file keeping its identity across two states. That
// is what vhdimap.Journal is for, and why this package implements it and the
// others do not.
package ntfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/aoiflux/libntfs"
	"github.com/aoiflux/libvhdi/change/internal/readonly"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// Volume is an NTFS volume presented as a vhdimap.Filesystem.
type Volume struct {
	v    *libntfs.Volume
	base int64
}

var (
	_ vhdimap.Filesystem    = (*Volume)(nil)
	_ vhdimap.Journal       = (*Volume)(nil)
	_ vhdimap.PartialWalker = (*Volume)(nil)
)

// Open reads the NTFS volume that begins at base within r.
//
// r is the whole decoded disk and size is its length, so every offset this
// volume reports is disk-absolute, which is what vhdimap.ByteRange requires.
// The volume is opened read-only and the reader is additionally wrapped so that
// no write can reach it even if libntfs later changes how it treats a reader
// that happens to implement io.WriterAt.
func Open(r io.ReaderAt, base, size int64) (*Volume, error) {
	if r == nil {
		return nil, fmt.Errorf("ntfs: nil reader")
	}
	v, err := libntfs.OpenWithOptions(readonly.Wrap(r), libntfs.Options{
		ReadOnly:   true,
		BaseOffset: base,
	})
	if err != nil {
		return nil, fmt.Errorf("ntfs: open at %d: %w", base, err)
	}
	if v.IsWritable() {
		// Unreachable as libntfs stands. If it is ever reached, the value in
		// hand is a write handle on evidence, and closing it is the only
		// acceptable response.
		return nil, errors.Join(fmt.Errorf("ntfs: volume at %d opened writable despite ReadOnly", base), v.Close())
	}
	if err := v.MFTDataRunsError(); err != nil {
		// libntfs opens a volume whose $MFT run list does not fit it and reports
		// the damage only here. The walk then skips every record the run list
		// cannot locate without a word, and each file in them would be reported
		// deleted, so the volume is refused instead.
		return nil, errors.Join(fmt.Errorf("ntfs: volume at %d: %w", base, err), v.Close())
	}
	return &Volume{v: v, base: base}, nil
}

// Close releases the volume.
func (vol *Volume) Close() error { return vol.v.Close() }

// Volume exposes the underlying libntfs volume, for a caller that wants
// something this adapter does not surface.
func (vol *Volume) Volume() *libntfs.Volume { return vol.v }

// Capabilities reports what this volume can answer.
func (vol *Volume) Capabilities() vhdimap.Capabilities {
	c := vol.v.Capabilities()
	return vhdimap.Capabilities{
		Name:            "ntfs",
		StableIdentity:  c.StableFileIdentity,
		HasGeneration:   c.IdentityReuseCounter,
		RecordsCreated:  c.CreationTimes,
		RecordsAccessed: c.AccessTimes,
		RecordsChanged:  c.MetadataChangeTimes,
		HasNamedStreams: c.AlternateDataStreams,
		HasJournal:      c.ChangeJournal,
		BaseOffset:      vol.base,
		// FileByID reads the record by number and the $MFT $BITMAP says
		// whether it is live, so neither depends on a walk reaching it.
		DirectLookup: true,
	}
}

// VolumeIdentity returns the boot sector's volume serial number.
func (vol *Volume) VolumeIdentity(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "ntfs-serial:" + strconv.FormatUint(vol.v.VolumeSerialNumber(), 16), nil
}

// strictWalkConfig makes a walk fail at the first live MFT record it cannot
// deliver whole: one that will not read or parse, lies past the $MFT's runs, or
// has lost an extension record or its $STANDARD_INFORMATION. Live is the $MFT
// $BITMAP's word, so free space that does not parse is not damage. Without it
// libntfs passes over such a record in silence, and the file reads as deleted.
func strictWalkConfig() libntfs.WalkConfig {
	return libntfs.WalkConfig{StopOnReadError: true}
}

// WalkFiles calls fn for every MFT record that parses and holds a file, or
// fails; see strictWalkConfig.
//
// One entry is reported per file, never one per data stream. A change confined
// to an alternate data stream is reported as a change to the file that owns it,
// because ExtentsForFile is keyed on identity alone and NTFS gives a stream no
// identity of its own. Capabilities.HasNamedStreams says such streams exist, so
// a consumer can qualify that attribution rather than be misled by it.
func (vol *Volume) WalkFiles(ctx context.Context, fn func(vhdimap.FileEntry) error) error {
	return vol.walk(ctx, strictWalkConfig(), fn)
}

// WalkFilesPartial is WalkFiles for a volume that may be damaged. A live record
// libntfs cannot deliver whole is returned as a skip instead of failing the
// walk, consecutive records with the same reason as one run. A record that has
// lost part of itself, such as one of its extension records, is delivered as
// well.
func (vol *Volume) WalkFilesPartial(ctx context.Context, fn func(vhdimap.FileEntry) error) ([]vhdimap.WalkSkip, error) {
	var runs skipRuns
	cfg := libntfs.WalkConfig{OnSkip: func(path string, entryNum uint64, reason libntfs.SkipReason, err error) error {
		runs.add(path, entryNum, string(reason), err)
		return nil
	}}
	if err := vol.walk(ctx, cfg, fn); err != nil {
		return nil, err
	}
	return runs.skips, nil
}

// skipRuns gathers the records a walk could not deliver. libntfs reports them
// one at a time and in record order, and a damaged cluster costs several
// neighbours, so merging them keeps a report readable.
type skipRuns struct{ skips []vhdimap.WalkSkip }

func (s *skipRuns) add(path string, entryNum uint64, reason string, err error) {
	if n := len(s.skips); n > 0 && path == "" {
		last := &s.skips[n-1]
		if last.Path == "" && last.Reason == reason && last.ID.Number+last.Records == entryNum {
			last.Records++
			return
		}
	}
	skip := vhdimap.WalkSkip{Path: path, ID: vhdimap.FileID{Number: entryNum}, Records: 1, Reason: reason}
	if err != nil {
		skip.Detail = err.Error()
	}
	s.skips = append(s.skips, skip)
}

// walk delivers every record cfg lets through as an entry, except extension
// records.
func (vol *Volume) walk(ctx context.Context, cfg libntfs.WalkConfig, fn func(vhdimap.FileEntry) error) error {
	err := vol.v.WalkFiles(ctx, cfg, func(path string, parentRef uint64, parentSeq uint16, e *libntfs.MFTEntry) error {
		if isExtensionRecord(e) {
			return nil
		}
		entry := vhdimap.FileEntry{
			ID: vhdimap.FileID{
				Number:     uint64(e.RecordNumber),
				Generation: uint64(e.SequenceNum),
			},
			ParentID: vhdimap.FileID{
				Number:     libntfs.FileReferenceEntry(parentRef),
				Generation: uint64(parentSeq),
			},
			Path:    path,
			Name:    baseName(path),
			IsDir:   e.IsDirectory(),
			Deleted: !e.IsInUse(),
		}

		// A record with no readable $FILE_NAME still has an identity and still
		// occupies clusters. It is reported rather than dropped: an unnamed
		// record whose clusters changed is evidence, and silence about it is
		// indistinguishable from it not having changed.
		if fname, err := e.GetFileName(); err == nil && fname != nil {
			// A file whose parent chain cannot be followed is filed under
			// OrphanDir by record number, which is not its name. Taking that as
			// the name would read as a rename whenever the parent was readable in
			// the other state.
			if entry.Name == "" || isOrphanPath(path) {
				entry.Name = fname.Name
			}
			entry.Size = int64(fname.RealSize)
		}
		if si, err := e.GetStandardInformation(); err == nil && si != nil {
			entry.Times = vhdimap.Times{
				Created:  si.CreateTime,
				Modified: si.ModifyTime,
				Accessed: si.AccessTime,
				Changed:  si.MFTChangeTime,
			}
		}
		return fn(entry)
	})
	if err != nil {
		return fmt.Errorf("ntfs: walk: %w", err)
	}
	return nil
}

// FileByID returns one record by MFT reference.
//
// The generation is checked. A record whose sequence number has moved on holds
// a different file in the same slot, and returning it is the precise mistake
// the reuse counter exists to prevent, so that case is ErrIdentityReused rather
// than a successful lookup of the wrong file.
//
// The $MFT $BITMAP decides whether the record is live, as it does for a walk.
// A free record that still parses is returned marked Deleted, which is what a
// deleted file's leftover record is; one that does not parse is
// vhdimap.ErrFileNotFound, because a free slot holds no file whatever its bytes
// say. A live record that does not parse is an error of its own: the file may
// well be there.
func (vol *Volume) FileByID(ctx context.Context, id vhdimap.FileID) (vhdimap.FileEntry, error) {
	if err := ctx.Err(); err != nil {
		return vhdimap.FileEntry{}, err
	}
	inUse, err := vol.v.MFTRecordInUse(id.Number)
	if err != nil {
		return vhdimap.FileEntry{}, fmt.Errorf("ntfs: entry %d: %w", id.Number, err)
	}
	e, err := vol.v.GetMFTEntry(id.Number)
	if err != nil {
		if !inUse {
			return vhdimap.FileEntry{}, fmt.Errorf("ntfs: entry %d is free: %w", id.Number, vhdimap.ErrFileNotFound)
		}
		return vhdimap.FileEntry{}, fmt.Errorf("ntfs: entry %d: %w", id.Number, err)
	}
	if isExtensionRecord(e) {
		return vhdimap.FileEntry{}, extensionRecordError(id.Number, e)
	}
	if uint64(e.SequenceNum) != id.Generation {
		return vhdimap.FileEntry{}, fmt.Errorf("ntfs: entry %d has sequence %d, want %d: %w",
			id.Number, e.SequenceNum, id.Generation, vhdimap.ErrIdentityReused)
	}

	entry := vhdimap.FileEntry{
		ID:      id,
		IsDir:   e.IsDirectory(),
		Deleted: !inUse || !e.IsInUse(),
	}
	if p, err := vol.v.PathFor(id.Number); err == nil {
		entry.Path = p
		entry.Name = baseName(p)
	}
	if fname, err := e.GetFileName(); err == nil && fname != nil {
		if entry.Name == "" || isOrphanPath(entry.Path) {
			entry.Name = fname.Name
		}
		entry.Size = int64(fname.RealSize)
		entry.ParentID = vhdimap.FileID{
			Number:     libntfs.FileReferenceEntry(fname.ParentDirectory),
			Generation: uint64(fname.ParentSeqNum),
		}
	}
	if si, err := e.GetStandardInformation(); err == nil && si != nil {
		entry.Times = vhdimap.Times{
			Created:  si.CreateTime,
			Modified: si.ModifyTime,
			Accessed: si.AccessTime,
			Changed:  si.MFTChangeTime,
		}
	}
	return entry, nil
}

// ExtentsForFile returns the disk ranges backing every data stream of a file.
//
// Named streams are included. A file whose only change is inside an alternate
// stream would otherwise intersect nothing and be reported as unchanged, which
// is how a tool misses data deliberately hidden in one.
//
// Resident content -- a small file living inside its own MFT record -- yields
// no range. Its bytes sit in the MFT's clusters, which any other record in the
// same cluster also occupies, so reporting them would attribute one file's
// change to every file that happens to share the cluster.
//
// A stream that cannot be mapped in full fails the call. The part it could not
// place may be the part that changed, and a map without it would call the file
// unchanged on the strength of the rest.
func (vol *Volume) ExtentsForFile(ctx context.Context, id vhdimap.FileID) ([]vhdimap.FileExtent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e, err := vol.v.GetMFTEntry(id.Number)
	if err != nil {
		return nil, fmt.Errorf("ntfs: entry %d: %w", id.Number, err)
	}
	if isExtensionRecord(e) {
		return nil, extensionRecordError(id.Number, e)
	}
	if uint64(e.SequenceNum) != id.Generation {
		return nil, fmt.Errorf("ntfs: entry %d: %w", id.Number, vhdimap.ErrIdentityReused)
	}

	var out []vhdimap.FileExtent
	for _, attr := range e.DataStreams() {
		frags, err := vol.v.AttributeFragments(attr)
		if err != nil {
			return nil, fmt.Errorf("ntfs: entry %d: map %s: %w", id.Number, attr.GetAttributeName(), err)
		}
		for _, f := range frags {
			if f.Resident || f.Length <= 0 {
				continue
			}
			// A hole keeps its position in the stream and loses its location,
			// so the runs after it stay correctly placed.
			ext := vhdimap.FileExtent{FileOffset: f.FileOffset}
			if !f.Sparse {
				ext.ByteRange = vhdimap.ByteRange{Offset: f.StartOffset, Length: f.Length}
			}
			out = append(out, ext)
		}
	}
	return out, nil
}

// RenamesBetween returns the renames the USN journal recorded between two
// markers produced by VolumeState.
//
// NTFS writes a rename as a pair of records, the old name and then the new one,
// both against the same file reference. The pair is matched on that identity
// rather than on adjacency, so other records interleaved between them do not
// break the match.
func (vol *Volume) RenamesBetween(ctx context.Context, from, to string) ([]vhdimap.RenameEvidence, error) {
	lo, err := parseMarker(from)
	if err != nil {
		return nil, err
	}
	hi, err := parseMarker(to)
	if err != nil {
		return nil, err
	}

	type pending struct {
		name   string
		parent vhdimap.FileID
	}
	olds := make(map[vhdimap.FileID]pending)
	var out []vhdimap.RenameEvidence

	err = vol.v.EachUSNRecordContext(ctx, func(rec *libntfs.USNRecord) error {
		if rec.USN < lo || (hi > 0 && rec.USN > hi) {
			return nil
		}
		id := vhdimap.FileID{
			Number:     libntfs.FileReferenceEntry(rec.FileReference),
			Generation: uint64(rec.FileSequence),
		}
		parent := vhdimap.FileID{
			Number:     libntfs.FileReferenceEntry(rec.ParentReference),
			Generation: uint64(rec.ParentSequence),
		}
		switch {
		case rec.Reason&libntfs.USNReasonRenameOldName != 0:
			olds[id] = pending{name: rec.Name, parent: parent}
		case rec.Reason&libntfs.USNReasonRenameNewName != 0:
			// A missing old-name record is ordinary on a busy volume: the
			// journal is circular and the first half may have aged out. The new
			// name still proves a rename happened, so it is reported with an
			// unknown origin rather than discarded.
			old := olds[id]
			delete(olds, id)
			out = append(out, vhdimap.RenameEvidence{
				ID:        id,
				OldName:   old.name,
				NewName:   rec.Name,
				OldParent: old.parent,
				NewParent: parent,
				When:      rec.Timestamp,
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("ntfs: usn journal: %w", err)
	}
	return out, nil
}

// VolumeState returns the highest USN present on this volume, as an opaque
// marker for RenamesBetween.
func (vol *Volume) VolumeState(ctx context.Context) (string, error) {
	var highest int64
	err := vol.v.EachUSNRecordContext(ctx, func(rec *libntfs.USNRecord) error {
		if rec.USN > highest {
			highest = rec.USN
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("ntfs: usn journal: %w", err)
	}
	return "usn:" + strconv.FormatInt(highest, 10), nil
}

func parseMarker(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(strings.TrimPrefix(s, "usn:"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("ntfs: bad journal marker %q: %w", s, err)
	}
	return v, nil
}

func baseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func isOrphanPath(p string) bool {
	return strings.HasPrefix(p, libntfs.OrphanDir+"/")
}

// isExtensionRecord reports whether e holds attributes its base record ran out
// of room for. Such a record is part of that file, not a file: the base record's
// $ATTRIBUTE_LIST brings its attributes in, so the base already maps its
// clusters. libntfs walks it like any other record, filed under OrphanDir for
// want of a name, and taken for a file it read as one added whenever a file
// grew past its record.
func isExtensionRecord(e *libntfs.MFTEntry) bool {
	return e.BaseRecordRef != 0
}

// extensionRecordError says that record n, an extension record, holds no file.
func extensionRecordError(n uint64, e *libntfs.MFTEntry) error {
	return fmt.Errorf("ntfs: entry %d is an extension record of entry %d: %w",
		n, libntfs.FileReferenceEntry(e.BaseRecordRef), vhdimap.ErrFileNotFound)
}
