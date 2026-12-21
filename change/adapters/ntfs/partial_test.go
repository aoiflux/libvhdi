// SPDX-License-Identifier: MIT

package ntfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"unicode/utf16"

	"github.com/aoiflux/libntfs"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// The on-disk layout of the attributes these tests write, from the NTFS format
// rather than from libntfs, so the tests check the library's reading of it.
const (
	ntfsAttrStandardInfo  = 0x10
	ntfsAttrFileName      = 0x30
	ntfsAttrBitmap        = 0xB0
	ntfsResidentHeader    = 24
	ntfsStandardInfoSize  = 48
	ntfsFileNameFixedSize = 66
	ntfsNamespaceWin32    = 1
	ntfsRecordIsDir       = 0x0002
	ntfsDirFileAttribute  = 0x10000000 // FILE_NAME_INDEX_PRESENT
	ntfsRootRecord        = 5
	ntfsMFTClusters       = 4
	ntfsRecordsPerCluster = ntfsClusterSize / ntfsRecordSize
)

// The records of the two-state volume the partial tests compare.
const (
	recFreedLeftover = 10 // a deleted file's record: free, still parses
	recOld           = 11 // old.txt: deleted between the states
	recDocs          = 12 // DOCS: torn in the newer state
	recDocsFile      = 13 // DOCS/a.txt: modified
	recLost          = 14 // lost.txt: blanked in the newer state, still live
	recNew           = 15 // new.txt: added

	clusterDocsFile = 9
	clusterNew      = 10
	clusterOld      = 11
	clusterLost     = 12
)

func residentAttr(typ uint32, value []byte) []byte {
	attr := make([]byte, (ntfsResidentHeader+len(value)+7)&^7)
	binary.LittleEndian.PutUint32(attr[0:], typ)
	binary.LittleEndian.PutUint32(attr[4:], uint32(len(attr)))
	binary.LittleEndian.PutUint16(attr[10:], ntfsResidentHeader) // name offset
	binary.LittleEndian.PutUint32(attr[16:], uint32(len(value)))
	binary.LittleEndian.PutUint16(attr[20:], ntfsResidentHeader) // value offset
	copy(attr[ntfsResidentHeader:], value)
	return attr
}

func fileNameValue(parent uint64, name string, dir bool) []byte {
	units := utf16.Encode([]rune(name))
	v := make([]byte, ntfsFileNameFixedSize+2*len(units))
	binary.LittleEndian.PutUint64(v[0:], parent|1<<48) // every record here has sequence 1
	if dir {
		binary.LittleEndian.PutUint32(v[56:], ntfsDirFileAttribute)
	}
	v[64] = byte(len(units))
	v[65] = ntfsNamespaceWin32
	for i, u := range units {
		binary.LittleEndian.PutUint16(v[ntfsFileNameFixedSize+2*i:], u)
	}
	return v
}

// namedRecord builds a file or directory record named name in parent, with
// one cluster of data when dataCluster is not zero.
func namedRecord(t *testing.T, number uint32, seq, flags uint16, parent uint64, name string, dataCluster int64) []byte {
	t.Helper()
	attrs := [][]byte{
		residentAttr(ntfsAttrStandardInfo, make([]byte, ntfsStandardInfoSize)),
		residentAttr(ntfsAttrFileName, fileNameValue(parent, name, flags&ntfsRecordIsDir != 0)),
	}
	if dataCluster != 0 {
		attrs = append(attrs, nonResidentAttr(ntfsAttrData, []libntfs.DataRun{{StartCluster: dataCluster, LengthClusters: 1}}))
	}
	return fileRecord(t, number, seq, flags, attrs...)
}

// ntfsVolume lays out a volume whose $MFT holds sixteen records, those given
// and its own, with a $BITMAP marking live ones in use.
func ntfsVolume(t *testing.T, live []uint32, records map[uint32][]byte) []byte {
	t.Helper()
	img := ntfsImage(t, []libntfs.DataRun{{StartCluster: ntfsMFTCluster, LengthClusters: 1}})

	bitmap := make([]byte, ntfsMFTClusters*ntfsRecordsPerCluster/8)
	for _, n := range append([]uint32{0}, live...) {
		bitmap[n/8] |= 1 << (n % 8)
	}
	mft := fileRecord(t, 0, 1, ntfsRecordInUse,
		residentAttr(ntfsAttrStandardInfo, make([]byte, ntfsStandardInfoSize)),
		residentAttr(ntfsAttrFileName, fileNameValue(ntfsRootRecord, "$MFT", false)),
		nonResidentAttr(ntfsAttrData, []libntfs.DataRun{{StartCluster: ntfsMFTCluster, LengthClusters: ntfsMFTClusters}}),
		residentAttr(ntfsAttrBitmap, bitmap))

	base := ntfsMFTCluster * ntfsClusterSize
	copy(img[base:], mft)
	for n, rec := range records {
		copy(img[base+int(n)*ntfsRecordSize:], rec)
	}
	return img
}

