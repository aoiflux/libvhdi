# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project
follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html) with the
usual pre-1.0 caveat: **any 0.x release may break API**, and the Breaking
sections below — not the version number — are the compatibility promise.

## A note on version history

Only **v0.1.0** and **v0.2.0** were ever published as git tags. An earlier
changelog described releases numbered 0.3.0 through 0.6.0 and the library
carried a `Version = "0.6.0"` constant, but no such tags exist, so no consumer
could ever have resolved them — Go modules resolve by tag. That changelog was
removed rather than corrected, which left the library with no history at all.

The work those entries described is real and is in the code. It was simply never
released. It is therefore folded into **v0.3.0** below, which is the first tag
after v0.2.0.

To keep this from recurring, the `Version` constant is gone. `Version()` now
reads the module version out of the build information the Go toolchain embeds at
link time, so it reports what was actually compiled in and cannot be wrong.

## [Unreleased]

## [0.5.2] - 2026-12-29

A security update for `change`. It moves to libntfs v0.5.1, which stops a forged
NTFS image from making the library hold large amounts of memory. Anyone who runs
`change` on images they do not trust should upgrade. Change reports of real
volumes are unchanged. The core module's code is unchanged and still has no
dependencies. No API change.

### Security

- **`change` and `examples/changes` use libntfs v0.5.1**, from v0.5.0. In
  libntfs v0.4.0 and v0.5.0, the error for a damaged `$ATTRIBUTE_LIST` held one
  error for every entry that could not be merged, and the record cache kept it
  while the volume was open. Records can share one list, so a small forged image
  could hold over 300 MB. libvhdi v0.5.0 and v0.5.1 used those versions. v0.4.3
  used libntfs v0.3.6, which libntfs did not check.
- Security IDs lost from a forged `$Secure` also take less memory: only the
  first 256 keep a full description of the damage.

### Changed

- libntfs v0.5.1 refuses an `$ATTRIBUTE_LIST` longer than 256 KiB, the most NTFS
  allows, with an error matching `ErrInvalidAttribute`. The limit was 64 MiB.
- libntfs's `AttributeListError` now joins at most 17 failures and says how many
  more there were. `errors.Is` and `errors.As` still find every kind they found
  before. The NTFS adapter passes the error on and never lists its parts.
- **The satellites require libvhdi v0.5.2**, and `examples/changes` requires
  `change` v0.5.2, so the core and `change` stay tagged in step.

### Tests

- The `change` suite passes against libntfs v0.5.1, with and without the race
  detector.
- `examples/changes -json` was built with libntfs v0.5.0 and with v0.5.1, and
  run on the two frozen Hyper-V checkpoints used for 0.5.1: Windows 10 20H2 and
  Windows Server 2016. Each pair of reports is identical apart from the time it
  was generated.
- A module outside the repository that requires `change` v0.5.2 and imports
  every adapter builds and vets.

## [0.5.1] - 2026-12-29

`change` moves to libntfs v0.5.0, and the README gains a logo and a new layout.
Change reports are unchanged: on two real Windows checkpoints they match 0.5.0's
line for line. The core module's code is unchanged and still has no
dependencies. No API change.

### Changed

- **`change` and `examples/changes` use libntfs v0.5.0**, from v0.4.0. The NTFS
  adapter calls nothing whose behaviour that release changes, so a change report
  is the same:
  - libntfs now decodes a file the Windows Overlay Filter compacted (CompactOS),
    where it returned `ErrWOFCompressed`. The adapter never reads file content.
    It already mapped every data stream of a file, so the `WofCompressedData`
    stream that holds such a file's content was already in its extent map.
  - `Volume.Open` now opens a live record with no usable `$FILE_NAME`, and
    refuses an extension record with no name with `ErrExtensionRecord`. The
    adapter reads records by number with `GetMFTEntry`, never with
    `Volume.Open`.
  - A caller that takes the libntfs volume from `ntfs.Volume.Volume()` gets
    v0.5.0's behaviour: a read of a WOF-compacted file returns its content.
- **The satellites require libvhdi v0.5.1**, and `examples/changes` requires
  `change` v0.5.1, so the core and `change` stay tagged in step.
- **The README has a logo and a new layout**: a header with badges, a short
  "Why libvhdi", a task guide, and the features grouped by purpose. What it
  describes is unchanged.

### Fixed

- Two README examples did not compile. In the extent provenance and chain
  provenance examples, a literal line break split the `Printf` format string
  where `\n` belonged.

### Tests

- The `change` suite passes against libntfs v0.5.0, with and without the race
  detector.
- `examples/changes -json` was built twice, with libntfs v0.4.0 and with v0.5.0,
  and run on two frozen Hyper-V checkpoints: Windows 10 20H2 (a report of
  6,065,911 lines) and Windows Server 2016 (11,525 lines). Each pair of reports
  is identical apart from the time it was generated.
- A module outside the repository that requires `change` v0.5.1 and imports
  every adapter builds and vets. Go ignores `change`'s own `replace` line there,
  as it will for every user.

## [0.5.0] - 2026-12-21

`change` can now compare the part of a damaged volume it can read, when asked,
and list what it could not. By default it still refuses such a volume, and now
does so on every filesystem it supports: the satellite modules move to aoiflux
library releases whose walks report what they step over. `change` can be
installed with `go get`. In the core, a PARTIALLY_PRESENT VHDX block, the kind
most of a Hyper-V checkpoint is made of, is read one run of written sectors at
a time instead of one sector at a time, with the same bytes. A reader that
returns short with no error now fails instead of leaving stale bytes,
mixed-format chains are tested end to end, and the deprecated
`VHDXBATParser.ReadBAT` is gone. The core module still has no dependencies.

This release also carries the read speed-up prepared as 0.4.4, which was never
tagged.

### Added

- **Partial comparison, opt-in.** `DiffOptions.AllowPartialVolume` (`-partial`
  in `examples/changes`) compares a volume that cannot be read in full instead
  of refusing it. Nothing is reported added, deleted or renamed because
  something could not be read:
  - A file found in one state only is added or deleted when the other state
    was read whole, or when that state's filesystem looks the file up by number
    and finds its record free or reused. Otherwise it is listed as not
    compared, with a reason: `absence-unproven`, `unreached` (the lookup found
    it live, somewhere the walk did not reach) or `lookup-failed`.
  - A file whose own record could not be read is `record-unread`. A rename
    stands only when the directory the file left was read in full in the newer
    state and the one it entered in the older; otherwise it is
    `rename-unproven`.
  - The result is marked `Partial`, with `Skipped` listing each region a state
    could not read and `NotCompared` each file left unclassified. `MaxFiles`
    caps both lists, each with its own note.
  - All six adapters implement it. ext, XFS and NTFS look files up by number
    (`Capabilities.DirectLookup`); FAT, exFAT and HFS+ cannot, so there a file
    found in one state only is not compared whenever the other state is
    partial. HFS+ is left out of direct lookup on purpose: libhfs warns that a
    search by CNID can miss a file behind a damaged key.
- **`vhdimap`: the contract for it, all optional.** `PartialWalker`,
  `WalkSkip`, `Capabilities.DirectLookup` and `ErrFileNotFound`. A
  `Filesystem` that implements none of them works as before.
- **Reports: `partial`, `skipped` and `not_compared`** on a changed volume, and
  a `change_volume_partial` warning on the document. A volume compared whole
  carries none of the new keys, so `SchemaVersion` stays 1.
- **`change` can be installed.** `go get github.com/aoiflux/libvhdi/change`
  failed outside this repository: the module required libvhdi v0.0.0, which
  was never tagged, and Go ignores a dependency's `replace` lines. The
  satellites now require v0.5.0, and CI refuses a v0.0.0 requirement.

### Changed

- **The satellite modules use the current aoiflux library releases.** `change`
  and `examples/changes` move to libext v0.5.1, libfat v0.4.0, libhfs v0.4.1,
  libntfs v0.4.0, libxfat v1.5.0 and libxfs v0.5.0, from libext v0.4.2, libfat
  v0.3.5, libhfs v0.3.2, libntfs v0.3.6, libxfat v1.4.2 and libxfs v0.4.1.
  `examples/offsets` moves to libext v0.5.1. libtable v0.2.4 was current.
  libntfs, libext, libhfs and libxfs add a way for a walk to report what it
  stepped over; libfat and libxfat report two losses they used to keep quiet.
  libext v0.5.0 and libhfs v0.4.0 are passed over: the Go module proxy serves
  them from earlier commits than their tags now name.
