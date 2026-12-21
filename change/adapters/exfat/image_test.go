// SPDX-License-Identifier: MIT

package exfat

import (
	"encoding/binary"
	"errors"
	"io"
	"unicode/utf16"

	"github.com/aoiflux/libvhdi/vhdimap"
)

// A 1 MiB exFAT volume, the smallest the specification allows, with one
// 512-byte sector per cluster. The layout follows section 3 of the exFAT
// specification: a main and a backup boot region of 12 sectors each, one FAT,
// then the cluster heap.
const (
	xSectorSize        = 512
	xClusterSize       = xSectorSize
	xVolumeSectors     = 2048
	xBootRegionSectors = 12
	xFATOffsetSector   = 2 * xBootRegionSectors
	xFATSectors        = 16
	xHeapOffsetSector  = xFATOffsetSector + xFATSectors
	xClusterCount      = xVolumeSectors - xHeapOffsetSector
	xDirEntrySize      = 32
	xEndOfChain        = 0xFFFFFFFF
	xSerialNumber      = 0x5EED5EED
	xUpcaseEntries     = 256

	xRootCluster   = 2
	xBitmapCluster = 3
	xUpcaseCluster = 4
)

// The directory entry types and flags the fixture writes, from section 7 of
// the specification.
const (
	xTypeBitmap         = 0x81
	xTypeUpcase         = 0x82
	xTypeFile           = 0x85
	xTypeStream         = 0xC0
	xTypeName           = 0xC1
	xAttrDirectory      = 0x10
	xAttrArchive        = 0x20
	xAllocationPossible = 0x01
	xNoFatChain         = 0x02
	xNameUnitsPerRecord = 15
	xTimestamp          = 0x55000000
)

// exfatImage is an exFAT volume under construction.
type exfatImage struct {
	data []byte
	root *dirWriter
}

// dirWriter appends entry sets to one directory cluster.
type dirWriter struct {
	data []byte
	at   int
}

// add appends records and returns the slot of the first.
func (w *dirWriter) add(records []byte) uint32 {
	slot := uint32(w.at / xDirEntrySize)
	copy(w.data[w.at:], records)
	w.at += len(records)
	return slot
}

func newExfatImage() *exfatImage {
	x := &exfatImage{data: make([]byte, xVolumeSectors*xSectorSize)}

	vbr := x.data[:xSectorSize]
	copy(vbr[0:3], "\xEB\x76\x90")
	copy(vbr[3:11], "EXFAT   ")
	binary.LittleEndian.PutUint64(vbr[0x48:], xVolumeSectors)
	binary.LittleEndian.PutUint32(vbr[0x50:], xFATOffsetSector)
	binary.LittleEndian.PutUint32(vbr[0x54:], xFATSectors)
	binary.LittleEndian.PutUint32(vbr[0x58:], xHeapOffsetSector)
	binary.LittleEndian.PutUint32(vbr[0x5C:], xClusterCount)
	binary.LittleEndian.PutUint32(vbr[0x60:], xRootCluster)
	binary.LittleEndian.PutUint32(vbr[0x64:], xSerialNumber)
	binary.LittleEndian.PutUint16(vbr[0x68:], 0x0100) // revision 1.0
	vbr[0x6C] = 9                                     // bytes per sector: 1 << 9
	vbr[0x6D] = 0                                     // sectors per cluster: 1 << 0
	vbr[0x6E] = 1                                     // one FAT
	vbr[0x6F] = 0x80                                  // drive select
	binary.BigEndian.PutUint16(vbr[0x1FE:], 0x55AA)
	for sector := 1; sector <= 8; sector++ {
		end := (sector + 1) * xSectorSize
		binary.LittleEndian.PutUint32(x.data[end-4:], 0xAA550000)
	}
	sum := bootChecksum(x.data[:11*xSectorSize])
	for at := 11 * xSectorSize; at < 12*xSectorSize; at += 4 {
		binary.LittleEndian.PutUint32(x.data[at:], sum)
	}
	copy(x.data[xBootRegionSectors*xSectorSize:], x.data[:xBootRegionSectors*xSectorSize])

	x.setFAT(0, 0xFFFFFFF8)
	x.setFAT(1, xEndOfChain)

	for _, c := range []uint32{xRootCluster, xBitmapCluster, xUpcaseCluster} {
		x.allocate(c)
		x.setFAT(c, xEndOfChain)
	}
	upcase := x.cluster(xUpcaseCluster)
	for code := range xUpcaseEntries {
		mapped := uint16(code)
		if code >= 'a' && code <= 'z' {
			mapped -= 'a' - 'A'
		}
		binary.LittleEndian.PutUint16(upcase[code*2:], mapped)
	}

	x.root = &dirWriter{data: x.cluster(xRootCluster)}
	bitmap := make([]byte, xDirEntrySize)
	bitmap[0] = xTypeBitmap
	binary.LittleEndian.PutUint32(bitmap[20:], xBitmapCluster)
	binary.LittleEndian.PutUint64(bitmap[24:], (xClusterCount+7)/8)
	x.root.add(bitmap)
	table := make([]byte, xDirEntrySize)
	table[0] = xTypeUpcase
	binary.LittleEndian.PutUint32(table[4:], tableChecksum(upcase[:xUpcaseEntries*2]))
	binary.LittleEndian.PutUint32(table[20:], xUpcaseCluster)
	binary.LittleEndian.PutUint64(table[24:], xUpcaseEntries*2)
	x.root.add(table)
	return x
}

