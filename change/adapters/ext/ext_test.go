// SPDX-License-Identifier: MIT

package ext

import (
	"bytes"
	"testing"
)

// readLog records the offset of every read made through it.
type readLog struct {
	r    *bytes.Reader
	offs []int64
}

func (l *readLog) ReadAt(p []byte, off int64) (int, error) {
	l.offs = append(l.offs, off)
	return l.r.ReadAt(p, off)
}

// TestOpenReadsTheVolumeAtItsBase pins where libext's reads land on the disk.
// libext's BaseOffset only shifts the offsets it reports, so a reader that
// starts at the disk sends libext to the disk's own byte 1024 for the
// superblock, which on a partitioned disk is the partition table's neighbour.
// Every ext volume not at offset 0 was refused as an invalid superblock.
func TestOpenReadsTheVolumeAtItsBase(t *testing.T) {
	const (
		base             = 1 << 20
		superblockOffset = 1024 // fixed by the ext format, from the volume's start
	)
	disk := &readLog{r: bytes.NewReader(make([]byte, 2<<20))}

	if _, err := Open(disk, base, disk.r.Size()); err == nil {
		t.Fatal("Open accepted a volume of zeros")
	}
	if len(disk.offs) == 0 {
		t.Fatal("Open read nothing")
	}
	if got := disk.offs[0]; got != base+superblockOffset {
		t.Errorf("first read at disk offset %d, want the superblock at %d", got, base+superblockOffset)
	}
}

// TestDefaultWalkIsStrict pins the option that keeps anything the walk could
// not read from dropping out of a diff in silence: a directory that cannot be
// listed, an entry whose inode cannot be read, a malformed record that ends a
// listing early, a directory nested past libext's depth cap. libext's own tests
// cover what the option does; this one covers that the adapter asks for it.
func TestDefaultWalkIsStrict(t *testing.T) {
	if !strictWalkOptions().StopOnReadError {
		t.Error("StopOnReadError is off, so an omission would leave the walk in silence")
	}
}

// TestOpenOptions pins that strictness is asked for per walk and not on the
// volume. libext applies a volume's StopOnReadError to every walk on it, so set
// there it would also stop a walk that is meant to step over damage and report
// it.
func TestOpenOptions(t *testing.T) {
	opts := openOptions(1<<20, 64<<20)

	if opts.StopOnReadError {
		t.Error("StopOnReadError is set on the volume, so no walk on it can step over damage")
	}
	if opts.BaseOffset != 1<<20 {
		t.Errorf("BaseOffset = %d, want %d", opts.BaseOffset, 1<<20)
	}
	if want := uint64(64<<20 - 1<<20); opts.ImageSize != want {
		t.Errorf("ImageSize = %d, want the %d bytes from the volume's start", opts.ImageSize, want)
	}
}
