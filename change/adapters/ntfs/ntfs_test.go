// SPDX-License-Identifier: MIT

package ntfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/aoiflux/libntfs"
	"github.com/aoiflux/libvhdi/vhdimap"
)

// A 64 KiB NTFS volume: sixteen 4 KiB clusters with the $MFT at cluster 4.
const (
	ntfsSectorSize        = 512
	ntfsClusterSize       = 4096
	ntfsSectorsPerCluster = ntfsClusterSize / ntfsSectorSize
	ntfsClusters          = 16
	ntfsMFTCluster        = 4
	ntfsRecordSize        = 1024
	ntfsRecordSizeCode    = 0xF6 // -10: records are 2^10 bytes
	ntfsIndexSizeCode     = 0xF4 // -12: index blocks are 2^12 bytes
	ntfsAttrData          = 0x80
	ntfsAttrEnd           = 0xFFFFFFFF
	ntfsNonResidentHeader = 64
	ntfsRecordInUse       = 0x0001
	ntfsUpdateSeqOffset   = 48
	ntfsUpdateSeqCount    = ntfsRecordSize/ntfsSectorSize + 1
	ntfsFirstAttrOffset   = (ntfsUpdateSeqOffset + 2*ntfsUpdateSeqCount + 7) &^ 7
)

// ntfsImage builds an openable volume whose $MFT record 0 carries mftRuns as
// its $DATA run list, written as given so it can describe an $MFT the volume
// cannot hold.
func ntfsImage(t *testing.T, mftRuns []libntfs.DataRun) []byte {
	t.Helper()
	img := make([]byte, ntfsClusters*ntfsClusterSize)

	bs := img[:ntfsSectorSize]
	copy(bs[0:], "\xEB\x52\x90NTFS    ")
	binary.LittleEndian.PutUint16(bs[11:], ntfsSectorSize)
	bs[13] = ntfsSectorsPerCluster
	binary.LittleEndian.PutUint64(bs[40:], ntfsClusters*ntfsSectorsPerCluster)
	binary.LittleEndian.PutUint64(bs[48:], ntfsMFTCluster)
	binary.LittleEndian.PutUint64(bs[56:], ntfsMFTCluster)
	bs[64] = ntfsRecordSizeCode
	bs[68] = ntfsIndexSizeCode
	binary.LittleEndian.PutUint64(bs[72:], 0xC0FFEE)
	bs[510], bs[511] = 0x55, 0xAA

	copy(img[ntfsMFTCluster*ntfsClusterSize:], mftRecord(t, mftRuns))
	return img
}

// mftRecord builds the $MFT's own record: a non-resident unnamed $DATA
// attribute over runs, fixup-stamped as NTFS writes it.
func mftRecord(t *testing.T, runs []libntfs.DataRun) []byte {
	t.Helper()
	return fileRecord(t, 0, 1, ntfsRecordInUse, nonResidentAttr(ntfsAttrData, runs))
}