- **Every adapter's default walk is whole or fails.** v0.4.3 made this true
  for FAT, exFAT and a damaged NTFS `$MFT` run list. The rest stepped over
  damage in silence, so the files in it read as deleted or created:
  - **ext** now also refuses an entry whose inode cannot be read, a listing a
    malformed record would end early, and a directory nested past libext's
    depth cap. `StopOnReadError` moves from the volume to the default walk,
    because libext applies a volume's setting to every walk on it, the partial
    one included.
  - **XFS** walks with `Strict`: an inode that will not open, or a directory
    that will not list in full, fails the walk. The adapter used to call
    `WalkRoot`, which discards the list of what it skipped.
  - **HFS+** fails at the first catalog record, node or leaf it cannot
    deliver. libhfs v0.4.1 walks this way by default; the adapter says so
    itself rather than rest on that.
  - **NTFS** fails at the first live MFT record it cannot deliver whole: one
    that will not read or parse, lies past the `$MFT`'s runs, or has lost an
    extension record or its `$STANDARD_INFORMATION`. Live is the `$MFT`
    `$BITMAP`'s word, so free space that does not parse is not damage.
  - **FAT and exFAT** already refused every skip reason but a revisit, so they
    refuse the two new ones too: a directory whose cluster chain ends early
    (`truncated-listing`, libfat) and a live entry set that cannot be assembled
    into an entry (`entry-set-dropped`, libxfat).
- **`FileByID` asks the allocation map.** NTFS consults the `$MFT` `$BITMAP`:
  a free record that still parses is returned marked `Deleted`, and one that
  does not is `ErrFileNotFound`. ext reads the inode's state from libext, so
  `Deleted` means libext reports it free; a slot never written is
  `ErrFileNotFound`. XFS returns `ErrFileNotFound` for an inode number with no
  inode behind it.
- **A partially present block takes one read per run of written sectors, not
  one per sector.** `VHDXBlockReader` read each written sector of a state-7
  block with its own `ReadAt`, so a fully written 2 MiB stretch cost 4096 reads.
  On a differencing chain it undid work already done: the resolver merges a
  block's sectors into runs by their bitmap bit and hands each run over in one
  call, and the block reader split it back into sectors. Neighbouring sectors
  that share a bitmap state are now served together, one `ReadAt` per written
  run and one clear per unwritten one. Reads return the same bytes. A read that
  fails partway now reports the bytes it delivered, as `io.ReaderAt` asks; the
  count used to stop at the start of the failing sector.
  - Reading one 2 MiB state-7 block from a file the OS has cached, so each
    read costs a system call and no disk time: 4097 reads and 34 MB/s before,
    2 reads and about 5.9 GB/s after when every sector is written; 69 MB/s to
    about 2.0 GB/s with 64-sector runs. A block of alternating single sectors
    has nothing to merge and is unchanged.
  - Through the resolver, on a two-disk chain on file: 63 MB/s to 889 MB/s.
  - Whole-disk SHA-256 of frozen Hyper-V checkpoints, each 127 GiB virtual,
    with the chain resolved: a four-image Fedora chain 80–88 s to 49–50 s, a
    seven-image Ubuntu chain 127–133 s to 113–117 s, and a three-image
    Windows 10 chain 139–144 s to 109–113 s. Every 64 MiB piece and the extent
    list matched 0.4.3. How much a chain gains depends on how much of it is
    state-7 blocks.
  - daffy, an image-diff tool, measured full file-level diffs of Hyper-V
    checkpoints with an experimental version of this change at 1.6 to 5.3
    times faster, with byte-identical reports.
- **Extent mapping reads a partially present block's sector bitmap once.**
  `Extents` classified a state-7 block of a non-differencing disk one sector
  at a time, each with a one-byte read of the bitmap: 2048 reads for a 1 MiB
  block. It now reads the bitmap bytes covering the range once and returns the
  same extents. The specification allows state 7 only in differencing disks,
  which take the resolver path and already read the bitmap once, so only an
  unusual image reached this. `vhdxSectorPresent`, which `VirtualToFileOffset`
  also uses, is now a one-sector call of the same code, so the two paths still
  share one implementation of the bitmap rule.

### Breaking

- **`bat.VHDXBATParser.ReadBAT` is removed**, deprecated since 0.4.2. It read
  the entry count for a non-differencing disk whatever the disk type, which
  loses the last chunk's sector bitmap on some differencing disks. Use
  `ReadBATForDiskType`; [MIGRATION.md](docs/MIGRATION.md) shows the one-line
  change. `bat.VHDBATParser.ReadBAT` is a different method and stays.
- **FAT12 and FAT16 root entries have new `file_number` values** in `change`
  reports (see Fixed), so they do not match reports from earlier versions.
- **`change` refuses damaged ext, XFS, HFS+ and NTFS volumes it used to
  compare in part** (see Changed). Set `AllowPartialVolume` to compare them.

### Fixed

- **A reader that returns short with no error now fails the read.**
  `io.ReaderAt` requires a short read to say why, and libvhdi mostly checked
  the error alone. On a differencing VHDX, a reader that broke the contract got
  wrong data through with no error in two places: a short read of a written run
  in a state-7 block returned whatever the buffer held, and a short read of a
  sector bitmap left written sectors marked absent, so they were read from the
  parent. Every read from the reader passed to `Open`, `OpenVHD`, `OpenVHDX` or
  a `ParentResolver` now goes through a guard that turns a short count with a
  nil error into an error wrapping `io.ErrUnexpectedEOF`. Size and path
  detection still see the reader itself, because they look for its methods.
- **An ext volume that does not start at byte 0 of the disk is opened.** It
  never was: every one was refused as "invalid ext superblock", so on a
  partitioned disk `change` compared no ext volume at all and said so only in
  a `change_volume` warning. libext adds `Options.BaseOffset` to the offsets it
  reports but reads from the start of its reader, and the adapter handed it
  the whole disk, so it looked for the superblock 1024 bytes into the disk.
  The adapter now hands libext the volume. On a frozen Ubuntu checkpoint the
  ext4 root, refused by 0.4.3, now reports 482,118 changed files.
- **The first entry of a FAT12 or FAT16 root directory was left out of the
  comparison.** The fixed root has no cluster, and libfat names it 0, so its
  first entry packed to the zero identity, which `change` treats as no
  identity. Root entries are now numbered as if the root were cluster 1, which
  the format reserves. Their `file_number` values change.
- **An NTFS file whose parent chain cannot be followed no longer reads as
  renamed.** libntfs files it under `$ORPHAN` by record number, and the adapter
  took that number as the file's name. The name now comes from the record.
- **An NTFS file that outgrew its MFT record was also reported as a second
  file.** Once a file's attributes no longer fit its record, NTFS moves some
  into an extension record. libntfs walks every record that parses, extension
  records included, and the adapter took each for a file of its own: at
  `/$ORPHAN/<record>` when it held no name, or at one of the file's hard-link
  names when it held a `$FILE_NAME`, as heavily linked Windows files do. The
  file itself was reported too, and already maps those clusters. The adapter
  now passes over extension records, and `FileByID` and `ExtentsForFile` return
  `ErrFileNotFound` for one. On a frozen Windows 10 checkpoint, 0.4.3 reported
  15,389 such records as added, deleted, modified or renamed, 4,835 of them
  under `$ORPHAN`. Each was read back from the volume and is an extension
  record, and every other entry in the report is unchanged.
- **An NTFS stream that cannot be mapped in full fails `ExtentsForFile`.** The
  adapter dropped such a stream and returned the rest of the file's map, so a
  write to the part it could not place read as no change. `Diff` now leaves the
  file out with an "extent map unreadable" note.
- **Two comparisons of the same states could produce different documents.**
  Changes were sorted by path and kind, and the loops that find them range over
  maps, so changes tied on both came out in a different order on each run, and
  `MaxFiles` could keep a different subset. Identity now breaks the tie, and
  `NotCompared` is ordered the same way. The "extent map unreadable" notes,
  also written in map order, are sorted.