// tear breaks a record's update sequence, as a write interrupted part way
// through it leaves it.
func tear(rec []byte) []byte {
	binary.LittleEndian.PutUint16(rec[ntfsSectorSize-2:], 0xBEEF)
	return rec
}

// partialStates builds the older and newer states of one volume. Between them
// old.txt is deleted, new.txt added and DOCS/a.txt written, and the newer state
// is damaged: DOCS's record is torn and lost.txt's blanked while still in use.
func partialStates(t *testing.T) (older, newer []byte) {
	t.Helper()
	const inUse, dir = ntfsRecordInUse, ntfsRecordInUse | ntfsRecordIsDir
	root := namedRecord(t, ntfsRootRecord, 1, dir, ntfsRootRecord, ".", 0)
	docs := namedRecord(t, recDocs, 1, dir, ntfsRootRecord, "DOCS", 0)
	docsFile := namedRecord(t, recDocsFile, 1, inUse, recDocs, "a.txt", clusterDocsFile)

	older = ntfsVolume(t, []uint32{ntfsRootRecord, recOld, recDocs, recDocsFile, recLost}, map[uint32][]byte{
		ntfsRootRecord: root,
		recOld:         namedRecord(t, recOld, 1, inUse, ntfsRootRecord, "old.txt", clusterOld),
		recDocs:        docs,
		recDocsFile:    docsFile,
		recLost:        namedRecord(t, recLost, 1, inUse, ntfsRootRecord, "lost.txt", clusterLost),
	})
	newer = ntfsVolume(t, []uint32{ntfsRootRecord, recDocs, recDocsFile, recLost, recNew}, map[uint32][]byte{
		ntfsRootRecord:   root,
		recFreedLeftover: namedRecord(t, recFreedLeftover, 1, 0, ntfsRootRecord, "leftover.txt", 0),
		recOld:           namedRecord(t, recOld, 2, 0, ntfsRootRecord, "old.txt", clusterOld),
		recDocs:          tear(namedRecord(t, recDocs, 1, dir, ntfsRootRecord, "DOCS", 0)),
		recDocsFile:      docsFile,
		recNew:           namedRecord(t, recNew, 1, inUse, ntfsRootRecord, "new.txt", clusterNew),
	})
	return older, newer
}

