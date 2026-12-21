# Migrating to v0.5.0

v0.5.0 removes one deprecated method and makes `change` stricter by default.
**Consumers of the root `libvhdi` API need no code changes.**

## Removed: `bat.VHDXBATParser.ReadBAT`

Deprecated since v0.4.2. It read `blockCount + ceil(blockCount/chunkRatio)`
entries whatever the disk type. On a differencing disk whose block count is not
a multiple of the chunk ratio, that stops short of the last chunk's sector
bitmap entry, and the sectors the disk holds in that chunk read from its
parent. Pass the disk type instead:

```go
// Before
t, err := p.ReadBAT(offset, blockCount, blockSize, sectorSize)

// After: types.DiskTypeDifferential when the metadata has a parent locator,
// otherwise types.DiskTypeDynamic or types.DiskTypeFixed.
t, err := p.ReadBATForDiskType(offset, blockCount, blockSize, sectorSize, types.DiskTypeDifferential)
```

`bat.VHDBATParser.ReadBAT`, for VHD, is a different method and stays.

## Behaviour change: a reader that returns short with no error now fails

`io.ReaderAt` requires a read that returns fewer bytes than asked to say why.
libvhdi now holds the reader you pass to `Open`, `OpenVHD`, `OpenVHDX` or a
`ParentResolver` to that. A short count with a nil error becomes an error
wrapping `io.ErrUnexpectedEOF`. On a differencing VHDX it used to get wrong
data through with no error: stale buffer bytes for a written run, and written
sectors served from the parent when the sector bitmap read came up short.
`*os.File`, `*bytes.Reader` and `io.SectionReader` already keep the contract.

## `change`: stricter by default, and one opt-in

- **More damaged volumes are refused.** The ext, XFS, HFS+ and NTFS adapters
  now fail a walk at the first thing it would have stepped over in silence:
  an ext or XFS inode that will not read, a live MFT record that will not
  parse, a catalog record or node that will not decode, an ext directory
  nested past libext's depth cap. Each refusal is a `change_volume` warning,
  as in v0.4.3. To compare such a volume anyway, set
  `DiffOptions.AllowPartialVolume` (`-partial` in `examples/changes`); the
  result lists what was skipped and which files could not be compared.
- **ext volumes on partitioned disks are compared for the first time.** Every
  ext volume not at byte 0 of the disk used to be refused as an invalid
  superblock, so a Linux guest's report held its EFI partition and nothing
  else. Expect its ext volumes, and their changed files, to appear.
- **FAT12 and FAT16 root entries have new `file_number` values.** The fixed
  root directory sits at cluster 0, so its first entry packed to the zero
  identity and was dropped from the comparison. Root entries are now numbered
  as if the root were cluster 1. Reports from earlier versions do not match on
  these numbers.
- **NTFS reports drop entries that were never files.** An MFT extension record
  holds attributes its file's own record ran out of room for, and each one
  used to be reported as a file of its own: at `/$ORPHAN/<record>`, or at one
  of the file's hard-link names. The file itself is still reported, once,
  under one of its names. Expect fewer NTFS entries; on a Windows 10
  checkpoint, 15,389 fewer.
- **`FileByID` asks the allocation map.** On ext, `Deleted` now means libext
  reports the inode free, and a slot that never held an inode returns an
  error wrapping `vhdimap.ErrFileNotFound`. NTFS consults the `$MFT`
  `$BITMAP`. On XFS, an inode number with no inode behind it returns an error
  wrapping `vhdimap.ErrFileNotFound`.
- **`vhdimap` additions are optional.** `PartialWalker` and
  `Capabilities.DirectLookup` are new, and a `Filesystem` that implements
  neither works as before.

# Migrating to v0.4.0

v0.4.0 adds pure VHD footer codecs to `types` and fixes which footer field
gives a VHD its size. **Consumers of the root `libvhdi` API need no code
changes.** Only code that touches `types.FileFooter` or
`types.ParsedFileFooter` directly has to change.

## Renamed fields