### Tests

- **Partially present blocks.**
  - `TestVHDXPartialBlockReadsMatchModel` compares reads of two consecutive
    state-7 blocks with a byte model, at 512- and 4096-byte sectors, with the
    blocks first in their chunk and partway into it. Layouts: every sector
    written, none, one run in the middle, alternating sectors, and runs that
    start, end or straddle bitmap byte boundaries. Reads start on every sector
    edge, a byte either side of it and mid-sector, and run for lengths within
    a sector, across sectors, and to the end of the second block.
  - `TestVHDXPartialBlockReadsEachRunOnce` counts the reads that reach the
    image: one bitmap read per block and one payload read per written run the
    request touches. It fails against 0.4.3, which took 4096 payload reads for
    a fully written 2 MiB block.
  - `FuzzVHDXPartialBlockRead` holds reads to the same model for any bitmap,
    range, sector size and position in the chunk.
  - `TestDifferencingVHDXPartialBlockReadsEachChildRunOnce` reads a state-7
    block of a differencing VHDX through the resolver and counts reads of the
    child's file: one payload read per written run. It fails against 0.4.3,
    which made 1149 payload reads for three runs. It also pins the resolver's
    own bitmap read on top of the block reader's, one per run, a known repeat
    the OS cache absorbs.
  - `TestVHDXPartialBlockExtentsReadTheBitmapOnce` maps a state-7 block of a
    non-differencing VHDX and requires one bitmap read, extents equal to a
    per-sector model, and `VirtualToFileOffset` agreeing at every run edge. It
    fails against 0.4.3, which made 2048 one-byte bitmap reads.
  - `BenchmarkVHDXPartialBlockRead` (block) reads a 2 MiB state-7 block from
    memory and from a file for three layouts and reports reads per operation.
    `BenchmarkSequentialReadDifferencingPartialBlock` (reader) reads a state-7
    block through a chain on files.
- **Short reads** (`reader/shortread_test.go`): a test reader returns half of
  any read touching a chosen range, with no error. Reads of a dynamic VHD
  payload, a fully present VHDX block, a state-7 run, a sector bitmap and a
  parent, and opens past a short VHDX metadata region, VHD dynamic header or
  format signature, must all fail with `io.ErrUnexpectedEOF`. Without the
  guard, the state-7 run and the sector bitmap returned wrong data with no
  error.
- **Mixed-format chains** (`reader/mixedchain_test.go`): a VHDX child over a
  VHD parent at 512- and 4096-byte sectors, and a VHD child over a VHDX parent,
  checked against a per-sector model for bytes, extents, the file each extent
  names and the child's changed ranges. A VHDX child naming the wrong VHD
  parent is refused with `ErrParentMismatch`. They found no bug.
- **Partial comparison, engine** (`change/partial_test.go`): each branch of
  the rule against a fake filesystem with skips, record runs and a
  free/reused/live record table, plus cancellation, `MaxFiles`, directories
  left out, and default mode refusing what partial mode compares.
  `FuzzPartialComparisonNeverMisclassifies` checks random inventories and
  skips against a model that knows the true file sets: nothing may be called
  added, deleted or renamed against it.
- **Partial comparison, end to end.** A FAT12 floppy with an unreadable
  directory, a hand-built 1 MiB exFAT volume (boot, up-case and entry-set
  checksums by the specification) with an unreadable directory and an entry set
  that will not assemble, and an NTFS volume with a damaged in-use record. Each
  is refused by default, and compared in part with its skips and uncompared
  files listed. ext, XFS and HFS+ test the mapping from library skips and
  inode states to the contract.
- **Regressions.** Each fails on the code it fixes:
  `TestFirstRootRecordHasAnIdentity` (FAT), `TestOpenReadsTheVolumeAtItsBase`
  (ext), and for NTFS `TestOrphanKeepsItsOwnName`,
  `TestAnExtensionRecordIsNotAFile`,
  `TestExtentsForFileReportsAStreamItCannotMap` and
  `TestAGrownFileIsModifiedAndNothingElse`, which compares a hand-built volume
  before and after a file's `$DATA` moves into an extension record. In
  `change`, `TestChangesSharingAPathAreOrderedByIdentity`,
  `TestPartialUncomparedSharingAPathAreOrderedByIdentity` and
  `TestUnreadableExtentMapNotesAreOrdered` compare five runs. Each adapter's
  `TestDefaultWalkIsStrict` pins the option that keeps its default walk whole.
- **Reports.** A partial volume carries `partial`, `skipped` and
  `not_compared`, and a volume compared whole serialises exactly as before.

## [0.4.3] - 2026-12-16

The satellite modules move to the current aoiflux library releases, and
`change` now compares a volume whole or not at all. Only real partitions are
opened, their offsets can no longer wrap, and a directory tree or `$MFT` that
cannot be read in full refuses the volume instead of being compared in part.
The core module is unchanged and still has no dependencies. No API change.

### Changed

- **The satellite modules use the current aoiflux library releases.**
  `change` and `examples/changes` move to libext v0.4.2, libfat v0.3.5, libntfs
  v0.3.6, libtable v0.2.4 and libxfat v1.4.2, from libext v0.4.0, libfat
  v0.3.3, libntfs v0.3.4, libtable v0.2.3 and libxfat v1.4.0.
  `examples/offsets` moves to libtable v0.2.4 and libext v0.4.2. libhfs v0.3.2
  and libxfs v0.4.1 were already current. None of these releases removes or
  renames API. Among their fixes, these reach a change report through the
  adapters:
  - exFAT entries whose names are 241 to 255 code units long are listed. They
    used to be left out of the walk, live or deleted (libxfat v1.4.2).
  - FAT entries with a byte from 0x7F up in the extension are listed. They used
    to be dropped (libfat v0.3.4).
  - An ext image with a forged inline-data size no longer ends the process with
    an out-of-memory fatal error when the walk lists an inline directory (libext
    v0.4.2).
  - An NTFS boot sector that made libntfs panic with an integer divide by zero
    is refused with an error (libntfs v0.3.5).
- **A volume that cannot be read in full is refused, not compared in part.**
  A walk that steps over part of a volume returns the same nil as a complete
  one. The files it missed then read as deleted, or as created when only the
  other state could be read, and nothing in the report said so. Each such
  volume now fails, and is reported in a `change_volume` warning that names
  the cause:
  - **ext.** From v0.4.2, libext skips a directory it cannot list and records
    a warning, where it used to end the walk. The adapter has no channel for
    libext's warnings, so it sets `Options.StopOnReadError`, which keeps the
    old behaviour.
  - **FAT and exFAT.** libfat and libxfat have always stepped over a directory
    they could not read, one naming a cluster outside the data area, and one
    at the depth limit. libxfat also steps over a directory it could read only
    in part. The adapters now hear about each skip through the `OnSkip`
    callbacks that libfat v0.3.4 and libxfat v1.4.1 added, and fail the walk on
    every reason but one. That one is a directory linked from two places,
    which is read once under the name met first, so nothing is missing. A skip
    reason a later library adds fails too.
  - **NTFS.** libntfs v0.3.6 opens a volume whose `$MFT` run list does not fit
    the volume, and reports it only through `MFTDataRunsError`. The walk then
    skips every record the run list cannot locate. The adapter now refuses
    such a volume with an error wrapping `libntfs.ErrInvalidMFTRuns`.

### Fixed

- **A partition entry whose byte range wraps is refused** rather than opened at
  the wrapped offset. `OpenVolumes` multiplied each entry's start LBA and
  length by the block size unchecked. A GPT entry starting at LBA 2^55+1 with
  512-byte blocks wrapped to byte offset 512, which passes every later bounds
  check, so a filesystem was looked for where the table records none. libtable
  keeps such an entry and warns about it rather than dropping it, so this was
  reachable from a crafted table. Offsets now come from libtable's checked
  `Table.ByteRange`. An entry it cannot address is reported in an error that
  names the partition and wraps `libtable.ErrOverflow`, and the remaining
  partitions are still opened.
