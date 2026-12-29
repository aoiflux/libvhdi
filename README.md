<div align="center">

<img src="assets/logo.svg" alt="libvhdi" width="520">

<h1>libvhdi</h1>

**Read VHD and VHDX virtual disks in pure Go, Hyper-V checkpoints included, with zero dependencies.**

[![Go Reference](https://pkg.go.dev/badge/github.com/aoiflux/libvhdi.svg)](https://pkg.go.dev/github.com/aoiflux/libvhdi)
[![CI](https://github.com/aoiflux/libvhdi/actions/workflows/ci.yml/badge.svg)](https://github.com/aoiflux/libvhdi/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/aoiflux/libvhdi)](https://github.com/aoiflux/libvhdi/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/aoiflux/libvhdi)](go.mod)
[![License: MIT](https://img.shields.io/github/license/aoiflux/libvhdi)](LICENSE)

[Quick start](#quick-start) ·
[Guide](#guide) ·
[Features](#features) ·
[API](#api) ·
[Examples](#example-programs) ·
[Docs](#documentation) ·
[Changelog](CHANGELOG.md)

</div>

libvhdi decodes VHD and VHDX images, differencing chains and Hyper-V
checkpoints included, into the virtual disk they describe. It is built to be
embedded in forensic tools, analysis pipelines and any program that needs to
look inside a virtual hard disk without a C dependency.

## Why libvhdi

- **Read-only, always.** Nothing in the library writes to an image. A VHDX log
  is replayed into memory, so a captured image reads as its last committed
  state while the file stays byte-identical.
- **Checkpoints resolve themselves.** Open the newest disk and its parents are
  found and checked against the identity each child records. A partially
  written block is resolved sector by sector.
- **Loud failures.** A missing parent, an unreplayable log or a malformed header
  is an error, never zeroes. Errors name the operation, format, offset and field
  at fault.
- **Every byte accounted for.** Extents report the holes, and which file in the
  chain supplies each sector.
- **Change tracking.** The core reports which byte ranges a checkpoint wrote.
  The opt-in `change` module reports which files it added, deleted, modified or
  renamed.
- **No dependencies.** The core module has no `require` line, and CI fails the
  build if anything outside the standard library becomes reachable.
- **Safe to share.** `ReadAt` is safe for concurrent use, and tested under the
  race detector.

## Installation

```bash
go get github.com/aoiflux/libvhdi
```

File-level change detection is a separate module, so the core keeps no
dependencies:

```bash
go get github.com/aoiflux/libvhdi/change
```

Requires Go 1.25 or later.

## Quick Start

```go
package main

import (
	"fmt"
	"log"

	libvhdi "github.com/aoiflux/libvhdi"
)

func main() {
	disk, err := libvhdi.OpenFile("disk.vhdx")
	if err != nil {
		log.Fatal(err)
	}
	defer disk.Close()

	fmt.Printf("format       : %v\n", disk.Format())
	fmt.Printf("virtual_size : %d bytes\n", disk.Size())
	fmt.Printf("block_size   : %d bytes\n", disk.BlockSize())
	fmt.Printf("sector_size  : %d bytes\n", disk.SectorSize())
	fmt.Printf("identifier   : %s\n", disk.GUIDString())

	buf := make([]byte, 512)
	n, err := disk.ReadAt(buf, 0)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("read %d bytes from offset 0\n", n)
}
```

## Guide

| I want to | Read |
|---|---|
| Open a checkpoint and have its parents found | [Differencing chains resolve themselves](#differencing-chains-resolve-themselves) |
| Open from a reader rather than a path | [Open from an io.ReaderAt](#open-from-an-ioreaderat) |
| Image only the parts of a disk that hold data | [Sparse-aware acquisition with extents](#sparse-aware-acquisition-with-extents) |
| Find where a virtual offset sits in the image file | [Virtual-to-file offset resolution](#virtual-to-file-offset-resolution) |
| Map a Hyper-V checkpoint directory | [Checkpoint trees and differencing chains](#checkpoint-trees-and-differencing-chains) |
| See which files a checkpoint changed | [File-level checkpoint diff](#file-level-checkpoint-diff) |
| Get a JSON report, or examine an image that will not open | [JSON reports](#json-reports) |
| Know what a result proves before relying on it | [docs/FORENSICS.md](docs/FORENSICS.md) |
| Upgrade from an earlier version | [docs/MIGRATION.md](docs/MIGRATION.md) |

## Features

| Disk type | VHD | VHDX |
|---|:---:|:---:|
| Fixed | ✔ | ✔ |
| Dynamic (sparse) | ✔ | ✔ |
| Differencing (checkpoints) | ✔ | ✔ |

A differencing chain may mix the two formats, in either order; see
[docs/SUPPORT-MATRIX.md](docs/SUPPORT-MATRIX.md) for the one caveat.

**Reading**

- Root import API: `github.com/aoiflux/libvhdi`
- Automatic format detection (`Open`, `OpenFile`)
- `io.ReaderAt`-compatible decoded stream for random-access reads
- Size derived from the reader; no explicit length needed for `*os.File`,
  `*bytes.Reader`, `io.SectionReader` or `fs.File`
- Automatic differencing parent chain resolution, verified against the identity
  recorded in each child — no manual `SetParent` wiring
- Sector-granular differencing resolution: partially-written blocks are resolved
  against the parent chain per sector, not per block
- Partial block reads via the sector bitmap (VHDX state-7 blocks), one read per
  run of written sectors
- VHDX log replay into a read-only in-memory overlay, so a captured image reads
  as its last committed state without being modified
- Hardware-accelerated CRC-32C (Castagnoli via SSE4.2 on x86) for VHDX
- Bulk BAT reads — single `ReadAt` call for the full allocation table

**Mapping and change tracking**

- Sparse-aware extent mapping (`Extents`), reporting holes and per-sector
  provenance through a differencing chain
- Virtual-to-file offset resolution (`VirtualToFileOffset`)
- Sparse streaming (`Stream`) — reads only what is backed, so a 4 TB device
  holding 8 GB costs 8 GB of reads
- Checkpoint tree discovery (`DiscoverChain`) — the full parent→children graph
  of a Hyper-V checkpoint directory, read from headers alone
- Block-level change tracking (`ChangedExtents`) — which byte ranges a
  checkpoint wrote, including regions it explicitly cleared
- File-level change tracking, in the opt-in `libvhdi/change` module — which
  *files* a checkpoint added, deleted, modified or renamed, across NTFS, ext,
  XFS, FAT, exFAT and HFS+, with each finding carrying the confidence its
  evidence supports

**Reports and errors**

- Versioned JSON reports (`report`) — disk, chain, checkpoint, allocation,
  integrity and change documents, each schema-versioned and self-describing
- Structured errors carrying the operation, format, byte offset and field at
  fault, with `ErrUnsupportedFeature` distinct from `ErrCorruptImage`
- Fails closed on missing parents, unreplayable logs and malformed headers rather
  than substituting zeroes
- **Zero dependencies, enforced in CI.** The core module has no `require` line
  and no `go.sum`, and a CI job fails the build if anything outside the standard
  library becomes reachable

## Documentation

| Document | Covers |
| --- | --- |
| [docs/SUPPORT-MATRIX.md](docs/SUPPORT-MATRIX.md) | What is supported, what is not, and what is not a VHD/VHDX concept |
| [docs/SPEC-COMPLIANCE.md](docs/SPEC-COMPLIANCE.md) | Deliberate deviations, recovery paths beyond the specification, and the qemu disagreement |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Module layout, the zero-dependency constraint, and the three tiers of change tracking |
| [docs/FORENSICS.md](docs/FORENSICS.md) | What the library guarantees, what to check before trusting a result, and the limitations worth stating in a report |
| [docs/MIGRATION.md](docs/MIGRATION.md) | Upgrading to v0.5.0, v0.4.0 and v0.3.0. Most consumers need no changes |
| [Release notes](https://github.com/aoiflux/libvhdi/releases/latest) | What changed in the current release, why it matters, and what it does not claim |
| [CHANGELOG.md](CHANGELOG.md) | Release history |

## Usage

### Open from an io.ReaderAt

`Open` detects the format and derives the size from the reader, so no explicit
length is needed for anything exposing `Size`, `Stat` or `Seek` — which covers
`*os.File`, `*bytes.Reader`, `io.SectionReader` and `fs.File`:

```go
f, err := os.Open("disk.vhdx")
if err != nil {
    log.Fatal(err)
}
defer f.Close()

disk, err := libvhdi.Open(f, nil)
if err != nil {
    log.Fatal(err)
}
defer disk.Close()
```

A bare `io.ReaderAt` exposing none of those must supply the size explicitly for
VHD images. VHDX locates every structure from fixed offsets and needs no size:

```go
disk, err := libvhdi.Open(r, &libvhdi.Options{Size: totalBytes})
```

### Differencing chains resolve themselves

`OpenFile`, `OpenFileWith` and `Open` all search the image's own directory for
the parents a differencing chain names, verifying each against the identifier
and virtual size recorded in its child. Opening only the newest disk yields a
correct contiguous device:

```go
disk, err := libvhdi.OpenFileWith("snapshot-3.vhdx", nil)
if err != nil {
    log.Fatal(err)
}
defer disk.Close() // closes the parents it opened, too

if disk.NeedsParent() {
    // Best-effort by default: the chain is incomplete, and reads that need the
    // missing parent return ErrParentRequired rather than zeroes.
    log.Printf("incomplete chain: %v", disk.ParentResolveError())
}
fmt.Printf("chain depth: %d\n", disk.ChainDepth())
```

Set `Options.RequireParentChain` to make an unresolvable parent a hard error at
open, or supply a custom `Options.ParentResolver` to search elsewhere:

```go
disk, err := libvhdi.OpenFileWith("snapshot-3.vhdx", &libvhdi.Options{
    ParentResolver:     libvhdi.DirParentResolver("/evidence/base-images"),
    RequireParentChain: true,
})
```

`FSParentResolver` resolves against an `fs.FS`, and `ParentResolverFunc` adapts
any function for chains held in a database, object store or acquisition format.

### Open a specific format

```go
f, err := os.Open("disk.vhd")
if err != nil {
    log.Fatal(err)
}
defer f.Close()

fi, _ := f.Stat()
disk, err := libvhdi.OpenVHD(f, fi.Size())
if err != nil {
    log.Fatal(err)
}
defer disk.Close()
```

### Attach a parent by hand

```go
parent, err := libvhdi.OpenFile("base.vhdx")
if err != nil {
    log.Fatal(err)
}
defer parent.Close()

child, err := libvhdi.OpenFile("snapshot.vhdx")
if err != nil {
    log.Fatal(err)
}
defer child.Close()

if err := child.SetParent(parent); err != nil {
    log.Fatal(err)
}

// Reads now transparently fall back to parent for unallocated blocks.
buf := make([]byte, 512)
child.ReadAt(buf, 0)
```

### Sparse-aware acquisition with extents

`Extents` reports which ranges of the disk are backed by real data and which are
holes, so an imaging tool reads only what exists instead of reading and writing
megabytes of zeroes:

```go
extents, err := disk.AllExtents()
if err != nil {
    log.Fatal(err)
}
for _, e := range extents {
    switch e.Kind {
    case libvhdi.ExtentZero:
        out.Seek(e.Length, io.SeekCurrent) // hole: skip it
    case libvhdi.ExtentMapped:
        buf := make([]byte, e.Length)
        disk.ReadAt(buf, e.VirtualOffset)
        out.Write(buf)
    case libvhdi.ExtentUnresolved:
        log.Printf("cannot account for [%d, %d): %s", e.VirtualOffset, e.End(), e.Path)
    }
}

total, _ := disk.MappedBytes() // how much actually has to be read
```

For a differencing chain each mapped extent also says which disk supplies it,
resolved per sector, so a partially-written block reports alternating child and
parent runs:

```go
for _, e := range extents {
    if e.Kind == libvhdi.ExtentMapped {
        fmt.Printf("virtual %d..%d <- %s +%d (chain depth %d)\n",
            e.VirtualOffset, e.End(), e.Path, e.FileOffset, e.ChainIndex)
    }
}
```

`ChainIndex` is 0 for the disk you opened, 1 for its parent, and so on. This is
provenance `VirtualToFileOffset` cannot express, since a single file offset cannot
describe bytes coming from several files.

### Virtual-to-file offset resolution

```go
virtualOffset := int64(0)
fileOffset, mapped, err := disk.VirtualToFileOffset(virtualOffset)
if err != nil {
    log.Fatal(err)
}
if mapped {
    fmt.Printf("virtual %d → file %d\n", virtualOffset, fileOffset)
} else {
    fmt.Println("region is sparse / parent-backed")
}
```

## API

### Open functions

| Function                                                    | Description                                                              |
| ----------------------------------------------------------- | ------------------------------------------------------------------------ |
| `Open(r io.ReaderAt, opts *Options) (*Disk, error)`         | Auto-detect format, derive size from the reader, resolve parent chains   |
| `OpenFileWith(path string, opts *Options) (*Disk, error)`   | As above, by path; defaults to resolving parents from the image's dir    |
| `OpenFile(path string) (*Disk, error)`                      | Auto-detect format and open a VHD or VHDX file by path                   |
| `OpenVHD(r io.ReaderAt, fileSize int64) (*Disk, error)`     | Open a VHD image from an `io.ReaderAt`                                   |
| `OpenVHDX(r io.ReaderAt, fileSize int64) (*Disk, error)`    | Open a VHDX image from an `io.ReaderAt`                                  |

### Options

The zero value is safe. Every field that relaxes a check is named so that
`false` is the strict setting.

```go
type Options struct {
    ParentResolver          ParentResolver // locate parents; nil disables auto-resolution
    Size                    int64          // explicit image size; 0 derives from the reader
    MaxChainDepth           int            // 0 means DefaultMaxChainDepth (32)
    AllowParentGUIDMismatch bool           // skip parent identity verification
    RequireParentChain      bool           // fail at open if the chain is incomplete
    AllowDirtyImage         bool           // open a VHDX with an unreplayed log
}

type ParentResolver interface {
    ResolveParent(req ParentRequest) (ParentSource, error)
}

func DirParentResolver(dirs ...string) ParentResolver
func FSParentResolver(fsys fs.FS) ParentResolver
```

### Errors

```go
ErrParentRequired  // read resolved to a parent that is not attached
ErrParentNotFound  // resolver exhausted its search
ErrParentMismatch  // located image is not the parent the child records
ErrChainTooDeep    // chain exceeds MaxChainDepth
ErrChainCycle      // chain refers back to a disk already in it
ErrSizeUnknown     // size neither derivable nor supplied
ErrDirtyImage      // VHDX log could not be replayed; image may be stale
ErrCorruptImage    // headers are inconsistent or describe structures the file cannot hold
```

### Disk methods

```go
type Disk struct { /* ... */ }

func (d *Disk) ReadAt(p []byte, offset int64) (int, error)
func (d *Disk) Close() error

func (d *Disk) Size() uint64
func (d *Disk) Format() types.FileFormat
func (d *Disk) DiskType() types.DiskType
func (d *Disk) BlockSize() uint32
func (d *Disk) SectorSize() uint32
func (d *Disk) IsDifferencing() bool
func (d *Disk) HasLog() bool
func (d *Disk) LogReplayed() bool
func (d *Disk) IsDirty() bool
func (d *Disk) LogReplayStats() (LogReplayStats, bool)
func (d *Disk) GUIDString() string
func (d *Disk) Identifier() [16]byte
func (d *Disk) Path() string

// Differencing disks
func (d *Disk) ParentFilename() string
func (d *Disk) ParentIdentifier() [16]byte
func (d *Disk) ParentLocators() []types.ParentLocatorEntry
func (d *Disk) SetParent(parent *Disk) error
func (d *Disk) NeedsParent() bool
func (d *Disk) Parent() *Disk
func (d *Disk) ChainDepth() int
func (d *Disk) Chain() []ChainEntry
func (d *Disk) ChainComplete() bool
func (d *Disk) ParentResolveError() error

// Offset resolution
func (d *Disk) VirtualToFileOffset(virtualOffset int64) (fileOffset int64, mapped bool, err error)

// Extent mapping
func (d *Disk) Extents(virtualOffset, length int64) ([]Extent, error)
func (d *Disk) AllExtents() ([]Extent, error)
func (d *Disk) MappedBytes() (int64, error)
```

```go
type Extent struct {
    VirtualOffset int64      // start in the virtual disk address space
    Length        int64
    Kind          ExtentKind // ExtentZero, ExtentMapped or ExtentUnresolved
    FileOffset    int64      // offset within the backing file, if mapped
    ChainIndex    int        // 0 = this disk, 1 = its parent, ...
    Path          string     // backing file, for provenance
}

func (e Extent) End() int64
```

`ReadAt` exposes the fully decoded logical stream at any byte offset. Reads are
clamped to the virtual disk size: a request straddling the end of the device
returns the available bytes and `io.EOF`.

For dynamic disks, unallocated regions read as zeroes. For differencing disks,
resolution happens at **sector** granularity in both formats: a partially-written
block carries a sector bitmap, and sectors whose bit is clear are served from the
parent chain rather than zero-filled. VHDX `PAYLOAD_BLOCK_NOT_PRESENT` (state 0)
resolves wholly to the parent, while `UNDEFINED`, `ZERO` and `UNMAPPED` read as
zeroes.

Differencing disks fail closed. Reading one before attaching a parent with
`SetParent` returns `ErrParentRequired` — zeroes would be indistinguishable from
genuine disk contents. Use `NeedsParent` to check.

`VirtualToFileOffset` translates a byte offset in the virtual disk's address
space to the corresponding byte offset in the `.vhd` / `.vhdx` backing file.
Returns `mapped = false` for sparse, unallocated, or parent-backed regions.

### Format and DiskType constants

```go
const (
    FormatUnknown = types.FileFormatUnknown
    FormatVHD     = types.FileFormatVHD
    FormatVHDX    = types.FileFormatVHDX
)

const (
    DiskTypeFixed        = types.DiskTypeFixed
    DiskTypeDynamic      = types.DiskTypeDynamic
    DiskTypeDifferential = types.DiskTypeDifferential
)
```

### VHD codecs (package `types`)

Pure functions over bytes and values, for tools and tests that produce a VHD
footer of their own. They are the code the reader verifies with, so a footer
built with them is one libvhdi accepts. None of them touches a file.

| Symbol                                                        | Description                                                                    |
| ------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| `Checksum(b []byte) uint32`                                   | One's complement of the byte sum: the VHD footer and dynamic header checksum   |
| `FooterChecksum(f *FileFooter) uint32`                        | The checksum `f` should carry, computed with its Checksum field taken as zero  |
| `(*FileFooter).MarshalBinary() ([]byte, error)`               | The 512-byte big-endian footer, every field at its specified offset            |
| `Epoch`                                                       | 2000-01-01T00:00:00Z, the VHD timestamp epoch                                  |
| `Time(v uint32) time.Time`                                    | Decode a VHD timestamp; 0 gives the zero Time ("none recorded")                |
| `Timestamp(t time.Time) uint32`                               | Encode a VHD timestamp; clamps to 0 and 0xFFFFFFFF instead of wrapping         |
| `CHSGeometry(totalSectors uint64) (uint16, uint8, uint8)`     | Cylinders, heads and sectors per track, per the specification's appendix       |
| `PackGeometry(c uint16, h, s uint8) uint32` / `UnpackGeometry` | The footer's Disk Geometry field: `c<<16 \| h<<8 \| s`                         |
| `FormatVersion1`, `FixedDataOffset`, `CreatorOSWindows`       | Footer field values: version 1.0, a fixed disk's Data Offset, `"Wi2k"`         |
| `FeatureTemporary`, `FeatureReserved`                         | Footer feature flags; `FeatureReserved` must always be set                     |

## Example Programs

Two of these — `offsets` and `changes` — are **separate modules** with their own
`go.mod`, because they use filesystem libraries and the core module must never
require one. They therefore do not build from the repository root: `cd` into the
example's directory first, as the commands below do. Everything else runs from
the root in the usual way.

### Partition table and filesystem detection

```
cd examples/offsets && go run . [flags] <disk.vhd|disk.vhdx>
```

Auto-detects partition tables (MBR, GPT) using
[libtable](https://github.com/aoiflux/libtable) and probes for filesystems
(NTFS, FAT, exFAT, ext2/3/4, HFS+). When an ext2/3/4 filesystem is found,
superblock details are printed via [libext](https://github.com/aoiflux/libext).

Optional flags:

- `-pt-offset <bytes>` — byte offset where partition table parsing starts
  (default 0)
- `-verbose-detect` — print all detection attempts
- `-dump-sectors N` — hex dump first N sectors (512 bytes each) from the decoded
  stream
- `-map-first-mib N` — print a per-MiB virtual-to-file mapping table for the
  first N MiB

**Example output on a dynamic VHDX containing an ext4 root filesystem:**

```
file             : disk.vhdx
format           : VHDX
disk_type        : dynamic
virtual_size     : 1.00 TB
block_size       : 1.00 MB
sector_size      : 512 bytes
identifier       : 43efe041-6fc7-42eb-89a1-085575a361c3

Filesystem detected at virtual offset 0: ext2/3/4 (no partition table)
Filesystem backing file offset: 12582912

--- filesystem info (libext) ---
  kind             : ext4
  uuid             : 08c19b1f-c199-4750-bffc-7e6ff300e6db
  block_size       : 4096 bytes
  inode_size       : 256 bytes
  total_blocks     : 268435456
  free_blocks      : 255846154
  total_inodes     : 67108864
  free_inodes      : 66600919
  groups           : 8192
  last_mount_time  : 2026-05-01 22:36:06 UTC
  last_write_time  : 2026-05-01 22:41:15 UTC
  last_mounted_at  : /distro
  mount_count      : 40 / 65535
  features         : ...
---
```

### Checkpoint trees and differencing chains

```
go run ./examples/chain [-json] [-recursive] <directory|disk>
```

Given a directory, scans it and prints the parent→children tree the images form,
reading headers only. Given a single image, prints the differencing chain behind
it.

A branched tree is reported as several devices, and the example says plainly
that which one is current cannot be determined from the disks — that fact lives
in the machine's `.vmcx` configuration, not in the images.

```
base.vhd  [VHD, base]
  +-cp1.avhd  [VHD, checkpoint]
    +-branch-a.avhd  [VHD, checkpoint]
    +-branch-b.avhd  [VHD, checkpoint]

this tree has branched into 2 devices:
  1. branch-a.avhd (complete)
  2. branch-b.avhd (complete)

  which one is current cannot be determined from the disks.
```

### JSON reports

```
go run ./examples/report -kind <disk|chain|allocation|integrity|change> <disk>
```

Emits a schema-versioned JSON document. `-hash` computes each file's SHA-256,
`-extents` includes the full extent list, and `-since N` selects the chain index
a change report measures from.

The integrity report is the one with no equivalent elsewhere: it describes an
image that **will not open**, saying which of its structures survived.

```
$ report -kind integrity damaged.vhd
  footer (trailing)        fail    ... field Cookie at offset 1051136 ...
  footer (mirror at 0)     pass
  dynamic disk header      pass
  full open                pass
```

That image opened, from its mirror footer, and the document records both the
recovery and the warning that qualifies it.

### Hex dump from the decoded stream

```
go run ./examples/readat <disk> <offset> <length>
```

### File-level checkpoint diff

```
cd examples/changes && go run . [-since N] [-json] [-blocks] [-partial] <disk.avhdx>
```

Reports which files a checkpoint wrote, by intersecting the byte ranges libvhdi
says the newer disks changed with the extent maps of the filesystems on the
volume. Only the files whose extents fall inside a written range are examined,
so the cost tracks what changed rather than how large the disk is.

Each finding carries a confidence — `proven` when a journal recorded the event,
`identified` when the filesystem's own reuse counter carried the file across
both states, `inferred` when the identity had to be synthesised because the
format records none. `-blocks` skips the filesystem layer entirely and reports
the changed byte ranges alone, which is what the core module gives you without
this module at all.

A volume that cannot be read in full is refused by default, with a warning
naming the cause. `-partial` (`DiffOptions.AllowPartialVolume`) compares the
readable part instead and lists what was skipped and which files could not be
compared. Nothing is reported added, deleted or renamed because something could
not be read; see [docs/FORENSICS.md](docs/FORENSICS.md).

This example is a separate module: it depends on `libvhdi/change`, which depends
on six filesystem libraries.

## Package Structure

| Package                      | Description                                                   |
| ---------------------------- | ------------------------------------------------------------- |
| `github.com/aoiflux/libvhdi` | Root API — `OpenFile`, `Disk`, format/type constants          |
| `reader`                     | `VirtualDisk` implementation, open functions, parent chaining |
| `bat`                        | VHD and VHDX Block Allocation Table parsers                   |
| `block`                      | Virtual-to-physical block readers for VHD and VHDX            |
| `diff`                       | Differencing disk resolver (parent chain read-through)        |
| `metadata`                   | VHDX metadata table and region table parsing                  |
| `report`                     | Versioned JSON report documents                               |
| `vhdimap`                    | Interfaces a filesystem parser implements for file-level change detection. Declarations only; imports nothing but the standard library |
| `types`                      | Data structure definitions, constants, GUIDs, error sentinels, pure VHD footer codecs |
| `internal/vhdxlog`           | VHDX log parsing and read-only replay overlay                 |
| `internal/binaryutil`        | Endian-aware parsing utilities, checksums                     |
| `internal/buildinfo`         | The library's own module version                              |

Filesystem adapters live in the separate `github.com/aoiflux/libvhdi/change`
module. Not importing it costs nothing: the core module has no dependencies and
[CI enforces that](.github/workflows/ci.yml).

## Robustness

The library is read-only and never writes to an image.
Pure footer codecs (checksum, CHS geometry, timestamp, footer marshal) are provided in `types` for tests and tools.

Structures read from an image are cross-checked before they drive any allocation
or read: block counts, table offsets and region sizes must be internally
consistent and must fit within the file. Malformed input produces an error
wrapping `ErrCorruptImage` rather than a panic or an oversized allocation.

Checksums are verified per format, and the two formats do not share an
algorithm: VHD footers and dynamic disk headers use the specification's
one's-complement byte sum, while VHDX headers, region tables and metadata use
CRC-32C.

A VHDX image whose active header carries a log GUID holds journalled writes that
may not have reached their final locations, so its block allocation table and
metadata can describe an earlier state than the last committed one. The log is
**replayed into an in-memory overlay** before anything else is parsed, so the disk
presents the committed state while the file on disk stays byte-identical — a
forensic copy is never modified.

A log whose entries do not form a complete, consecutively numbered sequence is
refused with `ErrDirtyImage` rather than partially applied, since replaying part
of a transaction could produce a state the writer never committed.
`Options.AllowDirtyImage` reads such an image as-is instead.

```go
if disk.HasLog() {
    if stats, ok := disk.LogReplayStats(); ok {
        // How much of the image was still in flight when it was captured.
        log.Printf("replayed %d entries over %d sectors", stats.Entries, stats.Sectors)
    }
}
```

| Method          | Meaning                                                  |
| --------------- | -------------------------------------------------------- |
| `HasLog()`      | the image carries journalled writes                      |
| `LogReplayed()` | the log was replayed; reads show the committed state      |
| `IsDirty()`     | carries a log that was **not** replayed; may be stale     |

`ReadAt` on a `Disk` is safe for concurrent use when the underlying
`io.ReaderAt` is, which holds for `*os.File` and `*bytes.Reader`. This is tested
rather than merely asserted: `reader/concurrent_test.go` runs many goroutines
against one `Disk` across the block reader, differencing chains, VHDX partial
blocks and the log replay overlay, and requires every result to match a
single-threaded reference. Extent mapping is safe alongside reads too.

Recording provenance for an evidence item means naming every file involved:

```go
for _, link := range disk.Chain() {
    fmt.Printf("%d: %s  %s  differencing=%v log=%v\n",
        link.Index, link.Path, link.GUIDString(), link.IsDifferencing, link.HasLog)
}
if !disk.ChainComplete() {
    log.Printf("chain incomplete: %v", disk.ParentResolveError())
}
```

## Development

Run all tests:

```
go test ./...
go test -race ./...
```

Fuzz the parsers. `FuzzVHDXStructures` splices fuzzer bytes into the header,
region table, metadata and BAT of a valid image and repairs the checksums, so the
budget goes on field values instead of payload bytes no parser reads:

```
go test ./reader/          -run '^$' -fuzz FuzzOpen           -fuzztime 60s
go test ./reader/          -run '^$' -fuzz FuzzVHDFooter      -fuzztime 60s
go test ./reader/          -run '^$' -fuzz FuzzVHDXStructures -fuzztime 60s
go test ./internal/vhdxlog -run '^$' -fuzz FuzzAnalyze        -fuzztime 60s
```

Test images are generated in-process by the builders in
`reader/vhdfixture_test.go` and `reader/vhdxfixture_test.go`, so the repository
carries no binary images. The only binary test data is the five 512-byte
Windows footers described below. The images are written to the published specifications
rather than to whatever the current parser accepts, which is what surfaced the
VHD checksum defect fixed in v0.2.0.

### Validating against real images

Synthetic fixtures cannot prove agreement with what other implementations emit —
a parser and a fixture written by the same author can be wrong together. Two
generators produce a corpus of real images with raw ground truth:

**qemu-img, no elevation required.** qemu can *create* VHD and VHDX, so a known
raw pattern is converted into an image and the pattern becomes the ground truth:

```
# Needs only qemu-img on PATH (scoop install qemu / winget install qemu).
pwsh -File scripts/gen-corpus-qemu.ps1 -OutputDir C:\corpus

$env:LIBVHDI_CORPUS = "C:\corpus"
go test ./reader/ -run TestCorpus -v
```

This covers both subformats in both formats, VHDX block sizes from 1 MB to 32 MB,
CHS-rounded VHD sizes, block-unaligned virtual sizes, all-sparse disks and a
512 MB disk. All of it decodes byte for byte.

**Interop finding.** On the one image where the two implementations disagree,
this library is the spec-conformant one. For a fixed VHD, qemu-img 11.0.0's
`vpc` driver reports the virtual size as the *file* length, which includes the
trailing 512-byte footer; converting such an image to raw therefore yields 512
extra bytes ending in the `conectix` signature, presented as disk contents. This
library takes the virtual size from the footer's own size field and clamps reads
to it, so the footer never enters the data stream. That is the behaviour
`TestFixedVHD_ReadAtDoesNotLeakFooter` guards.

**Windows footers, no setup.** `reader/testdata/footers` holds the 512-byte
footers of five VHDs Windows created, from 3 MiB to 127 GiB.
`TestWindowsFootersMatchTheCodecs` checks the CHS geometry, checksum and footer
layout against them on every `go test`, so this check needs no corpus.

**Hyper-V, requires elevation.** `scripts/gen-corpus.ps1` drives `New-VHD`, which
is the only route to a producer-generated *differencing chain* — qemu-img reports
"Backing file not supported" for both formats. Chain correctness otherwise rests
on the spec-derived fixtures.

Those fixtures missed both differencing defects fixed in v0.4.2: no test read a
partially present block at an unaligned offset, and the fixtures were sized
around the BAT miscount. Both were found on Hyper-V checkpoint chains outside
this repository, and the fixes were checked there too. No test here reads those
images.

The corpus tests compare the decoded stream byte for byte and probe block and
sector boundaries with random-access reads. They skip when `LIBVHDI_CORPUS` is
unset, and `TestCorpusHarnessSelfCheck` keeps the harness itself covered where
the tooling is absent.

## License

MIT. See [LICENSE](LICENSE).