// fileRecord lays out one MFT record from encoded attributes, in the order
// given, and stamps its header and update sequence as NTFS writes them.
func fileRecord(t *testing.T, number uint32, seq, flags uint16, attrs ...[]byte) []byte {
	t.Helper()
	rec := make([]byte, ntfsRecordSize)

	end := ntfsFirstAttrOffset
	for _, a := range attrs {
		if end+len(a)+4 > ntfsRecordSize {
			t.Fatalf("record %d: %d more attribute bytes do not fit", number, len(a))
		}
		copy(rec[end:], a)
		end += len(a)
	}
	binary.LittleEndian.PutUint32(rec[end:], ntfsAttrEnd)

	copy(rec[0:], "FILE")
	binary.LittleEndian.PutUint16(rec[4:], ntfsUpdateSeqOffset)
	binary.LittleEndian.PutUint16(rec[6:], ntfsUpdateSeqCount)
	binary.LittleEndian.PutUint16(rec[16:], seq)
	binary.LittleEndian.PutUint16(rec[18:], 1) // hard links
	binary.LittleEndian.PutUint16(rec[20:], ntfsFirstAttrOffset)
	binary.LittleEndian.PutUint16(rec[22:], flags)
	binary.LittleEndian.PutUint32(rec[24:], uint32((end+4+7)&^7))
	binary.LittleEndian.PutUint32(rec[28:], ntfsRecordSize)
	binary.LittleEndian.PutUint16(rec[40:], uint16(len(attrs)+1)) // next attribute ID
	binary.LittleEndian.PutUint32(rec[44:], number)

	// The update sequence array keeps each sector's last two bytes, which the
	// sequence number then overwrites; a reader checks and restores them.
	const usn = 0x0001
	binary.LittleEndian.PutUint16(rec[ntfsUpdateSeqOffset:], usn)
	for i := range ntfsUpdateSeqCount - 1 {
		tail := (i+1)*ntfsSectorSize - 2
		copy(rec[ntfsUpdateSeqOffset+2+2*i:], rec[tail:tail+2])
		binary.LittleEndian.PutUint16(rec[tail:], usn)
	}
	return rec
}

// nonResidentAttr encodes an unnamed attribute whose value lies in runs.
func nonResidentAttr(typ uint32, runs []libntfs.DataRun) []byte {
	var clusters uint64
	for _, r := range runs {
		clusters += r.LengthClusters
	}
	runlist := libntfs.EncodeRunlist(runs)
	attr := make([]byte, (ntfsNonResidentHeader+len(runlist)+7)&^7)
	binary.LittleEndian.PutUint32(attr[0:], typ)
	binary.LittleEndian.PutUint32(attr[4:], uint32(len(attr)))
	attr[8] = 1 // non-resident
	binary.LittleEndian.PutUint16(attr[10:], ntfsNonResidentHeader)
	binary.LittleEndian.PutUint64(attr[24:], clusters-1) // last VCN
	binary.LittleEndian.PutUint16(attr[32:], ntfsNonResidentHeader)
	size := clusters * ntfsClusterSize
	binary.LittleEndian.PutUint64(attr[40:], size) // allocated
	binary.LittleEndian.PutUint64(attr[48:], size) // real
	binary.LittleEndian.PutUint64(attr[56:], size) // initialised
	copy(attr[ntfsNonResidentHeader:], runlist)
	return attr
}