| Before | After | Footer offset |
| --- | --- | --- |
| `types.FileFooter.DiskSize` | `types.FileFooter.OriginalSize` | 40 |
| `types.FileFooter.DataSize` | `types.FileFooter.CurrentSize` | 48 |
| `types.ParsedFileFooter.DataSize` | `types.ParsedFileFooter.OriginalSize` | 40 |

The footer stores Original Size (the size at creation) at offset 40 and Current
Size at offset 48. The old field names had the two the wrong way round, and so
did the reader. The names were changed, not just the comments, so code that
relied on the old meaning fails to compile rather than going on with it.

`ParsedFileFooter.MediaSize` keeps its name and is still the virtual size. It
now comes from Current Size.

## Behaviour change: expanded VHDs report their current size

On a VHD grown after creation (for example with `Resize-VHD`), `Size()`,
`Geometry().VirtualSize` and `ParsedFileFooter.MediaSize` used to report the
size at creation, and reads stopped there. They now report the current size,
and the whole disk is readable. `Provenance().OriginalSize` now reports the
size at creation, as documented; before, it reported the current size.

On every other VHD, the two sizes are equal and nothing changes. New-VHD
writes equal sizes, and so does almost every other producer.

## New: footer codecs

`types` now exports `Checksum`, `FooterChecksum`, `(*FileFooter).MarshalBinary`,
`Epoch`, `Time`, `Timestamp`, `CHSGeometry`, `PackGeometry` and `UnpackGeometry`,
plus the constants `FormatVersion1`, `FeatureTemporary`, `FeatureReserved`,
`FixedDataOffset` and `CreatorOSWindows`. They are pure: they encode values into
bytes and back, and libvhdi still never writes an image. A tool that writes a
fixed VHD can build its footer with them, and check its output by opening it
with `OpenVHD`:

```go
f := types.FileFooter{
    Features:         types.FeatureReserved,
    FormatVersion:    types.FormatVersion1,
    NextOffset:       types.FixedDataOffset,
    ModificationTime: types.Timestamp(time.Now()),
    CreatorOS:        types.CreatorOSWindows,
    OriginalSize:     size,
    CurrentSize:      size,
    DiskGeometry:     types.PackGeometry(types.CHSGeometry(size / 512)),
    DiskType:         uint32(types.DiskTypeFixed),
}
copy(f.Signature[:], types.VHDFooterSignature)
f.Checksum = types.FooterChecksum(&f)
footer, _ := f.MarshalBinary()
```

## Go version

The go directive dropped from `go 1.26.2` to `go 1.25`, so requiring libvhdi no
longer raises your module's go line past 1.25.

# Migrating to v0.3.0

v0.3.0 is the first release after v0.2.0 and it is breaking, but narrowly. The
removals are API that could never be satisfied; the one behaviour change is a
foot-gun becoming a choice.

**Most consumers need no changes.** A parsing-only consumer using `OpenFile`,
`ReadAt`, `Format`, `Size`, `BlockSize`, `SectorSize` and `IsDifferencing` —
which is the whole of the known consumer's usage — compiles unchanged.

Start here: build against v0.3.0 and see whether anything breaks. If nothing
does, you are done.

## Breaking changes

### `Version` is now a function

```go
// Before
fmt.Println(libvhdi.Version)

// After
fmt.Println(libvhdi.Version())
```

The constant said `"0.6.0"` while the newest tag was `v0.2.0`, so it was simply
wrong and no consumer could have resolved the version it claimed. `Version()`
reads the module version out of the build information the Go toolchain embeds at
link time, so it reports what was actually compiled in and cannot drift again.

It can return `"(devel)"` when libvhdi is the main module, or `"unknown"` when no
build information is available. Both are honest answers, and a report generator
must be able to record that it could not determine its own version rather than
fail or invent one. **Do not compare the result against a version string
without parsing it first.**

`libvhdi.ModulePath` is new and is the module path the lookup keys on.

### A nil `Options.ParentResolver` now means "the default"