- **Only real partitions are opened as volumes.** libtable maps the whole
  disk, so its rows include the MBR and GPT structures, extended containers
  and the free space between partitions. `OpenVolumes` tried every row. On
  every GPT disk that added a warning for each header, entry array and gap.
  Worse, free space that still held a deleted
  partition's boot sector was opened and compared as if it were a live volume.
  Rows libtable does not mark as allocated are now passed over. This predates
  0.4.3.
- **A partition table with no partitions, or a partition that cannot hold a
  volume, is reported.** Both used to produce no volumes and no warning, which
  reads the same as a disk where nothing changed. A table listing no
  partitions, and a partition entry that starts at offset 0, holds no bytes, or
  starts past the end of the disk, now each produce an error.

### Tests

- `TestUnaddressablePartitionIsRefused` builds a GPT, with valid CRCs and a
  backup, whose only entry starts at LBA 2^55+1. It checks that no volume is
  opened and that the only error wraps `libtable.ErrOverflow`. It fails against
  the old arithmetic, which tried the entry at offset 512.
- `TestOnlyRealPartitionsAreOpened` puts a FAT boot-sector signature in a GPT
  disk's free space and checks that only the one real partition is tried.
  `TestEmptyPartitionTableIsReported` checks that an empty GPT produces exactly
  one error. Both fail against the old loop, which tried every row.
- The FAT adapter's tests build a 1.44 MB FAT12 floppy by hand. A directory
  whose chain runs into a bad cluster, and one naming a cluster past the data
  area, each fail `WalkFiles`, and the bad-cluster one also fails the index
  `FileByID` reads. A cross-linked directory still walks in full. All but the
  last fail against the old adapter, which returned nil.
- `TestSkipPolicy`, in the FAT and exFAT adapters, checks every skip reason
  against the adapter's own walk options, including a reason the library has
  yet to define. exFAT has no image-level test: its fixture needs boot,
  up-case and entry-set checksums, and libxfat's own tests cover when each
  reason is raised.
- The NTFS adapter's tests build a 64 KiB volume whose `$MFT` record carries a
  chosen run list. A run longer than the volume, and one starting past its
  end, are refused with `libntfs.ErrInvalidMFTRuns`. A sound run list opens.
  The refusals fail against the old adapter.
- `TestPartitionSpanRefusesWrappingRanges`, `TestPartitionSpanOrdinaryEntry`
  and `TestPartitionSpanDefaultsBlockSize` pin the offset helper: wrapping
  starts and lengths at 512- and 4096-byte blocks, a range ending past
  `math.MaxInt64`, an ordinary entry, and the 512-byte default for a table that
  reports no block size.
- `TestOpenOptionsStopOnReadError` checks that the ext adapter asks for
  `StopOnReadError`. libext's own tests cover what the option does.

## [0.4.2] - 2026-10-29

Two data-correctness fixes for differencing VHDX. Both returned wrong bytes with
no error, so anything indexed or hashed from an affected read held content the
snapshot never had. Both were found by DUES on a Hyper-V corpus and checked
against libyal vhdimount. No API break.

### Fixed

- **Data correctness: an unaligned read in a PARTIALLY_PRESENT block returned
  bytes from the start of the sector** (PAR-31). `VHDXBlockReader` read each
  present sector of a state-7 block from the start of the sector, even for
  the first sector of a read that begins partway into it. The result was
  shifted back by the read's offset within the sector. Sector-aligned reads
  were correct, so the damage showed where data is read at odd offsets: on a
  Hyper-V Ubuntu chain, the ext4 root inode, 256 bytes into a sector, read
  wrong in every layer, and the newest snapshot listed no files. Every differencing
  VHDX was affected, through `ReadAt` and through the chain resolver. Each
  chunk is now read from the block offset it is copied to.
- **Data correctness: a differencing VHDX that ends partway through a chunk
  lost that chunk's sector bitmap** (PAR-33). A chunk's sector bitmap entry
  follows its payload entries in the BAT, and a differencing BAT holds whole
  chunks (MS-VHDX 2.5). The parser read `N + ceil(N/R)` entries, which stops
  short of the last chunk's bitmap entry whenever the block count `N` is not
  a multiple of the chunk ratio `R`. That bitmap was then taken as absent:
  every PARTIALLY_PRESENT block in the last chunk was read wholly from the
  parent (or as zeroes with no parent), and `Extents` reported its sectors as
  the parent's. A disk smaller than one chunk lost its only bitmap. Hyper-V's
  default 127 GiB disk has 2 MiB blocks and `R = 2048`, so its last 3 GiB were
  affected; every differencing layer in the DUES corpus ends inside a chunk.
  The BAT is now read with the count the specification gives for the disk
  type, `ceil(N/R) × (R + 1)` for a differencing disk.

### Added

- `bat.VHDXBATEntryCount(blockCount, chunkRatio, diskType)` returns the
  MS-VHDX 2.5 BAT entry count for a disk type: `ceil(N/R) × (R + 1)` for a
  differencing disk, `N + floor((N - 1)/R)` for a fixed or dynamic one. The
  reader validates the BAT size with the same function that sizes the read,
  so the two cannot drift apart.
- `bat.VHDXBATParser.ReadBATForDiskType` reads that many entries.

### Deprecated

- `bat.VHDXBATParser.ReadBAT`. Its behaviour is unchanged, which means it
  still misses the last chunk's sector bitmap of a differencing disk whose
  block count is not a multiple of the chunk ratio. Use
  `ReadBATForDiskType`. The reader no longer calls it.

### Changed

- **A differencing VHDX whose BAT region, or file, is too small for the
  specification's entry count is refused** with `ErrCorruptImage`. Before, it
  opened and silently lost its last chunk's sector bitmap. Hyper-V writes the
  full count: a 127 GiB disk needs 65,568 entries (524,544 bytes) of its
  1 MiB region. Every layer of the DUES corpus opens.
- A fixed or dynamic VHDX needs one BAT entry fewer than before, which is
  the specification's count. For such a disk whose block count is a multiple
  of the chunk ratio, the last chunk's sector bitmap is now reported absent.
  The specification does not require that entry to exist, and these disk
  types never use it: a PARTIALLY_PRESENT block is invalid outside a
  differencing disk.

### Tests

- `TestVHDXPartialBlockUnalignedReads` (block) and
  `TestDifferencingVHDXUnalignedReadsInPartialBlock` (a chain opened with
  `OpenFileWith`) read at every start offset in the first two sectors, at
  lengths within, up to and across sector boundaries, for 512- and
  4096-byte sectors, and compare each result with a byte model.
  `TestDifferencingVHDXUnalignedReadReport` is the reproduction from the
  report.
- `TestVHDXPartialBlockExtentsMatchReadAt` checks that the bytes at each
  mapped extent's file offset are the bytes `ReadAt` returns, for a range
  starting mid-sector. `Extents` was already right; `ReadAt` was not.
- `TestDifferencingVHDXPartialLastChunk` gives a disk a PARTIALLY_PRESENT
  block in a one-block last chunk and checks reads, `vhdxSectorPresent` and
  `Extents`. `TestDifferencingVHDXSingleChunkBitmap` covers a disk smaller
  than one chunk. `TestDifferencingVHDXExactChunkMultiple` is the control
  that already passed.
- `TestVHDXBATEntryCount`, `TestVHDXBATForDiskTypeLastPartialChunk` and
  `TestVHDXGeometryBATCount` pin the counts, the parsed bitmap offsets and the
  BAT size check.
- The fixture BAT region grows from 512 KiB to 1 MiB, because the
  4096-byte-sector differencing fixture now needs 16 bytes more than 512 KiB.
  Two fixture comments that described the old count as a format rule are
  corrected.

## [0.4.1] - 2026-10-11

Follow-up fixes to v0.4.0. No API change.

### Changed

- **`types.Epoch` is documented as informational** (VHDI-R1). It is an exported
  variable, so a caller can assign it. `Time` and `Timestamp` use an unexported
  constant and never read `Epoch`, so assigning it has no effect on any codec.
  That was already so in v0.4.0, but nothing said it or tested it. `Epoch` stays
  exported, because removing it would break the API.
