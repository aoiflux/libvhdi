// SPDX-License-Identifier: MIT

package ntfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/aoiflux/libntfs"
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
	rec := make([]byte, ntfsRecordSize)

	var clusters uint64
	for _, r := range runs {
		clusters += r.LengthClusters
	}
	runlist := libntfs.EncodeRunlist(runs)
	attrLen := (ntfsNonResidentHeader + len(runlist) + 7) &^ 7
	end := ntfsFirstAttrOffset + attrLen
	if end+4 > ntfsRecordSize {
		t.Fatalf("a %d-byte run list does not fit the record", len(runlist))
	}

	attr := rec[ntfsFirstAttrOffset:end]
	binary.LittleEndian.PutUint32(attr[0:], ntfsAttrData)
	binary.LittleEndian.PutUint32(attr[4:], uint32(attrLen))
	attr[8] = 1 // non-resident
	binary.LittleEndian.PutUint16(attr[10:], ntfsNonResidentHeader)
	binary.LittleEndian.PutUint64(attr[24:], clusters-1) // last VCN
	binary.LittleEndian.PutUint16(attr[32:], ntfsNonResidentHeader)
	size := clusters * ntfsClusterSize
	binary.LittleEndian.PutUint64(attr[40:], size) // allocated
	binary.LittleEndian.PutUint64(attr[48:], size) // real
	binary.LittleEndian.PutUint64(attr[56:], size) // initialised
	copy(attr[ntfsNonResidentHeader:], runlist)
	binary.LittleEndian.PutUint32(rec[end:], ntfsAttrEnd)

	copy(rec[0:], "FILE")
	binary.LittleEndian.PutUint16(rec[4:], ntfsUpdateSeqOffset)
	binary.LittleEndian.PutUint16(rec[6:], ntfsUpdateSeqCount)
	binary.LittleEndian.PutUint16(rec[16:], 1) // sequence number
	binary.LittleEndian.PutUint16(rec[18:], 1) // hard links
	binary.LittleEndian.PutUint16(rec[20:], ntfsFirstAttrOffset)
	binary.LittleEndian.PutUint16(rec[22:], ntfsRecordInUse)
	binary.LittleEndian.PutUint32(rec[24:], uint32((end+4+7)&^7))
	binary.LittleEndian.PutUint32(rec[28:], ntfsRecordSize)
	binary.LittleEndian.PutUint16(rec[40:], 1) // next attribute ID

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