func (x *exfatImage) cluster(n uint32) []byte {
	at := (xHeapOffsetSector + int(n) - 2) * xSectorSize
	return x.data[at : at+xClusterSize]
}

// clusterRange is where cluster n sits on the volume.
func clusterRange(n uint32) vhdimap.ByteRange {
	return vhdimap.ByteRange{Offset: int64(xHeapOffsetSector+n-2) * xSectorSize, Length: xClusterSize}
}

func (x *exfatImage) setFAT(cluster, next uint32) {
	at := xFATOffsetSector*xSectorSize + int(cluster)*4
	binary.LittleEndian.PutUint32(x.data[at:], next)
}

// allocate marks a cluster in use in the allocation bitmap.
func (x *exfatImage) allocate(n uint32) {
	bitmap := x.cluster(xBitmapCluster)
	bitmap[(n-2)/8] |= 1 << ((n - 2) % 8)
}

// dir allocates a one-cluster directory and returns a writer for it.
func (x *exfatImage) dir(n uint32) *dirWriter {
	x.allocate(n)
	x.setFAT(n, xEndOfChain)
	return &dirWriter{data: x.cluster(n)}
}

// file allocates a one-cluster contiguous file filled with fill.
func (x *exfatImage) file(n uint32, fill byte) {
	x.allocate(n)
	for i := range x.cluster(n) {
		x.cluster(n)[i] = fill
	}
}

// entrySet builds a file entry set: the file record, its stream extension and
// its name records, with the set checksum section 6.3.3 defines. A directory
// is FAT-chained over one cluster; a file is one contiguous cluster.
func entrySet(name string, dir bool, firstCluster uint32) []byte {
	units := utf16.Encode([]rune(name))
	nameRecords := (len(units) + xNameUnitsPerRecord - 1) / xNameUnitsPerRecord
	set := make([]byte, (2+nameRecords)*xDirEntrySize)

	primary := set[:xDirEntrySize]
	primary[0] = xTypeFile
	primary[1] = byte(1 + nameRecords)
	attrs, flags := uint16(xAttrArchive), byte(xAllocationPossible|xNoFatChain)
	if dir {
		attrs, flags = xAttrDirectory, xAllocationPossible
	}
	binary.LittleEndian.PutUint16(primary[4:], attrs)
	for _, at := range []int{8, 12, 16} {
		binary.LittleEndian.PutUint32(primary[at:], xTimestamp)
	}

	stream := set[xDirEntrySize : 2*xDirEntrySize]
	stream[0] = xTypeStream
	stream[1] = flags
	stream[3] = byte(len(units))
	binary.LittleEndian.PutUint16(stream[4:], nameHash(units))
	binary.LittleEndian.PutUint64(stream[8:], xClusterSize)
	binary.LittleEndian.PutUint32(stream[20:], firstCluster)
	binary.LittleEndian.PutUint64(stream[24:], xClusterSize)

	for i := range nameRecords {
		rec := set[(2+i)*xDirEntrySize : (3+i)*xDirEntrySize]
		rec[0] = xTypeName
		for j := range xNameUnitsPerRecord {
			if k := i*xNameUnitsPerRecord + j; k < len(units) {
				binary.LittleEndian.PutUint16(rec[2+j*2:], units[k])
			}
		}
	}
	binary.LittleEndian.PutUint16(primary[2:], setChecksum(set))
	return set
}

// bootChecksum is section 3.4's: VolumeFlags and PercentInUse may change
// without the checksum being rewritten, so they are left out of it.
func bootChecksum(region []byte) uint32 {
	var sum uint32
	for i, b := range region {
		if i == 106 || i == 107 || i == 112 {
			continue
		}
		sum = (sum<<31 | sum>>1) + uint32(b)
	}
	return sum
}

func tableChecksum(data []byte) uint32 {
	var sum uint32
	for _, b := range data {
		sum = (sum<<31 | sum>>1) + uint32(b)
	}
	return sum
}

// setChecksum is section 6.3.3's, which skips the checksum's own two bytes.
func setChecksum(set []byte) uint16 {
	var sum uint16
	for i, b := range set {
		if i == 2 || i == 3 {
			continue
		}
		sum = (sum<<15 | sum>>1) + uint16(b)
	}
	return sum
}

// nameHash is section 7.7.3's, over the up-cased name.
func nameHash(units []uint16) uint16 {
	var hash uint16
	for _, u := range units {
		if u >= 'a' && u <= 'z' {
			u -= 'a' - 'A'
		}
		for _, b := range []byte{byte(u), byte(u >> 8)} {
			hash = (hash<<15 | hash>>1) + uint16(b)
		}
	}
	return hash
}

var errUnreadableSector = errors.New("unreadable sector")

// failingReader fails every read that touches one byte range, the way a disk
// with a bad sector there would.
type failingReader struct {
	r   io.ReaderAt
	bad vhdimap.ByteRange
}

func (f failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off < f.bad.Offset+f.bad.Length && off+int64(len(p)) > f.bad.Offset {
		return 0, errUnreadableSector
	}
	return f.r.ReadAt(p, off)
}