- **The satellite modules use the current filesystem library releases**
  (VHDI-R2). `change` and `examples/changes` move to libext v0.4.0, libfat
  v0.3.3, libntfs v0.3.4 and libtable v0.2.3. `examples/offsets` moves from
  libtable v0.1.1 and libext v0.1.0 to libtable v0.2.3 and libext v0.4.0. No
  code change was needed. The core module still has no dependencies.

### Tests

- **The CHS port is checked against Windows on every run** (VHDI-T1).
  `reader/testdata/footers` holds the 512-byte footers of VHDs created by the
  Windows virtual disk API: fixed 3 MiB, 512 MiB, 1 GiB and 40 GiB, and a
  dynamic 127 GiB. `TestWindowsFootersMatchTheCodecs` parses each, recomputes
  `CHSGeometry(CurrentSize/512)` and `FooterChecksum`, compares them with what
  Windows stored, and round-trips the bytes through `MarshalBinary`. It needs
  no environment variable, so CI runs it. All five match, including the values
  v0.4.0 had derived by hand. A README next to the footers records how they
  were made. The full-image `TestCorpusVHDFootersMatchTheCodecs` is unchanged.
- `TestReassigningEpochDoesNotChangeTheCodecs` assigns `types.Epoch` and checks
  that `Time` and `Timestamp` are unaffected.

## [0.4.0] - 2026-10-11

Pure VHD footer codecs for tools and tests that produce footers of their own,
and a fix to which footer field gives a VHD its size. Breaking, narrowly: two
`types.FileFooter` fields and one `types.ParsedFileFooter` field are renamed to
the names the specification gives them. See [docs/MIGRATION.md](docs/MIGRATION.md).

### Breaking

- **`types.FileFooter.DiskSize` and `DataSize` are now `OriginalSize` and
  `CurrentSize`**, and **`types.ParsedFileFooter.DataSize` is now
  `OriginalSize`**. The old names described the fields the wrong way round, and
  they were read the wrong way round too (see Fixed). A rename makes code that
  set or read them fail to compile instead of silently keeping the old meaning.

### Fixed

- **A VHD expanded after creation reported its old size.** The footer records
  Original Size at offset 40 and Current Size at offset 48. libvhdi read offset
  40 as the virtual size and reported offset 48 as `Provenance().OriginalSize`.
  On an image grown with `Resize-VHD`, `Size()` therefore reported the size at
  creation, and reads stopped there, so everything past the old end was out of
  reach. The test fixture wrote the same swapped layout, so the suite passed.
  Images straight from New-VHD record equal sizes, so the real-image corpus did
  not catch it either. `MediaSize`, `Size()` and `Geometry().VirtualSize` now
  come from Current Size, and `Provenance().OriginalSize` from Original Size. A
  new test writes the two fields by offset, independently of the fixture.
- **Documentation of three footer fields.** `ModificationTime` and
  `ParentModificationTime` were documented as Unix timestamps; they count
  seconds from 2000-01-01T00:00:00Z, which is how the library has decoded them
  since v0.3.0. `FileFooter.Checksum` and `DynamicDiskHeader.Checksum` were
  documented as CRC-32; they are the specification's one's-complement byte sum.
  The VHDX header and region-table checksums now say CRC-32C rather than CRC-32.
  `ParsedFileFooter.Features` described the flags as bit 1 temporary, bit 0
  reserved and bit 31 always set; the specification defines 0x00000001 as
  Temporary and 0x00000002 as Reserved, which must always be set.

### Added

- **Pure VHD footer codecs in `types`.** They read and write byte slices and
  values, never files; libvhdi still writes no image. They are the code the
  reader itself verifies with, exported so that a producer computes a footer
  exactly the way libvhdi checks it:
  - `Checksum(b []byte) uint32`: the one's-complement byte sum.
  - `FooterChecksum(f *FileFooter) uint32`: the checksum `f` should carry, with
    its Checksum field taken as zero.
  - `(*FileFooter).MarshalBinary() ([]byte, error)`: the 512-byte big-endian
    structure, every field at its specified offset.
  - `Epoch`, `Time(uint32) time.Time` and `Timestamp(time.Time) uint32`: the
    2000-based timestamp. `Time(0)` is the zero Time, meaning "none recorded".
    `Timestamp` clamps out-of-range times to 0 and 0xFFFFFFFF rather than
    wrapping them.
  - `CHSGeometry(totalSectors uint64)`: a direct port of the specification
    appendix's "CHS Calculation".
  - `PackGeometry` and `UnpackGeometry`: the footer's Disk Geometry field.
- **Footer field constants in `types`**, typed to match the `FileFooter` fields:
  `FormatVersion1`, `FeatureTemporary`, `FeatureReserved`, `FixedDataOffset`
  and `CreatorOSWindows` ("Wi2k").

### Changed

- **The go directive is `go 1.25`, down from `go 1.26.2`.** The core module uses
  nothing newer, which `go vet`'s `stdversion` check confirms. A module that
  requires libvhdi no longer has its own go line raised to 1.26.2. The
  satellite modules (`change`, `examples/offsets` and `examples/changes`) are at
  `go 1.25.5`, the lowest version their dependencies allow.
- The reader now uses the exported codecs internally, so there is one
  implementation of each. `internal/binaryutil.VHDChecksum` is gone; it was
  internal.

### Tests

- The codecs are tested against the specification rather than against
  themselves. Each footer field is checked at its specified offset. The checksum
  is checked against an independently written byte sum. `Timestamp` and `Time`
  round-trip every year from 2000 to 2136, including both ends of the range.
  `CHSGeometry` is checked at each branch boundary of the appendix algorithm,
  with expected values derived by hand, at 512 MiB, 1 GiB and 127 GiB, and in a
  100,000-size sweep that confirms no geometry describes more sectors than the
  disk holds.
- A footer built with the codecs passes the parser's checksum check, and fails
  it with any single byte flipped. It round-trips through the parser to an
  identical struct, and the fixture's footer round-trips to identical bytes. A
  fixed VHD built from the codecs alone opens with `OpenVHD`.
- `TestCorpusVHDFootersMatchTheCodecs` holds the codecs to Hyper-V's own
  footers: for every `.vhd` in `LIBVHDI_CORPUS`, the geometry, checksum and
  bytes must match exactly.

## [0.3.0] - 2026-09-17

Everything since v0.2.0. Breaking, but narrowly: the removals are API that could
never be satisfied, plus one silent foot-gun that is better as a loud one.

### Fixed

- **VHD absolute-path parent locators were undecodable.** The `W2ku` platform
  code was defined as `0x5732316B`, whose bytes spell `"W21k"`. The spec value is
  `0x57326B75`. Every real absolute-path locator therefore fell to the `default`
  branch of `readLocatorPath`, kept an empty `Value`, and was dropped from the
  parent candidate list. Only relative (`W2ru`) locators and the legacy
  512-byte `ParentFilename` field ever drove VHD parent resolution. No test
  caught it: the only `W2ku` coverage constructed a `ParentLocatorEntry` literal
  and never went through the parser.

- **VHDX parents were accepted on virtual-size match alone.** This is the most
  serious defect in the release, because it could silently produce a *wrong
  reconstruction of a disk* rather than an error.

  `MetadataValues.ParentIdentifier` was declared but never assigned. Its only
  source is the VHDX `parent_linkage` locator key, which the metadata parser
  discarded — it kept `relative_path`, `absolute_win32_path` and `volume_path`
  and nothing else. So `ParentIdentifier()` always returned the zero GUID for
  VHDX, and `verifyParent` short-circuited before it ever compared anything.
  Any same-sized VHDX in the search directory would be attached as the parent.

  `parent_linkage` is now parsed and the identity is verified. This makes the
  documented guarantee true; it was false before.

  The optional `parent_linkage2` key is deliberately left unparsed. It would
  only ever widen what counts as an acceptable parent, and widening the check
  this release exists to introduce -- on a reading of the specification this
  implementation cannot test against a producer that emits the key -- is not a
  trade worth making. It is recorded as a known deviation instead.