```go
// Before: nil suppressed resolution in Open, but was the default in OpenFile.
disk, err := libvhdi.Open(r, nil)   // did NOT resolve parents

// After: nil means the default in both.
disk, err := libvhdi.Open(r, nil)   // resolves parents, like OpenFile

// To suppress resolution, say so:
disk, err := libvhdi.Open(r, &libvhdi.Options{
    ParentResolver: libvhdi.NoParentResolution,
})
```

`Open` and `OpenFile` documented near-identical behaviour and then behaved
differently, and nothing reported the difference. A differencing disk opened
through `Open` never found its parent, and the symptom — `ErrParentRequired` on
read — is indistinguishable from a parent that is genuinely absent.

**Who this affects:** only code that passed `nil` options to `Open` *and*
intended no resolution. If you were attaching parents by hand with `SetParent`
afterwards, pass `NoParentResolution`.

`Open` also now records the path when the reader names one — an `*os.File`
does — which is what gives the chain search somewhere to look.

### Removed API

Every item here had no caller inside the library or out, and in most cases no
possible caller.

| Removed | Use instead |
| --- | --- |
| `diff.Chain`, `NewChain`, `AddParent`, `Depth`, `Reader`, `BuildVHDResolver` | `Disk.Chain()` |
| `diff.NewVHDResolver`, `diff.NewVHDXResolver` | `diff.New(diff.Config{...})` |
| `bat.BAT`, `bat.SectorRange` | — no implementations existed |
| `block.Block`, `block.BlockReader` | — `ReadSector` was implemented by nobody |
| `metadata.MetadataReader`, `metadata.ItemReader` | — `WriteMetadata` was a write method in a read-only library |
| `VHDXImageHeaderParser.VerifyImageHeaderChecksum` | `ReadImageHeaderAt`, which verifies inline and correctly |
| `types.IOHandle`, `types.AccessFlag`, `types.ParentLocatorHeader` | — declarations with no referents |
| `types.CRC32Polynomial`, `CRC32Initial`, `CRC32FinalXOR` | — CRC-32C lives in `internal/binaryutil` |

`VerifyImageHeaderChecksum` is worth calling out: it was not merely unused but
wrong, computing the CRC over 4024 bytes where the format specifies all 4096. If
you were calling it, it was telling you valid headers were corrupt.

### `ExtentKind` has a new value

```go
switch e.Kind {
case libvhdi.ExtentMapped:
    // ...
case libvhdi.ExtentZero:
    // ...
case libvhdi.ExtentUnresolved:
    // ...
case libvhdi.ExtentZeroedByChild:   // NEW
    // A differencing disk explicitly cleared this range.
}
```

`ExtentZeroedByChild` reads as zeroes exactly like `ExtentZero`, so code that
treats unrecognised kinds as "not mapped" stays correct. Code that enumerated
the kinds exhaustively needs the new case.

The distinction matters for change tracking: clearing a region is a *write*, and
a deletion that zeroes its blocks shows up only this way. Two predicates make
the two questions separable:

```go
e.Kind.ReadsAsZero()   // true for ExtentZero and ExtentZeroedByChild
e.Kind.IsWrite()       // true for ExtentMapped and ExtentZeroedByChild
```

This kind is VHDX-only. A VHD differencing disk has no block state meaning
zero, so a cleared region on a VHD chain reads back as the parent's old
contents — see `docs/SUPPORT-MATRIX.md`.

## Behaviour changes that are not API changes

These need no code edits, but they change what you get back.

### VHD timestamps move forward thirty years

Both the footer's creation time and the dynamic header's parent modification
time were decoded with `time.Unix`. VHD counts seconds from **1 January 2000**,
not the Unix epoch, so every date the library reported was thirty years early —
an image created in 2024 presented as 1994.

If you stored timestamps produced by v0.2.0 or earlier, they are wrong by
946,684,800 seconds. Adding that offset corrects them.

A raw zero now decodes as the zero `time.Time` rather than as midnight on
1 January 2000, because a zero field means the producer recorded no timestamp and
rendering it as an instant invents a fact. Test with `IsZero()`.