func openImage(t *testing.T, img []byte) *Volume {
	t.Helper()
	vol, err := Open(bytes.NewReader(img), 0, int64(len(img)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

func entriesByNumber(t *testing.T, walk func(func(vhdimap.FileEntry) error) error) map[uint64]vhdimap.FileEntry {
	t.Helper()
	out := map[uint64]vhdimap.FileEntry{}
	if err := walk(func(e vhdimap.FileEntry) error {
		out[e.ID.Number] = e
		return nil
	}); err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}

// TestOrphanKeepsItsOwnName: libntfs files a record whose parent cannot be
// followed under /$ORPHAN/<record number>. That path is the walk's, but the
// name is still the file's own, and taking the record number for it made the
// file read as renamed against a state whose parent was readable.
func TestOrphanKeepsItsOwnName(t *testing.T) {
	// DOCS's record is free, so a.txt's parent chain is broken on a volume that
	// is otherwise sound: the strict walk accepts it.
	img := ntfsVolume(t, []uint32{ntfsRootRecord, recDocsFile}, map[uint32][]byte{
		ntfsRootRecord: namedRecord(t, ntfsRootRecord, 1, ntfsRecordInUse|ntfsRecordIsDir, ntfsRootRecord, ".", 0),
		recDocsFile:    namedRecord(t, recDocsFile, 1, ntfsRecordInUse, recDocs, "a.txt", clusterDocsFile),
	})
	vol := openImage(t, img)

	got := entriesByNumber(t, func(fn func(vhdimap.FileEntry) error) error {
		return vol.WalkFiles(context.Background(), fn)
	})[recDocsFile]

	if got.Path != libntfs.OrphanDir+"/13" {
		t.Errorf("Path = %q, want it filed under %s", got.Path, libntfs.OrphanDir)
	}
	if got.Name != "a.txt" || got.ParentID.Number != recDocs {
		t.Errorf("Name = %q, parent %d; want a.txt in record %d", got.Name, got.ParentID.Number, recDocs)
	}

	byID, err := vol.FileByID(context.Background(), got.ID)
	if err != nil || byID.Name != "a.txt" {
		t.Errorf("FileByID = %q, %v; want a.txt", byID.Name, err)
	}
}

// TestPartialWalkReportsWhatTheStrictWalkRefuses: the damage that fails the
// default walk is listed instead, record by record, and everything else is
// delivered.
func TestPartialWalkReportsWhatTheStrictWalkRefuses(t *testing.T) {
	_, newer := partialStates(t)
	vol := openImage(t, newer)

	if err := vol.WalkFiles(context.Background(), func(vhdimap.FileEntry) error { return nil }); err == nil {
		t.Fatal("the strict walk accepted a torn live record")
	}

	var skips []vhdimap.WalkSkip
	got := entriesByNumber(t, func(fn func(vhdimap.FileEntry) error) error {
		var err error
		skips, err = vol.WalkFilesPartial(context.Background(), fn)
		return err
	})

	want := []vhdimap.WalkSkip{
		{ID: vhdimap.FileID{Number: recDocs}, Records: 1, Reason: string(libntfs.SkipTornRecord)},
		{ID: vhdimap.FileID{Number: recLost}, Records: 1, Reason: string(libntfs.SkipCorruptRecord)},
	}
	if len(skips) != len(want) {
		t.Fatalf("skips = %+v, want %+v", skips, want)
	}
	for i := range want {
		s := skips[i]
		s.Detail = ""
		if s != want[i] {
			t.Errorf("skip %d = %+v, want %+v", i, skips[i], want[i])
		}
		if skips[i].Detail == "" {
			t.Errorf("skip %d carries no detail", i)
		}
	}

	for _, n := range []uint64{0, ntfsRootRecord, recDocsFile, recNew} {
		if _, ok := got[n]; !ok {
			t.Errorf("record %d was not delivered", n)
		}
	}
	for _, n := range []uint64{recDocs, recLost} {
		if _, ok := got[n]; ok {
			t.Errorf("record %d was delivered although it was skipped", n)
		}
	}
	if e := got[recDocsFile]; e.Name != "a.txt" {
		t.Errorf("a.txt under a torn directory is named %q", e.Name)
	}
}

// TestFileByIDTellsAGoneFileFromAnUnreadableOne is what lets a partial
// comparison call a file deleted or added at all.
func TestFileByIDTellsAGoneFileFromAnUnreadableOne(t *testing.T) {
	_, newer := partialStates(t)
	vol := openImage(t, newer)
	ctx := context.Background()

	if !vol.Capabilities().DirectLookup {
		t.Fatal("DirectLookup is off")
	}
	for _, tc := range []struct {
		name    string
		id      vhdimap.FileID
		deleted bool
		want    error
	}{
		{"live", vhdimap.FileID{Number: recDocsFile, Generation: 1}, false, nil},
		{"free, still parsing", vhdimap.FileID{Number: recFreedLeftover, Generation: 1}, true, nil},
		{"free and reused", vhdimap.FileID{Number: recOld, Generation: 1}, false, vhdimap.ErrIdentityReused},
		{"free and blank", vhdimap.FileID{Number: 9, Generation: 1}, false, vhdimap.ErrFileNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := vol.FileByID(ctx, tc.id)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if err == nil && e.Deleted != tc.deleted {
				t.Errorf("Deleted = %v, want %v", e.Deleted, tc.deleted)
			}
		})
	}

	for _, n := range []uint64{recDocs, recLost} {
		_, err := vol.FileByID(ctx, vhdimap.FileID{Number: n, Generation: 1})
		if err == nil || errors.Is(err, vhdimap.ErrFileNotFound) || errors.Is(err, vhdimap.ErrIdentityReused) {
			t.Errorf("record %d, live and unreadable: err = %v, want an error that proves nothing", n, err)
		}
	}
}

// TestSkipRunsMergeNeighbours: libntfs reports each record; a cluster of them
// lost together reads better as one run, but only when nothing tells them
// apart.
func TestSkipRunsMergeNeighbours(t *testing.T) {
	var runs skipRuns
	cause := errors.New("bad sector")
	runs.add("", 20, "read-error", cause)
	runs.add("", 21, "read-error", cause)
	runs.add("", 22, "read-error", cause)
	runs.add("", 23, "torn-record", cause)
	runs.add("", 25, "torn-record", cause)
	runs.add("/a", 26, "partial-record", cause)
	runs.add("/b", 27, "partial-record", cause)

	want := []struct {
		first, count uint64
		path         string
	}{{20, 3, ""}, {23, 1, ""}, {25, 1, ""}, {26, 1, "/a"}, {27, 1, "/b"}}
	if len(runs.skips) != len(want) {
		t.Fatalf("runs = %+v, want %d of them", runs.skips, len(want))
	}
	for i, w := range want {
		s := runs.skips[i]
		if s.ID.Number != w.first || s.Records != w.count || s.Path != w.path || s.Detail != "bad sector" {
			t.Errorf("run %d = %+v, want %d+%d at %q", i, s, w.first, w.count, w.path)
		}
	}
}

// NTFSPartialStates hands the two-state volume to the external tests, which can
// import package change where this package's tests cannot: change imports it.
func NTFSPartialStates(t *testing.T) (older, newer []byte, written []vhdimap.ByteRange) {
	older, newer = partialStates(t)
	written = []vhdimap.ByteRange{
		{Offset: clusterDocsFile * ntfsClusterSize, Length: ntfsClusterSize},
		{Offset: clusterNew * ntfsClusterSize, Length: ntfsClusterSize},
	}
	return older, newer, written
}