- **Unknown required region entries were ignored in the primary region table.**
  MS-VHDX requires an implementation to fail on a region it does not understand
  that is marked required. `locateRegions` implemented the rule correctly, but
  its error was discarded at the call site. A primary table carrying such a
  region *plus* valid BAT and Metadata entries yielded non-zero offsets, so the
  secondary table was never consulted and the mandated failure never surfaced.
  The rule was only ever enforced on the fallback path. This is precisely the
  forward-compatibility guard the specification exists to provide.

- **`Extents` over-reported mapped bytes for VHDX partially allocated blocks.**
  `blockFileOffset` treated any allocated BAT entry as fully mapped, and block
  state 7 sets `IsAllocated`. Unlike `VirtualToFileOffset`, it never consulted
  the sector bitmap. On a non-differencing VHDX with state-7 blocks,
  `Extents`, `AllExtents` and `MappedBytes` claimed a file offset for sectors
  that `ReadAt` correctly served as zeroes — so a sparse-aware imaging tool
  driven by the extent map would have copied uninitialised bytes as though they
  were data.

- **VHD timestamps were decoded against the wrong epoch.** Both the footer's
  creation time and the dynamic disk header's parent modification time were read
  as Unix timestamps. VHD counts seconds from 1 January 2000, so every date the
  library reported was thirty years early: an image created in 2024 presented as
  1994. A raw zero now decodes as the zero `time.Time` rather than as midnight on
  1 January 2000, because a zero field means the producer recorded no timestamp
  and rendering it as an instant invents a fact.

- **A damaged VHD tail made an otherwise intact image unopenable.** Dynamic and
  differencing disks mirror the footer at offset 0 for exactly this case, and the
  library never read it. It also rejected the 511-byte footer Microsoft Virtual
  PC wrote before the format was documented. Both are now recovery paths, tried
  in order after the conformant footer fails, and when all three fail the error
  names each location. A footer is never accepted at offset 0 for a fixed disk,
  where offset 0 is payload rather than a mirror.

- **VHDX region offsets were checked for 512-byte alignment; the specification
  requires 1 MB.** The first megabyte holds the file identifier, both headers and
  both region tables, so the weaker check admitted a region placed on top of
  them. Region overlap was not checked at all - two regions on the same bytes
  both parse, and whichever is read second decodes bytes belonging to the other.
  Unknown region types participate in the overlap check: the library does not
  know what such a region holds, but it does know nothing else may occupy that
  space. Duplicate region types are refused.

  The unknown-required-region rule now runs before the structural checks, so a
  malformed unknown-required region can no longer be downgraded to "damaged
  table" and skipped by falling through to the secondary copy.

- **VHDX metadata item offsets and lengths were never bounds-checked** against
  the region containing them, so a crafted pair read outside it. Items must now
  fit the region, must not overlap the metadata table itself, must not exceed the
  format's 1 MB maximum, and must have a zero offset when they have zero length.
  Zero-length items are skipped rather than parsed - they were previously
  decoding the table's own signature bytes as a value.

- **The VHDX creator string decoded to a single character.** The file
  identifier's Creator field is 512 bytes of UTF-16 little-endian, and it was
  read as a NUL-terminated byte string — so it stopped at the high byte of the
  first character and "Microsoft Windows 10.0" came back as "M". It is now
  decoded correctly and surfaced through `Provenance`.

- **The VHD per-block sector bitmap computed to zero bytes** for any block
  smaller than 4096, and zero passed validation. A zero-sized bitmap puts every
  block's data one sector early and leaves a differencing disk with no
  sector-presence information, so every sector appears to come from the parent.
  It is now floored at one sector and rounds up rather than truncating.

### Changed

- **`vhdimap.ByteRange` offsets are disk-absolute, not volume-relative.** The
  package originally documented them the other way and told implementations to
  say which they returned. That was the wrong shape: relating two coordinate
  spaces is the one mistake in this design that produces a confident *wrong
  answer* rather than an error, because a volume-relative range compared against
  a whole-disk one still intersects, and every file appears changed or none does.

  Requiring one coordinate space removes the arithmetic instead of documenting
  it. It also matches the parsers rather than fighting them: all six adapted
  libraries already have a `BaseOffset` option that is added to every offset they
  report, so each adapter passes the partition's base and the result needs no
  adjustment. `Capabilities.BaseOffset` now records the base that *was* applied,
  for reporting, rather than one the caller is expected to add.

- **`vhdimap.Filesystem.ExtentsForFile` returns `[]FileExtent`, not
  `[]ByteRange`.** A disk range alone cannot say *where inside a file* a change
  fell, and deriving the position by accumulating run lengths is wrong for any
  file with a hole — a sparse run occupies file offsets while occupying no disk,
  so every offset after the first hole would be shifted. `FileExtent` carries
  both axes, which every one of the six libraries already had to hand.

- **`Version` is now a function, not a constant.** `Version()` derives the
  module version from `runtime/debug.ReadBuildInfo`. It returns `"(devel)"` when
  libvhdi is the main module and `"unknown"` when no build information is
  available, so a report generator can always record *something* about the
  producing tool.

- **A nil `Options.ParentResolver` now means the default, not "do nothing".**
  `Open` and `OpenFile` documented near-identical parent resolution and then
  behaved differently: `OpenFile` searched the image's own directory, `Open` with
  nil options searched nowhere, and nothing reported the difference. A
  differencing disk opened the second way never found its parent, and the
  symptom - `ErrParentRequired` on read - is indistinguishable from a parent that
  is genuinely absent. `Open` also records the path when the reader names a file,
  which is what gives the chain search somewhere to look.

  Callers relying on nil to suppress resolution must now pass
  `NoParentResolution`.

### Added

- **Warnings.** Refusing to open a damaged image and opening it silently are both
  wrong for forensic use: the first loses recoverable evidence, the second
  presents a recovered or unverified reconstruction as an intact one.
  `Disk.Warnings()` returns the caveats for a disk and every parent attached
  below it, each carrying the path of the image it concerns. Four kinds ship:
  `footer_recovered`, `parent_timestamp_mismatch`, `parent_identity_unverifiable`
  and `parent_identity_unchecked`.

- **`FooterSource()` and `FooterRecovered()`**, reporting which copy of the VHD
  footer a disk was opened from. An image opened from a fallback is damaged, and
  an acquisition record has to say so rather than presenting it as an intact
  read.

- **Parent modification time is now compared.** A differencing child records its
  parent's modification time and nothing ever checked it. A parent written to
  since the child was created makes the reconstructed device wrong in a way no
  other check detects - the identifier still matches and the size still matches.
  It is a warning, not an error: filesystem timestamps do not survive a copy, so
  failing the open would refuse far more good images than bad ones.
  `ParentSource.ModTime` carries the value from the resolver.

- **`Geometry()` and `Provenance()`.** The parsers always decoded CHS geometry,
  the creating application, its version and host OS, the feature word, the
  saved-state flag and the size a disk had at creation — and then dropped every
  one of them. None was reachable through the public API, so none could appear in
  a report. `ParsedFileFooter` now retains them and two accessors surface them.

  `Geometry.HasCHS()` distinguishes a VHD that recorded a zero geometry from a
  VHDX, which has no such field at all. `Provenance` is deliberately per-image
  rather than per-chain: a child and its parents are often produced by different
  tools at different times, and flattening that loses the detail that makes a
  chain explicable.

- **`report`**, versioned JSON documents describing images: `DiskReport`,
  `ChainReport`, `CheckpointReport`, `AllocationReport`, `IntegrityReport` and
  `ChangeReport`.

  These are separate data transfer objects rather than json tags on the parse
  structs. Tagging `types.*` would tie the on-disk parse to the on-the-wire
  schema, so renaming a parser field would silently break every stored report.

  Every document carries a `schema_version`, so a consumer can refuse one it
  does not understand rather than misread it; provenance identifying the image,
  its size, an optional SHA-256 and the producing library version; and the
  caveats. GUIDs serialise as canonical strings rather than sixteen numbers.
  Sizes are exact numbers with a human-readable sibling, not instead of one. An
  image that recorded no creation time has the field omitted rather than filled
  with an epoch date.

  `IntegrityReport` is the one with no equivalent before: opening an image
  verifies its structures but a caller only learns pass or fail. It records each
  verdict separately, distinguishing *absent* from *failed* — a fixed VHD has no
  dynamic header and no mirror footer, and reporting those as failures would show
  every healthy fixed image failing checks. On an image that will not open, it
  says which structures survived, which is the difference between writing an
  image off and recovering it.

  `ChangeReport` lives here, file-level DTOs included, so a pipeline that reads
  and validates change reports never imports a filesystem library. Its `tier`
  field makes an absent `volumes` unambiguous: no filesystem analysis was run,
  rather than no files changed.