### VHDX parents are now verified

Before v0.3.0, `MetadataValues.ParentIdentifier` was never assigned, so a VHDX
parent was accepted on virtual size alone — any same-sized VHDX in the search
directory would be attached. **This could silently produce a wrong
reconstruction of a disk.**

A chain that opened before may now fail with `ErrParentMismatch`. That is the
fix working: the image that was being attached was not the parent. If you need
the old behaviour for a damaged chain, `Options.AllowParentGUIDMismatch` is the
opt-out, and it now raises a `parent_identity_unchecked` warning so the
resulting device is not mistaken for a verified one.

### Damaged VHDs may now open

A dynamic or differencing VHD whose trailing footer is unreadable is now
recovered from its mirror at offset 0, and a 511-byte Virtual PC footer is
accepted. Images that previously failed with `invalid VHD footer signature` may
now open.

Check `FooterRecovered()` or the warnings before treating such an image as
intact.

### Stricter VHDX validation

Some malformed images that previously opened are now refused:

- Region offsets must be 1 MB aligned, not 512-byte aligned.
- Regions must not overlap, and no region type may appear twice.
- Metadata items must fit their region and must not overlap the metadata table.
- An unknown *required* region entry or metadata item is refused even when the
  secondary region table is intact.

Each of these admitted an image that would decode into plausible-looking wrong
data. If a real image is refused, that is a bug — please report it with the
image.

### Errors carry more

Parser errors are now `*StructuralError`, carrying the operation, format, byte
offset and field name. They still wrap the same sentinels, so `errors.Is` checks
keep working:

```go
if errors.Is(err, libvhdi.ErrCorruptImage) { /* unchanged */ }
```

New: `ErrUnsupportedFeature`, distinct from `ErrCorruptImage`. A reserved VHD
disk type or an unknown required VHDX metadata item is now the former. If you
were matching on `ErrCorruptImage` to mean "cannot read this image", match on
both:

```go
if errors.Is(err, libvhdi.ErrCorruptImage) || errors.Is(err, libvhdi.ErrUnsupportedFeature) {
    // cannot read
}
```

They are separate because one says the file is broken and the other says to try
a different tool, and conflating them sends an examiner looking for damage that
is not there.

The error sentinels moved from `reader` to `types`, but `reader.ErrCorruptImage`
is now the same value rather than a second one — so `errors.Is` answers the same
regardless of which layer noticed, which it did not before.

## New things worth adopting

None of these are required.

- **`Geometry()` and `Provenance()`** surface CHS geometry, creator application,
  version and host OS, creation time, the saved-state flag and the original size.
  All were parsed and then discarded before.
- **`Stream`** reads only what is backed. A 4 TB device holding 8 GB costs 8 GB
  of reads rather than 4 TB.
- **`DiscoverChain`** builds the parent→children tree of a checkpoint directory
  from headers alone.
- **`ChangedExtents`** says which byte ranges a checkpoint wrote. For which
  *files*, add the `libvhdi/change` module; the core stays as it is.
- **`report`** produces schema-versioned JSON documents.
- **`GUIDString` / `ParseGUID`**. Both formats store a GUID's first three fields
  little-endian, so printing the bytes in order yields a string that looks like
  a GUID and names a different one.
- **Context variants** of every whole-disk operation. `ReadAt` deliberately
  keeps its `io.ReaderAt` signature.

## Your module graph does not change

libvhdi has no dependencies and v0.3.0 adds none. Upgrading cannot pull anything
into your build, and CI fails the library's own build if that ever stops being
true.

Filesystem-aware features live in the separate `github.com/aoiflux/libvhdi/change`
module, which v0.3.0 introduces. It carries six filesystem libraries and
`libtable`; none of them can reach your build unless you import it, and CI fails
the library's own build if the core ever does.

If you do want file-level change tracking, add it as its own requirement:

```
go get github.com/aoiflux/libvhdi/change
```
