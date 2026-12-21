// SPDX-License-Identifier: MIT

package change

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/aoiflux/libvhdi/vhdimap"
)

// State names one side of a comparison.
type State string

const (
	StateOlder State = "older"
	StateNewer State = "newer"
)

// Skipped is part of one state a partial walk could not read.
type Skipped struct {
	State State
	vhdimap.WalkSkip
}

// UncomparedReason says why a partial comparison left a file unclassified.
// The values are stable: match on them.
type UncomparedReason string

const (
	// UncomparedRecordUnread means the file's own record lies in part of a
	// state that could not be read, so neither what was delivered of it nor a
	// lookup of it can be trusted to classify it.
	UncomparedRecordUnread UncomparedReason = "record-unread"

	// UncomparedAbsenceUnproven means the file was found in one state only,
	// the other was read in part, and its filesystem cannot look a file up
	// without a walk reaching it. The file may sit in what was not read.
	UncomparedAbsenceUnproven UncomparedReason = "absence-unproven"

	// UncomparedUnreached means the file was found by one state's walk only,
	// but a direct lookup found it live in the other as well, somewhere that
	// state's walk could not reach.
	UncomparedUnreached UncomparedReason = "unreached"

	// UncomparedLookupFailed means the file was found in one state only, and
	// the lookup that would have settled whether it is in the other failed.
	UncomparedLookupFailed UncomparedReason = "lookup-failed"

	// UncomparedRenameUnproven means the file was found in both states under
	// different names, and a directory that would confirm the rename was not
	// read in full: another link to the file may sit there.
	UncomparedRenameUnproven UncomparedReason = "rename-unproven"
)

// Uncompared is a file a partial comparison found but did not classify,
// because what could not be read might change the answer.
type Uncompared struct {
	// Entry is the file in the newer state and Previous in the older. The one
	// for a state the file was not found in is the zero value.
	Entry    vhdimap.FileEntry
	Previous vhdimap.FileEntry

	Reason UncomparedReason

	// Detail is the error behind UncomparedLookupFailed.
	Detail string
}

// walked is what one state's walk delivered, and what it could not read.
type walked struct {
	entries map[vhdimap.FileID]vhdimap.FileEntry
	skips   []vhdimap.WalkSkip

	// The index below is built only when there are skips.
	runs       []recordRun
	unlisted   map[uint64]struct{}
	reached    map[uint64]struct{}
	unknownDir bool
}

type recordRun struct{ first, count uint64 }

func newWalked(entries map[vhdimap.FileID]vhdimap.FileEntry, skips []vhdimap.WalkSkip) *walked {
	w := &walked{entries: entries, skips: skips}
	if !w.partial() {
		return w
	}

	w.unlisted = make(map[uint64]struct{})
	for _, s := range skips {
		switch {
		case s.Records > 0:
			w.runs = append(w.runs, recordRun{first: s.ID.Number, count: s.Records})
		case s.ID.IsZero():
			w.unknownDir = true
		default:
			w.unlisted[s.ID.Number] = struct{}{}
		}
	}
	sort.Slice(w.runs, func(i, j int) bool { return w.runs[i].first < w.runs[j].first })

	// A directory counts as reached when the walk delivered it or anything in
	// it. Derived from the inventory, so a whole walk pays nothing for it.
	w.reached = make(map[uint64]struct{}, len(entries))
	for _, e := range entries {
		w.reached[e.ParentID.Number] = struct{}{}
		if e.IsDir {
			w.reached[e.ID.Number] = struct{}{}
		}
	}
	return w
}

func (w *walked) partial() bool { return len(w.skips) > 0 }

// recordUnread reports whether file number n lies in a run of records this
// state could not read.
func (w *walked) recordUnread(n uint64) bool {
	// Runs may overlap, so every run starting at or before n is a candidate.
	end := sort.Search(len(w.runs), func(i int) bool { return w.runs[i].first > n })
	for _, run := range w.runs[:end] {
		if n-run.first < run.count {
			return true
		}
	}
	return false
}