- **`vhdimap`**, the bridge between libvhdi's block-level view of a disk and a
  filesystem's file-level view of it — interfaces only, still zero-dependency.
  It declares what a volume parser must provide for file-level change detection
  and implements none of it, naming no particular library.

  `Journal` and `OwnerIndex` are separate interfaces rather than methods
  returning `ErrNotSupported`, so a partial implementation is a compile-time
  fact a type assertion can see rather than a runtime surprise. `Capabilities`
  lets a caller distinguish "this format records no access time" from "this
  file's access time was zero" — without it a change report would claim every
  file's atime changed on a filesystem that has none.

  The package's own tests implement the whole contract over a map, which is the
  design's real test: if only a disk-backed parser could satisfy these
  interfaces, the diff engine could not be tested without an image.

- **Block-level change tracking**, the first of three tiers and the only one
  most consumers need. `ChangedExtents(ctx, sinceChainIndex)` returns the ranges
  of the virtual disk written by the disks nearer the leaf than the given index;
  `ChangedSince(ctx, path)` asks the same question by file, which is how a caller
  holding a checkpoint tree thinks about it. `ChangedBytes` sizes a delta
  acquisition. None of it needs filesystem knowledge, which is why it is in the
  core.

- **`ExtentZeroedByChild`**, without which change tracking silently
  under-reports deletions. A differencing disk that clears a region records
  `PAYLOAD_BLOCK_ZERO` or `PAYLOAD_BLOCK_UNMAPPED` — a *write* that reads back
  identically to a region nothing ever touched. `ExtentZero` could not tell the
  two apart, so clearing a region looked like an absence.

  This is VHDX-only, and the limitation is VHD's rather than this library's: a
  VHD differencing disk has no block state meaning zero, and its sector bitmap
  distinguishes only "mine" from "the parent's". A region cleared on a VHD chain
  reads back as the parent's old contents — the clearing did not happen at the
  format level. Deletion-aware change detection needs VHDX, and there is a test
  pinning that so it is not mistaken for a defect here.

  `ExtentKind.ReadsAsZero()` and `ExtentKind.IsWrite()` separate the two
  questions this raises.

- **Checkpoint discovery.** A Hyper-V checkpoint is not a format: it is a
  differencing disk, conventionally named `.avhdx`, whose parent is the disk as
  it stood when the checkpoint was taken. Everything needed to *read* one
  already worked. What was missing was any way to see the shape of a set of them.

  `Chain()` walks upward from one image to its ancestors, which is the wrong
  direction — checkpoints branch, and from a leaf a sibling branch is invisible.
  `DiscoverChain` scans a directory and builds the whole parent-to-children
  `Tree`, with `Roots()`, `Leaves()`, `Lineage()` and `Lineages()`.

  Only headers are read: `Probe`/`ProbeFile` stop short of the block allocation
  table, so surveying a folder of terabyte-scale checkpoints costs a few
  kilobytes per file rather than megabytes. Images are linked by recorded
  identity, never by virtual size or parent filename — either of those would
  build a plausible tree that is wrong. A VHDX child names its parent by the
  parent's *data-write* GUID rather than its virtual disk identifier, and
  `DiskInfo.LinkIdentity` keeps the two apart.

  A file that cannot be probed becomes a node carrying the error rather than
  failing the scan: one corrupt image must not stop the rest of the tree being
  described, and the unreadable file may be the link that would have joined two
  halves of it. Non-image files are recorded in `Tree.Skipped`, since a machine
  folder holds `.vmcx`, `.vmrs` and `.bin` files that would otherwise bury the
  real failures.

  A branched tree has several leaves and **no single current disk**. Which one a
  virtual machine is using is recorded in its configuration, not in the disks, so
  the library reports the branches and declines to guess. Parsing `.vmcx`/`.vmrs`
  is out of scope — they are undocumented proprietary formats — which means
  checkpoint *display names* are not recoverable from the disks alone.

- **`ErrSplitImage`.** Neither specification defines a split or segmented
  multi-file layout; in VHD and VHDX a multi-file disk is always a differencing
  chain. A file named like a VMDK extent is a different format, so it is now
  rejected by name with an explanation rather than reported as an invalid
  signature.

- **Sparse streaming.** The README described sparse acquisition in prose and
  gave callers no way to do it: the only whole-device read was `ReadAt` in a
  loop, which moves the entire virtual size through memory including the zeroes
  the image never stored. `Disk.Stream` walks the extent map and reads only what
  is backed, so a 4 TB device holding 8 GB of data costs 8 GB of reads.

  Runs never span an extent, so each carries one kind, one backing file and one
  chain index — which is what lets a caller record provenance per run rather than
  per disk. `StreamOptions.FailOnUnresolved` chooses what an unattached parent
  means, because neither answer is safe by default: failing loses a partial
  acquisition that may be all there is, and continuing risks a consumer treating
  the gap as zeroes.

  `Disk.SectionReader()` is the other direction — a dense `io.SectionReader` for
  handing the device to a hasher, an archiver or a filesystem parser.

- **Context support**: `ReadAtContext`, `ExtentsContext`, `AllExtentsContext` and
  `MappedBytesContext`. `ReadAt` itself deliberately keeps its signature, since
  being an `io.ReaderAt` is what makes a disk composable with the standard
  library and with a filesystem parser layered on top. `AllExtentsContext` walks
  in chunks so cancellation is checked during the walk rather than only at its
  start; it returns exactly what `AllExtents` returns.

- **`StructuralError` and `ErrUnsupportedFeature`.** A bare "invalid VHD footer
  signature" told an examiner that something failed and nothing else: not which
  copy of the footer, not at what offset. Once the library gives up, examining
  the image by hand is the only recourse, and an error that names a location is
  where that starts. Parser errors now carry the operation, the format, the byte
  offset and the specification's own name for the field at fault.

  `ErrUnsupportedFeature` separates a well-formed image this library cannot read
  — a reserved VHD disk type, an unknown required VHDX metadata item — from a
  damaged one. One says the evidence is broken; the other says to try a different
  tool, and conflating them sends an examiner looking for damage that is not
  there.

  The sentinels moved to `types`, which every other package imports, so a parser
  in `metadata` or `bat` can wrap them without an import cycle back to `reader`.
  `reader.ErrCorruptImage` is now the same value rather than a second one, so
  `errors.Is` answers the same regardless of which layer noticed.

- **`GUIDString` and `ParseGUID`** in the root package. Both formats store the
  first three fields of a GUID little-endian and the rest big-endian, so printing
  the bytes in order yields a string that looks like a GUID and names a different
  one. `examples/open` was making exactly that mistake.

- `NoParentResolution`, a `ParentResolver` that suppresses automatic resolution.

- `ModulePath`, the module path `Version()` keys its build-information lookup on.

- **The `github.com/aoiflux/libvhdi/change` module — file-level change
  tracking.** libvhdi says which byte *ranges* a checkpoint wrote;
  this module says which *files*. It is a separate module, so importing nothing
  costs nothing and the core keeps its zero-dependency guarantee.

  Six adapters ship, over the sibling libraries: NTFS (libntfs), ext2/3/4
  (libext), XFS (libxfs), FAT12/16/32 (libfat), exFAT (libxfat) and HFS+/HFSX
  (libhfs). `change.Compare` takes a disk and a chain position and returns the
  same schema-versioned `report.ChangeReport` the core produces, with the file
  detail filled in.

  The comparison is **block-guided**, not an inventory diff. The changed ranges
  are intersected with the partition table, then with each file's extent map, so
  only files that overlap something written are examined. Inventorying both
  states would mean reading a terabyte to find a megabyte of changes.

  Every finding carries a confidence, and the three levels record which evidence
  was available rather than how good the answer is. `proven` means a journal
  recorded the event, which only NTFS's USN journal supplies. `identified` means
  the filesystem keeps a real reuse counter — ext's generation, XFS's `di_gen`,
  NTFS's sequence number — so the file was followed by an identity the
  filesystem itself maintains. `inferred` means the identity had to be
  synthesised because the format records none, which is FAT, exFAT and HFS+.

  ext and XFS both have journals and both expose them, and neither implements
  `vhdimap.Journal`. jbd2 and the XFS log record block writes, not rename
  events: recovering a rename would mean parsing old directory blocks out of
  journal copies and diffing their entries, which reconstructs the rename rather
  than reading it. Calling that journal-proven would overstate what happened.

  Every reader handed to a filesystem library is wrapped so that it implements
  `io.ReaderAt` and nothing else, so a library that opportunistically
  type-asserts to `io.WriterAt` cannot find one. libntfs is additionally opened
  with its own `ReadOnly` option and the volume is refused if it still reports
  itself writable.