// TestOpenRefusesAnMFTRunListOutsideTheVolume: libntfs opens such a volume and
// reports the damage on the side. The records the run list cannot locate are
// then skipped by the walk without a word, and every file in them would be
// reported deleted.
func TestOpenRefusesAnMFTRunListOutsideTheVolume(t *testing.T) {
	for _, tc := range []struct {
		name string
		runs []libntfs.DataRun
	}{
		{"longer than the volume", []libntfs.DataRun{{StartCluster: ntfsMFTCluster, LengthClusters: 1 << 40}}},
		{"starting past its end", []libntfs.DataRun{{StartCluster: 1 << 30, LengthClusters: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vol, err := Open(bytes.NewReader(ntfsImage(t, tc.runs)), 0, ntfsClusters*ntfsClusterSize)
			if err == nil {
				vol.Close()
				t.Fatal("Open accepted an $MFT run list the volume cannot hold")
			}
			if !errors.Is(err, libntfs.ErrInvalidMFTRuns) {
				t.Errorf("err = %v, want one wrapping libntfs.ErrInvalidMFTRuns", err)
			}
		})
	}
}

func TestOpenAcceptsASoundMFTRunList(t *testing.T) {
	runs := []libntfs.DataRun{{StartCluster: ntfsMFTCluster, LengthClusters: 1}}

	vol, err := Open(bytes.NewReader(ntfsImage(t, runs)), 0, ntfsClusters*ntfsClusterSize)
	if err != nil {
		t.Fatalf("Open refused a sound volume: %v", err)
	}
	if err := vol.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// TestDefaultWalkIsStrict pins the option that makes a live MFT record the walk
// cannot deliver whole fail it. Without it libntfs passes over such a record in
// silence, and the file it held reads as deleted. libntfs's own tests cover what
// the option does; this one covers that the adapter asks for it.
func TestDefaultWalkIsStrict(t *testing.T) {
	if !strictWalkConfig().StopOnReadError {
		t.Error("StopOnReadError is off, so a lost MFT record would leave the walk in silence")
	}
}

// The layout of a record that has outgrown itself, from the NTFS format.
const (
	ntfsAttrAttributeList   = 0x20
	ntfsBaseRecordRefOffset = 32 // in the record header; zero in a base record
	ntfsAttrListEntrySize   = 32 // 26 bytes, padded to 8
	ntfsAttrListNameOffset  = 26
)

// The records of a volume where grown.bin's $DATA moves into an extension
// record between the two states, as NTFS does once a base record is full.
const (
	recGrown          = 13
	recGrownExtension = 14

	clusterGrownBefore = 9
	clusterGrownAfter  = 12
)

// attributeListEntry encodes the $ATTRIBUTE_LIST entry that places an unnamed
// attribute of type typ, from VCN 0, in record holder.
func attributeListEntry(typ uint32, holder uint64) []byte {
	e := make([]byte, ntfsAttrListEntrySize)
	binary.LittleEndian.PutUint32(e[0:], typ)
	binary.LittleEndian.PutUint16(e[4:], ntfsAttrListEntrySize)
	e[7] = ntfsAttrListNameOffset
	binary.LittleEndian.PutUint64(e[16:], holder|1<<48) // sequence 1
	return e
}

// extensionRecord builds a live extension record of base holding attrs.
func extensionRecord(t *testing.T, number uint32, base uint64, attrs ...[]byte) []byte {
	t.Helper()
	rec := fileRecord(t, number, 1, ntfsRecordInUse, attrs...)
	binary.LittleEndian.PutUint64(rec[ntfsBaseRecordRefOffset:], base|1<<48)
	return rec
}

// grownStates builds the two states: grown.bin keeps its $DATA in its own
// record, then the newer state finds it in an extension record and written at
// a new cluster.
func grownStates(t *testing.T) (older, newer []byte) {
	t.Helper()
	root := namedRecord(t, ntfsRootRecord, 1, ntfsRecordInUse|ntfsRecordIsDir, ntfsRootRecord, ".", 0)
	older = ntfsVolume(t, []uint32{ntfsRootRecord, recGrown}, map[uint32][]byte{
		ntfsRootRecord: root,
		recGrown:       namedRecord(t, recGrown, 1, ntfsRecordInUse, ntfsRootRecord, "grown.bin", clusterGrownBefore),
	})
	newer = ntfsVolume(t, []uint32{ntfsRootRecord, recGrown, recGrownExtension}, map[uint32][]byte{
		ntfsRootRecord: root,
		recGrown: fileRecord(t, recGrown, 1, ntfsRecordInUse,
			residentAttr(ntfsAttrStandardInfo, make([]byte, ntfsStandardInfoSize)),
			residentAttr(ntfsAttrFileName, fileNameValue(ntfsRootRecord, "grown.bin", false)),
			residentAttr(ntfsAttrAttributeList, attributeListEntry(ntfsAttrData, recGrownExtension))),
		recGrownExtension: extensionRecord(t, recGrownExtension, recGrown,
			nonResidentAttr(ntfsAttrData, []libntfs.DataRun{{StartCluster: clusterGrownAfter, LengthClusters: 1}})),
	})
	return older, newer
}

// NTFSGrownStates hands grownStates to the external tests, with the cluster
// the newer state wrote.
func NTFSGrownStates(t *testing.T) (older, newer []byte, written []vhdimap.ByteRange) {
	older, newer = grownStates(t)
	return older, newer, []vhdimap.ByteRange{{Offset: clusterGrownAfter * ntfsClusterSize, Length: ntfsClusterSize}}
}

// TestAnExtensionRecordIsNotAFile: libntfs delivers every record that parses,
// extension records included, under /$ORPHAN since they carry no name. Taken
// for files, they were reported added whenever a file outgrew its record,
// alongside the file itself, which already maps their clusters.
func TestAnExtensionRecordIsNotAFile(t *testing.T) {
	_, newer := grownStates(t)
	vol := openImage(t, newer)
	ctx := context.Background()

	walks := map[string]func(func(vhdimap.FileEntry) error) error{
		"strict": func(fn func(vhdimap.FileEntry) error) error { return vol.WalkFiles(ctx, fn) },
		"partial": func(fn func(vhdimap.FileEntry) error) error {
			skips, err := vol.WalkFilesPartial(ctx, fn)
			if len(skips) != 0 {
				t.Errorf("partial walk skipped %+v on a sound volume", skips)
			}
			return err
		},
	}
	for name, walk := range walks {
		got := entriesByNumber(t, walk)
		if _, ok := got[recGrownExtension]; ok {
			t.Errorf("%s walk delivered extension record %d as a file", name, recGrownExtension)
		}
		if got[recGrown].Name != "grown.bin" {
			t.Errorf("%s walk did not deliver grown.bin: %+v", name, got[recGrown])
		}
	}

	ext := vhdimap.FileID{Number: recGrownExtension, Generation: 1}
	if _, err := vol.FileByID(ctx, ext); !errors.Is(err, vhdimap.ErrFileNotFound) {
		t.Errorf("FileByID(extension) err = %v, want ErrFileNotFound", err)
	}
	if _, err := vol.ExtentsForFile(ctx, ext); !errors.Is(err, vhdimap.ErrFileNotFound) {
		t.Errorf("ExtentsForFile(extension) err = %v, want ErrFileNotFound", err)
	}

	extents, err := vol.ExtentsForFile(ctx, vhdimap.FileID{Number: recGrown, Generation: 1})
	if err != nil {
		t.Fatalf("ExtentsForFile(grown.bin): %v", err)
	}
	want := vhdimap.ByteRange{Offset: clusterGrownAfter * ntfsClusterSize, Length: ntfsClusterSize}
	if len(extents) != 1 || extents[0].ByteRange != want {
		t.Errorf("grown.bin maps %+v, want its data in the extension record at %+v", extents, want)
	}
}

// TestExtentsForFileReportsAStreamItCannotMap: a stream whose runs end before
// its declared size was dropped from the map without a word. A change in the
// part that could not be placed then read as no change at all.
func TestExtentsForFileReportsAStreamItCannotMap(t *testing.T) {
	data := nonResidentAttr(ntfsAttrData, []libntfs.DataRun{{StartCluster: clusterGrownBefore, LengthClusters: 1}})
	const declared = 2 * ntfsClusterSize
	for _, off := range []int{40, 48, 56} { // allocated, real and initialised sizes
		binary.LittleEndian.PutUint64(data[off:], declared)
	}
	img := ntfsVolume(t, []uint32{ntfsRootRecord, recGrown}, map[uint32][]byte{
		ntfsRootRecord: namedRecord(t, ntfsRootRecord, 1, ntfsRecordInUse|ntfsRecordIsDir, ntfsRootRecord, ".", 0),
		recGrown: fileRecord(t, recGrown, 1, ntfsRecordInUse,
			residentAttr(ntfsAttrStandardInfo, make([]byte, ntfsStandardInfoSize)),
			residentAttr(ntfsAttrFileName, fileNameValue(ntfsRootRecord, "short.bin", false)),
			data),
	})
	vol := openImage(t, img)

	extents, err := vol.ExtentsForFile(context.Background(), vhdimap.FileID{Number: recGrown, Generation: 1})
	if !errors.Is(err, libntfs.ErrIncompleteFragments) {
		t.Fatalf("ExtentsForFile = %+v, %v; want an error matching libntfs.ErrIncompleteFragments", extents, err)
	}
}