// readInFull reports whether this state read the whole of the directory its
// entries name as dir: the walk reached it, and no skip covers it.
func (w *walked) readInFull(dir uint64) bool {
	if !w.partial() {
		return true
	}
	if w.unknownDir || w.recordUnread(dir) {
		return false
	}
	if _, ok := w.unlisted[dir]; ok {
		return false
	}
	_, ok := w.reached[dir]
	return ok
}

// partialRule decides which files a partial comparison can classify.
//
// The requirement it exists to meet is that nothing is reported added,
// deleted or renamed because something could not be read. Such a file is
// listed as not compared instead, with the reason.
type partialRule struct {
	older, newer *walked
	from, to     vhdimap.Filesystem
}

// inBoth judges a file both walks delivered.
func (p *partialRule) inBoth(prev, entry vhdimap.FileEntry) UncomparedReason {
	n := entry.ID.Number
	if p.older.recordUnread(n) || p.newer.recordUnread(n) {
		return UncomparedRecordUnread
	}
	// A rename is the old name gone and the new one new. A file with several
	// links is delivered under one of them, so each claim needs the state that
	// would contradict it to have read the directory involved.
	if isRename(prev, entry) &&
		(!p.newer.readInFull(prev.ParentID.Number) || !p.older.readInFull(entry.ParentID.Number)) {
		return UncomparedRenameUnproven
	}
	return ""
}

// onlyInNewer judges a file the newer walk delivered and the older did not.
func (p *partialRule) onlyInNewer(ctx context.Context, id vhdimap.FileID) (UncomparedReason, string) {
	return p.oneSided(ctx, id, p.newer, p.older, p.from)
}

// onlyInOlder judges a file the older walk delivered and the newer did not.
func (p *partialRule) onlyInOlder(ctx context.Context, id vhdimap.FileID) (UncomparedReason, string) {
	return p.oneSided(ctx, id, p.older, p.newer, p.to)
}

// oneSided decides whether a file found in one state is proven absent from
// the other. Only then does added or deleted stand.
func (p *partialRule) oneSided(ctx context.Context, id vhdimap.FileID, own, other *walked, otherFS vhdimap.Filesystem) (UncomparedReason, string) {
	if own.recordUnread(id.Number) || other.recordUnread(id.Number) {
		return UncomparedRecordUnread, ""
	}
	if !other.partial() {
		return "", ""
	}
	if !otherFS.Capabilities().DirectLookup {
		return UncomparedAbsenceUnproven, ""
	}
	e, err := otherFS.FileByID(ctx, id)
	switch {
	case err == nil && !e.Deleted:
		return UncomparedUnreached, ""
	case err == nil, errors.Is(err, vhdimap.ErrFileNotFound), errors.Is(err, vhdimap.ErrIdentityReused):
		return "", ""
	default:
		return UncomparedLookupFailed, err.Error()
	}
}

func isRename(prev, entry vhdimap.FileEntry) bool {
	return prev.Name != entry.Name || prev.ParentID != entry.ParentID
}

// partialNotes explains a partial result to a reader of the report.
func partialNotes(older, newer *walked) []string {
	var notes []string
	for _, side := range []struct {
		state State
		w     *walked
	}{{StateOlder, older}, {StateNewer, newer}} {
		if !side.w.partial() {
			continue
		}
		notes = append(notes, fmt.Sprintf(
			"the %s state was read in part: %d regions could not be read, and a file they may hold "+
				"is listed as not compared rather than reported as changed", side.state, len(side.w.skips)))
	}
	return notes
}

func skippedOf(older, newer *walked) []Skipped {
	out := make([]Skipped, 0, len(older.skips)+len(newer.skips))
	for _, s := range older.skips {
		out = append(out, Skipped{State: StateOlder, WalkSkip: s})
	}
	for _, s := range newer.skips {
		out = append(out, Skipped{State: StateNewer, WalkSkip: s})
	}
	return out
}