### Removed

Every item here is public surface that could never be satisfied. None of it had
any caller, inside the library or out.

- **`diff/chain.go` in its entirety** — `Chain`, `NewChain`, `AddParent`,
  `Depth`, `Reader`, `BuildVHDResolver`. Zero references and no tests.
  `Disk.Chain()` is the working equivalent.

- **`diff.NewVHDResolver` and `diff.NewVHDXResolver`.** Both were deprecated and
  both returned a resolver with `blockSize == 0` when configuration failed, so a
  caller ignoring the absence of an error got an object that could not resolve
  anything.

- **Six interfaces with no implementations**: `bat.BAT`, `block.BlockReader`,
  `metadata.MetadataReader`, `metadata.ItemReader`, and with them
  `bat.SectorRange` and `block.Block`. `ReadSector` was implemented by nobody and
  `WriteMetadata` was a write method in a read-only library.

- **`VHDXImageHeaderParser.VerifyImageHeaderChecksum`** and its helper. It was
  never called and it was also wrong: it computed the CRC over 4024 bytes, where
  the format specifies all 4096. `ReadImageHeaderAt` does it correctly inline.

- **`types.IOHandle`, `types.AccessFlag`, `types.ParentLocatorHeader`,
  `types.CRC32Polynomial`, `types.CRC32Initial`, `types.CRC32FinalXOR`.**
  Declarations with no referents; CRC-32C lives in `internal/binaryutil`.

- The `Version` string constant. See Changed above.

`VHDXFileInfoParser` was on the same list and is **kept**: it decodes the VHDX
creator string, which is real provenance a forensic report wants. It is wired
into the open path rather than deleted.

### Tests

- **Cycle detection was never tested**, despite a fixture comment saying it
  should be. A two-image A→B→A chain, a self-referential disk, and the
  `RequireParentChain` variant now cover it.
- **VHDX header selection** where the *first* header carries the higher sequence
  number. Every fixture wrote 1 then 2, so the second always won and the
  selection logic never ran. A companion test confirms a higher sequence does
  *not* win when that header fails its checksum — preferring a damaged structure
  over an intact one would be worse than not choosing at all.
- Five-deep chains, a parent whose virtual size disagrees with its child, a
  parent carrying an unreplayable log, and the property that a parent's format is
  detected rather than inherited.
- The `diff` and `metadata` packages had no tests at all; both now have them.
  `diff`'s cover the misconfiguration paths the reader cannot reach, which matter
  because a wrongly-built resolver does not fail loudly — it returns the wrong
  disk.
- **Benchmarks**, of which there were none: the extent walk on a single disk and
  a chain, dense and sparse whole-device reads, random sector reads, and open
  versus probe.
- Fuzz seeds for the footer recovery paths. Recovery code runs precisely when
  the conformant structures have already failed, which makes it the easiest part
  of a parser to trick.
- **A checked-in fuzz corpus**, at `reader/testdata/fuzz/` and
  `internal/vhdxlog/testdata/fuzz/`: 165 inputs the toolchain identified as
  expanding coverage, harvested from its own cache. A corpus that lives only in
  the build cache is discarded on every clean checkout and every CI runner, so
  each run starts from the hand-written seeds and rediscovers the same paths —
  and, more importantly, an input that once provoked a crash stops being tested.
- **The change module's diff engine is tested against an in-memory map**, not
  against filesystem images. That is the real test of the `vhdimap` design: if
  only a disk-backed parser could satisfy those interfaces, the classification
  logic could not be tested without six images existing first. The cases that
  matter are the ones that are hard to produce on demand on a real volume — a
  reused file number reported as a modification, a rename with no journal to
  prove it, a file-relative offset across a hole, two volumes that disagree on
  their own identity.
- The read-only shim is tested by handing it a value implementing both
  `io.ReaderAt` and `io.WriterAt` and asserting the writer cannot be recovered.

### Documentation

- **`docs/MIGRATION.md`** — upgrading from v0.2.0. Most consumers need no
  changes: the only known consumer's call sites compile unchanged, verified by
  reproducing every one of them against this tree.
- **`docs/SUPPORT-MATRIX.md`** — what is supported, what is not, and what is not
  a VHD/VHDX concept at all. Split and segmented multi-file disks are in the
  third category: neither specification defines one.
- **`docs/SPEC-COMPLIANCE.md`** — the five deliberate deviations, each with its
  reasoning, plus the recovery paths that go beyond the specification and the
  qemu disagreement over a fixed VHD's virtual size. Replaces the dangling
  pointer the README used to carry.
- **`docs/ARCHITECTURE.md`** — module layout, the zero-dependency constraint and
  how it is enforced, the three tiers of change tracking, and the base-offset
  hazard that turns a wrong partition offset into a confident wrong answer.
- **`docs/FORENSICS.md`** — what the library guarantees, the four checks to make
  before trusting a result, and the limitations worth stating in a report. Now
  also how to read a change report's confidence levels, and why a document
  reporting no files is not a document that found no changes.
- The support matrix gains a per-filesystem table for the change module, naming
  what each adapter can prove and what it can only infer, plus what a change
  report deliberately does not claim.

### Examples

- **`examples/chain`** — prints the checkpoint tree a directory forms, or the
  differencing chain behind one image. Reports a branched tree as several
  devices and says plainly that which is current cannot be determined from the
  disks.
- **`examples/report`** — emits any of the five document kinds.
- **`examples/changes`** — reports which files a checkpoint wrote, with each
  finding's confidence. `-blocks` skips the filesystem layer and reports the
  changed byte ranges alone, which is what the core module gives you without the
  change module at all. A separate module, like `examples/offsets`.
- `examples/readat` now computes the SHA-256 it previously only imported the
  package for.
- `examples/open` uses the exported `GUIDString` instead of a hand-rolled
  formatter that ignored the format's field ordering.

### Notes

- `Options.AllowMissingParent` was planned in 0.2.0 to let callers opt back into
  the pre-0.2.0 behaviour of returning zeroes for an unresolved parent. It is
  deliberately **not** implemented: it would re-enable the silent-corruption
  mode that release fixed. `ExtentUnresolved` gives a caller the same
  information without the risk of mistaking padding for data.

## [0.2.0] - 2026-07-26

The first release with the fail-closed differencing semantics the library
relies on today: a read that resolves to an unattached parent returns
`ErrParentRequired` rather than zeroes, because zeroes are indistinguishable
from genuine disk contents. A fixed VHD's trailing footer no longer leaks into
the data stream, guarded by `TestFixedVHD_ReadAtDoesNotLeakFooter`.

## [0.1.0]

Initial release. VHD and VHDX parsing, fixed and dynamic disks, checksum
verification.

[Unreleased]: https://github.com/aoiflux/libvhdi/compare/v0.5.2...HEAD
[0.5.2]: https://github.com/aoiflux/libvhdi/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/aoiflux/libvhdi/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/aoiflux/libvhdi/compare/v0.4.3...v0.5.0
[0.4.3]: https://github.com/aoiflux/libvhdi/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/aoiflux/libvhdi/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/aoiflux/libvhdi/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/aoiflux/libvhdi/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/aoiflux/libvhdi/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/aoiflux/libvhdi/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/aoiflux/libvhdi/releases/tag/v0.1.0
