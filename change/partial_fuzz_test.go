// SPDX-License-Identifier: MIT

package change_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sort"
	"testing"

	"github.com/aoiflux/libvhdi/change"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// The model's shape. Small numbers keep a failing case readable; the fuzzer
// supplies the variety.
const (
	modelMaxDirs      = 8
	modelMaxFiles     = 30
	modelFirstFile    = 100
	modelRoot         = 1
	modelBlocksPerID  = 4
	modelPercent      = 100
	modelDirSkipOdds  = 15 // percent of directories whose listing fails
	modelAnonSkipOdds = 20 // percent of those the walk cannot name
	modelRunOdds      = 25 // percent of states with a run of unreadable records
	modelTornOdds     = 30 // percent of unreadable records still delivered in part
)

// truthFile is a file or directory as it really is in one state.
type truthFile struct {
	id      vhdimap.FileID
	parent  uint64
	name    string
	isDir   bool
	touched bool
}

func (f truthFile) link() string { return fmt.Sprintf("%d/%s", f.parent, f.name) }

// partialModel is a volume in two states, the truth about both, and fakes
// that deliver what a damaged walk of each would.
type partialModel struct {
	older, newer map[uint64]truthFile // by file number
	from, to     *fakeFS
	written      []vhdimap.ByteRange
}

func newPartialModel(seed uint64) *partialModel {
	rng := rand.New(rand.NewPCG(seed, seed^0x9E3779B97F4A7C15))
	chance := func(percent int) bool { return rng.IntN(modelPercent) < percent }

	m := &partialModel{older: map[uint64]truthFile{}, newer: map[uint64]truthFile{}}

	// Directories exist unchanged in both states, so every rename moves a file
	// between directories both states hold.
	dirs := 1 + rng.IntN(modelMaxDirs)
	parentOf := map[uint64]uint64{modelRoot: 0}
	for d := uint64(modelRoot + 1); d <= uint64(dirs); d++ {
		parentOf[d] = 1 + rng.Uint64N(d-1)
		dir := truthFile{id: vhdimap.FileID{Number: d, Generation: 1}, parent: parentOf[d], name: fmt.Sprintf("d%d", d), isDir: true}
		m.older[d], m.newer[d] = dir, dir
	}
	randomDir := func() uint64 { return 1 + rng.Uint64N(uint64(dirs)) }

	files := uint64(rng.IntN(modelMaxFiles + 1))
	for n := uint64(modelFirstFile); n < modelFirstFile+files; n++ {
		f := truthFile{id: vhdimap.FileID{Number: n, Generation: 1}, parent: randomDir(), name: fmt.Sprintf("f%d", n)}
		switch roll := rng.IntN(modelPercent); {
		case roll < 20: // added
			f.touched = true
			m.newer[n] = f
		case roll < 35: // deleted
			m.older[n] = f
		case roll < 50: // renamed, perhaps modified too
			m.older[n] = f
			f.parent, f.name, f.touched = randomDir(), f.name+"-renamed", chance(50)
			m.newer[n] = f
		case roll < 60: // record reused by a different file
			m.older[n] = f
			f.id.Generation, f.touched = 2, true
			m.newer[n] = f
		case roll < 75: // modified
			m.older[n] = f
			f.touched = true
			m.newer[n] = f
		default: // unchanged
			m.older[n], m.newer[n] = f, f
		}
	}

	lookups := chance(50)
	m.from = m.damage(rng, m.older, parentOf, lookups)
	m.to = m.damage(rng, m.newer, parentOf, lookups)

	for _, f := range m.newer {
		if f.touched {
			m.written = append(m.written, extentOf(f.id))
		}
	}
	// A range no file owns keeps the comparison from ending early on an empty
	// set, which would make every seed without a touched file vacuous.
	m.written = append(m.written, r(1<<40, blk))
	return m
}

func extentOf(id vhdimap.FileID) vhdimap.ByteRange {
	return r(int64(id.Number*modelBlocksPerID+id.Generation)*blk, blk)
}

// damage builds the fake for one state, hiding what a damaged walk would not
// deliver and recording what it would report as skipped.
func (m *partialModel) damage(rng *rand.Rand, truth map[uint64]truthFile, parentOf map[uint64]uint64, lookups bool) *fakeFS {
	chance := func(percent int) bool { return rng.IntN(modelPercent) < percent }
	fs := newFake("model", vol)
	if lookups {
		fs.lookups()
	}

	unlisted := map[uint64]bool{}
	for d := range parentOf {
		if !chance(modelDirSkipOdds) {
			continue
		}
		unlisted[d] = true
		skip := vhdimap.WalkSkip{ID: vhdimap.FileID{Number: d}, Reason: "read-error"}
		if chance(modelAnonSkipOdds) {
			skip.ID = vhdimap.FileID{}
		}
		fs.skip(skip)
	}
	// An entry is hidden when any directory above it could not be listed.
	hiddenBelow := func(parent uint64) bool {
		for d := parent; d != 0; d = parentOf[d] {
			if unlisted[d] {
				return true
			}
		}
		return false
	}

	var runFirst, runCount uint64
	if chance(modelRunOdds) {
		runFirst = 1 + rng.Uint64N(modelFirstFile+modelMaxFiles)
		runCount = 1 + rng.Uint64N(4)
		fs.skipRecords(runFirst, runCount)
	}
	inRun := func(n uint64) bool { return n >= runFirst && n-runFirst < runCount }

	for _, f := range truth {
		path := fmt.Sprintf("/%s", f.link())
		fs.add(f.id.Number, f.id.Generation, path, f.parent, extentOf(f.id).Offset, blk)
		if f.isDir {
			fs.markDir(f.id.Number, f.id.Generation)
		}
		torn := inRun(f.id.Number) && chance(modelTornOdds)
		if hiddenBelow(f.parent) || (inRun(f.id.Number) && !torn) {
			fs.hide(f.id.Number, f.id.Generation)
		}
	}
	return fs
}

func (m *partialModel) delivered(fs *fakeFS, id vhdimap.FileID) bool {
	_, ok := fs.files[id]
	return ok
}

// check holds the result to the truth: nothing claimed that did not happen,
// and nothing that happened and was seen left out of both lists.
func (m *partialModel) check(t *testing.T, d *change.VolumeDiff) {
	t.Helper()
	inOlder := func(id vhdimap.FileID) (truthFile, bool) {
		f, ok := m.older[id.Number]
		return f, ok && f.id == id
	}
	inNewer := func(id vhdimap.FileID) (truthFile, bool) {
		f, ok := m.newer[id.Number]
		return f, ok && f.id == id
	}

	claimed := map[vhdimap.FileID]bool{}
	for _, c := range d.Changes {
		id := c.Entry.ID
		if id.IsZero() {
			id = c.Previous.ID
		}
		claimed[id] = true
		was, before := inOlder(id)
		now, after := inNewer(id)
		switch c.Kind {
		case change.KindAdded:
			if before || !after {
				t.Errorf("%v reported added; in older %v, in newer %v", id, before, after)
			}
		case change.KindDeleted:
			if !before || after {
				t.Errorf("%v reported deleted; in older %v, in newer %v", id, before, after)
			}
		case change.KindRenamed:
			if !before || !after || was.link() == now.link() {
				t.Errorf("%v reported renamed; older %+v (%v), newer %+v (%v)", id, was, before, now, after)
			}
		case change.KindModified:
			if !before || !after || !now.touched || was.link() != now.link() {
				t.Errorf("%v reported modified; older %+v (%v), newer %+v (%v)", id, was, before, now, after)
			}
		}
	}
	for _, u := range d.NotCompared {
		id := u.Entry.ID
		if id.IsZero() {
			id = u.Previous.ID
		}
		if claimed[id] {
			t.Errorf("%v is both reported changed and not compared", id)
		}
		claimed[id] = true
	}

	// Every change a walk saw must be accounted for, either way.
	expect := func(id vhdimap.FileID, what string) {
		if !claimed[id] && (m.delivered(m.from, id) || m.delivered(m.to, id)) {
			t.Errorf("%v was %s and seen by a walk, but is neither reported nor listed as not compared", id, what)
		}
	}
	for n, now := range m.newer {
		was, before := m.older[n]
		switch {
		case !before || was.id != now.id:
			expect(now.id, "added")
		case was.link() != now.link():
			expect(now.id, "renamed")
		case now.touched:
			expect(now.id, "modified")
		}
	}
	for n, was := range m.older {
		if now, after := m.newer[n]; !after || now.id != was.id {
			expect(was.id, "deleted")
		}
	}
}

func modelSummary(m *partialModel) string {
	var lines []string
	for _, side := range []struct {
		name string
		fs   *fakeFS
	}{{"older", m.from}, {"newer", m.to}} {
		lines = append(lines, fmt.Sprintf("%s: lookups=%v skips=%+v", side.name, side.fs.caps.DirectLookup, side.fs.skips))
		var ids []string
		for id := range side.fs.unwalked {
			ids = append(ids, fmt.Sprint(id))
		}
		sort.Strings(ids)
		lines = append(lines, fmt.Sprintf("  hidden: %v", ids))
	}
	return fmt.Sprint(lines)
}

// FuzzPartialComparisonNeverMisclassifies is the property the feature rests on:
// whatever could not be read, a partial comparison reports no file added,
// deleted, renamed or modified that was not.
func FuzzPartialComparisonNeverMisclassifies(f *testing.F) {
	for seed := range uint64(64) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed uint64) {
		m := newPartialModel(seed)
		d, err := change.Diff(context.Background(), m.from, m.to, m.written, partial)
		if err != nil {
			t.Fatalf("Diff: %v", err)
		}
		m.check(t, d)
		if t.Failed() {
			t.Logf("model: %s", modelSummary(m))
		}

		// Without damage the option changes nothing.
		if len(m.from.skips) == 0 && len(m.to.skips) == 0 {
			fresh := newPartialModel(seed)
			want, err := change.Diff(context.Background(), fresh.from, fresh.to, fresh.written, nil)
			if err != nil {
				t.Fatalf("default Diff: %v", err)
			}
			if got, want := sortedSummary(d), sortedSummary(want); got != want {
				t.Errorf("partial on a whole volume = %s, default = %s", got, want)
			}
		}
	})
}

func sortedSummary(d *change.VolumeDiff) string {
	var out []string
	for _, c := range d.Changes {
		id := c.Entry.ID
		if id.IsZero() {
			id = c.Previous.ID
		}
		out = append(out, fmt.Sprintf("%s:%v", c.Kind, id))
	}
	sort.Strings(out)
	return fmt.Sprint(out)
}
