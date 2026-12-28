# Real-image fixture toolchain

Small disk and filesystem images that the Go tests decompress and parse. Each
fixture has an independent oracle (`<name>.expect.json`) computed by the
partitioning/filesystem tools or from the source tree, never by Minutiae.

Generating fixtures needs Docker. Running the tests never does: the generated
`*.img.gz` and `*.expect.json` files are committed under each package's
`testdata/`.

## Generate

From the repository root:

```bash
docker build -t minutiae-fixtures tools/fixtures
docker run --rm --privileged -v "$PWD:/work" -w /work minutiae-fixtures bash tools/fixtures/gen.sh all
```

`gen.sh <fixture>` builds one fixture (`volume-gpt`, `volume-mbr`, `ext4`, `fat`, `exfat`, `f2fs`, `ewf`, `apfs`; `hfsplus`, `apfs-populated` and `ext4-xattr` each need their own image, see "HFS+ fixtures", "APFS populated fixture" and the `ext4_xattr.sh` row below).
`--privileged` is needed by `exfat` only (see below; `f2fs` no longer mounts, see "F2FS deleted entries come from the QEMU guest"); every other fixture runs without it.

With Git Bash on Windows, stop MSYS rewriting the container paths:

```bash
MSYS_NO_PATHCONV=1 docker run --rm --privileged -v "C:/GIT/Minutiae:/work" -w /work minutiae-fixtures bash tools/fixtures/gen.sh all
```

Scripts must keep LF line endings (`.gitattributes` enforces this).

## Fixtures

| Script | Output (`internal/volume/testdata/`) | Oracle source |
|---|---|---|
| `volume-gpt.sh` | `gpt-disk.img.gz`, `gpt-disk.expect.json` | `sfdisk --json`, cross-checked with `sgdisk -i` |
| `volume-mbr.sh` | `mbr-disk.img.gz`, `mbr-disk.expect.json` | `sfdisk --json` |
| `ext4.sh` + `ext4_oracle.py` + `ext4_freeblocks.py` | `ext4-4k-csum`, `ext4-1k-blockmap-ext2`, `ext4-inline`, `ext4-1k-metabg-uninit` (`.img.gz` + `.expect.json`, in `internal/filesys/ext4/testdata/`) | the source tree handed to `mke2fs -d` (walked by `ext4_oracle.py`: type, size, sha256, mode, mtime, symlink targets), the generator's own list of `debugfs rm` operations (deleted names), `dumpe2fs -h` (label, uuid, block size, features) and the full `dumpe2fs` report (`free_blocks`: the free block ranges, inclusive `[first, last]`, parsed by `ext4_freeblocks.py`; the tests compare the reader's unallocated space with them exactly) |
| `ext4_xattr.sh` (+ `ext4_oracle.py`, `ext4_freeblocks.py`; NOT part of `all`, runs in the pinned `minutiae-recover-fixtures` image: `docker run --rm -v "<repo>:/work" -w /work minutiae-recover-fixtures bash tools/fixtures/gen.sh ext4-xattr`, no `--privileged`) | `ext4-xattr` (`.img.gz` + `.expect.json`, in `internal/filesys/ext4/testdata/`; 4 MiB, 1 KiB blocks, `metadata_csum,64bit,ea_inode`) | as `ext4.sh` (source tree, `debugfs rm`, `dumpe2fs`) plus `xattrs`: for each attribute, its name and size from `debugfs ea_list`, the SHA-256 of its value from `debugfs ea_get -f` then `sha256sum`, and its storage kind (`inode`, `block`, `ea_inode`), asserted by the script against `debugfs stat` (the File ACL block of `/file1`, the EA-inode flag `0x200000`); `ea_inode` is the number of the inode that holds `user.huge`. libext2fs never shares an xattr block, so there is no shared block here (the shared case is tested with the builder only). `debugfs ea_set -f` reads at most one block, so the EA-inode value is 1024 bytes. `debugfs ea_set` leaves the parent's `i_blocks` short by the EA-inode value, so the script runs `e2fsck -fy` (exit 0 or 1; its report is printed, and the xattr block of `/file1` must be byte-identical before and after, so the repair provably touched only the parent's `i_blocks`) and pins `s_lastcheck`; it also pins the ctime and atime `mke2fs -d` copied from the real clock (`sif`), except the EA inode's (they hold the hash and reference count). Byte-identical across runs (generated twice, three seconds apart). It never regenerates a committed fixture: the generator image `minutiae-fixtures` has an unpinned base |
| `fat.sh` + `fat_tree.sh` + `fat_oracle.py` + `fat_chains.py` | `fat12`, `fat16`, `fat32` (`.img.gz` + `.expect.json`, in `internal/filesys/fat/testdata/`) | the source tree (`fat_oracle.py`: type, size, sha256, mtime), the generator's own list of deleted names, `fsck.fat -v` (geometry, data-area offset, cluster count, clusters in use) and `mshowfat` (the cluster chain of every live file and directory; the free clusters are the ones no live chain holds, `fat_chains.py` fails unless that count equals what `fsck.fat -v` reports in use; the tests compare the reader's unallocated space and every file's runs with them exactly) |
| `exfat.sh` + `exfat_chains.py` (also `fat_tree.sh`, `fat_oracle.py`) | `exfat` (`.img.gz` + `.expect.json`, in `internal/filesys/exfat/testdata/`) | the source tree, the generator's deleted names, and `dump.exfat` (boot report: geometry, serial, label; `-c -d <path>`: the cluster chain of every live path; the free clusters are the ones no chain, bitmap, up-case table or root holds, cross-checked against dump.exfat's "Free Clusters") |
| `apfs.sh` + `apfs_oracle.py` | `apfs-ci`, `apfs-cs`, `apfs-multichunk` (`.img.gz` + `.expect.json`, in `internal/filesys/apfs/testdata/`) | the `mkapfs` arguments (label, UUIDs, case flags) and an independent Python decoder of the finished image (see "APFS determinism and limits"); `apfsck` must accept the image |
| `apfs-populated.sh` + `apfs_tree.py` + `apfs_populate.sh` + `apfs_guest.c` + `apfs_populated_oracle.py` (image `minutiae-fixtures-apfs`, `Dockerfile.apfs`) | `apfs-populated` (`.img.gz` + `.expect.json`, in `internal/filesys/apfs/testdata/`) | a container populated by the real `linux-apfs-rw` kernel driver under QEMU from a source tree, a snapshot included; an independent Python decode of the image compared with that source tree, plus `apfsck` (see "APFS populated fixture") |
| `hfsplus.sh` + `hfsplus_oracle.py` + `hfsplus_normalize.py` (image `minutiae-fixtures-hfs`) | `hfsplus-empty`, `hfsx-empty`, `hfsplus-journal`, `hfsplus-1k`, `hfsplus-wrapped`, `hfsplus-populated` (`.img.gz` + `.expect.json`, in `internal/filesys/hfsplus/testdata/`; also `hfsplus_populate.sh` + `hfsplus_tree.py`) | an independent Python parse of the volume header, B-trees (extents-overflow records included), allocation bitmap and journal files, cross-checked against `fsck.hfsplus` and `blkid`; for the populated image also the source tree the Linux driver was fed (see "HFS+ fixtures") |
| `ewf.sh` + `ewf_inspect.py` + `ewf_normalize.py` | `ewf-disk.img.gz` (the raw source disk), `ewf-<variant>.E0N.gz` (one `.gz` per segment file of `single-none`, `single-best`, `multi-none`, `seed-small`) and `ewf-fixtures.expect.json`, in `internal/image/ewf/testdata/` | the raw disk (its sha256/md5/sha1/size, built from the committed ext4 and fat12 fixtures), an independent Python decoder (`ewf_inspect.py`: every section and Adler-32, every chunk, the rebuilt media equals the raw disk byte for byte), `ewfverify`, `ewfinfo` (whitelisted geometry and hash fields) and `ewfexport -f raw` (sha256 equals the raw disk) |
| `f2fs.sh` + `f2fs_tree.sh` + `f2fs_oracle.py` + `f2fs_normalize.py` | `f2fs-extra-attr`, `f2fs-default` (`.img.gz` + `.expect.json`, in `internal/filesys/f2fs/testdata/`) | the source tree handed to `sload.f2fs` (`f2fs_oracle.py tree`: type, size, sha256, mode, mtime, symlink targets), and the reports of `fsck.f2fs -l/-f/-t/-M`, `dump.f2fs -s/-n` and `blkid` on the finished image (`f2fs_oracle.py layout`: superblock and checkpoint fields, features, uuid, label, the NAT block address of every inode, the data-block extents of every file, the free main-area blocks from the SIT bitmaps). The oracle cross-checks the tools against each other (fsck vs dump on every shared field, SIT popcount vs `valid_block_count`, fsck's tree vs the source tree, the file map vs file sizes) and the generator fails on any mismatch, on an unclean `fsck.f2fs`, or when no file is fragmented |
| `f2fs_recover.sh` + `f2fs_recover_oracle.py` (image `minutiae-recover-fixtures`; `gen.sh f2fs-recover`) | `f2fs-recover-nodiscard`, `f2fs-recover-discard` (`.img.gz` + `.expect.json`, in `internal/filesys/f2fs/testdata/recover/`) | volumes written and deleted by the kernel f2fs driver in the QEMU guest; an independent Python decoder of the finished image checked against `fsck.f2fs -t/-M/-f`, `dump.f2fs -n/-s` and the bytes the guest was told to write (see "F2FS recovery fixtures (3D)") |
| `f2fs_recover.sh rollforward` + `f2fs_recover_oracle.py rollforward` (image `minutiae-recover-fixtures`; `gen.sh f2fs-rollforward`) | `f2fs-rollforward` (`.img.gz` + `.expect.json`, in `internal/filesys/f2fs/testdata/rollforward/`) | a crash image written by the kernel f2fs driver in the QEMU guest (fsynced files after the last checkpoint, no unmount) with its roll-forward chain, an independent decoder oracle and the kernel's own replay of a copy (see "F2FS roll-forward fixture (3H)") |
| `fat_recover.sh` + `fat_recover_oracle.py` (image `minutiae-recover-fixtures`, `Dockerfile.recover`; `gen.sh fat-recover`) | `fat12-recover`, `fat16-recover`, `fat32-recover` (`.img.gz` + `.expect.json`, in `internal/filesys/fat/testdata/recover/`) | volumes written and deleted by the kernel `vfat` driver in the QEMU guest; an independent Python reader of the finished image checked against `mshowfat`, `fsck.fat -v` and the source tree (see "FAT recovery fixtures (3B)") |
| `exfat_recover.sh` + `exfat_recover_oracle.py` (image `minutiae-recover-fixtures`; `gen.sh exfat-recover`) | `exfat-recover` (`.img.gz` + `.expect.json`, in `internal/filesys/exfat/testdata/recover/`) | a volume written and deleted by the kernel `exfat` driver in the QEMU guest; an independent Python parse of the finished image checked against the allocation bitmap, `dump.exfat` and the source tree (see "exFAT recovery fixture (3B)") |
| `ext4_recover.sh` + `ext4_recover_oracle.py` (+ `recover_guest.sh`, `lib.sh`, `ext4_recover_probe.py`; image `minutiae-recover-fixtures-510`; `gen.sh ext4-recover`, NOT part of `all`, no `--privileged`, no loop device, no host mount, no kernel module on the host) | `ext4-recover`, `ext3-recover`, `ext4-recover-sameboot`, `ext4-recover-wiped` (`.img.gz` + `.expect.json`, in `internal/filesys/ext4/testdata/recover/`; QEMU images are not byte-reproducible, so image and oracle regenerate together and every test checks `generator.image_sha256` first) | volumes written and deleted by the kernel ext4 driver inside a QEMU guest, read back by an independent Python reader (`ext4_recover_oracle.py`: stale inodes, maps and extent leaves cross-checked with `debugfs` and `dumpe2fs`), never Minutiae; see "ext4 recovery fixtures (3C)" |
| `ext4_journal.sh` + `ext4_journal_oracle.py oracle` (+ `recover_guest.sh`, `lib.sh`, `ext4_lib.sh`; image `minutiae-recover-fixtures-510`; `gen.sh ext4-journal`, NOT part of `all`, no `--privileged`, no loop device, no host mount, no kernel module on the host) | `ext4-journal-clean`, `ext4-journal-crash`, `ext3-journal-clean` (`.img.gz` + `.expect.json`, in `internal/filesys/ext4/testdata/journal/`; image and oracle regenerate together and every test checks `generator.image_sha256` first) | jbd2 journals written by the kernel ext4 driver inside a QEMU guest, decoded by an independent Python decoder with its own crc32c and cross-checked against `debugfs logdump` and `dumpe2fs` (`ext4_journal_oracle.py`, never Minutiae); see "ext4 journal fixtures (3G)" |
| `carve_gen.sh` + `carve_objects.py` + `carve_place.py` (image `minutiae-carve-fixtures`, `Dockerfile.carve`; `gen.sh carve`, NOT part of `all`) | `internal/carve/testdata/objects/` (22 real-encoder objects + `objects.expect.json`) and `carve-fat12`, `carve-ext4`, `carve-raw` (`.img.gz` + `carve.expect.json`, in `internal/examine/testdata/carve/`) | objects from Pillow, ffmpeg (libx264), `heif-enc`, `sqlite3`, `zip`, `gzip`, `plistlib`; placement read back from `mshowfat`, `fsck.fat -v`, `debugfs blocks` and `dumpe2fs` (see "Carving fixtures (3E)") |
| `slack.sh` + `slack_oracle.py` + `slack_guest.sh` (image `minutiae-recover-fixtures`; `gen.sh slack`, NOT part of `all`) | `fat16-slack`, `exfat-slack`, `ext4-slack`, `f2fs-slack` (`.img.gz` + `.expect.json`, in `internal/filesys/{fat,exfat,ext4,f2fs}/testdata/slack/`) | volumes written and deleted by the kernel drivers in the QEMU guest on sentinel-filled images, plus a volume tail; the filesystems' tools (`mshowfat`, `debugfs stat`, `dump.f2fs -i`) and the oracle's own raw reads (see "Slack fixtures (3F)") |
| `carve_images_gen.sh` + `carve_images_objects.py` + `carve_images_place.py` (the same image `minutiae-carve-fixtures`; `gen.sh carve-images`, NOT part of `all`) | `internal/carve/testdata/objects/` (18 real-encoder image-format objects + `images.expect.json`) and `carve-images` (`.img.gz` + `carve-images.expect.json`, in `internal/examine/testdata/carve/`) | objects from ImageMagick, Pillow, `libtiff-tools`, `icoutils`, `avifenc`, `cjxl`; facts from `identify`, `tiffinfo`, `tiffdump`, `icotool`, `avifdec`, `jxlinfo` and a Python box lister (see "Carving fixtures, image formats (3E2)") |
| `window_media.py FFMPEG OUTDIR` (no container: Python and an ffmpeg with libx265 and libx264; NOT part of `gen.sh`) | `hevc.mp4`, `heic-grid.heic`, `long.mp4` in `internal/cli/testdata/media/` | ffmpeg n8.1.4 (libx265, libx264) encoded the videos and the tiles, the script writes the boxes of the HEIC; the place and the colours of its tiles were read with the HEIF decoder of Windows 11 (112 x 160: cyan, blue over magenta, green over yellow, red), and `TestRealBrowserShowsMedia` expects them |
| `coast.py` (no container: Python; NOT part of `gen.sh`) | `coast.bin` in `internal/draw/` (no test fixture: a part of the program) | the coast lines of Natural Earth 1:110 million v5.1.2 (public domain), rounded to hundredths of a degree; the script holds the address and the SHA-256 of the source; `TestCoast` compares it with four capes |
| `usa.py` (no container: Python; NOT part of `gen.sh`) | `usa.bin` in `internal/draw/` (no test fixture: a part of the program) | borders, highways and towns of the United States Census Bureau, 2023 (public domain), within 0.0005 degrees of the source; the script names the 59 files (340 MB), pins their SHA-256 sums and describes the format; another version of zlib can pack the same content into other bytes; `TestUSALiesWhereItIs` compares it with known places |

## Determinism

Disk and partition GUIDs, the MBR disk id and all layouts are fixed in the
scripts, and images are compressed with `gzip -n -9`, so regenerating with the
same package versions yields identical files. Each `expect.json` records a
`generator` object: `image_sha256` (the sha256 of the uncompressed image, which
the tests check so an image and its oracle cannot drift apart), the versions of
the packages used (from `dpkg-query`) and
the exact commands.

### ext4 determinism

The ext4 images are byte-identical across runs (checked by generating twice and
comparing every output sha256). That needs:

- `E2FSPROGS_FAKE_TIME=1700000000`, a fixed `-U` uuid, `-E hash_seed=...,root_owner=0:0`;
- a source tree on tmpfs (`/dev/shm`, so directory enumeration is creation order; not
  proven necessary) created in sorted order, every mtime set
  with `touch -h -d` to a distinct value older than `SOURCE_DATE_EPOCH`
  (the source ctime is "now"; mke2fs clamps it to `SOURCE_DATE_EPOCH`, which the
  Dockerfile sets, so the image does not depend on the real clock);
- `debugfs -w -R "ssv lastcheck 1700000000"` after `e2fsck -fyD`: `e2fsck`
  stamps `s_lastcheck` with the real clock and ignores the fake time, which
  was the only source of nondeterminism found.

The oracle excludes the files later removed with `debugfs rm` (the generator's
`deleted` list) and lists `/lost+found` (created by `mke2fs`, not in the source
tree) under `mke2fs_created`. Directory mtimes are the source tree's: `e2fsck -D`
and `debugfs rm` do not touch them.

### FAT and exFAT determinism

Both are byte-identical across runs (checked by generating twice and comparing
every output sha256). `mkfs.fat`, `mcopy`, `mkfs.exfat` and `exfat-fuse` stamp
creation/access times (and `mkfs.exfat` the volume serial) from the clock, so
they run under `faketime -f '2023-11-14 22:13:20'` (a frozen clock; with
`FAKETIME_DONT_FAKE_MONOTONIC=1`, else the FUSE daemon hangs, and `NO_FAKE_STAT=1`,
else the source files' mtimes shift and `mcopy -m` copies the shifted ones). Source
mtimes are even (FAT stores 2 s steps). The FAT volume id is fixed (`-i 1234ABCD`);
`mkfs.exfat 1.2.9` has no serial option, so the serial comes from the frozen
clock and the oracle reads it from `dump.exfat`.

Fixture details worth knowing:

- Long names, a lower-case 8.3 name (NTRes flags), a mixed-case long name, accents and CJK
  are in both. The FAT images also hold an 8.3-only name with non-ASCII characters
  (`/ÉTÉ.TXT`, no long-name entries; `mcopy` stores É as the byte 0x90). The volume does not
  record its code page, so the reader decodes bytes at or above 0x80 as code page 437 and
  keeps the raw bytes in `RawName`; the oracle's expected name is the source tree's. The
  file is added by `fat_tree.sh` (`tree_oem=1`, fat only) after the source mtimes are
  assigned, so the exFAT image is unchanged and no other entry's time moves.
  A surrogate pair (an emoji) is only in the exFAT image: `mtools` cannot store one.
- `/frag/c-large-fragmented.bin` is fragmented: a is written, b is written, a is
  deleted, c is written. On FAT32 `mtools` allocates from the FSInfo next-free hint, which
  skips a's clusters, so the script resets the hint to 0xFFFFFFFF (unknown) first.
  a's directory slot is reused by c, so a is not in the `deleted` list; the
  other deleted names are long ones (a deleted short entry loses its first character)
  and `/gone-directory` is removed with its content (`mdeltree` / `rm -r`).
- FAT32 needs 65525 clusters, so the smallest image (512-byte clusters) is 34 MiB raw
  (about 400 KiB gzipped); the fuzz tests cut their seeds after the last used cluster.
- Single-character names are avoided: `dump.exfat -d` fails to resolve `/deep/a`.

### EWF determinism

`ewf.sh` acquires a GPT disk (8 MiB; partition 1 = the smallest committed ext4 fixture, partition 2 =
`fat12.img.gz`; partitions are 4 KiB aligned because the smallest ext4 image is 6.25 MiB, so 1 MiB
alignment would not fit 8 MiB) with the real `ewfacquire` (the tool's default format, `-d sha1`), under a
frozen `faketime` clock (the acquisition and system dates are in the header sections). The four E01 sets
were byte-identical across two generation runs (compared by hand on every output sha256; `ewf.sh` does not check it) and
`ewfacquire 20140816` needs no further normalisation: it writes an all-zero set identifier (the volume
payload field at offset 64), so `ewf_normalize.py` rewrites nothing (the generator log prints "0 section(s)
rewritten"). The normaliser stays in the pipeline as a safeguard: it pins a non-zero set identifier to a
fixed GUID and recomputes the payload Adler-32, nothing else, so a tool version that randomises it does
not break reproducibility. If a later `ewf-tools` makes the outputs differ run to run in another field,
extend the normaliser for that one field.

Order of work: acquire, normalise, `ewf_inspect.py` (fails unless the decoded media equals the raw disk and
the stored hashes match), `ewfverify`, `ewfinfo`, `ewfexport`, and only then `gzip -n -9`. The generator
fails on any disagreement and when the committed outputs would exceed 2 MiB. `expect.json` holds the raw
disk hashes, the partitions (with the source fixture of each), and per variant the segment files (size and
sha256 of the E01 bytes), geometry, chunk counts by kind, the stored hashes, every table and section, the
header fields and the location of the first compressed and first uncompressed chunk. Only whitelisted
fields of the tools' output are parsed; none is stored verbatim.

Regenerate with `docker run --rm -v "$PWD:/work" -w /work minutiae-fixtures bash tools/fixtures/gen.sh ewf`
(about 30 s, not privileged; it reads the committed ext4 and fat12 fixtures from the tree, so regenerate
those first if they ever change, and commit the new `ewf` outputs with them).

Committed in `internal/image/ewf/testdata/` (bytes, as stored; 1,389,704 bytes of `.gz` files plus the 31,915-byte
oracle, 1,421,619 in all):

| File | Bytes | Content |
|---|---|---|
| `ewf-disk.img.gz` | 346,007 | the raw 8 MiB GPT disk every variant wraps (the oracle for the media) |
| `ewf-single-none.E01.gz` | 349,468 | one segment, `-c none`: 256 chunks, all uncompressed |
| `ewf-single-best.E01.gz` | 336,508 | one segment, `-c best`: 128 chunks (126 compressed, 2 uncompressed) |
| `ewf-multi-none.E01.gz` .. `.E05.gz` | 11,913 / 3,156 / 2,992 / 330,118 / 650 | five segments, `-c none`, 63+63+63+63+4 chunks |
| `ewf-seed-small.E01.gz` | 8,892 | the first MiB only (32 compressed chunks): the fuzz seed |
| `ewf-fixtures.expect.json` | 31,915 | the oracle (see above) |

The tests gunzip each file in memory; no `.E01` is stored uncompressed. The `error2` section, table base 0 and
other layouts the real writer does not produce are covered by the `ewftest` builder only.

If `sgdisk` hangs in the container, an earlier container left a dead FUSE mount (a stuck `exfat` run) that
blocks the VM's global sync; remove that container, or abort its connection (`mount -t fusectl none /mnt`
in a privileged container, then `echo 1 > /mnt/<id>/abort` for the connection with a pending request).

The `error2` section is not produced by any variant (ewfacquire only writes it after a read error); its
layout was checked once against an image acquired from a device-mapper `error` target, outside the generator.

### exFAT needs a privileged container

Nothing in exfatprogs copies files into an image, and the Docker Desktop kernel
has no exfat driver (`mount -t exfat` fails). `exfat.sh` attaches the image to a loop
device (`losetup -f --show`) and mounts it with the FUSE driver `mount.exfat-fuse`
(package `exfat-fuse`, installed by the Dockerfile), which needs `/dev/fuse` and
`CAP_SYS_ADMIN`: run the container with `--privileged`. The script checks for both and
stops with a message that says so. If a machine cannot run privileged containers,
the committed `exfat.img.gz` is still used by the tests; only regenerating it is
impossible there, and the builder-based tests (`exfattest`) are the coverage that
needs no image tools.

Caveat (ruling F38): `losetup` can autoload the `loop` kernel module in the Docker
Desktop VM or on a host where loop is a module rather than built in, and `/dev/fuse`
needs the fuse driver. This pre-dates the rule that kernel modules load only in a QEMU
guest and is allowed per construct by the guard test; moving the exFAT fixture to the
QEMU guest is a backlog item, not done here.

### APFS determinism and limits

`apfs.sh` makes EMPTY containers with `mkapfs` (package `apfsprogs` 0.2.0-1, a
separate last layer of the Dockerfile so every earlier layer and fixture is
unchanged) on regular files; no privileges are needed. `apfsck` must accept each
image and `apfs_oracle.py` must pass all of its cross-checks, or the script fails.

| Fixture (`internal/filesys/apfs/testdata/`) | mkapfs arguments | Notes |
|---|---|---|
| `apfs-ci` | defaults, `-L fixture`, 64 MiB | case- and normalization-insensitive (incompatible features 0x1), hashed directory-record keys |
| `apfs-cs` | `-s -z -L fixture-cs`, 64 MiB, other UUIDs | case- and normalization-sensitive (incompatible features 0), plain directory-record keys |
| `apfs-multichunk` | defaults, `-L multichunk`, 129 MiB | two space-manager chunks; the second (256 blocks, all free) has no bitmap block (`ci_bitmap_addr` 0); the Go tests may skip it under `-short` |

Determinism (checked by generating twice and comparing every output sha256, and by
the generator itself, which builds each image twice and `cmp`s them):

- `mkapfs` stamps the volume's creation time, the root and private-dir inode
  times and the directory records' `date_added` from the clock, so it runs under
  `faketime -f '2023-11-14 22:13:20'` (frozen; `FAKETIME_DONT_FAKE_MONOTONIC=1`,
  `NO_FAKE_STAT=1`). Without it two runs differ in about 60 bytes.
- the container and volume UUIDs are arguments (`-U`, `-u`); without them they are
  random. The label is `-L`.
- `mkapfs` writes only the blocks it needs and never zeroes the rest of the device:
  every image starts from a brand-new sparse file (`truncate -s`), never a reused one.
- Minimum size: 512 KiB (`such tiny containers are not supported` below). The
  fixtures are 64 MiB (one chunk) and 129 MiB (two chunks; chunk = 128 MiB at 4 KiB
  blocks). A CAB layer needs more than `sm_cibs_per_cab` = 507 CIBs, that is more
  than 63,882 chunks (507 x 126), about 8 TiB: far too large to make or commit, so the
  CAB layout is builder-only.
- `apfs-big.sh` makes ONE empty container of more than 16 GiB (default 17 GiB, 136
  chunks) to learn what the real `mkapfs` writes for several chunk-info blocks (CIBs)
  and whether a chunk-info address block (CAB) appears. Its image is never committed
  (`*.big.img` and `*.sparse.img` are gitignored) and the script refuses to write one
  inside the repository. Every file it writes goes under `$APFS_BIG_WORK`, a host
  directory bind-mounted into the container, never the container's own filesystem or a
  Docker volume (those grow the Docker Desktop virtual disk, which never shrinks).
  The script resolves both paths with `pwd -P` and refuses (exit 2) any that lies inside
  the repository BEFORE it creates anything. It also refuses (exit 2, printing the
  figures from `df -Pk`) unless the free space at the scratch location is at least the
  image size plus 30 GiB.
  Probe (writes only under the scratch directory, which it empties again):
  `MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD:/work" -v "$SCRATCH:/scratch" -e APFS_BIG_WORK=/scratch -w /work minutiae-fixtures bash tools/fixtures/apfs-big.sh`.
  Keep the image and write the oracle file: add `internal/filesys/apfs/testdata /scratch/apfs-bigcib.sparse.img`
  as the two arguments. The image is built once, in place, as `<keep>.partial` and
  renamed to the keep path only when every gate has passed, so a failed run leaves no
  image. Disk cost: a bind mount on Windows (Docker Desktop) may not preserve holes, so
  the image may occupy its full 17 GiB; the true peak is ONE image (about 17 GiB, plus
  the megabyte-sized oracle files), so keep at least 47 GiB free at the scratch location
  (or lower `APFS_BIG_SIZE`, which must stay above 15.75 GiB). The run is not part of
  `gen.sh all`. Determinism across runs is checked by hand, with one image on disk at a
  time: build, record the image's sha256, delete the image, build again at the same
  path and compare the two sha256 values; differing values mean the generator is not
  deterministic.
  Run the test on the kept image with `MINUTIAE_APFS_BIG_IMAGE=<keep path>`
  (`TestAPFSBigContainerMatchesOracle`; without the variable it SKIPS). The image and
  its oracle file `apfs-bigcib.expect.json` are regenerated together.
- `mkapfs` (this version) has `-s` (case-sensitive: normalization-insensitive
  flag only) and `-z` (normalization-sensitive: no flags, so also case-sensitive);
  the fixtures use the two extreme combinations.

The oracle (`apfs_oracle.py`, written from Apple's APFS reference with `struct`,
sharing no code with Minutiae) decodes the container superblock and checkpoint
ring, the ephemeral objects, the container and volume object maps, the volume
superblock, every fs-tree record, the (empty) snapshot-metadata and
extent-reference trees, the space manager with every chunk-info record and bitmap,
and the free block ranges. It fails the generator unless: every object checksum
verifies; the label, UUIDs and case flags equal the `mkapfs` arguments;
`sm_free_count` = the sum of `ci_free_count` = the zero-bit count of the bitmaps;
the chunk and CIB counts follow from the block count; no free range overlaps block
0, the checkpoint areas or the internal pool; every verified object block is
allocated; and every non-zero block of the image is a verified object or a known
raw block. Its `measured` section records what the reference leaves open (ring
shape, drec key form, bitmap polarity, tree storage types, ...).

Limits: these three are EMPTY volumes (the populated one is "APFS populated fixture", below), so
there are no files, no extra directory records (only `root` and `private-dir`),
no xattrs, hard links, symlinks, file extents, snapshots or encrypted volumes, and a single checkpoint (no ring
wrap-around or fallback). Files, extents, xattrs, hard links, symlinks, clones and a snapshot are
covered by the populated fixture; encryption, compression, a second volume, several snapshots and
ring wrap-around by the synthetic builder only and, for real data, by the manual `realimages` test.

### Supplying a real APFS image (manual `realimages` test)

The committed `apfs-ci`, `apfs-cs` and `apfs-multichunk` fixtures are empty; `apfs-populated`
covers files, extents, clones, symlinks, xattrs, hard links, one snapshot and name hashes against an image
written by a Linux driver. Images written by Apple software (compression, encryption, several snapshots,
fusion layouts, extended inode fields) are validated against the synthetic builder only. An examiner can
validate them against a real, populated image with the build-tagged test
`internal/filesys/apfs/realimages_test.go`:

```bash
MINUTIAE_TEST_IMAGES=/path go test -tags realimages ./internal/filesys/apfs -run TestRealImages -v
```

It reads every `<name>.img` or `<name>.img.gz` in `$MINUTIAE_TEST_IMAGES/apfs/`
that has a `<name>.expect.json` beside it, opens the image with `apfs.Open` and
asserts: no checksum warning (other warnings are listed); the volumes, with role,
encryption and case-sensitivity; for every unencrypted volume the exact live tree
(path, type, size, SHA-256, `mode&07777`, mtime in seconds, symlink target,
hard-link groups) and the exact tree of each snapshot the JSON names under
`/<volume>/.snapshots/<name>/`; `ErrEncrypted` for an encrypted volume; the number
of unallocated blocks when given; and that no free run overlaps any file's runs.
The expected-output JSON is documented in the header of the test file:

```json
{"image_sha256": "<hex>", "unallocated_blocks": 12345,
 "volumes": [{"name": "Test", "role": "none", "encrypted": false, "case_insensitive": true,
   "tree": [{"path": "/a.txt", "type": "file", "size": 5, "sha256": "<hex>", "mode": 420,
             "mtime": 1700000000, "hardlink_group": "g1"},
            {"path": "/sym", "type": "symlink", "link": "a.txt", "mode": 511, "mtime": 1700000000}],
   "snapshots": [{"name": "snap1", "tree": []}]}]}
```

How to produce an image (from memory, NOT verified on a Mac here: check each
command on your machine):

1. Create a container image without a partition map:
   `hdiutil create -size 64m -layout NONE -fs APFS -volname Test test.dmg`, mount it.
2. Populate it: files, a hard link (`ln`), a symlink (`ln -s`), a sparse file
   (`dd if=/dev/zero of=sparse bs=1 count=0 seek=1048576` or `dd ... seek=`), a clone
   (`cp -c`), extended attributes (`xattr -w`).
3. Create a snapshot on the mounted test volume (`tmutil localsnapshot` only works
   on a boot volume; for a test volume use `fs_snapshot_create(2)`, or the
   `snapUtil` tool), then modify the live tree.
4. With the volume still mounted print the live tree:
   `tools/fixtures/apfs_expect.sh /Volumes/Test` (the `tree` array), and for each
   snapshot mount it (`mount_apfs -s <snapshot> <device> <dir>`) and run the same
   script on that mount point.
5. Unmount, detach, convert to a raw image (`hdiutil convert test.dmg -format UDTO -o test`
   writes `test.cdr`; rename it to `test.img`) and check that the first block holds
   "NXSB" at byte offset 32.
6. Put `test.img` (or `.img.gz`) and the JSON in `$MINUTIAE_TEST_IMAGES/apfs/`.

A data volume of an iOS or other device image works the same when it is
unencrypted; an encrypted volume is only asserted to be `ErrEncrypted`.
`go vet -tags realimages ./...` compiles the test (the normal check does not set the tag).

#### Populating a real APFS image on Linux: Docker Desktop kernel ruled out (Task 8)

Goal: a populated real fixture (files, extents, symlinks, xattrs, hard links, sparse
files, snapshots, name hashes on non-root names) with an oracle from the source tree
and `apfsck`. The first attempt was loading the out-of-tree `linux-apfs-rw` module into
the Docker Desktop VM kernel (`6.6.87.2-microsoft-standard-WSL2`, `CONFIG_MODVERSIONS=y`,
no module tree). `apfs.ko` built against the matching Microsoft source, but loading it
failed (`Invalid relocation target`, then `disagrees about version of symbol
module_layout`: the rebuilt kernel differs from the running one). The only remaining
way, editing the module's `__versions` table to defeat the ABI check, would load
out-of-tree code into the kernel every container on the machine shares, so it was
refused and not done: **no module is ever loaded into the Docker Desktop VM or the
host kernel**. (The one `insmod -f` attempt tainted that kernel until Docker Desktop was
restarted; `/proc/filesystems` never had `apfs`.) The route below runs the module in a
guest kernel of its own, inside QEMU, and needs no privileges at all.

### Supplying real device samples for recovery (manual `realimages` test)

The kernel-written recovery fixtures show the best case: no discard, a fresh mount. How the recovery
commands behave on a real Android or iOS device (file-based encryption, discard or TRIM, years of
churn, `secure_delete` databases) is unvalidated until an examiner runs the build-tagged harness
`internal/cli/realimages_recovery_test.go` over their own samples:

```bash
MINUTIAE_TEST_IMAGES=/path go test -tags realimages ./internal/cli -run TestRealImagesRecovery -v
```

The samples live OUTSIDE the repository (the test fails at once when the root resolves inside it) and are
never committed. They may be personal data, so the logs carry exit codes, counts, methods, classes and
types only, never a path or a file name. Without the variable every test SKIPs. The layout, which the
default tests check (`internal/cli/realimages_layout_test.go`), is:

```
$MINUTIAE_TEST_IMAGES/recovery/<name>.img | <name>.img.gz | <name>.E01 (+ .E02 ...)
$MINUTIAE_TEST_IMAGES/recovery/<name>.expect.json
$MINUTIAE_TEST_IMAGES/recovery-db/<set>/expect.json
$MINUTIAE_TEST_IMAGES/recovery-db/<set>/<database> [<database>-wal] [<database>-journal]
```

Every expect file is decoded strictly: an unknown key, an image without its expect file (or the reverse),
a database the set does not hold, an empty `steps`, a step with no `min`, `max` or constraint, or a stray file
is an error naming the entry by its position and kind (never its file name), never a skipped check. The SHA-256 of the sample is compared first (for `.img.gz` the decompressed bytes, for
`.E01` the first segment file); a mismatch fails before any command runs.

A device image (`recovery/<name>.expect.json`); each `{min, max}` pair bounds the artifacts that step
added, and an omitted side is not checked:

```json
{
  "image_sha256": "<64 hex digits of the image bytes>",
  "platform": "android",
  "partition": 3,
  "fstype": "ext4",
  "steps": {
    "recover":     {"min": 1, "methods": ["ext4-extent-leaf", "ext-inode-intact"], "sha256": ["<content that must appear>"]},
    "use_journal": {"mode": "stale", "min": 0},
    "rollforward": {"max": 0},
    "journal":     {"min": 1},
    "carve":       {"min": 1, "types_min": {"sqlite": 1}},
    "slack":       {"min": 0}
  }
}
```

`partition` is optional (omitted: no `-p`); `fstype` is the `fs_type` that `image info --json` reports for
the partition; `platform` is `android`, `ios` or `other`. `recover` runs `image recover --all`
(`methods` is the allowed set), `use_journal` runs `--use-journal <mode>` and counts method
`ext4-journal-inode`, `rollforward` runs `--rollforward --all` and counts class `post-checkpoint-file`,
`journal` runs `image journal report`, `carve` runs `image carve` (`types_min` counts the `sig=<type>`
basis of the carved artifacts) and `slack` runs `image slack`. At least one step is required.

A database set (`recovery-db/<set>/expect.json`), for Android and iOS databases including
`secure_delete` ones:

```json
{
  "db": "mmssms.db",
  "db_sha256": "<64 hex digits>",
  "platform": "android",
  "secure_delete": false,
  "written": {"min": 1},
  "methods": {"freelist": {"min": 0}},
  "freelist_pages_zeroed": {"max": 0}
}
```

`secure_delete` is documentary (logged). `methods` is checked against the per-method row counts of
`sqlite recover --json`, and a method the report does not list counts 0.

How to derive the bounds: run the commands by hand first (`image recover --list`, `image carve --list`,
`sqlite recover --list`), record what a competent reading of the device says should be there, and write
the bounds from that, not from the tool's output. A device that discards or erases (`discard` or TRIM
mounts, a `secure_delete` database) states `max: 0` for the steps it is expected to find nothing in. An
image of an FBE `userdata` partition is expected to yield ciphertext only: bound the recovered content
accordingly and never expect a readable database from it. Record a run in `docs/limitations/recovery.md`
by hand ("Real-device outcomes"); a finding becomes a synthetic variant, and the sample stays out of
the repository.

### APFS populated fixture

`apfs-populated` is written by the real `linux-apfs-rw` kernel driver, so file data,
extents, clones, xattrs, hard links, symlinks, a snapshot and non-root name hashes are
validated against an image that neither the test builder nor Minutiae wrote. It lives in
a SEPARATE image, `minutiae-fixtures-apfs` (`Dockerfile.apfs`), so the main image's pinned
layers and every other fixture stay byte-identical (checked: `gen.sh apfs` in the main
image leaves `git status` clean). `apfs-populated` is deliberately not part of `all`.

```bash
docker build -f tools/fixtures/Dockerfile.apfs -t minutiae-fixtures-apfs tools/fixtures
MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD:/work" -w /work minutiae-fixtures-apfs bash tools/fixtures/gen.sh apfs-populated
```

No `--privileged` is needed. A run takes about 1 minute.

How it works (the same route as the HFS+ fixture):

- `Dockerfile.apfs` (Debian 12 `bookworm-slim`, pinned by digest) installs the Debian kernel
  `linux-image-6.1.0-53-amd64` and its `linux-headers`, `qemu-system-x86`, `busybox-static`,
  and builds from pinned git commits `apfsprogs` v0.2.1 (`mkapfs`, `apfsck`, `apfs-snap`;
  commit `3721463b...`) and `linux-apfs-rw` v0.3.21 (commit `8a376002...`, built out of tree
  against those headers: `apfs.ko`, vermagic `6.1.0-53-amd64 SMP preempt mod_unload modversions`).
  The apt packages are pinned by version name but fetched from the live Debian mirror, which
  drops superseded kernel versions: a rebuild after that fails until the image is moved to
  `snapshot.debian.org` (as `Dockerfile.hfs` already is); the committed fixtures are unaffected.
- `apfs-populated.sh` formats a 32 MiB image with `mkapfs -L populated` (default:
  case-insensitive, hashed directory-record keys) under `faketime`, with fixed UUIDs, then
  `apfs_populate.sh` boots that Debian kernel under QEMU software emulation (`-accel tcg`, no
  `/dev/kvm`) with a busybox initramfs holding `virtio_blk`, `libcrc32c`, `apfs.ko`, the tarballs
  and operation lists made by `apfs_tree.py`, and a static helper `apfs_guest.c` (`FICLONE`,
  `setxattr`, `pwrite`, `utimensat`, the snapshot ioctl). The guest mounts the image `-o readwrite`,
  extracts the tree, writes the fragmented and sparse files, takes the snapshot `snap1`, changes the
  tree (a deleted file, a rewritten file, a new directory), unmounts cleanly and powers off. The
  guest clock starts at the fixture clock (`-rtc clock=vm -icount`). The module is never loaded
  anywhere but in that guest.
- the generator then requires `apfsck` to accept the image (exit status 0; it also checks that
  `apfsck` did not change it) and runs the oracle, `apfs_populated_oracle.py`.

What the image holds (the oracle fails the generator if any of it is missing): an fs tree of 2
levels (2913 records, 72 nodes; a 600-entry directory); a 3 MiB file; two files of 128 blocks
written alternately block by block with an `fsync` after each, so each is in over 100 extents; four
sparse files (hole at the end, hole first, hole between data, no data at all); six symlinks
(relative, absolute, dangling, to a directory, a 203-byte target, non-ASCII name); xattrs
(embedded, empty, binary, a stream-stored 6000-byte value, and one on a directory); a three-link
hard-link group; a clone pair sharing every extent (`FICLONE`: one physical run); NFC names
(Latin, Greek, Cyrillic, Hangul, Japanese, an emoji, `ß`, `İ`, a titlecase digraph) and NFD names
in another directory, case variants; 255-byte names; setuid, sticky and read-only modes, a
non-root owner; deep nesting; the snapshot `snap1` (xid 261) whose tree differs from the live tree;
free queues with pending blocks; four checkpoints in the ring.

The oracle (`apfs_populated_oracle.py`) extends `apfs_oracle.py` (written from Apple's APFS
reference, sharing no code with Minutiae). From the image alone it decodes the newest
checkpoint, the container and volume object maps (with their snapshot tree), the volume
superblock, the snapshot metadata tree, every fs-tree record of the live tree and of the
snapshot (inodes and their extended fields, directory records and their name hashes, xattrs,
file extents, sibling links and maps), the physical extent tree, the free queues and the space
manager with every bitmap. It compares the result with the SOURCE TREE (`apfs_tree.py`'s
`final/` and `snap1/` directories, `specials.json` for xattrs and clones), never with Minutiae,
and fails unless every path, type, size, SHA-256 of the content read through the decoded
extents, mode, owner, mtime to the nanosecond, symlink target, xattr name and value, and
hard-link group is equal for the live tree (678 paths) and for the snapshot (677). Its other
checks: every object checksum; every directory-record hash equals CRC-32C of the NFD,
case-folded name as UTF-32 without the NUL (true for all 678 records, non-ASCII ones included);
the snapshot metadata, name records, omap snapshot tree and `apfs_num_snapshots` agree;
`sm_free_count` = the sum of `ci_free_count` = the zero bits of the bitmaps; no block that any
reachable structure or file uses is free in a bitmap (blocks a bitmap marks allocated that
nothing reaches are listed: here one stale metadata object of an older transaction; the main
free queue's pending range is accounted for). The Go side compares the reader with it in
`TestAPFSMatchesOracle/populated` (tree, types, modes, owners, sizes, mtimes, hashes, xattr
names, per-file runs, content rebuilt from the runs, snapshot tree, record counts, exact
`Unallocated`) and in the examine end-to-end test `TestExtractFromPopulatedAPFS` (artifacts,
provenance, runs, snapshot extraction, exact unallocated export, `case verify`).

Findings about a real driver-written image (all recorded in the oracle):

- The driver stores symlink inodes with mode `0755` (Linux symlinks are `0777`); the oracle
  asserts every symlink is `0755`. Symlink targets are in the `com.apple.fs.symlink` xattr.
- Linux xattr names carry the fake prefix `osx.`; on the volume the names are bare
  (`osx.com.example.small` is stored as `com.example.small`).
- The snapshot ioctl does not flush inode changes still in memory (a symlink time change was
  missing from the snapshot until the guest ran `sync`): the guest syncs before `snap`.
- The driver keeps few physical-extent records (4 here); most files have `file_extent` records only.
- Deleting or rewriting a file after the snapshot leaves its old blocks allocated (the snapshot
  uses them); blocks freed in the newest transaction sit in a free queue and stay allocated in
  the bitmap until a later transaction (`Unallocated` does not report them, matching the oracle).
- The 22-bit directory-record name hash is CRC-32C (no final complement) of the UTF-32 code
  points of the NFD name WITHOUT the terminating NUL, after Unicode case folding on a
  case-insensitive volume (Python `casefold()` reproduces the driver's table for the names here:
  `ß`, `İ`, `ǅ`, Greek, Cyrillic, Hangul). The Go reader verifies this hash for every name that is valid
  UTF-8 and made only of code points assigned in Unicode 9.0 (all 678 stored hashes here verify).

Reproducibility: NOT byte-identical. Generated twice with the final scripts, the two images
had different sha256 values (`d1fb63ef...` and `4454c83c...`; with three earlier runs, five
different images in five runs). The cause is the number and timing of the transactions the
driver commits while the guest's background writeback runs, which QEMU's emulation does not
make deterministic; the logical content (every path, size, hash, mtime, xattr), the xid of the
final checkpoint (264) and the record counts were the same in every run checked, while block
addresses and some ids moved. So `expect.json` carries `generator.image_sha256` and the tests
check it first; always regenerate `apfs-populated.img.gz` and `apfs-populated.expect.json`
TOGETHER (a different image with the old oracle fails the sha256 check at once). `mkapfs`
itself is deterministic under `faketime`.

Not covered by the populated image: encryption, compression (`com.apple.decmpfs`), a second
volume, several snapshots or a deleted snapshot, a case-sensitive volume (the empty `apfs-cs` has
the flags only), fusion drives, space-manager CIB/CAB layers, deleted-entry recovery, and
anything a macOS writer does differently from this driver. Lookup of a name that differs from
the stored one only in Unicode normalization or case is found by the reader (the volume is
normalization-insensitive; `TestAPFSMatchesOracle/populated/name_lookup` asserts NFC and NFD queries).

`apfs-reoracle.sh <outdir>` re-emits the expectation file for the committed image with the current oracle (no QEMU): it refuses an image whose sha256 differs from the old oracle and any change other than the added `xattr_values`. The fixture's snapshot holds the same xattrs as the live tree, so the oracle cannot tell the two views apart: the snapshot view of xattr values is pinned by the builder test `TestXattrsReadFromTheSnapshotView`, not by this fixture.

### F2FS determinism

Both F2FS images are byte-identical across runs (checked by generating twice and
comparing every output sha256). That needs:

- `faketime -f '2023-11-14 22:13:20'` around `mkfs.f2fs` and `sload.f2fs`, with
  `FAKETIME_DONT_FAKE_MONOTONIC=1` and `NO_FAKE_STAT=1` (the source files' own mtimes are
  what `sload.f2fs` copies; it stamps atime and ctime with the same value and leaves the
  creation time zero);
- `mkfs.f2fs -r`: the checkpoint version is seeded from `rand()` and `-r` fixes the seed
  (the version is the constant 1804289383); a fixed `-U` uuid and `-l` label;
- `f2fs_normalize.py`: `mkfs.f2fs` and `sload.f2fs` write the running kernel's `uname`
  string into the superblock's `version` and `init_version` fields, so the Docker Desktop
  kernel would end up in the fixture. The script replaces both fields in both superblock
  copies with a fixed text and recomputes each copy's checksum (it checks the stored
  checksums first; `fsck.f2fs` then verifies the new ones). This is the only host
  dependence found; the oracle's `generator.commands` lists it;
- the images live in `/tmp` and the source tree in `/dev/shm` (Docker caps `/dev/shm` at
  64 MiB); in every run the inode numbers followed the sorted names.

What `sload.f2fs` does with the tree: small files and symlinks (the largest inline one here is the 584-byte symlink; the 5000-byte file is not inline) become
inline data, the 600-entry directory gets several dentry blocks, and **holes are written
out as zero blocks**, so no F2FS fixture file has a hole (the "sparse" file is fully
allocated, 1026 blocks, and is the one whose addresses spill into a direct node). It also
fails with "Can't find free block" for a single file of 7 MiB (7000000 bytes work, 7340032 do not), whatever the
image size, so no fixture file needs an indirect node. Holes, indirect and double-indirect
nodes, and node-chain damage are left to the `f2fstest` builder tests. The fragmented
file is `/sparse-islands.bin` (the warm-data log skips the segment the cold-data log holds);
the generator fails unless one file has more than one extent. The two images differ only in
features: `f2fs-extra-attr` is `-O extra_attr,inode_checksum,sb_checksum,inode_crtime`,
`f2fs-default` uses the `mkfs.f2fs` defaults (no feature bits, no checksums).

The oracle's facts come from the tools, not from Minutiae: `fsck.f2fs -l` and `dump.f2fs
-d 1` (superblock and checkpoint fields, which must agree), `fsck.f2fs -t` (path to inode
number, which must list exactly the source tree), `dump.f2fs -n0~-1` (NAT: inode number to
block address), `fsck.f2fs -d 1 -M` (the data-block extents of every file with data blocks,
in file order; inline files and directories do not appear), `dump.f2fs -s0~-1` (the SIT
bitmap of every main-area segment; the free blocks are the clear bits, as inclusive
absolute block ranges in `free_blocks`, with their count; the popcount must equal the
checkpoint's `valid_block_count`, which fsck must also report as matching), `fsck.f2fs -f
--dry-run` (every check must be `[Ok..]`) and `blkid -p` (type, label, uuid). The image
hash is checked unchanged after the read-only tools ran. The tools print the feature bits
in unprefixed hex (`928` is `0x928`).

### F2FS deleted entries come from the QEMU guest

F2FS keeps no deletion time and `sload.f2fs` cannot delete, so deleted entries exist only if
files are removed through a kernel mount. `f2fs.sh` no longer tries one (ruling F37, 3B): a
kernel mount of a modular filesystem can load a module into the Docker Desktop VM or the
host, which this repository never does; kernel mounts happen only in the QEMU guest (3A's
guest mounts f2fs, see "Recovery fixtures: toolchain probe"). The committed fixtures were
always built without the mount path (the Docker Desktop kernel has no f2fs module), so
they have `"deleted": []` and a `generator.note` saying so; the three removable files are
ordinary live files in the oracle, and deleted-entry coverage is left to the `f2fstest`
builder tests. Removing the mount path changes no committed fixture or oracle. Plan 3D adds the kernel-written deleted-entry images: see "F2FS recovery fixtures (3D)".

## HFS+ fixtures

`gen.sh hfsplus` runs in a SEPARATE image, `minutiae-fixtures-hfs`
(`Dockerfile.hfs`), because `hfsprogs` (`mkfs.hfsplus`, `fsck.hfsplus`) is not
installable in the main image and that image's pinned layers must not change
(every existing fixture stays byte-identical; checked by running `gen.sh all`
and seeing no change under `git status`). `hfsplus` is deliberately not part of
`all`; without `mkfs.hfsplus` `gen.sh` stops with a message naming the image.

```bash
docker build -f tools/fixtures/Dockerfile.hfs -t minutiae-fixtures-hfs tools/fixtures
docker run --rm -v "$PWD:/work" -w /work minutiae-fixtures-hfs bash tools/fixtures/gen.sh hfsplus
```

No `--privileged` is needed.

### Feasibility probe (2026-10-03, Docker Desktop, kernel 6.6.87.2-microsoft-standard-WSL2)

| Probe | Result |
|---|---|
| `debian:bookworm-slim` main / trixie / bullseye main | `hfsprogs`: no candidate |
| bullseye `non-free` on `archive.debian.org` | `540.1.linux3-4` (not needed) |
| **bookworm `non-free`** (chosen) | **`540.1.linux3-5+b1`**: installs directly, no source build |
| base image | `debian:bookworm-slim@sha256:3783cc01769c7b2b1b83a5c5ad96c815348e28ed7da68e2e3687004faa906251` (pinned in `Dockerfile.hfs`) |
| `mkfs.hfsplus` flags | `-v` label, `-s` case-sensitive (HFSX), `-J [size]` journaled, `-b` block size, `-w` HFS wrapper, `-N` dry run, `-i` first CNID, `-n`/`-c` node and clump sizes |
| `fsck.hfsplus -n -f` | works on a plain file image (read-only check) |
| `grep hfsplus /proc/filesystems` | absent |
| `modprobe hfsplus` | `Module hfsplus not found` (the kernel ships no module) |
| `--privileged` `mount -t hfsplus -o loop` | `unknown filesystem type 'hfsplus'` |

Consequence for the mkfs-only route: nothing in hfsprogs copies files into an
image, so those five fixtures are EMPTY volumes. The populated fixture
(`hfsplus-populated`) uses the route below instead.

### Populated image: the Linux hfsplus driver under QEMU (tier 2, reached)

Docker Desktop's kernel has no `hfsplus` module, but the Debian kernel that can
be installed in the image has (`CONFIG_HFSPLUS_FS=m`, `linux-image-6.1.0-53-amd64`
from bookworm). `hfsplus_populate.sh` boots it under QEMU software emulation
(`qemu-system-x86_64 -accel tcg`: no `/dev/kvm`, no `--privileged`, about 20 s)
with a busybox initramfs, the modules `virtio_blk`, `hfsplus`, `nls_utf8` and
the tarballs written by `hfsplus_tree.py`; the guest mounts the 16 MiB image
(`mkfs.hfsplus -c d=1,r=1`: one block of clump, because the driver preallocates
one clump per file and never gives it back, which fills a small volume),
extracts phase 1 (the tree and 400 one-block fillers), deletes the odd fillers,
extracts phase 2 (a 150-block file that fills the holes: 18 extents, so the
extents-overflow tree has records), unmounts and powers off. Run it with
`--shm-size=1g` (the work directory is under `/dev/shm`; it falls back to
`/tmp` if that is smaller than 256 MiB):

```bash
docker run --rm --shm-size=1g -v "$PWD:/work" -w /work minutiae-fixtures-hfs bash tools/fixtures/gen.sh hfsplus
```

What it holds (the oracle's `checks` fail the generator if any of it is missing):
a catalog of depth 3 (1674 leaf records), a 600-entry directory, a 3 MiB file,
a file with 18 extents plus extents-overflow records, symlinks (absolute,
relative, dangling), a three-link hard-link group with its hidden private
folder, mode/owner/mtime variety, UTF-8 names (stored decomposed), a
255-unit ASCII name and an 85-character CJK one.

Findings about a real kernel-written volume (all recorded in the oracle, all
reader-visible):

- **The private folder is named with four real NUL units** (`\0\0\0\0HFS+ Private Data`),
  as macOS does (the driver's source spells them U+2400 and maps them to NUL), and it
  sorts LAST among the root's children, after names up to U+65E5 (`oracle.private_folder`,
  `root_children_in_leaf_order`). `fsck.hfsplus` walks the tree with Apple's own
  comparison and accepts that order, so NUL folds above every other unit, as the reader
  assumes (`foldUnit(0) = 0xFFFF`); `TestRealPrivateFolderSortsLastAndIsFoundByDescent`
  checks every catalog key pair of this image against the reader's comparison and that
  the descent finds the folder with no scan. This settles the earlier "unverified" ruling
  for the HFS+ (case-folding) catalog.
- The hidden inode is named `iNode<random number below 2^30>` (the driver draws it
  with `get_random_bytes`); its link-record special fields hold the number, its own
  special field the link count.
- The driver writes the backup volume header when it MOUNTS (attributes: inconsistent
  set, unmounted clear) and does not refresh it at unmount; the primary header is
  correct. The oracle accepts a backup header that differs from the primary in the
  attributes word and the modify date only.
- Names are decomposed (NFD): `café` is stored `cafe` + U+0301. Names outside the BMP
  cannot be created (the utf8 NLS turns each byte of a 4-byte sequence into `?`).
- Hard-link records carry the original's dates and permissions only through the iNode:
  the reader (like macOS) takes everything but name and CNID from the iNode.
- A directory's valence, `fileCount` (counts the iNode files too) and `folderCount`
  (does not count the private folder) are recorded in the oracle.

Not covered by the populated image: deleted entries (HFS+ keeps none), decmpfs
compression (macOS-only), extended attributes (the driver can only write them
through `setfattr`; the attributes file is empty here), non-BMP names, journaling
(the driver mounts a journaled volume read-only), HFSX.

Reproducibility: the guest clock is virtual (`-rtc clock=vm -icount`) and the
guest rewinds it to the fixture time every 0.2 virtual seconds
(`hfsplus_populate.sh`), so every date the driver stamps is `2023-11-14 22:13:20`
whatever the host load. The cause of the earlier instability, found by comparing
a differing run with the committed image (`cmp -l`): exactly ONE byte differed,
the low byte of the primary volume header's modify date (offset 1047, `0x80` vs
`0x81`). Under `-icount` the guest needs about one virtual second from setting
its clock to unmounting, so the unmount stamp sat on the boundary of the next
second and host timing decided which side it fell on (3 of 9 regenerations
differed, more often on a loaded host); the oracle accepted every variant. The
rewinding loop removes the boundary, so the kernel-written field needs no
post-write normalization. The one random number, the hidden inode's name, is
rewritten to `100000001` by `hfsplus_normalize.py linkid` (the guest runs again
when the random number has a different number of digits). After the fix the
populated image was regenerated 15 times (12 of them with a second generator
running at the same time on the same host, 2 of them in a freshly rebuilt pinned image)
and was byte-identical to the committed one every time, as were all
12 committed files in the 5 runs compared in full (the five empty fixtures were
identical in every run compared). The package set is pinned in
`Dockerfile.hfs`: apt reads `snapshot.debian.org` as of 2026-10-03 and every
recorded package (`generator.packages`) is installed at its exact version, so a
rebuilt image either has the same toolchain or the build fails; a rebuild of the
pinned Dockerfile gave the same versions and byte-identical fixtures. The
snapshot service must stay reachable for a rebuild (an existing image keeps
working without it). Still, a different host CPU or QEMU could in principle
change timing, so the committed `expect.json` carries the sha256 of the
committed image and the tests check it first: always regenerate
`hfsplus-populated.img.gz` and `hfsplus-populated.expect.json` TOGETHER (a
different image with the old oracle fails the sha256 check at once).

### Images (8 MiB raw each except the populated one, `internal/filesys/hfsplus/testdata/`)

| Image | `mkfs.hfsplus` | What it holds |
|---|---|---|
| `hfsplus-empty` | `-v FIXTURE` | HFS+ (H+, version 4), 4 KiB blocks, root folder and system files only |
| `hfsx-empty` | `-s -v FIXTURE` | HFSX (HX, version 5), case-sensitive (binary key compare 0xBC) |
| `hfsplus-journal` | `-J -v FIXTURE` | journaled: real `.journal_info_block` (CNID 17) and `.journal` (CNID 16, 512 KiB) catalog files in the root |
| `hfsplus-1k` | `-b 1024 -v FIXTURE` | 1 KiB allocation blocks (smaller than the 4 KiB B-tree node size) |
| `hfsplus-wrapped` | `-w -v FIXTURE` | classic HFS wrapper (master directory block `BD`) embedding the HFS+ volume at byte 45056 (`volume_offset` in the oracle) |
| `hfsplus-populated` (16 MiB) | `-c d=1,r=1 -v FIXTURE`, then filled by the Linux hfsplus driver (see "Populated image") | a real populated tree: 3-level catalog, 600-entry folder, 3 MiB file, 18-extent file with extents-overflow records, symlinks, hard links with the private folder, UTF-8 names |

What the five mkfs images validate against Apple's own formatter: the volume header (both
copies), the five special-file forks, B-tree headers and node maps, the
catalog key/record/thread layouts, the allocation bitmap, the journal files and
the wrapper embedding. What they do NOT: a populated tree. The populated image
covers a multi-level catalog, hard links, fragmented files, overflow extents,
decomposed Unicode and symlinks against a kernel-written volume. Still
builder-only (verified against the Go builder and Apple's fsck on builder images,
tier 3, `hfsplus.sh check-builder <dir>`, never against a macOS-written volume):
extended attributes, decmpfs compression, resource forks, deletion, HFSX with
content, journals with transactions, non-BMP names. macOS- and iOS-written
volumes are covered only by the manual `realimages` test.

### Oracle (`hfsplus_oracle.py`)

A second, hand-written parse (never Minutiae) plus external tools; the
generator FAILS on any disagreement (each passed check is listed in `checks`
of the `expect.json`). Cross-checks: header fields and both header copies;
allocation-bitmap popcount = `totalBlocks - freeBlocks`; the set of allocated
blocks equals EXACTLY the header blocks plus every extent of the special files
and of every catalog file fork; catalog walked top-down and along the leaf
chain (same leaves), keys strictly increasing, threads match records,
valence, `fileCount`/`folderCount`, node map vs `freeNodes`; journal info and
files agree and the journal region is zero; `fsck.hfsplus -n -f` exit status;
`blkid -p -o export` TYPE, LABEL and UUID (the UUID is also recomputed from
the volume id: MD5 of Apple's namespace plus the id, version-3 bits); the image
sha256 is unchanged after the read-only tools. `expect.json` carries
`free_blocks` (inclusive block ranges counted from the volume start, so for the
wrapped image add `volume_offset` for byte offsets), `free_count`, every
catalog entry (path, CNID, type, size, sha256, extents, mode, dates) and
`populated`. With `--source-tree` (the populated image) the oracle also resolves
the extents-overflow records (a fork's extents are its 8 inline ones plus the
records, which must continue block for block and none may be orphaned), finds
the private folder and the hard-link records, and compares the whole visible
tree with the source tree: names (NFD), types, modes, sizes, content sha256,
file mtimes, symlink targets and the hard-link groups. Checks of that image are
aggregated (digits normalized) in `checks`; the order of the catalog keys is
checked only for adjacent ASCII names and parent ids, the rest by `fsck.hfsplus`. Stated limitation: the Python parse is a second
implementation by the same author as the reader; its independence rests on
`fsck.hfsplus` and `blkid` agreeing, not on a different author.

Facts the oracle recorded about `mkfs.hfsplus` output (they shape the reader's tests):

- Volume dates are the frozen clock (1700000000); `.journal` is created one second later.
- The root folder and the journal files have no BSD info: `fileMode` is 0 for the root and `0o100000` (type bits only) for files, so `mode&0o7777` is 0; `attributeModDate`, `accessDate`, `backupDate` are 0 (absent).
- `-J` leaves the journal uninitialised: journal info flags are `in-FS|need-init` (0x5) and the whole journal is zero; there is no journal header to parse (the first mount writes it).
- **HFSX quirk:** `mkfs.hfsplus -s` leaves the root folder record without `kHFSHasFolderCountMask` (0x10), and Apple's `fsck_hfs` reports `HasFolderCount flag needs to be set (id = 2)` and exits 8; nothing else is reported. The generator keeps the formatter's real output, requires exactly that report (`--fsck-issue`) and records it in `external_tools.fsck.known_issues`. A builder HFSX image must set the flag to pass `check-builder`.
- `blkid` reports `TYPE=hfsplus` for HFSX and for the wrapped volume.

### Determinism

The five mkfs images are byte-identical across runs (generated twice, every output sha256 compared; the populated image: see above).
`mkfs.hfsplus` takes its dates from the clock, frozen with `faketime -f
'2023-11-14 22:13:20'` (`FAKETIME_DONT_FAKE_MONOTONIC=1`, `NO_FAKE_STAT=1`), but
draws the 64-bit volume id (finderInfo words 6-7) from a random source; two
runs differed only in those 8 bytes, in both header copies.
`hfsplus_normalize.py` rewrites the id (`MINUTIAE`, `4d494e5554494145`) in both
copies (in the embedded volume for the wrapped image). Also `gzip -n -9`, a
fixed work directory, `umask 022`, a root check and a cleanup trap.

### Builder images (`hfsplus.sh check-builder <dir>`)

Runs `fsck.hfsplus -n -f` on every `*.img` directly in `<dir>` and exits non-zero
when any fails. `MINUTIAE_WRITE_BUILDER_IMAGES=<dir> go test -run TestBuilderImagesPassFsck ./internal/filesys/hfsplus`
writes the builder's images (`builderImages()`: plain, multi-level catalog, HFSX
case-sensitive and case-folding, hard links, overflow extents, a catalog file
with overflow extents, attributes, resource fork, compressed files, wrapper,
wrapped HFSX, journaled, 1 KiB blocks); the ones fsck cannot accept go to
`<dir>/exempt/` with the reasons in `REASONS.txt`.

Result (2026-10-04): 12 of the 15 images pass `fsck.hfsplus -n -f`. Before that, the
run found two BUILDER defects, now fixed (and pinned by
`TestBuilderMatchesFsckExpectations`): a file with extended attributes must carry
`kHFSHasAttributesMask` (0x04) in its catalog flags (fsck counts the files that have
attributes: "Incorrect number of extended attributes"), and a hard-link record's
createDate must be the private folder's ("Bad hard link creation date"). The three
exempt images are accepted by the reader on purpose:

- `hardlinks-owned` (hard links whose files have a non-zero uid/gid): fsck says
  "filelink prime buckets do not match" / "Incorrect number of file hard links"; with
  uid = gid = 0 it passes (the builder's `hardlinks` image and the Linux-written
  fixture). The builder writes no link chain (prev/next link ids, `kHFSHasLinkChainMask`),
  which the Linux driver does not write either; the cause of the owner dependence is
  unconfirmed.
- `journaled-clean`: the builder lays out the journal info block and journal but
  adds no `.journal_info_block` and `.journal` catalog files, so fsck reports
  orphaned blocks (the real journal fixture has the files).
- `wrapped-hfsx`: Apple never embeds HFSX in a wrapper (the embedded signature must
  be `H+`); the reader accepts both on purpose.

## Recovery fixtures: toolchain probe (2026-10-07)

Sub-project 3 (deleted-data recovery) needs images in which a real kernel has
written and then deleted files. This section is the measured base that plans
3B-3H start from; nothing here is a Go test and nothing runs in the default test
run. Files: `Dockerfile.recover`, `recover_probe.sh`.

Build and run (no `--privileged`; the guest kernel runs under QEMU TCG, and every
`modprobe`/`insmod` happens inside that guest, never in the host or the Docker VM
kernel):

```bash
docker build -f tools/fixtures/Dockerfile.recover -t minutiae-recover-fixtures tools/fixtures
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures bash tools/fixtures/recover_probe.sh
```

(Git Bash on Windows rewrites `/work`: set `MSYS_NO_PATHCONV=1` and pass the host
path in Windows form.) The build took about 4.5 minutes, the probe 40-70 s.

### Pins

- Base: `debian:bookworm-slim@sha256:3783cc01769c7b2b1b83a5c5ad96c815348e28ed7da68e2e3687004faa906251`
  (the digest `Dockerfile.hfs` pins).
- apt reads `snapshot.debian.org` at `SNAPSHOT=20261003T000000Z` (main only; the
  same snapshot date as the HFS+ image). Every package is pinned to an exact
  version: `qemu-system-x86=1:7.2+dfsg-7+deb12u18+b3`,
  `linux-image-amd64=6.1.187-1`, `linux-image-6.1.0-53-amd64=6.1.187-1`,
  `busybox-static=1:1.35.0-4+deb12u1+b1`, `e2fsprogs=1.47.0-2+b2`,
  `f2fs-tools=1.15.0-1`, `exfatprogs=1.2.0-1+deb12u1`,
  `exfat-fuse=1.3.0+git20220115-2`, `dosfstools=4.2-1`,
  `mtools=4.0.33-1+really4.0.32-1`, `sqlite3=3.40.1-2+deb12u2`,
  `faketime=0.9.10-2.1`, `python3=3.11.2-1+b1`, `jq=1.6-2.1+deb12u2`,
  `gzip=1.12-1`, `kmod=30+20221128-1`, `cpio=2.13+dfsg-7.1`. The kernel is the
  concrete package `linux-image-6.1.0-53-amd64` (the metapackage `linux-image-amd64`
  is pinned to the same version). Built image id: `minutiae-recover-fixtures`
  (manifest sha256 `2d0f691d26bd...`, local build, not pushed).

### Measured facts (this run; nothing is estimated)

| Fact | Measured |
|---|---|
| Guest kernel | `6.1.0-53-amd64`, `/boot/vmlinuz-6.1.0-53-amd64` (8230848 bytes) |
| QEMU | `QEMU emulator version 7.2.22 (Debian 1:7.2+dfsg-7+deb12u18+b3)`, `-accel tcg`, no KVM, `-m 512` |
| ext4 driver | module (`CONFIG_EXT4_FS=m`; needs `crc32c_generic`, `jbd2`, `mbcache`, `crc16`); mounts under TCG: yes |
| f2fs driver | module (`CONFIG_F2FS_FS=m`, `CONFIG_F2FS_FS_COMPRESSION=y`; needs `zstd_compress`, `lz4_compress`, `lz4hc_compress`, `crc32_generic`); mounts under TCG: yes |
| exfat driver | module (`CONFIG_EXFAT_FS=m`, no dependencies); mounts under TCG: yes |
| vfat driver | modules `fat` + `vfat` (`CONFIG_FAT_FS=m`, `CONFIG_VFAT_FS=m`); mounts under TCG: yes |
| Guest actions per filesystem | write one 3-block file (12288 bytes), `sync`, `rm`, `sync`, `umount`: every step ok on all four |
| Optional modules | `crc32c-intel` and `crc32-pclmul` fail to insert in the TCG guest (`No such device`, the CPU model lacks the feature); the generic modules work, so they are not needed |
| Boot time (TCG) | kernel uptime 5.13 s when the modules are loaded (3.95 s and 4.28 s in two earlier runs); the whole four-filesystem guest run took 11, 12 and 16 s of wall time (qemu start to exit) |
| Guest clock | `date -s "2023-11-14 22:13:20"` succeeds, reads back `2023-11-14 22:13:20`, and advances (`22:13:21` after `sleep 1`). The probe does not pin it against drift: `hfsplus_populate.sh` shows how (`-rtc clock=vm`, `-icount`, a rewind loop) |
| Host tools | `mke2fs 1.47.0`, `mkfs.f2fs 1.15.0 (2022-05-13)`, `fsck.f2fs 1.15.0`, `exfatprogs 1.2.0` (`mkfs.exfat`, `dump.exfat`), `mkfs.fat`/`fsck.fat 4.2`, `mtools 4.0.32` (`mcopy`), `debugfs 1.47.0`, `sqlite3 3.40.1`, `faketime 0.9.10`, `Python 3.11.2`, `jq-1.6`, `gzip 1.12`, `BusyBox v1.35.0`, `exfat-fuse 1.3.0+git20220115-2` |
| `faketime -f "2023-11-14 22:13:20"` on host tools | `mke2fs` (with `-U` and `-E hash_seed`): two runs identical; `mkfs.f2fs -U`: identical; `mkfs.exfat` (no serial option; the serial comes from the clock): identical; `mkfs.fat -i`: identical; `mkfs.fat` without `-i`: identical (the id comes from the clock); `dumpe2fs` shows `Filesystem created: Tue Nov 14 22:13:20 2023` |
| Guest has no mkfs | the mkfs tools are dynamically linked and the initramfs holds only busybox: the host formats each 64 MiB disk, the guest mounts it (the brief's "mkfs inside the guest" was not done; formatting on the host is equivalent for these probes) |
| Unclean quit | `quit` on the QEMU monitor (`-monitor unix:<sock>,server,nowait`) ends the guest at once with no flush. The probe wrote 3 blocks to ext4 with no `sync`, quit, and `fsck.ext4 -n` reported `clean, 11/16384 files, 9513/65536 blocks`, exactly the figures of a freshly formatted disk: the unsynced write never reached the image |
| Host read-back | the guest disk is a plain raw file; after the guest exits, `e2fsck -n`, `fsck.f2fs` (on a copy; it has no dry-run switch and left the copy byte-identical), `fsck.fat -n`, `dump.exfat` and `debugfs` read it with no mount and no privileges |

A guest that must be stopped uncleanly (a crash image for journal or roll-forward
probes) is stopped with the monitor command `quit`. A build step reads the image back as above or with the Go
readers.

Reading these facts: the `/lib/modules/6.1.0-53-amd64/kernel/fs` listing in the probe
output also shows `hfsplus`, `hfs`, `btrfs`, `xfs`, `jfs` and others as
modules; only the four above were exercised.

### QEMU images are not byte-reproducible

The faketime result above holds for host-side `mkfs` only. An image a guest kernel
has written depends on transaction timing (the number and order of journal and
writeback commits under QEMU), as the populated HFS+ and APFS fixtures already
showed (their determinism notes above). Regenerate such an image TOGETHER with its
`expect.json` oracle, never one without the other, and have each test pin the image
sha256 against the oracle first. The vfat disk's volume serial in the probe differed
in every run (`0xeaeefad8`, `0x6af67b21`, `0x7beefb71`): the guest-side formatting
in the probe used no fixed id and no faketime.

### Unknown until the part's own probe

Not measured here and not to be assumed (each gets its own probe in the named part,
and the spec §18 "from memory" items stay marked until then):

- [x] ext4 `i_block` / extent tree residue after unlink (3C): see "ext4 recovery probe (3C)" (the map and `i_size` are cleared, a depth-1 leaf survives at its home location after a clean unmount)
- [x] `exfat-fuse` FAT-chain residue after delete (3B): superseded by ruling F3 (the
      fixtures use the KERNEL drivers in the QEMU guest, never exfat-fuse); the kernel
      exfat driver, on delete, clears the InUse bits of the entry set and the allocation-
      bitmap bits and KEEPS the FAT entries of a chained file (see "FAT/exFAT recovery probe (3B)", P3)
- [x] F2FS node-block survival after unlink, and `nodiscard` mount behaviour (3D): measured, see
      "F2FS recovery probe (3D)"
- [x] jbd2 stale journal region contents (3G): measured, see "ext4 journal probe (3G)"
- [x] F2FS roll-forward node chain after an fsync'd write and an unclean quit (3H): measured, see
      "F2FS roll-forward probe (3H)"
- [ ] `sqlite3` WAL / rollback-journal leftovers (3J)
- [ ] whether the guest clock holds a fixed time without the rewind loop for a longer run

## FAT/exFAT recovery probe (3B)

Measured 2026-10-08 with `recover_fat_probe.sh` (library: `recover_guest.sh`) in the
`minutiae-recover-fixtures` image of the section above: kernel `6.1.0-53-amd64`, the
`vfat` and `exfat` drivers inside the QEMU TCG guest (`-smp 1`, no KVM, no
`--privileged`, no FUSE, no loop device, no host mount; the guest's own `/init`
loads the modules). The host formats (FAT16 4 MiB `mkfs.fat -F 16 -s 1 -i 1234ABCD`,
exFAT 8 MiB `mkfs.exfat -L PROBE -c 512`, both under `faketime`, both with
512-byte clusters) and READS the finished images with a raw Python reader
(cross-checked with `mshowfat`, `fsck.fat` and `dump.exfat`). Run:

```bash
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures bash tools/fixtures/recover_fat_probe.sh
```

The probe took about 3 minutes. Differences from the plan's wording, forced by
measurement: the vfat guest also needs `nls_ascii` (the kernel's default
`iocharset` is `ascii`; without it the mount fails with `IO charset ascii not
found`); the guest links its applets itself (`busybox --install` in `/init`), so
the host side of the scripts never names a module command; each op list runs one
boot per stage and every stage image is kept, which is how "before" and "after" are
both read from files.

The module guard (`TestRecoverFixtureScriptsLoadNoKernelModules`, internal/archtest) checks every
`tools/fixtures/*.sh`, every Dockerfile's RUN lines and the subprocess calls of every `*.py`.
It is a tripwire against accidental host-side kernel or privilege use, not a sandbox:
deliberately obfuscated commands (string-built names such as `ins""mod`, indirection
through files a script writes itself) are out of scope, and reviewers read every
fixture script.

Stage sequence per filesystem (each stage is one guest boot on the previous
stage's image; files `A.BIN`..`F.BIN`; sizes in 512-byte clusters: A 6, B 4, C 8,
D 4, E 6, F 14): s1w write A,B,C,D; s2d `rm` B,D; s3w write E; s4f `dd
if=/dev/zero` until ENOSPC (`FILL.BIN`); s5d `rm` A,C; s6w write F (14 clusters =
A + C); s7d `rm` F; s9n (from an empty volume, ONE mount) write A,B,C, `rm` B,
write D, E. exFAT only: s8v length probes.

### Probe facts

| Id | Fact (this run, measured) |
|---|---|
| P1 | vfat, `rm`: the kernel sets the directory entry's first byte to `0xE5` and keeps everything else, including first cluster and size (checked for contiguous B and D and for the two-run F). It ZEROES every FAT entry of the chain (all 4 of B, all 14 of F, the end-of-chain mark included). A deleted vfat file keeps only (first cluster, size) in its directory entry; the chain is gone |
| P2 | vfat allocation order: ascending next-fit from the last allocated cluster, with wrap. Cluster 2 is not the first allocation (the first file of a fresh volume starts at cluster 3; cluster 2 is reached only after the search wraps: `FILL.BIN` = 23..8096 then 2). Within ONE mount a deleted file's hole is NOT reused while later clusters are free (s9n: A=3-8, B=9-12, C=13-20, `rm` B, D=21-24, E=25-30). After a fresh mount (every stage is one) the search restarts at cluster 3 and takes the lowest free clusters: after `rm` B,D, E (6 clusters) = 9-12,21-22. On a full volume with only A and C freed, F took them ascending: 3-8 then 13-20 |
| P3 | exFAT, `rm`: (a) contiguous file (B, D; also A, C): `NoFatChain` set, entry-set types `85 C0 C1` become `05 40 41` (InUse cleared), first cluster, DataLength and ValidDataLength kept, allocation-bitmap bits CLEARED, FAT entries never written (all 0 before and after). (b) fragmented file F (clusters 18-23 and 28-35, written into the two holes of a full volume; `NoFatChain` clear): InUse cleared (`85 C0 C1` to `05 40 41`), first cluster and size kept, bitmap bits CLEARED, and the FAT entries are KEPT byte for byte (13 links and the end-of-chain `ffffffff` are all still present after the delete). **F1 gate: the kernel exFAT driver keeps the FAT entries of a deleted chained file, so Task 8 (exfat-fatchain) PROCEEDS**; the Task 13 fixture must prove it (`fat_residue: "chain-kept"`). Not tested: how long the entries survive once the freed clusters are reallocated (a reallocation rewrites them) |
| P4 | exFAT allocation order: as vfat, except that the first allocation is the first free cluster of the heap (18 on this volume). Wrap-around to the heap start was NOT observed on exFAT (the fill ran to the last cluster, 12289, without needing it). Within one mount: next-fit (s9n: A=18-23, B=24-27, C=28-35, `rm` B, D=36-39, E=40-45; B's hole is not reused). After a fresh mount: lowest free clusters first (s3w: E = 24-27 then 36-37, a two-run file with `NoFatChain` clear). Full volume, A and C freed: F = 18-23 then 28-35, ascending |
| P5 | exFAT `ValidDataLength` < `DataLength` with busybox tools: NO. `truncate -s 5000` on an empty file, `truncate -s 4000` on a 100-byte file, `dd seek=6 count=1` (a write past the end) and `dd seek=8 count=0` all gave ValidDataLength == DataLength (5000, 4000, 3584, 4096). The `valid-data-length` scenario is therefore builder-only (a hand-built exfattest image), not a kernel fixture |
| P6 | `dd if=/dev/zero of=FILL.BIN bs=512` until ENOSPC leaves ZERO free clusters on both volumes (vfat 8095 clusters, exFAT 12288; free count derived from the FAT / bitmap is 0, and `dump.exfat` agrees: `Free Clusters: 0`). After `rm` of A and C (the only files freed) the free set is exactly A's and C's clusters (vfat 3-8,13-20; exFAT 18-23,28-35), and the file written next occupies exactly those clusters |

Decisions that follow: the F1 gate is open (Task 8 proceeds; a stale exFAT chain
is real on the kernel image); the `valid-data-length` scenario is builder-only
(P5). For the F20 check of Tasks 12-13: P2 and P4 are ascending within the free
set after a fresh mount and next-fit within a mount, so the write-order table
may assume "ascending, no reuse of a hole inside one mount while later clusters
are free"; the full-volume technique (free set exactly the target's clusters)
does not depend on it and stays the rule (ruling F19).

### Raw evidence (the `HEX` lines of the probe output)

vfat B.BIN (32-byte directory entry, clusters 9-12) and its FAT16 entries, before
and after `rm`:

```
entry BEFORE  422020202020202042494e200005aab16e576e570000aab16e570900d0070000
entry AFTER   e52020202020202042494e200005aab16e576e570000aab16e570900d0070000
FAT BEFORE    0a000b000c00ffff
FAT AFTER     0000000000000000
```

vfat F.BIN (two runs, 3-8 and 13-20):

```
entry BEFORE  462020202020202042494e200003aab16e576e570000aab16e570300581b0000
entry AFTER   e52020202020202042494e200003aab16e576e570000aab16e570300581b0000
FAT BEFORE    040005000600070008000d000e000f0010001100120013001400ffff
FAT AFTER     00000000000000000000000000000000000000000000000000000000
```

exFAT B.BIN (contiguous, clusters 24-27; the entry set is 3 x 32 bytes, printed
here one line per entry). Stream flags byte `03` = AllocationPossible + NoFatChain:

```
BEFORE  8502d12b20000000aab16e57aab16e57aab16e57080880808000000000000000
        c003000532ad0000d0070000000000000000000018000000d007000000000000
        c10042002e00420049004e000000000000000000000000000000000000000000
AFTER   0502d12b20000000aab16e57aab16e57aab16e57080880808000000000000000
        4003000532ad0000d0070000000000000000000018000000d007000000000000
        410042002e00420049004e000000000000000000000000000000000000000000
FAT bytes of clusters 24-27, before and after: 00000000000000000000000000000000
bitmap bytes 2-3 (clusters 18-33) before: ffff, after: 3ffc   (clusters 24-27 cleared, 18-23 and 28-33 untouched)
```

exFAT F.BIN (fragmented, clusters 18-23 and 28-35). Stream flags byte `01` =
AllocationPossible only, the chain is in the FAT:

```
BEFORE  850289ea20000000aab16e57aab16e57aab16e57050580808000000000000000
        c001000532af0000581b0000000000000000000012000000581b000000000000
        c10046002e00420049004e000000000000000000000000000000000000000000
AFTER   050289ea20000000aab16e57aab16e57aab16e57050580808000000000000000
        4001000532af0000581b0000000000000000000012000000581b000000000000
        410046002e00420049004e000000000000000000000000000000000000000000
FAT BEFORE  13000000140000001500000016000000170000001c0000001d0000001e0000001f00000020000000210000002200000023000000ffffffff
FAT AFTER   13000000140000001500000016000000170000001c0000001d0000001e0000001f00000020000000210000002200000023000000ffffffff
bitmap bytes 2-4 (clusters 18-41) before: ffffff, after: c003fc   (clusters 18-23 and 28-35 cleared; 24-27 belong to E and stay set)
```

exFAT A.BIN (contiguous, clusters 18-23), C.BIN (28-35), D.BIN (36-39), deleted by `rm`
(`HEX` lines; bitmap byte N covers clusters 2+8N .. 9+8N; FAT bytes of all these
clusters are zero before and after, the files being `NoFatChain`):

```
A  bitmap byte 2 (clusters 18-25)  before ff  after c0      (18-23 cleared)
C  bitmap bytes 3-4 (26-41)        before ffff after 03fc   (28-35 cleared)
D  bitmap byte 4 (clusters 34-41)  before 3f  after 03      (36-39 cleared; 34-35 stay set, they are C; 40-41 were free)
entry-set types for A, C, D: 85 c0 c1 before, 05 40 41 after
```

(The words below are abridged by hand from the probe output; the raw log is not stored. Rerunning the probe regenerates it, and the stage images differ only in timestamps and serial numbers.)
Allocation evidence (P2 vfat: FAT16 entries of clusters 2-31, two bytes each,
little endian; P4 exFAT: bitmap bytes 0-7 = clusters 2-65). The stage names are those
above; `ENTRY` lines are the reader's listing of the same image.

```
vfat s0  (empty)          000000000000000000...  all zero
vfat s1w (A,B,C,D)        0000 0400 0500 0600 0700 0800 ffff 0a00 0b00 0c00 ffff 0e00 ... 1400 ffff 1600 1700 1800 ffff
                          cluster 2 free, A starts at 3 (3->4->...->8 EOC), B 9-12, C 13-20, D 21-24
vfat s2d (rm B,D)         0000 0400 ... 0800 ffff 0000 0000 0000 0000 0e00 ... 1400 ffff 0000 0000 ...
vfat s3w (E)              ... 0a00 0b00 0c00 1500 ... 1600 ffff   E = 9-12 then 21-22 (12->21, 22 EOC)
vfat s4f (full)           ffff 0400 ...                  cluster 2 = ffff: FILL.BIN ends there
vfat s4f tail, 8090-8096  9b1f 9c1f 9d1f 9e1f 9f1f a01f 0200   cluster 8096 -> 2 (wrap), 2 -> ffff
vfat s5d (rm A,C)         ffff 0000 ... (3-8 zero)  0a00 0b00 0c00 1500 0000 ... (13-20 zero)
vfat s6w (F)              ffff 0400 0500 0600 0700 0800 0d00 0a00 ...   F = 3-8 then 13-20 (8->13)
vfat s9n (one boot)       0000 0400 ... 0800 ffff 0000*4 0e00 ... 1400 ffff 1600 1700 1800 ffff 1a00 1b00 1c00 1d00 1e00 ffff
                          A 3-8, (B 9-12 deleted, free), C 13-20, D 21-24, E 25-30: no hole reuse
exfat s0 (empty)          ffff000000000000      clusters 2-17 in use (bitmap, upcase, root), 18+ free
exfat s1w                 ffffffff3f000000      A 18-23, B 24-27, C 28-35, D 36-39
exfat s2d (rm B,D)        ffff3ffc03000000
exfat s3w (E)             ffffffff0f000000      E = 24-27 and 36-37 (hole B, then hole D)
exfat s4f (full)          ffffffffffffffff      and bitmap bytes for clusters 12234-12289: ffffffffffffff
exfat s5d (rm A,C)        ffffc003fcffffff      18-23 and 28-35 free
exfat s6w (F)             ffffffffffffffff      F = 18-23 then 28-35
exfat s9n (one boot)      ffff3ffcff0f0000      A 18-23, hole 24-27 (B), C 28-35, D 36-39, E 40-45
```

Listings (`ENTRY` lines of the probe output):

```
vfat  s4f   A 3-8, E 9-12,21-22, C 13-20, FILL.BIN start 23 size 4134400 chain 23-8096,2
vfat  s9n   A 3-8, D 21-24, C 13-20, E 25-30
exfat s4f   A 18-23, E 24-27,36-37 (NoFatChain clear), C 28-35, FILL.BIN 38-12289 (NoFatChain set)
exfat s9n   A 18-23, D 36-39, C 28-35, E 40-45
```

exFAT length probes (P5): ValidDataLength (stream offset 8) and DataLength (offset
24) in each entry set as the guest left it:

```
T1 truncate -s 5000 on an empty file   VDL 8813000000000000  DataLength 8813000000000000
T2 100-byte file, truncate -s 4000     VDL a00f000000000000  DataLength a00f000000000000
T3 dd seek=6 count=1                   VDL 000e000000000000  DataLength 000e000000000000
T4 dd seek=8 count=0                   VDL 0010000000000000  DataLength 0010000000000000
```

## ext4 recovery probe (3C)

Measured 2026-10-25 with `recover_ext4_probe.sh` (host-side reader `ext4_recover_probe.py`; library
`recover_guest.sh`, now with an `ext4` arm and an optional guest-clock argument whose default keeps 3B's
time). No `--privileged`, no loop device, no host mount: the host formats the images under `faketime`, the
QEMU TCG guest (`-m 512 -smp 1`) loads `virtio_blk virtio_pci crc32c_generic ext4` through its own `/init`, and
the host READS each finished image with a raw Python reader of its own (own crc32c, checked against
`debugfs`/`e2fsck`). Two kernels, the same workload, run in the container:

```bash
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures     bash tools/fixtures/recover_ext4_probe.sh   # 6.1.0-53
docker build -f tools/fixtures/Dockerfile.recover510 -t minutiae-recover-fixtures-510 tools/fixtures                  # once
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures-510 bash tools/fixtures/recover_ext4_probe.sh   # 5.10.223
```

`Dockerfile.recover510` (FROM the image above) unpacks Debian bullseye's `linux-image-5.10.0-32-amd64` 5.10.223-1
(SHA256 pinned) with `dpkg-deb -x`: files only, nothing installed, no module indexed at build time. The guest
library walks the module dependencies with `modinfo -F depends` when a kernel directory has no `modules.dep`,
and `GUEST_KVER` (set to 5.10.0-32-amd64 by that image) picks the kernel. The security archive's 5.10.262 is not
served by the snapshot mirror, hence the main-archive package. The raw output of both runs is kept by the 3C
ledger (`task-1-probe-output.txt`); the evidence below was derived inside the container runs.

Images: `ext4`: 16 MiB, 1 KiB blocks, `-t ext4 -O metadata_csum,64bit,inline_data,^orphan_file -m 0 -J size=1 -N 4096`
(two groups, 64-byte descriptors); `ext3`: 8 MiB, `-t ext3 -O ^dir_index -m 0 -J size=1 -N 2048`, mounted `-t ext4`.
One guest boot per stage with a clock one hour later each time. `e2fsck -fn` exits 0 after every boot. A boot takes
6-25 s, an image gzips to 150-250 KiB (the `deep` workload is the large part). Stages: s1w writes `e1` (3 blocks),
`e5`/`e5b` (inline data, 40 and 100 bytes), `e8` (sparse: logical blocks 0-1 and 10-11), a 90-entry directory and
`deep` (200 blocks written one block at a time alternating with a pad file, so it is fragmented and has a depth-1
tree); two `dd` passes then fill the volume; s2f is the pre-delete image; s3d unlinks `e1 e5 e5b e8`, `deep`
and two directory entries (the first record of directory block 1 and a middle one). Branches of s3d: `rs`/`rp` create
files at the same clock as the delete boot / one hour later; `sb` writes and unlinks a depth-1 file in ONE boot.

### Facts (E1-E12), per kernel

| Id | Fact | 6.1.0-53 | 5.10.223 |
|---|---|---|---|
| E1 | extent file, after `rm` + clean unmount | `i_size` 0, `i_blocks` 0, `links_count` 0, `dtime` set, `i_generation` unchanged, inode checksum valid; in-inode header kept (magic, max 4) with entries 0, the 48 entry bytes zero; inode bit clear, data bits clear, data bytes unchanged | identical |
| E2 | depth-1 file (48-65 extents, one leaf) | in-inode header entries 0, depth 0, but the old index entry (leaf block number) survives in bytes 12-23 of `i_block`; the leaf block is free and **byte-equal to before**, its tail checksum verifies under (inode, `i_generation`), `i_generation` unchanged | identical |
| E3 | ext3 block-map file (20 blocks, one indirect block) | all 15 `i_block` pointers zero, `i_size` 0; the freed indirect block's bytes and the data are unchanged | identical |
| E4 | directory record, non-first | merged into the predecessor's `rec_len`; **inode, name_len, file_type and name all zeroed** (wiped) | merged; **inode (55), name_len, name KEPT**, the record's own `rec_len` kept |
| E4 | directory record, first of block 1 | `inode` 0, `rec_len` kept, name_len, type and name zeroed | `inode` 0, `rec_len` kept, name_len, type and name KEPT |
| E5 | inline-data file | `i_block` and `system.data` kept, `i_size` kept (links 0, dtime set, inode free) | identical |
| E6/E11 | inode reuse | the next file takes the lowest freed inode number, with the same clock and one hour later; its `i_generation` differs. A journalled ext4 has no recently-deleted check | identical |
| E7 | `dd` to ENOSPC with `-m 0` | does NOT reach zero: 327 blocks (2%) stay free (kernel reserve); `df` shows 0 available. After an `rm` the next file takes blocks only from the freed set | identical |
| E8 | sparse file | two extents (0-1, 10-11), no hole extent | identical |
| E9 | `e2fsck -fn` | 0 after every boot | identical |
| E12 | inode-bitmap checksum (formula of 3C-R18, 64-byte descriptors, hi branch) | verifies for every initialised group of every image; `bg_itable_unused`/flags read; an uninitialised group (`INODE_UNINIT`, mke2fs state) stores 0, not a checksum | identical |

### Same-boot delete (`sb`)

A depth-1 file written and unlinked in the same boot: the in-inode root is cleared as in E2 (the stale index entry
survives), but the leaf blocks at their home location are older versions: two free blocks verify under (inode,
`i_generation`), hold 101-102 entries whose data equals the payload, and do not cover logical blocks 0-199. The
fully committed leaves are only in the journal (about 66 allocated blocks verify under the same key). So after a
same-boot delete the leaf method finds partial or no home leaf, never wrong data.

### Gates (coordinator rulings 3C-C1, 3C-C2)

- `GATE-L: open (demoted: clean-boundary only; same-boot delete leaves no valid home leaf, the method does not fire)`
  Measured: clean boundary 1/1 leaf intact on both kernels. Same-boot: valid but partial leaves (above); the ruling treats
  a leaf that does not give a complete chain as not firing.
- `GATE-K: closed` on both kernels: a kernel `rm` leaves no intact in-inode map (ext4: entries 0 and zeroed entries; ext3: pointers zero).
- `GATE-S: zeroed` on both kernels: `i_size` is 0 (inline-data inodes keep it, and have no map).
- `GATE-U: reuse` on both kernels, same clock and +1 h.
- Dirent route (3C-C1): 6.1 wipes a deleted record; 5.10 keeps inode and name of a merged (non-first) record and the name of a
  first-in-block record (inode zeroed). Kernel-deleted `dirent:` entries therefore exist only on older kernels.

`UnlinkEffects` (Task 2) that reproduce the kernel: ext4 file with extents: `FreeBlocks, FreeInode, ZeroSize, ZeroBlocksCount,
ClearExtentRoot` (for a depth-1 file the kernel additionally leaves the old index entry bytes in `i_block`); ext3 file:
`FreeBlocks, FreeInode, ZeroSize, ZeroBlocksCount, ZeroBlockPointers`.

## FAT recovery fixtures (3B)

`fat_recover.sh` (+ `fat_recover_oracle.py`, library `recover_guest.sh`) builds three FAT volumes that the KERNEL
`vfat` driver writes and deletes inside the QEMU TCG guest (ruling F3: no mtools writes, no `mdel`, no kernel module on
the host, no `--privileged`). Output, in a subdirectory so `fixture_test.go`'s `testdata/*.img.gz` glob and its
old-schema oracle never see it (ruling F15): `internal/filesys/fat/testdata/recover/{fat12,fat16,fat32}-recover.img.gz`
and `.expect.json` (each at most about 150 KiB gzipped, ruling F6). Regenerate image and oracle together (QEMU images are
not byte-reproducible; `generator.image_sha256` binds them, every test checks it first):

```bash
docker build -f tools/fixtures/Dockerfile.recover -t minutiae-recover-fixtures tools/fixtures
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures bash tools/fixtures/gen.sh fat-recover
```

`fat-recover` and `exfat-recover` are in the not-in-`all` list of `gen.sh`; `gen.sh` stops, naming the image to build,
when QEMU or the guest kernel is missing (checked for every target). `exfat-fuse`, installed by `Dockerfile.recover`,
is unused. Self-check: `TestRecoverFixturesHoldWhatTheyClaim` (internal/filesys/fat).

Images (`mkfs.fat -i 1234ABCD -n FIXTURE -s 1` under `faketime`, 512-byte clusters, guest `-t vfat -o utf8`):

| Image | Size | Notes |
|---|---|---|
| `fat12-recover` | 1440 KiB | |
| `fat16-recover` | 8192 KiB | |
| `fat32-recover` | 33040 KiB, `-f 1` | the minimum for a 512-byte-cluster FAT32 (65536 clusters) with ONE FAT copy: the FAT of a full volume is nearly incompressible, and anything larger exceeds the 150 KiB budget |

### How the scenarios are made (placement is never trusted: rulings F19, F22)

Probe facts P2 and P6 (above) give the allocator model: next-fit with wrap inside one mount, the lowest free cluster
at or above the first data cluster after a fresh mount, and a free set that is EXACTLY the freed files' clusters on a
full volume. The script relies only on this: every scenario family has its own directory (deleting a target frees only
that family's clusters and a new file cannot take its directory slot); the volume is FULL (`fill.bin` written until
ENOSPC) before every hole-consuming or reuse step; writes go only to writer directories made in boot 1; the writing
phase W precedes the deleting phase D (only `rm`), so the final free set is the union of the deleted files' clusters
whatever order the allocator chose. Four guest boots, each a fresh mount on the previous boot's image:

1. populate: every directory first, then the family files (the volume is not full);
2. `fill.bin` until ENOSPC, then the hole steps: `rm a.bin c.bin` and write the 6-cluster `f.bin` (the only free
   clusters are a's and c's, so `f.bin` is fragmented around `b.bin` / `D.BIN`) in `frag-live` and `frag-dead`;
3. phase W, one family at a time, each ending with the volume full again (the "ascending" row of F22: the writes take
   the freed clusters in ascending order);
4. phase D: `rm` only.

The host reads the image after boots 1, 2 and 3 (`fat_recover_oracle.py snap`: the true chain of every live file,
needed for files deleted later; the volume must be full after boot 2 and have exactly the lfn file's 3 clusters free
after boot 3) and after boot 4 (`final`). Four boots instead of the plan's two because the true chain of a file the
guest deletes before the image is read cannot be known otherwise (`c.bin` of the frag families, the files written in
phase W).

| Family (directory) | Steps | Final state |
|---|---|---|
| `contiguous` | `target.bin` (5 clusters), `rm` in D | intact on disk: contiguous-equal |
| `zero-size` | `target.dat` (0 bytes), `rm` in D | skip `empty` |
| `reuse-all` | `rm target.bin` (6) in W, then `/reuse-all-w/took.bin` (6) | every cluster live: skip `no-free-bytes` |
| `reuse-head` | `rm target.bin` (6), `/reuse-head-w/took.bin` (2) then `rest.bin` (4) | head and rest live: skip `no-free-bytes` |
| `cut-l` | `rm target.bin` (6), `/cut-l-w/filler.bin` (4, listed overwriter, `rm` in D) then `tail.bin` (2, live) | target cut after 4 clusters, overlapping the listed `filler.bin` (confidence 20; filler 30) |
| `cut-h` | `rm target.bin` (6), `/cut-h-hid/filler.bin` (4) then `/cut-h-w/tail.bin` (2, live), `rm -r /cut-h-hid` in D | target cut after 4 clusters holding the hidden overwriter's bytes (not equal to the source, no listed overlap) |
| `frag-live` | `a.bin` (2), `b.bin` (3, stays), `c.bin` (4); `rm a c`; `f.bin` (6) takes both holes; `rm f.bin` in D | `f.bin` is fragmented around the live `b.bin`: cut after its first fragment |
| `frag-dead` | `a.bin` (2), `D.BIN` (3, an upper-case 8.3 name: no long-name entries, so its deleted entry is short-only, F104), `c.bin` (4); `rm a c`; `f.bin` (6); `rm D.BIN f.bin` in D | `f.bin`'s contiguous range is all free but holds `D.BIN`'s bytes: complete, not equal to the source |
| `lfn` | the ONLY entry `a-long-deleted-name-for-slot-reuse.bin` (3 clusters, 3 long-name entries); `rm`, then create the empty `NEW.TXT` | `NEW.TXT` takes the first slot (the first on-disk long-name entry, the end of the name): `lfn-tail-lost` |
| `gone` | `gone/inner.bin` (2), `rm -r /gone` in D | the directory is a deleted `not-a-file`; `inner.bin` is under a deleted directory (`listed: false`) |

Helpers of a scenario that are deleted entries too (the `c.bin` hole, `D.BIN`, the writers' `filler.bin`, the hidden
`cut-h-hid` directory) carry the family `<family>-aux`, so the self-check's per-family assertions (for example "every
`frag-*` entry has two fragments") apply to the scenario's own file. The slot of a hole's `a.bin` is taken by `f.bin`
(the same slot size), so only `c.bin` remains as a deleted entry there; the oracle states what the image holds either way.

### The oracle (`fat_recover_oracle.py`, never Minutiae)

An independent Python reader of the finished image (BPB, FAT12/16/32, directories, long names) cross-checked against
`mshowfat` (every live chain), `fsck.fat -v` (geometry, clusters in use) and the source tree the guest was fed (every
live file's bytes). From the image alone it derives, per deleted short entry (in every live directory, plus the first
cluster of a deleted directory): `range` = the first cluster for ceil(size/512) clusters; `captured` = the leading part
of `range` whose clusters are free (no live chain holds them; the count equals the FAT's zero entries and `fsck.fat -v`);
`cut`; `outcome` (skip `not-a-file`, `empty`, `no-free-bytes`, or recover with method `fat-contiguous`);
`equal_source` (the final bytes of `captured` equal the source, uncut only); `overlaps` (other LISTED entries whose
captured ranges intersect); `confidence` = min(55, 20 if cut, 30 if overlaps); `name_state` (`lfn-intact` when the
deleted long-name entries, checksummed against the short name with its first byte recovered, spell the source name,
`lfn-tail-lost` when they spell a proper prefix, `short-only` without any); `true_chain` from the snapshot that saw the
file live. A deleted entry is tied to its source file by directory, kind and size (and long-name text), and the script
fails when that is not unique. The generator exits 1 with `family <name> missing: ...; re-rule, do not edit the ops`
when a required outcome family (`contiguous-equal`, `empty`, `cut-prefix`, `skip-no-free-bytes`, `not-equal-complete`,
`overlap`, `lfn-tail-lost`, `short-only`) occurs in none of the three images, and when a scenario family or the shape of the
contiguous / fragmented files is missing from one. No test compares timestamps from these images.

NOT produced by a real driver (builder tests only): cross-linked chains, bad or reserved clusters inside a range, orphan
LFN sets, a first cluster outside the volume, a size larger than the volume.

## exFAT recovery fixture (3B)

`exfat_recover.sh` (+ `exfat_recover_oracle.py`, library `recover_guest.sh`) builds one exFAT volume that the KERNEL
`exfat` driver writes and deletes inside the QEMU TCG guest (ruling F3: no `exfat-fuse`, no loop device, no
`--privileged`, no kernel module on the host). Output, in a subdirectory (ruling F15):
`internal/filesys/exfat/testdata/recover/exfat-recover.img.gz` (130494 bytes) and `.expect.json`. Regenerate image and
oracle together (QEMU images are not byte-reproducible; `generator.image_sha256` binds them):

```bash
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures bash tools/fixtures/gen.sh exfat-recover
```

The script exits 1 when it wrote no image (ruling F102), so `gen.sh exfat-recover` never reports success for nothing.
Self-check: `TestExfatRecoverFixturesHoldWhatTheyClaim` (internal/filesys/exfat). `exfat-fuse`, installed by
`Dockerfile.recover`, is unused.

The image is 8 MiB, `mkfs.exfat -L FIXTURE -c 4096` under `faketime` (1536 clusters of 4096 bytes), guest `-t exfat`. The
method is that of "FAT recovery fixtures (3B)" (rulings F19, F22): one directory per family, the volume FULL (`fill.bin`
until ENOSPC) before every reuse step, writer directories made first, phase W before phase D (only `rm`), four fresh-mount
guest boots with host snapshots after boots 1-3 for the true chains. Sizes are `k*4096-7` bytes.

| Family (directory) | Steps | Final state |
|---|---|---|
| `contiguous` | `target.bin` (5 clusters), `rm` in D | the kernel keeps `NoFatChain` for it: `exfat-nofatchain`, equal to the source, 75 |
| `zero-size` | `target.dat` (0 bytes), `rm` in D | skip `empty` |
| `reuse-head` | `rm target.bin` (6), `/reuse-head-w/took.bin` (2) then `rest.bin` (4) | every cluster live: skip `no-free-bytes` |
| `cut-h` | `rm target.bin` (6), `/cut-h-hid/filler.bin` (4) then `/cut-h-w/tail.bin` (2, live), `rm -r /cut-h-hid` in D | target cut after 4 clusters holding the hidden overwriter's bytes (20) |
| `chained` | `a.bin` (2), `b.bin` (3, stays), `c.bin` (4); `rm a c`; `f.bin` (6) takes both holes, so it is fragmented and gets a FAT chain; `rm f.bin` in D | `f.bin`: `no_fat_chain` false, `fat_residue` `chain-kept` (probe fact P3: the kernel keeps the FAT entries), `exfat-fatchain` 65 (30 with the overlap); the hole's `c.bin` is `NoFatChain`, complete and not equal to the source |
| `gone` | `gone/inner.bin` (2), `rm -r /gone` in D | a deleted directory (`not-a-file`); `inner.bin` is under it (`listed: false`) |

`valid-data-length` is builder-only: probe fact P5 (`ValidDataLength` below `DataLength` cannot be reached with the guest's
tools), so the oracle exits 1 if any entry has them differ. Helper entries carry the family `<family>-aux` (as in the FAT
fixtures). The oracle is an independent Python parse of the finished image (boot sector, FAT, allocation bitmap, entry
sets), cross-checked against the allocation bitmap (its zero bits equal the clusters no live chain holds), `dump.exfat`
(cluster size, total clusters, `Free Clusters`), and the source tree (every live file's bytes). The pinned `dump.exfat`
(exfatprogs 1.2.0) has no per-file option, so `no_fat_chain` is cross-checked against the FAT instead: a `NoFatChain` file's
FAT entries are zero, a chained file's are all written (and the flag must not change between the snapshot that saw the file
live and its deleted entry). The flag is read from the Stream entry (bit 1 of its flags), independently of the FAT; the FAT check runs over the file's own run at SNAPSHOT time only (not on the final image) and fails the generator closed on a mismatch, so a NoFatChain file that sits on clusters holding stale FAT entries of an earlier chained file stops the run instead of being guessed past. `exfat_chains.py` (the exFAT listing fixture) needs `dump.exfat -c -d <path>`, which exfatprogs 1.2.0 (this recover image) lacks: it belongs to the default `minutiae-fixtures` image, not to `minutiae-recover-fixtures`. Per deleted file the oracle adds `no_fat_chain`, `data_length`, `valid_data_length` and
`fat_residue` (`not-chained`, `chain-kept` or `chain-cleared`, read from the FINAL FAT along the true chain); `expect.method`
is `exfat-nofatchain` (75) when `no_fat_chain`, `exfat-fatchain` (65) when the chain is kept, else `exfat-contiguous` (55),
with the caps 20 (cut) and 30 (overlap). The generator exits 1 naming a missing family (`nofatchain-equal`, `empty`,
`chained`, `skip-no-free-bytes`, `cut-prefix`, `not-equal-complete`), and exits 1 with "re-rule F1" if the chained file's
FAT chain is not kept. The FAT-fixture-only fields `name_state` do not apply (exFAT names are always whole entries).

## ext4 recovery fixtures (3C)

`ext4_recover.sh` (+ `ext4_recover_oracle.py`; libraries `recover_guest.sh`, `lib.sh` and the raw reader `ext4_recover_probe.py`)
builds four ext images that the KERNEL ext4 driver writes and deletes inside the QEMU TCG guest (no `--privileged`, no loop
device, no host mount, no kernel module on the host: the host formats under `faketime`, runs `debugfs -w rm` for the
`intact-debugfs-*` targets and READS finished images). Output, in a subdirectory so the globs and the schema of
`TestExt4MatchesOracle` never see them: `internal/filesys/ext4/testdata/recover/{ext4-recover,ext3-recover,ext4-recover-sameboot,ext4-recover-wiped}.img.gz`
and `.expect.json`. QEMU images are not byte-reproducible: image and oracle are regenerated together and every test checks
`generator.image_sha256` first. The positive images need BOTH guest kernels, which is the `minutiae-recover-fixtures-510` image
(the 5.10.223 kernel that Task 1 added next to the 6.1 one, see "ext4 recovery probe (3C)"); `gen.sh` stops, naming the images
to build, when QEMU or either kernel is missing:

```bash
docker build -f tools/fixtures/Dockerfile.recover -t minutiae-recover-fixtures tools/fixtures
docker build -f tools/fixtures/Dockerfile.recover510 -t minutiae-recover-fixtures-510 tools/fixtures
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures-510 bash tools/fixtures/gen.sh ext4-recover
```

Both Docker images, `minutiae-recover-fixtures` and `minutiae-recover-fixtures-510`, are kept after the plan is done, for
regeneration (the kernels and QEMU in them are pinned by snapshot and sha256); do not remove them. A regeneration may need
re-tuning of the scenario ops and fails closed when a family does not occur. See `docs/limitations.md` ("ext4 recovery
fixtures") for what the real images do not cover. A run takes about 6 minutes (a boot is 7-60 s) and needs about 300 MB in the container's own `/tmp`. `FIXTURE_KEEP_DIR=<dir>` (a
debugging aid, never set by `gen.sh`) copies the stage images and the guest logs there. `ext4-recover` is in the not-in-`all`
list of `gen.sh`. Self-checks: `TestExt4RecoverFixturesHoldWhatTheyClaim` and `TestExt4RecoverWipedImageListsNothing`
(internal/filesys/ext4).

| Image | Kernel | Format (`faketime`, fixed UUID and hash seed) | Raw | Gzipped | SHA-256 of the raw image |
|---|---|---|---|---|---|
| `ext4-recover` | 5.10.223 | `-t ext4 -b 1024 -O metadata_csum,64bit,inline_data,^orphan_file -m 0 -J size=1 -N 16384` | 16 MiB | 257855 | `d2a9d5e3c35b8dc1594d4fa6e3f12e20961bff5941b31cf7ba7f319f70f92825` |
| `ext3-recover` | 5.10.223 | `-t ext3 -b 1024 -O ^dir_index,^orphan_file -m 0 -J size=1 -N 8192`, mounted by the ext4 driver | 8 MiB | 123184 | `f21950efcef4f5e77057e9b7f5347683c82ea2fff7fea6a8ef32b103efeb635c` |
| `ext4-recover-sameboot` | 5.10.223 | as `ext4-recover` with `-N 256` | 4 MiB | 245007 | `ae8d8c4cdbf456ac278f9c3523006451bed53af0d162d602c2d590e54411e030` |
| `ext4-recover-wiped` | 6.1.0-53 | as `ext4-recover` with `-N 256` | 4 MiB | 11148 | `0ce519d021db1c08229f6d2e017aab05e1dde10c2d852415a8d2116e948de6b0` |

(The values above are those of the committed images; a regeneration changes them, and then also the oracle.) Each image is at
most 400 KiB gzipped; the payload (pseudo-random `pattern` bytes) is about 190 KiB in `ext4-recover` and 200 KiB in
`ext4-recover-sameboot`; every fill and pad block is zero.

### Kernels (ruling 3C-C1)

The 6.1 driver WIPES a deleted directory record (inode, name, type), the 5.10 driver keeps the inode number and the name of a
merged record (and the name of a first-in-block record, whose inode it zeroes). Positive fixtures therefore come from 5.10;
`ext4-recover-wiped` is the negative control: the files `wa.bin` and `wb.bin` are removed by 6.1, their names are nowhere in
their directory, and the reader lists nothing (`deleted_entry_count` 0, `wiped` lists the two files with `name_in_directory:
false` and `inode_free: true`). Probe gates (all measured, `generator.gates`): `L` open (a freed leaf of a depth-1 file keeps its
extents at the clean boundary), `K` closed (a kernel `rm` clears the in-inode map), `S` zeroed (`i_size` is 0), `U` reuse (the
next file takes the lowest freed inode number).

### How the scenarios are made (placement is never trusted: rulings 3C-R13, F19, F22)

- **Checkerboard (3C-R30).** One zero file takes most of the volume, then 15 pairs of directories `pad/a/gNN/dNNN` (kept) and
  `pad/b/gNN/dNNN` (removed) with 20 one-block zero files each are created alternately (`tar`, in one boot), a second zero file
  takes every remaining free block, and `pad/b` is removed: every free block is then a hole of one block, and a file written
  afterwards is fragmented with one extent per block (a depth-1 tree; 96 blocks give two leaves). The ordinary allocator
  prefers the longest free run, then the lowest block, which the rest relies on. In `ext3-recover` an 8-block spacer file is
  removed with `pad/b`: the four tail blocks of the reuse target are written in one request and take four of its blocks, so
  they are the longest free run when the reuser comes.
- **No reserve.** The kernel keeps 2% of a volume out of reach of ordinary writes. Every boot that fills or reuses space first
  writes 0 to `/sys/fs/ext4/vda/reserved_clusters`, so a full volume has NO free block (the generator checks it with
  `dumpe2fs`), and after an `rm` the free set is exactly the removed file's blocks.
- **Donors.** A reuser would take the lowest freed inode number, which is the target's own. A "donor" (an empty file created
  earlier, so with a lower number) is removed first and the reuser takes the donor's number. The `inode-reused` step instead
  lets an empty file take the freed number of the target on purpose. Directories get a 200-character first entry so that none
  is an inline directory (an inline directory zeroes the inode of its first record).
- **Phases.** `ext4-recover`: 1 layout and checkerboard, 2 the deep files, 3 fill to ENOSPC, 4-7 one reuse step each (tail,
  head, leaf, inode), 8 the kernel `rm` of the remaining targets, then the host `debugfs rm` of the `intact-debugfs-*` targets.
  `ext3-recover`: layout and checkerboard, the reuse target (logical blocks 12-15 first, so its indirect block and tail get the
  lowest blocks), fill, host `debugfs rm` of the reuse target (on the full volume), the reuse boot, the kernel `rm`, then host
  `debugfs rm`. Every guest boot passes a clock of the base time (2023-11-14 22:13:20) plus N hours; `e2fsck -fn` exits 0 after
  every boot and the finished image is read after each.

| Family (image) | Steps | Outcome the oracle derives |
|---|---|---|
| `small-kernel` (ext4) | 3-block file, kernel `rm` | skip `no-map` (the kernel cleared the map; no leaf at depth 0) |
| `zero-size` (ext4) | empty file, kernel `rm` | skip `no-map` |
| `inline` (ext4) | 40-byte inline-data file, kernel `rm` | skip `unsupported` |
| `hardlink` (ext4) | `ln`, then `rm` of the first name | skip `reused` (the inode is still allocated) |
| `inode-reused` (ext4) | a 60-byte inline file, `rm`, then an empty file takes its inode number | skip `reused` |
| `deep-kernel` (ext4) | 96 one-block extents (2 leaves), written in an earlier boot than the kernel `rm` | `ext4-extent-leaf`, 20 (file end unknown), `kernel_state.leaf_intact` true, equal_source `prefix-of-artifact` |
| `sparse-kernel` (ext4) | 9 data blocks at even logical blocks | `ext4-extent-leaf` stopped at `hole@1`, 20, `artifact-is-prefix` |
| `deep-reuse-tail` (ext4) | 16 blocks, tail half written first; `rm`, a 3-block reuser takes the lowest holes | leaf, cut after 8 blocks, 20, `artifact-is-prefix` |
| `deep-reuse-head` (ext4) | 16 blocks; `rm`, a 2-block reuser takes the head, and is itself removed by the kernel afterwards | leaf, complete but not equal to the source (`no`), 20 |
| `leaf-reused` (ext4) | 16 blocks; `rm`, a 9-block reuser takes the leaf block | skip `no-map` (the only leaf is gone) |
| `intact-debugfs-small` / `intact-debugfs-deep` (ext4) | `debugfs rm` (map, size and tree intact; 12 extents, one leaf) | `ext-inode-intact`, 80, `full` |
| `deep-same-boot` (`ext4-recover-sameboot`) | 200 blocks interleaved with a pad file, written and removed in ONE boot | `ext4-extent-leaf`, 20, a correct prefix (see below) |
| `blockmap-kernel-direct` / `-indirect` (ext3) | 5-block and 20-block files, kernel `rm` | skip `no-map` (all 15 pointers zeroed) |
| `intact-debugfs-indirect` (ext3) | 20-block file with an indirect block, `debugfs rm` | `ext-inode-intact`, 80, `full` |
| `intact-debugfs-reused` (ext3) | 16-block file, `debugfs rm` on the full volume, a 1-block reuser takes the longest free run (its four tail blocks) | `ext-inode-intact`, cut after 12 blocks, 20, `artifact-is-prefix` |
| `first-record` (ext3) | first record of block 1 of a 90-entry directory, kernel `rm` | skip `undecided` (the kernel zeroed the inode number; `inode=unknown`), the batch exits 1 |

Helper entries are deleted entries too and carry the family `<name>-aux`: `deep-reuse-head-aux` (the removed reuser),
`inode-donor-aux` (the donors: `reused` when a reuser took the number, else `no-map`) and `pad-aux` (the removed `pad/b`
directory: `not-a-file`, or `reused` when a later file took its inode number). The same-boot file is the case of ruling 3C-C2
(amended): the journal revokes the last version of a freed leaf, so after a delete in the same boot the home block may hold an
older version. In the committed image the home leaves are the complete chain (200 blocks), so the result is a correct prefix
capped at 20 (`file-end-unknown`); the probe's 16 MiB run kept only partial older versions. The self-check accepts either, and
refuses a mis-assembled map. The generator exits 1 with "family ... did not realise its scenario; re-rule, do not edit the ops"
when a required family does not occur or does not end as in the table, and when a `equal_source` kind occurs in no image.

### The oracle (`ext4_recover_oracle.py`, never Minutiae)

An independent Python reader of the finished image (superblock, group descriptors, bitmaps with a CRC32C of its own,
inodes, extent trees, block maps, directory blocks) cross-checked with `debugfs stat` (the true maps) and `dumpe2fs` (the free
blocks), the stage image of every boot, and the source files the guest was fed. It scans every live directory for deleted
records by the slack-scan rule, derives for each the stale inode (inode bitmap, link count, dtime, file type), the stale map
(with the free-map-block and hole rules) and the extent leaves of the free blocks bound to the inode by the metadata
checksum, and from the facts the planner's cut, confidence and overlap caps. The rules are re-implemented from the spec in
another language, not read from Minutiae. The TRUE map of a file is read from the last stage image in which it was live (by
path or alias); the same-boot file has none, so its true blocks are found by the content of its source blocks
(`true_basis: content-scan`). Fields beyond the plan's schema: `incomplete` (the artifact is flagged incomplete; it differs
from `cut` for a file whose end is unknown or whose map ends early), `candidates` (every candidate the reader offers, with
`blocks`, `size`, `stop` and `assumptions`), `candidate_methods`, `totals` (`recovered`, `skipped_by` as the recover command counts it,
`undecided`), `unlisted_count` (deleted entries the generator did not delete; 0), `true_basis`, and `wiped`. Block runs are
`[first block, count]`; `reader_blocks` and `reader_stop` are those of the first candidate, before the free-space cut.
`deleted_entry_count` counts every deleted record the reader walks (17 in `ext4-recover`, 7 in `ext3-recover`, 1 in
`ext4-recover-sameboot`, 0 in `ext4-recover-wiped`).

Regeneration depends on the kernel's block allocator placement and may need re-tuning of the ops; the generator fails closed
(exit 1) when a required family does not occur, so a regenerated image can never silently lose a scenario.

NOT produced by a real kernel (builder tests only): an unclean image (`needs_recovery`), a damaged or hostile stale map,
cross-linked or out-of-range map blocks, a leaf index that overflows, two deleted names of one inode other than the hard link,
a block-map file with a double-indirect block, encrypted inodes, and an inline directory.

## ext4 journal probe (3G)

`recover_ext4_journal_probe.sh` (run in `minutiae-recover-fixtures-510`; no image was built for it) boots the QEMU guest on both
kernels (Debian `5.10.0-32-amd64` = 5.10.223 and `6.1.0-53-amd64`; `ext4.ko` and `jbd2.ko` are loaded only by the guest's own
`/init`) and decodes the finished images on the host with `ext4_journal_oracle.py probe`, an independent jbd2 decoder with its own
crc32c (independent code, not an independent specification: the layout is the kernel header's, from memory). Wherever the decoder and
a tool report the same field they are compared, and a difference exits 1: 276 comparisons, 0 differences (live scan against
`debugfs logdump -a` event by event; the stale view against `logdump -O -a`; the journal superblock against `dumpe2fs -h`; the journal
inode and every file inode, with its map and tree/indirect blocks, against `debugfs stat`). Raw output:
`ext4-journal-probe/probe.txt` (run 2026-10-31, `JSIZE=1`, e2fsprogs 1.47.0, QEMU 7.2.22). It is not byte-reproducible: the kernels
stamp times and the placement depends on the allocator.

Stages per kernel, one guest boot each, the guest clock one hour later each time:

- `ext4-p1`: `live`, 24 interleaved blocks of `deep` and `pad` (so `deep` has a depth-1 tree), `small`, three fillers; clean unmount.
- `ext4-p2`: rm `small` and `deep`; clean unmount.
- `ext4-p3`: 24 interleaved blocks of `same` and `spad`, then rm `same` in the same boot; clean unmount.
- `ext4-p4`: write `x`, sync, rm `x`, sync, write `y` with fsync, append to `live` with fsync, an unsynced `z`; then
  `GUEST_HALT=crash` (`GUEST-CRASH`, `echo b > /proc/sysrq-trigger`; QEMU exits under `-no-reboot`).
- `ext4-p5`: a normal mount of a COPY of `ext4-p4`, which makes the kernel replay. `ext4-p4` is not changed (sha256 equal before and after).
- `ext3-p1`, `ext3-p2`: a block-mapped file `bm`, mounted by the ext4 driver.

Format: ext4 16 MiB `-t ext4 -b 1024 -O metadata_csum,64bit,^orphan_file -m 0 -J size=1 -N 4096`; ext3 8 MiB
`-t ext3 -b 1024 -O ^dir_index,^orphan_file -m 0 -J size=1 -N 2048`. Both under `faketime`, with a fixed UUID and hash seed.

### Gates (2026-10-31)

| Gate | Result | Branch it picks |
|---|---|---|
| J1 (STOP) | HOLDS on both kernels. The decoder's live scan of `ext4-p4` equals `logdump -a` (31 events: 4 committed transactions, seq 63-66, 23 tags, end block 32). The journal superblock verifies (type 4, `s_blocksize` 1024, `s_maxlen` 1024, `s_first` 1, checksum type 4). Tag size 16. Every checksum the journal records verifies: 139 descriptor tails, 146 commit blocks (ext4), 715 tags, and the revoke tails. The ext3 journal has no checksums, so its blocks are unverified and counted as such | the 3G-R2 to R4 layout stands |
| J2 (STOP) | HOLDS on both kernels. After p1 and p2, a committed live-state copy in a STALE fragment of `ext4-p2` has the deleted inode's `i_generation`, the pre-delete `i_block` bytes (so the map) and the pre-delete size: `small` (2 copies, newest seq 28, journal block 184, tag checksum verified), `deep` (25 copies, depth-1 root) and, on ext3, `bm` (3 copies, newest seq 6, journal block 38, `unverified`: no checksums) | the journal-inode source has copies to find |
| J3 | yes. `logdump -O` exists in 1.47.0, exits 0 and lists stale transactions (it prints `Found sequence S (not E) at block B: end of journal` and goes on). The decoder's view from journal block 1 equals it on 5 images per kernel | a stale cross-check goes in Task 14 |
| J4 (STOP) | HOLDS on both kernels. After the no-sync reboot `needs_recovery` is set, `s_start` is 1, `s_sequence` 63, and 4 committed transactions are live. The fsynced `y` (2048 bytes) and the appended `live` (1600 bytes) are in committed live transactions. The replay of the copy lists `y` and `live` with the payload sha256, and neither `x` nor `z`; dmesg says `recovery complete`. `e2fsck -fn` on `ext4-p4` exits 4 | the crash route works as 3G-R20 says |
| J5 | yes on both kernels. Read straight from the disk (`O_DIRECT`) in the guest, `s_start` is 1 after the first sync and unchanged after the second, while the home inode-table slot of `x` is created after the first sync and deleted (links 0, dtime set) after the second | family `crash-live-copy` is possible |
| J6 | yes on both kernels. The delete transaction of depth-1 `deep` holds a revoke record for its one leaf block (5.10: 9355, 6.1: 9346), and on ext3 for the single-indirect block of `bm` (1592, 1591) | a revoked map-block copy is the state before the delete |
| J7 | NO (builder-only). On 6.1 the same-boot `same` file has a depth-1 tree and the journal copies give its full map (24 blocks, equal to the blocks found by content; the newest copy of its leaf is itself revoked). On 5.10 it was NOT reproduced after p2: the file stayed at depth 0 (extents in the inode), so there is no leaf to find. That is workload-dependent and allocator-dependent, not a proof that 5.10 cannot do it: `same` was written in p3, after p2 had freed blocks, while the depth-1 `deep` was written on a fresh image | `jsameboot` stays builder-only |
| J8 | yes on both kernels. The ext3 journal has features `(none)` (`journal_incompat_revoke` once a revoke was written), no 64-bit, no checksums, 8-byte tags; the decoder with 8-byte tags equals `logdump -O` | ext3: 8-byte tags, no checksums |
| J9 | `-J size=1` (1024 blocks, the mke2fs minimum) keeps the copies. p1 writes 29 transactions in 204 log blocks, p2 1 in 10, p3 25 in 177, p4 4 in 31. The log restarts at `s_first` (journal block 1) at every mount, so each boot overwrites the head of the previous one and the older tail survives. The p1 live-state copies of `small` survive p2 (2) and p3 (1); those of `bm` survive ext3 p2 (3) | `-J size=1` |
| J10 | identical: the same features, tag size, checksum type, flag values and block types over all stages; only the data differs (a kernel's images hold more or fewer revoke blocks) | one decoder for both kernels |
| J11 | clean: no `fast_commit` (neither the file system feature nor the journal's) and no `async_commit` | no fast-commit path in the fixtures |

### Facts (both kernels agree unless one is named)

| Fact | Value | Command (inside `recover_ext4_journal_probe.sh`) | Date |
|---|---|---|---|
| Journal of a fresh `mke2fs` | features `(none)`, sequence 1, start 0, 1024 blocks, journal inode 8 with a backup in the superblock | `dumpe2fs -h` of the formatted image | 2026-10-31 |
| Journal features after the first mount of the ext4 image | incompat `0x12` (`journal_64bit` + `journal_checksum_v3`); `journal_incompat_revoke` (0x1) is added only when the first revoke record is written (`ext4-p2`: `0x13`) | `FACT J1.jsuper`, checked with `dumpe2fs -h` | 2026-10-31 |
| Journal features of the ext3 image | `(none)`, then `journal_incompat_revoke` after the first revoke; never 64-bit or checksum | the same | 2026-10-31 |
| Header block layout | big-endian; magic `0xC03B3998`; type 1 descriptor, 2 commit, 4 superblock v2, 5 revoke | decoder against `logdump -a` | 2026-10-31 |
| Tag layout | 16 bytes with checksum v3 (`blocknr`, `flags` (low 16 bits at offset 6), `blocknr_high`, `checksum`); 8 bytes on ext3. The decoder walks `SAME_UUID`, `LAST_TAG` and the 16-byte UUID rule and matches `logdump` on every tag | the same | 2026-10-31 |
| Checksums | the seed is crc32c(`~0`, journal UUID). The superblock, the descriptor tail, the revoke tail, the commit block (`h_chksum[0]` at offset 0x10) and the tag (`crc32c(crc32c(seed, be32(seq)), block as logged)`, all 32 bits with v3) all verify wherever the journal records them: 139 descriptor tails, 146 commit blocks, 715 tags (both kernels) and the revoke tails (1 on 5.10, 4 on 6.1). The ext3 journal records no checksums, so its 9 descriptors, 10 commits, 1 revoke block and the tags of the unverified copies (57 in all) are counted as unchecked, never as verified | the decoder, `FACT J1.checksums` | 2026-10-31 |
| Where a mount starts logging | at `s_first` (journal block 1), every time, also after a clean unmount | `FACT J9.stage` (`new_first_jblk=1`) | 2026-10-31 |
| Clean unmount | `s_start` 0, `s_sequence` the next transaction id; everything still in the log is a stale fragment | `FACT J1.jsuper` | 2026-10-31 |
| Crash image `ext4-p4` | `needs_recovery`, `s_start` 1, `s_sequence` 63, 4 committed live transactions, then `end-of-log@32` | `FACT J4.state` | 2026-10-31 |
| Inode reuse in one boot | `y` took the inode number freed by `x` (13). The live region holds both incarnations, told apart by `i_generation`: `x` (seq 63 created, seq 64 deleted) has generation 3454102274 on 5.10 (2650133438 on 6.1), `y` (seq 65) has 1556851764 (1032942188 on 6.1). The generations are random per run | `FACT J4.copies` | 2026-10-31 |
| As-found view of the crash image | `debugfs` already sees `y` in the home inode table | `FACT J4.as-found` | 2026-10-31 |
| Replay of a copy | `EXT4-fs (vda): recovery complete`; `ext4-p4` unchanged | `FACT J4.dmesg`, `FACT P4.sha256` | 2026-10-31 |
| `e2fsck -fn` | exit 0 on every clean image on both kernels; exit 4 on the crash image | `FACT E2FSCK` | 2026-10-31 |
| Deleted inode on disk | links 0, dtime set, size 0, `i_generation` kept; `i_block` is all zero on ext3 and NOT all zero on ext4 (not decoded further here) | `FACT J2.on-disk` | 2026-10-31 |
| Inode-table copy | the 256-byte slot at `((ino-1) mod ipg) * 256` of the logged block; the inode checksum verifies | `FACT J2.result` | 2026-10-31 |

Not exercised by this probe, so still "from memory" and builder-tested only: the `ESCAPE` flag (it never occurred), a second descriptor
block in one transaction, the PASS_SCAN rule at a bad checksum, the revoke rule across fragments, `csum_v2` (its tag size has 2 padding
bytes in the kernel header, which 3G-R4 does not mention), the wrap of the log, the fast-commit area and async commit. The crash route
(`GUEST_HALT=crash`) is independent of 3H's monitor-quit mode.

## ext4 journal fixtures (3G)

`ext4_journal.sh` (+ `ext4_journal_oracle.py oracle`; libraries `recover_guest.sh`, `lib.sh`, `ext4_lib.sh` and the 3C oracle
`ext4_recover_oracle.py` with its raw reader `ext4_recover_probe.py`) builds three images whose jbd2 journal was written by the
KERNEL ext4 driver (Debian `5.10.0-32-amd64` = 5.10.223) inside the QEMU TCG guest: no `--privileged`, no loop device, no host
mount, no kernel module on the host (the guest's own `/init` loads `ext4.ko` and `jbd2.ko`; the host formats under `faketime` and
READS finished images with `debugfs`, `dumpe2fs`, `e2fsck` and the oracle). Output, in a subdirectory so the globs of
`TestExt4MatchesOracle` never see them: `internal/filesys/ext4/testdata/journal/{ext4-journal-clean,ext4-journal-crash,ext3-journal-clean}.img.gz`
and `.expect.json`. QEMU images are not byte-reproducible: image and oracle are regenerated together and every test checks
`generator.image_sha256` first. Run it in the existing `minutiae-recover-fixtures-510` image (no image was built for this task;
the 5.10 kernel is the only one the script needs); `ext4-journal` is in the not-in-`all` list of `gen.sh`, which stops, naming the
images to build, when QEMU or a guest kernel is missing (the script itself needs the 5.10 one):

```bash
docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures-510 bash tools/fixtures/gen.sh ext4-journal
```

A run takes about 7 minutes (a boot is 6-17 s; the oracle needs about 100 MB) and `FIXTURE_KEEP_DIR=<dir>` (a debugging aid,
never set by `gen.sh`) copies the stage images, the guest logs, the manifests and the payload there. A regeneration may need
re-tuning of the ops and FAILS CLOSED: the generator exits 1 with `family <name> did not realise its scenario; re-rule, do not edit
the ops` when a family is missing or misshaped (for example `jsmall` with no stale copy, or `crash-live-copy` with `s_start` moved).
Self-checks (`internal/filesys/ext4/journal_fixture_test.go`, no journal reader involved): `TestExt4JournalFixturesHoldWhatTheyClaim`
(the image sha256, the 400 KiB budget, the journal superblock, every transaction's header, tags, revokes, commit block and every
checksum recomputed from the bytes with a crc32c of its own, the captured bytes of every recovery the oracle derives, every family,
every `equal_source` kind) and `TestExt4JournalFixturesLiveFilesMatchSource` (the live reader opens the as-found files with their
source hashes). The reader, examine and command tests that hold the journal reader to the oracle are listed in [../../docs/testing.md](../../docs/testing.md); how the system works is in [../../docs/systems/ext4-journal.md](../../docs/systems/ext4-journal.md).

| Image | Format (`faketime`, fixed UUID and hash seed) | Raw | Gzipped | SHA-256 of the raw image |
|---|---|---|---|---|
| `ext4-journal-clean` | `-t ext4 -b 1024 -O metadata_csum,64bit,inline_data,^orphan_file -m 0 -J size=1 -N 4096`; clean unmount after every boot | 16 MiB | 130099 | `576662d1789ea28d4f0a7a2e9fe0e56bc59f4ed850c003df7ee4215c4de84b05` |
| `ext4-journal-crash` | the same; the last boot ends with `GUEST_HALT=crash` | 16 MiB | 46008 | `e63d036cf81b087ac7fed31f7b968a4e607833fdfffc968013c2ffbf61482438` |
| `ext3-journal-clean` | `-t ext3 -b 1024 -O ^dir_index,^orphan_file -m 0 -J size=1 -N 2048`, mounted by the ext4 driver | 8 MiB | 40856 | `561b1062899ac9e9e11117ab0de05bb9f524f9618a28f740545db29e2e1c969c` |

(The values above are those of the committed images; a regeneration changes them, and then also the oracle.) `inline_data` is
added to the format of plan 3G-R21 because family `jinline` needs it. The journal is 1024 blocks (`-J size=1`, gate J9). Journal of
the committed images (from the oracle): `ext4-journal-clean` 178 transactions, all stale, journal sequence 329, `s_start` 0, all 178
confirmed by `logdump -O`; `ext4-journal-crash` 59 transactions (5 live, sequence 66 to 70, `needs_recovery`, `s_start` 1, all 5
confirmed by `logdump -a`; 54 stale ones from the boot before, which the raw decoder of the self-check and the oracle's own decoder read but `logdump` does not: no external tool confirms them); `ext3-journal-clean` 6 transactions, no checksums, 8-byte tags, 1
confirmed by `logdump -O`.

### The boots

- **`ext4-journal-clean`** (one guest boot each, the guest clock one hour later than the previous one):
  1. layout: the directories (each target has its own directory, whose first entry is a 200-character name, so the directory is a
     block directory and a later insertion never overwrites the deleted record of a removed name), two donors, `jgone`, `jin`,
     and empty placeholders for every file a later boot writes;
  2. `rm jgone`;
  3. churn: 130 rounds of `chmod` + `sync` over 24 files (about 1200 log blocks: the 1024-block log wraps once), then a zero file
     to ENOSPC cut back to a hole of 256 blocks;
  4. write: 100 more rounds (so that the targets land at high log positions, beyond the reach of the shorter boots after), then
     `jreuse` (3 blocks), `jdeep` and `pad` (24 interleaved blocks each: a depth-1 tree), `jtrunc`, `jsmall`, `jh1` + `jh2`, `jswap`
     (all inside the hole), a zero file to ENOSPC: the volume is full;
  5. reuse: `rm` of the block donor, 40 rounds, `jreuse` grows by a 4-block tail written in one request into the donor's blocks,
     `jtrunc` is truncated to 0, a zero file refills the volume;
  6. delete: `jswap` and its donor are removed, `jswapb` is written over its blocks and removed, `jreuse` and its donor are removed
     and a 1-block reuser is written, then `jsmall`, `jdeep`, `jh1`, `jin`, `jtrunc` are removed.
- **`ext4-journal-crash`**: boot 1 writes `live` (700 bytes), 60 rounds of `chmod`+`sync` (the stale fragments) and a 9000-block
  zero file (it takes the volume into its second group, so that no group is `BLOCK_UNINIT`). Boot 2: an empty donor, `cgap` (16
  blocks) and `x` (1500 bytes) created with a `sync` each, the three removed with a `sync`, `jc` written with `fsync` (it takes the
  donor's inode number; its two blocks land away from `x`'s and `cgap`'s, so `x` stays recoverable in full), 300 bytes appended to `live` with `fsync` (inside
  its only block), an unsynced `z`; then `GUEST_HALT=crash`: the guest `/init` prints `GUEST-CRASH` and writes `b` to
  `/proc/sysrq-trigger` (an immediate reboot with no sync and no unmount; QEMU runs `-no-reboot` and exits).
- **`ext3-journal-clean`**: boot 1 writes three fillers, then `bm_small` (5 blocks, direct) and `bm_ind` (20 blocks, one indirect
  block), with a `sync` after each; boot 2 removes both.

### Placement is never trusted

The kernel's allocator and journal decide where things land, so the oracle reads every outcome from the finished image. What the
ops do to make the scenarios happen: `reserved_clusters` is set to 0 before every boot that fills, so a full volume has NO free block
(the generator checks it with `dumpe2fs`) and, after an `rm`, the free set is the removed files' blocks; the ordinary allocator takes
the longest free run, then the lowest block, so the reuser lands in the donor's tail (the 4-block run is longer than the 3-block head);
a freed inode number is taken by the next file created in the same group, lowest first, so every inode that is needed after the first
`rm` is created BEFORE it, and a donor with a lower number is removed together with each target that a reuser follows; a mount restarts
logging at `s_first`, so a shorter later boot overwrites only the head of the log, and the targets are written late in a long boot.
The probe's `O_DIRECT` reads of the disk (README, "ext4 journal probe (3G)") forced the kernel to write the buffers of the blocks they
read; the fixture boots read nothing that way, so the crash image is as the kernel left it: `e2fsck -fn` exits 0 on it (the probe's
exit 4 was most likely caused by that read), and `generator.fsck_exit` records the exit of every image.

### Families

The oracle derives, for every deleted directory record, what a recovery must yield in each journal mode: `none` (3C alone), `committed`
(journal copies from committed transactions of the live region) and `stale` (live and stale regions). `none` is 3C's own answer
(`ext4_recover_oracle.py`); the two computations must agree or the oracle exits 1. On a clean image the live region is empty, so
`committed` adds nothing to `none`: the `committed` column of the plan's table is the `none` one (for `jdeep` it is the 3C leaf outcome,
not `no-map`).

| Image | Family | Steps | `none` / `committed` / `stale` |
|---|---|---|---|
| clean | `jsmall` | 3-block file written in boot 4, `rm` in boot 6 | `no-map` / `no-map` / journal inode, 40, `full` |
| clean | `jdeep` | depth-1 file (24 extents, one leaf kept free) | 3C leaf, 20, `prefix-of-artifact` / the same / journal inode, 40, `full`, the tree block read from a journal copy |
| clean | `jtrunc` | written, truncated to 0 in a later boot, then `rm` | `no-map` in every mode (the newest live-state copy has size 0) |
| clean | `jgone` | written, `rm`, then a churn that wraps the log | `no-map` in every mode (no live-state copy survives) |
| clean | `jreuse` | `rm` after a full fill, a 1-block reuser takes the first block of the tail | `no-map` / `no-map` / journal inode, cut, 20, `artifact-is-prefix` |
| clean | `jhardlink` | `ln`, `rm` of one name | `reused` in every mode |
| clean | `jinline` | 40-byte inline file, `rm` | `unsupported` in every mode |
| clean | `jswap` (added) | `rm`, a second file written over its blocks and removed | `no-map` / `no-map` / journal inode, 30 (overlap), equal_source `no` |
| crash | `crash-live-copy` (J5) | `x` created, `sync`, `rm`, `sync`, later `fsync`s, crash | `no-map` / journal inode, 40, `journal-not-replayed`, live region / the same, `full` |
| crash | `crash-created` | `jc` created and `fsync`ed in the crash boot | not in the as-found tree; a `journal_only` row (inode-table copies, the replayed content) |
| crash | `crash-update` | `live` appended and `fsync`ed | as-found size 700 and content the old; the replay lists 1000 bytes (a `journal_only` row) |
| ext3 | `bm-small`, `bm-indirect` | 5- and 20-block block-map files, `rm` in a later boot | `no-map` / `no-map` / journal inode, 40, `journal-copy-unverified`, `full` |

`jsameboot` (a depth-1 file written and removed in one boot) is NOT produced: on the 5.10 kernel it stayed at depth 0 in the probe
(gate J7), so it stays builder-only. `jswap` is the one family beyond the plan's table: it is the only way a real kernel makes an
artifact that differs from its source although its blocks are free (`equal_source` `no`); without it that kind occurs in no image.
Helper entries carry the family `aux-donor` or `aux-gap` (or `unlisted`): the donors, `cgap`, and the removed `jswapb`. A donor whose
number a later file took names that file's inode, so its `stale` answer is that file's data (`inode-not-reused-since-entry-deleted`
is an assumption, not a fact).

### The oracle (`ext4_journal_oracle.py oracle`, never Minutiae)

Its decoder is the one of the probe: its own crc32c, journal superblock, live scan by the kernel's PASS_SCAN rule, stale fragments,
tag copy states, revokes and inode-table copies (3G-R2 to R6, from the kernel header layout: independent code, not an independent
specification). Cross-checks, each exiting 1 on a difference: the live transactions and tags against `debugfs logdump -a` event by
event (crash image); the stale view against `logdump -O -a` (clean images; on a log that wrapped every block of the ring parses and
`logdump -O` goes round forever, so its output is read up to 8 MiB and compared with the decoder's walk, which stops at the first
repeated block: one lap); every transaction's tags and revokes against the same output (`logdump: true` in `txns`); the journal
superblock against `dumpe2fs -h`; the journal inode map against `debugfs stat <8>`; each deleted file's true blocks against `debugfs
stat` of the last stage image that shows it live; the free blocks against `dumpe2fs`; and the crash image against the kernel's own
replay of a COPY of it (an extra guest boot, never committed; the sha256 of the crash image is checked before and after): the files the
replay lists must be `jc` (its source) and `live` (old content plus the appended bytes), and must not list `x` or `z`. It derives
`expect` by restating 3G-R11 to R13 in Python (the eligible copies, the newest live-state copy of the same generation, the map blocks of
the same point in time, the free-prefix cut, the caps 65 / 40 / 30 / 20), reusing the 3C oracle's map walker with the map blocks read
from journal copies.

`expect.json` (the schema Task 14 reads; block runs are `[first block, count]`; `txns` has one transaction per line):

- `generator`: `image_sha256`, `kernel`, `packages`, `commands` (every guest op), `fsck_exit`, `gates`, `logdump_old`, `replay_oracle`;
- `fs_type`, `block_size`, `deleted_entry_count`, `unlisted_count`, `totals` (per mode: `recovered`, `skipped_by`, `undecided`);
- `journal`: `inode`, `version`, `block_size`, `blocks`, `first`, `sequence`, `start`, `features` (short names in bit order, compat
  first), `feature_compat`, `feature_incompat`, `needs_recovery`, `live_stop`, `csum_type`, `tag_size`;
- `txns`: `seq`, `region` (`live`/`stale`), `start_jblk`, `commit_jblk` (-1 none), `committed`, `checksum` (`ok`/`bad`/`not-recorded`),
  `revoked`, `logdump`, `tags` (`fsblock`, `jblk`, `flags`, `copy`, `revoked`, `escaped`);
- `deleted`: the 3C fields (`path`, `name`, `family`, `inode`, `generation`, `source_sha256`, `source_size`, `true_basis`, `true_blocks`,
  `tree_blocks`, `kernel_state`) plus `expect` per mode (`outcome`, `skip`, `method`, `seq`, `region`, `size`, `captured_blocks`, `cut`,
  `incomplete`, `confidence`, `assumptions`, `equal_source`, `stop`, `candidate_methods`, `overlaps`, `tree_sources`) and
  `journal_copies` (counts of the eligible copies of the inode by state);
- `journal_only` (crash): `path`, `family`, `inode`, `replayed_size`, `replayed_sha256`, `as_found_present`, `as_found_size`,
  `as_found_sha256`, `inode_table_copies` (`[fs block, journal block]`), `copy_seqs`; `live`: the as-found live files with their source
  hashes; `families`; `replay` (crash): the listing of the kernel's replay and its dmesg lines.

NOT produced by a real kernel (builder tests only): bad checksums, overwritten slots with checksums, escaped blocks, revokes of
inode-table blocks, `async_commit`, `fast_commit`, v1 superblocks, external journals, the caps (65 is reachable only on a builder
image; on a real image the method never exceeds 40), a live region without `needs_recovery`, multi-descriptor transactions, a
checksum failure that ends the live scan, and a same-boot depth-1 map (`jsameboot`).

## F2FS recovery probe (3D)

What does the KERNEL f2fs driver (Debian `6.1.0-53-amd64`, QEMU TCG guest) leave behind after
unlink, rename and a fill-to-ENOSPC, with and without discard? Plan 3D's index, SSA check,
version rule and fixture families branch on the answers. Files: `f2fs_recover_probe.sh` (stages),
`f2fs_recover_oracle.py` (independent decoder, subcommand `probe`; Task 9 adds `snap` and `final`),
`recover_guest.sh` (new `f2fs` arm; `GUEST_DRIVE_OPTS` is appended to the `-drive` value and
`GUEST_TIMEOUT` sets the time limit, default 900 s), `lib.sh` (`stamp <bytes> <seed>`: every 4 KiB
block is the 32-byte record `<seed>:<block>`, NUL-padded and repeated, so any block found anywhere
is traceable and the payload compresses).

```bash
MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures \
  bash tools/fixtures/f2fs_recover_probe.sh > probe.txt 2>&1
```

No `--privileged`; every write runs in the guest, the host formats (128 MiB, `faketime`,
`mkfs.f2fs -O extra_attr,inode_checksum,sb_checksum`, `f2fs_normalize.py`) and reads the finished
images. Work files live under `/tmp` inside the container (removed on exit). Guest stages plus the
read-only tool captures took 103 s of wall time (run of 2026-10-25); the decode takes seconds.
Development aid: `PROBE_KEEP=<dir>` copies the stage images and captures out so the decoder can be
re-run without the guest.

### What ran

Two workloads, each on a fresh volume (the large one is an ADDITION to the plan's p1-p5, made because the small one cannot decide G2, G3 and G5, see below). **small** (the plan's): p1 writes `/p/A` (20 KiB), `/p/B`
(5 MiB), `/p/C` (12 MiB), `/p/H` (blocks 0 and 3 only), `/p/I` (100 bytes, inline), `/p/R`, and
`/s/x/f1..f3` (a small, inline directory); p2 `mv /p/R /p/R2`; p3 removes A B C H I R2 and f1;
p4 creates `/p/N1..N8`; p5 `dd if=/dev/zero` to ENOSPC (`df` showed 100 %), `sync`, `rm`.
Mounted `nodiscard,noatime`, one boot per stage, every stage image kept. **large**: the same files
between 300 and 900 empty files in `/g`, created `f2/f3` after the second batch, and `rm -r /g` with
the unlinks (stages l1, l2, l3, fill l5). The large workload exists because in the small one every
stale node block still lies in a CURRENT segment (no SSA block is written for those, nothing is
freed), so G2 and G3 cannot be decided there. Discard images: d1/d3 (small) and m1/m3 (large) with
`-o discard,noatime` and QEMU `discard=unmap`. After each boot `fsck.f2fs -f --dry-run` ran on a
copy (exit status 0 for all 14 captured images), plus `fsck.f2fs -t`, `dump.f2fs -d 1 -s0~-1`, `-n0~-1` and
`-a0~-1`. The decoder's superblock and checkpoint fields, every NAT entry and every SIT segment
(type, valid count, valid map) agree with `dump.f2fs` on all 14 compared images, `fsck.f2fs -t`
agrees with the decoded paths and inode numbers, and the inode checksum of every decoded inode
verifies (`CROSSCHECK` lines).

### Facts (small = the plan's workload, large = with `/g`; both agree unless stated)

| Q | Fact | Value | Evidence (`HEX` lines of the probe output, below) |
|---|---|---|---|
| Q1 | stale inode, dnode and indirect blocks at the pre-delete NAT address | byte-identical to stage W for A, B, C and also H, I, R2, f1, in both workloads (12 node blocks in each) | `Q1 inode A head/footer`, `Q6 A inode ... before/after` |
| Q2 | NAT after the delete | every deleted nid resolves to address 0 (version 1, ino kept); the other copy still holds the old address; the NAT journal holds 0 entries, the SIT journal 1 | `Q2 NAT entry` |
| Q3 | SIT of the stale node segments | the deletes leave the segment with `vblocks` 0 and its node type (warm node, type 4; the cold-node segment of C's indirect node is type 5); the type survives the free | `Q3 SIT entry` (`0x1000` = type 4, count 0) |
| Q4 | SSA of a stale node block in a closed segment | `nid` equals the footer nid, version 0, ofs 0, footer type byte 1 (node); in a current segment the SSA block is not written (nid 0, type 0). `cur_node_segno` is main-relative and the block at main + seg*512 + blkoff - 1 is the last written node with its SIT bit set (checked on all three node cursors of stage W). The SSA part rests on 11 blocks from one segment (large) | `Q4 SSA entry` |
| Q5 | footer `cp_ver` of stale copies | low 32 bits = the checkpoint version in force when the block was written (in the small and large workloads: 1804289383 = mkfs's; 1804289387 for the renamed inode's second copy), all below stage D's 1804289396; the high 32 bits are 0 for mkfs's version and a CRC afterwards (`0xe69e1e81`, `0xaa1d15fb` in two runs); `CP_CRC_RECOVERY_FLAG` (0x40) is set in every checkpoint (`ckpt_flags` 0xc5, compact summaries) | `Q5 footer` |
| Q6 | discard (`discard,noatime` + `discard=unmap`) | large: data blocks outside the current segments 4096 of 4096 zero; stale node blocks outside the current segments 11 of 11 zero (small: no block lies outside the current segments, undecidable). Inside the current segments (large): 12 of 268 data blocks and 0 of 1 node blocks (C's indirect node, cold node cursor) are zero. The zeroing inside current segments is unexplained (observed, not a rule); "gone" is measured outside them, on kernel 6.1 with QEMU `discard=unmap` only | `Q6 B data`, `Q6 A inode` |
| Q7 | node numbering | B uses `i_nid[0]`; C uses `i_nid[0]`, `i_nid[1]` and `i_nid[2]` (indirect, one direct child); every dnode and indirect node has footer ino == owner and `ofs` equal to the 3D-R26 table (1, 1, 2, 3, 4) | `Q7` lines |
| Q8 | copies per deleted nid | 1 copy each, 2 for the renamed inode (versions 1804289383 and 1804289387); no same-version tie among the 12 nids | `Q8` lines |
| Q9 | rename | the newest copy of the inode (version 1804289387) has `i_name` `R2`; the older copy (1804289383) has `R`; both survive the delete | `Q9 inode ... i_name` |
| Q10 | nid reuse | small: `/p/N1..N8` took the freed nids 7-14 (lowest first). With the `/g` churn (an EARLIER run of this probe with a different workload: `/g` files, and f2/f3 created before the second batch; raw output `f2fs-probe/probe-run2-earlier-workload.txt`, the only churned-volume measurement) they took 455-462, new nids, and no freed nid | `Q10 NAT entry` |
| Q11 | fill to ENOSPC (`foreground GC` 0, `background GC` 0) | small: B's and C's data blocks (1280 and 3072) are overwritten while their stale inodes stay intact; A, H, R2 data blocks are untouched. large: the freed node segment is reused as a DATA segment (SIT type 1): 11 of the 13 stale node copies are overwritten, the cold-node copy and the copy in the current warm segment stay | `Q11 B data` |
| Q12 | inline directory `/s/x` after `rm f1` | the dentry bitmap bit is cleared and the record keeps hash, ino (18) and name `f1`; the other slots are `.`, `..`, `f2`, `f3` | `Q12 dir inode inline area` |
| Q13 | `dd seek=3 conv=notrunc` | the hole blocks 1 and 2 are `NULL_ADDR` (0), the written blocks 0 and 3 have addresses | `Q13 H i_addr` |

### Gates

| Gate | Verdict | Basis |
|---|---|---|
| G1 | HOLDS | A, B, C (and H, I, R2, f1) stale node blocks byte-identical to stage W in both workloads; every `ofs` equals `nodeOffset` |
| G2 | KEEP | large: 11 stale node blocks in non-current segments (all from one segment), 0 with `ssa.nid != footer.nid` (small: undecidable, all in current segments) |
| G3 | SIT | large: all 11 stale copies lie in segment 1, left at `vblocks` 0 and still typed warm node (type 4); SSA footer type is node as well |
| G4 | HOLDS | every copy of every deleted nid has `low32(cp_ver)` below stage D's checkpoint version, in both workloads |
| G5 | gone | stale node blocks outside the current segments are zero after a discard mount, and so are the data blocks (large: 11/11 and 4096/4096); inside current segments the zeroing is unexplained and not a rule; kernel 6.1 with QEMU `discard=unmap` only |
| G6 renamed | real | Q9, in both workloads |
| G6 nidreuse | real, SMALL workload only | Q10: ran only in the small workload (not run in the large one); the earlier churned run took new nids |
| G6 reuse | real, SMALL workload only | Q11: freed data blocks overwritten while the stale inode is intact: true for B and C, false for A, H and R2; large workload: builder-only (the fill overwrites the stale inodes too) |

Ruling 3D-C1: R20's "a mixed result is a stop" binds the reader-rule gates G1, G2, G3 and G4. G6 is a
fixture-family constructibility gate: a family is kernel-made if the probe shows it at least once in a
stated workload; mixed per-file results are recorded, not a stop. For Task 9: build the `nidreuse` and
`reuse` fixtures from the small workload, and take the G2, G3 and G5 expectations from the large one.

### From-memory facts this probe confirmed (kernel 6.1 only)

Footer `cp_ver` (low half = checkpoint version, high half = CRC), `CP_CRC_RECOVERY_FLAG` 0x40,
`CP_COMPACT_SUM_FLAG` 0x4, the checkpoint cursor offsets 36/68/84/116 and main-relative segment
numbers, SSA entry layout (7 bytes) and footer type byte 4091 (`SUM_TYPE_NODE` 1), SIT segment types 4 and 5
(warm and cold node) and the 74-byte entry with MSB-first valid bits, the NAT/SIT version
bitmaps and the NAT/SIT journals in the compact summary, the inode layout (`i_nid` at 4052, footer at 4072, `ofs` = flag >> 3, inode checksum), and the
inline dentry layout. Other kernels and vendor forks are unmeasured.

### Raw evidence (`HEX` lines)

```
HEX[small] Q1 inode A head(0..96)                       a48100210000000000000000010000000050000000000000060000000000000000f153650000000000f153650000000000f1536500000000ff741903ff741903ff741903b0519dd300000000000000000000
HEX[small] Q1 inode A footer                            07000000070000000100000067458b6b0000000001120000
HEX[small] Q2 NAT entry nid=7 copy0 (ver,ino,addr)      000700000000120000
HEX[small] Q2 NAT entry nid=7 copy1 (current=1)         010700000000000000
HEX[large] Q3 SIT entry seg=1 (block), 74 bytes         0010000000000000...
HEX[large] Q4 SSA entry of blk=4908 (7 bytes) + footer type byte 3401000000000001
HEX[small] Q5 footer nid=7 blk=4608                     07000000070000000100000067458b6b0000000001120000
HEX[small] Q6 A inode block 4608 last 24 bytes, before  07000000070000000100000067458b6b0000000001120000
HEX[small] Q6 A inode block 4608 last 24 bytes, after   000000000000000000000000000000000000000000000000
HEX[small] Q6 B data block 17920 first 16 bytes, before 423a3000000000000000000000000000
HEX[small] Q6 B data block 17920 first 16 bytes, after  00000000000000000000000000000000
HEX[small] Q9 inode 17 copy blk=4617 i_namelen+i_name   010000005200000000000000
HEX[small] Q9 inode 17 copy blk=4621 i_namelen+i_name   020000005232000000000000
HEX[small] Q10 NAT entry nid=7 in p4 (ver,ino,addr)     00070000000e120000
HEX[small] Q11 B data block 17920 first 16 bytes, stage D 423a3000000000000000000000000000
HEX[small] Q11 B data block 17920 first 16 bytes, after fill 00000000000000000000000000000000
HEX[small] Q12 dir inode inline area head               000000001b0000000000000000000000000000000000000000000000000000000000000000000000060000000100020000000005000000020002b85bf5fe1200000002000126b02f9b13000000020001d5b1
HEX[small] Q13 H i_addr[0..5]                           061600000000000000000000071600000000000000000000
```

The `Q6 A inode` pair is the discard image (d1, d3): the node block is all zero after the delete;
`Q11 B data` is the nodiscard fill. The whole run's output (guest logs, the `FACT[...]` and `GATE[...]`
lines) is committed as `f2fs-probe/probe-run3.txt`. Provenance: the `HEX` lines for Q2, Q3, Q4, Q6, Q9,
Q10 and Q11 were added to the decoder AFTER the container run and were produced host-side (Python 3.13)
from the retained images of that run, so the committed oracle differs from the one that ran in the
container by those lines; the non-HEX output of the host-side run was diffed identical to the
container's. The `HEX` lines are appended at the end of `probe-run3.txt`. `f2fs-probe/` also holds the
earlier run (`probe-run2-earlier-workload.txt` and `.note`), a different workload (f2/f3 created before
the second batch), cited only for the churned-volume figures of Q10.

## F2FS roll-forward probe (3H)

What does the KERNEL f2fs driver (Debian `6.1.0-53-amd64`, QEMU TCG guest) leave in the warm-node log when
files are written and fsynced and the machine then dies without a checkpoint, and what does the kernel's own
recovery make of that log on the next mount? Plan 3H's chain rule, footer marks, oracle route and fixture
families branch on the answers. Files: `f2fs_rollforward_probe.sh` (stages), `f2fs_recover_oracle.py`
(subcommand `rfprobe`; functions `checkpoint_crc`, `footer_version`, `chain` (the 3H-R2 walk), `node_kind`
now with xattr; Task 12 adds `rollforward`), `recover_guest.sh` (new crash mode, below). Raw output:
`f2fs-probe/rollforward-probe.txt` (the `heavy.sh` queue-wait lines of the run were removed; nothing else).

```bash
MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures \
  bash tools/fixtures/f2fs_rollforward_probe.sh > probe.txt 2>&1
```

No `--privileged`; the module is loaded only by the guest's own `/init`. The image is the existing
`minutiae-recover-fixtures` (no new image). The host formats (128 MiB, `faketime`, `mkfs.f2fs -O
extra_attr,inode_checksum,sb_checksum`, `f2fs_normalize.py`) and reads the finished images. Work files
live under `/tmp` inside the container. Run of 2026-10-31: the three guest boots plus the tool captures took
24 s of wall time in the second run (the first run: 47 s; decode: seconds).

**Crash mode of `recover_guest.sh`.** `GUEST_CRASH=1` (same value for `guest_initrd` and `guest_run`): the
guest `/init` prints `GUEST-CRASH-READY` after the last op and sleeps (no `sync`, no unmount); `guest_run`
starts QEMU with `-monitor unix:<rd>.mon,server,nowait` in the background, waits for the marker (at most
`GUEST_TIMEOUT`), reads the `(qemu)` prompt, sends `quit` through the socket, waits about 5 s (best effort), then `kill -TERM` and, after 3 s, `kill -9`, removes the socket, checks that the process is gone and fails when the marker never came. A QEMU that survives `quit` is not an error: the killed state is a valid crash, but only content the guest had fsynced is reproducible (unfsynced state depends on timing). Observed in the second run: `quit` ended QEMU within 5 s (in the first run, which did not read the prompt first, QEMU was still running at 20 s and was killed). Non-crash behaviour is unchanged, but not byte-for-byte: the initrd `/init` text gains one line (the crash check) for every caller.

### What ran

- **base boot** (`nodiscard,noatime,background_gc=off`): `mkdir /rf /upd`, `/upd/append.bin` (20 KiB, `pattern`),
  `sync`, clean unmount.
- **crash boot** (same options, crash mode): `echo 3600 > /sys/fs/f2fs/vda/cp_interval` (reads back 3600),
  `sync`, then `dd conv=fsync` of `/rf/small.bin` (20 KiB), `/rf/direct.bin` (5 MiB, `stamp`),
  `/rf/indirect.bin` (12 MiB, `stamp`), and `dd seek=5 conv=notrunc,fsync` of 8 KiB onto `/upd/append.bin`.
  The guest printed the `checkpoint_ver` of both checkpoint packs straight from `/dev/vda` (caches dropped)
  after the `sync` (tag A) and after the last fsync (tag B). Then the host quit QEMU.
- **replayed boot**: a copy of the crash image, normal mount, `dmesg | grep f2fs`, `ls -lR`, `size sha256` of
  every file under `/mnt/rf` and `/mnt/upd`.
- Host reads: `fsck.f2fs -f --dry-run`, `dump.f2fs -d 1 -s0~-1 / -n0~-1` on copies; the decoder's
  superblock, checkpoint, NAT and SIT agree with `dump.f2fs` on all three images (`CROSSCHECK` lines);
  `fsck.f2fs -d 3 -f --dry-run` on a copy of the crash image (H3).

### Gates

| Gate | Kind | Verdict | Value |
|---|---|---|---|
| H1 | STOP | PASS | the chain rule of 3H-R2 holds: 8 fsynced nodes lie in the chain from the warm cursor, all with `cp_ver == ver \| crc<<32`, `ckpt_flags` 0xc5 (0x40 set, 0x20 (FASTBOOT) clear, 0x200 (NOCRC) clear), the walk ends at a block whose footer version is 0 (stop `version@4617`); no block outside the chain carries the expected version; the per-file node counts (small 1, direct 2, indirect 4 = inode + dnodes of ofs 1, 2, 4, append 1) are asserted |
| H2 | STOP | PASS | new inode `0x7` (cold, fsync, dent); direct nodes `0xb`, `0x13`, `0x23` = `ofs<<3 \| 0x3` (cold, fsync, no dent); the appended file's inode `0x3` |
| H5 | STOP | PASS | `checkpoint_ver` after the base sync 1804289387 == at the end of the ops == crash image; the three new inode numbers have no NAT entry (address 0) |
| H3 | branch | no | `fsck.f2fs -d 3 -f --dry-run` prints no chain listing (135 lines, none names a chain block): Task 12 does not cross-check against it; the decoder, the operation log and the kernel replay are the oracle |
| H4 | branch | no | the guest busybox (1.35.0) has no `fsync` applet: the fixtures use `dd conv=fsync` (a new file: `dd if=SRC of=DST bs=4096 conv=fsync`; an append: `seek=<blocks> conv=notrunc,fsync`) |
| H6 | branch | yes | the kernel's replay of a copy mounts and creates all three new files; size and sha256 of all four files equal the bytes written up to the fsync, so stage `r` is the content oracle |
| H7 | branch | yes | the 12 MiB file's indirect node (nid 13) is NOT in the chain, and is not on the disk at all (no block of the main area carries nid 13, NAT entry 0): family `indirect` expects `node-missing` |

### Facts (value, command, date: all 2026-10-31, `f2fs_rollforward_probe.sh`, kernel 6.1.0-53)

| Fact | Value | Command / source |
|---|---|---|
| H1 | checkpoint pack at block 512, version 1804289387, `ckpt_flags` 0xc5, `checksum_offset` 4092, stored crc `0x683ec3e9`; cursors (main-relative seg, blkoff) hot (0,5), warm (1,1), cold (2,0); chain start = 4096 + 1*512 + 1 = block 4609; expected footer version `0x683ec3e96b8b456b`; 8 nodes, blocks 4609..4616 consecutive, each `next_blkaddr` = block + 1; chain order = nid order: inode 7 (small), inode 8, dnode 9 (ofs 1), inode 10 (indirect.bin), dnodes 11 (ofs 1), 12 (ofs 2), 14 (ofs 4), inode 6 (append.bin); stop at 4617, footer all zero | `rfprobe` `FACT H1` |
| H2 | flag words as in the gate row; the inode of every new file carries DENT, no direct node does; the cold bit (0x1) is set on EVERY chain node (it marks "not a directory"), so it is not a distinguishing mark in the chain; `ofs` = flag >> 3 as in 3D | `FACT H2` |
| H3 | exit 0, 135 lines, 2 lines match `fsync/roll/recover/warm/dnode/chain` (both `alloc_type[CURSEG_...]`), image unchanged after the run | `fsck.f2fs -d 3 -f --dry-run` on a copy |
| H4 | no `fsync` applet in busybox 1.35.0 (Debian 1:1.35.0-4+deb12u1); `dd` supports `conv=fsync`, `conv=notrunc`, `seek` | `busybox --list` |
| H5 | versions: base image 1804289387; guest after the base sync 1804289387 (packs 1804289387 and 1804289386); at the end 1804289387; crash image 1804289387; NAT journal 0 entries; NAT of inodes 7, 8, 10: `(0,0,0)`; of 6: `(0,6,4608)` | `CPVER` guest lines, `FACT H5` |
| H6 | after the replay (guest): `/rf/small.bin` 20480, `/rf/direct.bin` 5242880, `/rf/indirect.bin` 12582912, `/upd/append.bin` 28672 bytes, all four sha256 equal to the written bytes (the append file: original 20 KiB + 8 KiB); kernel messages: `recover_inode`, `recover_dentry`, `recover_data ... recovered = 5 / 864, 416 / 864, 1018, 1018, 172 / 2`, then the mount's own checkpoint (the kernel prints version 6b8b456c = 1804289388); the replayed image after the guest's clean unmount has version 1804289391 | `sha256sum` in the replayed boot, `dmesg` |
| H7 | `indirect.bin` last chain inode: `i_nid = [11, 12, 13, 0, 0]`; nid 13 (the indirect node) has no block anywhere in the main area and no NAT entry; chain holds dnodes of ofs 1, 2, 4 (the dnode under the indirect node is in the chain) | `FACT H7` |
| H8 | `/upd/append.bin` (ino 6): live NAT entry `(0,6,4608)`; ONE chain node, its inode (`0x3`, size 28672), no direct node (blocks 5 and 6 fit the 923 inline address slots); 7 data addresses, 5 with the SIT bit set (old) and 2 clear (new); after the replay `i_size` 28672 | `FACT H8` |
| H9 | data blocks of the three new files: 5 + 1280 + 3072 addresses, 0 with a set SIT bit | `FACT H9` |
| H10 | `fsck.f2fs -f --dry-run` exit status 0 on the crash image (and 0 on the base image) | `FACT H10` |
| H11 | the chain starts in segment 1 and does not cross a segment boundary (8 nodes) | `FACT H11` |
| H12 | inode checksums of the 4 chain inodes: all valid | `FACT H12` |

### Single-run observations

The probe ran twice with identical results for the facts below; each is still one configuration (dd fsync, `cp_interval` 3600, no memory pressure, one kernel). "The indirect node is never written before the crash" (H7) and "`fsck.f2fs -d 3` prints no chain" (H3) were each observed in these runs only; a different writeback pattern or tool version could differ. The reader never depends on either: a chain-served indirect node is refused by rule, and the oracle does not use `fsck.f2fs`.

### Differences from the plan's wording

- H7: the plan expected the indirect node "in the cold-node segment, not in the chain". The kernel never wrote it
  before the crash (a dirty indirect node stays in memory until the next checkpoint; `fsync` writes only dnodes).
  The branch (`node-missing`) is the same. 3H-R6's and Task 2's wording "written to the cold-node log" is true of
  a checkpointed image (3D probe Q3) and not of a crash image.
- H8: an append that fits the inode's own address slots writes only the inode node (flag `0x3`, no direct node).
- H4: no `fsync` applet; the dd route is the fixture route.
- Crash mode: in the first run QEMU did not exit within 20 s of `quit` and was killed; after the fix (read the monitor prompt first) it exited within 5 s.

### Raw evidence (`HEX` lines)

```
HEX H1 chain[0] footer (24 bytes)         0700000007000000070000006b458b6be9c33e6802120000
HEX H1 chain[1] footer (24 bytes)         0800000008000000070000006b458b6be9c33e6803120000
HEX H1 chain[2] footer (24 bytes)         09000000080000000b0000006b458b6be9c33e6804120000
HEX H1 chain[5] footer (24 bytes)         0c0000000a000000130000006b458b6be9c33e6807120000
HEX H1 chain[7] footer (24 bytes)         0600000006000000030000006b458b6be9c33e6809120000
HEX H1 stop block footer (24 bytes)       000000000000000000000000000000000000000000000000
```

Footer layout: nid, ino, flag, cp_ver (8 bytes: low half 0x6b8b456b = the version, high half 0x683ec3e9 = the
checkpoint's stored crc), next_blkaddr.

### From-memory facts this probe confirmed (kernel 6.1 only)

`CP_CRC_RECOVERY_FLAG` 0x40 set and `CP_NOCRC_RECOVERY_FLAG` (0x200; 0x20 is `CP_FASTBOOT_FLAG`) clear (both flags read clear, the no-CRC value itself is from memory); the footer version rule (`cp_ver` =
version | stored checkpoint checksum << 32); the warm-node cursor (index 1, main-relative) as the chain start and
`next_blkaddr` as the link; footer FSYNC bit 0x2 and DENT bit 0x4 (cold bit 0x1); the inode of a new file carries
FSYNC and DENT, its direct nodes FSYNC only; the replay creates a file at an fsynced inode node with the dentry
mark and applies the nodes up to the last fsynced one. Not confirmed by a direct measurement: `XATTR_NODE_OFFSET`
(no xattr node occurred), the replay of a LIVE inode whose chain inode has no direct node beyond the inode (only the
size was seen), the no-CRC rule (the flag was never set).

## F2FS roll-forward fixture (3H)

`f2fs-rollforward.img.gz` and `.expect.json` (in `internal/filesys/f2fs/testdata/rollforward/`): a 128 MiB F2FS volume
(329,947 bytes gzipped, 134,217,728 bytes raw) that the KERNEL f2fs driver (Debian `6.1.0-53-amd64`, QEMU TCG guest)
left in a crash state: files written and fsynced after the last checkpoint, then QEMU quit with no checkpoint and no
unmount. The warm-node log therefore holds a chain of 16 node blocks (stop `version@4636`, complete) that the kernel's
recovery would replay on the next mount. The image is `minutiae-recover-fixtures` (existing; no new image).

```bash
MSYS_NO_PATHCONV=1 HEAVY_TIMEOUT=90m bash .superpowers/sdd/heavy.sh docker run --rm -v "$PWD:/work" -w /work \
  minutiae-recover-fixtures bash tools/fixtures/gen.sh f2fs-rollforward
```

`gen.sh f2fs-rollforward` runs `f2fs_recover.sh <outdir> rollforward`; with no variant argument the script still builds
`nodiscard` and `discard` as before (the 3D images are not regenerated by the new target). Generation took 45 s of
wall time after the container started. No `--privileged`; the module is loaded only by the guest's own `/init`.

### Stages (three guest boots; mount `nodiscard,noatime,background_gc=off`)

- **w**: `mkdir` of every family directory, the live files, and the stage-w content of the two updated files; `sync`, clean unmount. Every directory node is checkpointed, so a later fsync of a file in it needs no checkpoint.
- **c** (`GUEST_CRASH=1`, `recover_guest.sh`): `echo 3600 > /sys/fs/f2fs/vda/cp_interval`, `sync` (the base sync), the checkpoint-pack versions printed from `/dev/vda` (tag A), the family writes (`dd conv=fsync`; the guest's busybox has no `fsync` applet), the versions again (tag B), then the host sends `quit` through the QEMU monitor. `fsck.f2fs -f --dry-run` may exit non-zero on this stage only; its exit status is recorded in `generator.fsck_exit.c`, never masked.
- **r** (a COPY of the crash image, never committed): a normal mount (the kernel's own recovery), `dmesg`, and `size sha256` of every family path. It feeds the oracle only.

`cp_interval=3600` and `background_gc=off` are there so that no checkpoint (timer) and no cleaning (background GC) run
during the writes; the generator checks that it worked: the checkpoint version after the base sync, at the end of the
ops and in the crash image must be equal (H5), and no new inode may have a NAT entry. These are the measured result of
one setting; whether another setting would also have held was not isolated.

The crash image's checkpoint is the stage-w UNMOUNT checkpoint (`ckpt_flags` 0xc5, `CP_UMOUNT_FLAG` set): the base sync
wrote none, because nothing was dirty (observed: the version did not change; the cause, that the kernel skips a
checkpoint when nothing is dirty, was not isolated). So the live reader sees no unclean-checkpoint warning on this
image, and the roll-forward chain is "an unmount checkpoint followed by a chain" (see `rollforward.go`).

### Families (all measured on this kernel; each has its own directory)

| Family | Path | Writes | Oracle expectation (the outcome, not only presence) |
|---|---|---|---|
| `small` | `/rf/small/target.bin` | 20 KiB, fsync | post-checkpoint, recover, equal to the written bytes, 60 |
| `direct` | `/rf/direct/target.bin` | 5 MiB (`stamp`), fsync; `i_nid[0]` | recover, equal, 60 |
| `indirect` | `/rf/indirect/target.bin` | 12 MiB, fsync; `i_nid[2]` | recover as a prefix, stop `node-missing@37`, 20; the captured bytes are the prefix of the replayed file |
| `holes` | `/rf/holes/target.bin` | blocks 0 and 3, each fsynced | prefix, stop `hole@1`, 20 |
| `inline` | `/rf/inline/target.txt` | 100 B, fsync | skip `unsupported` |
| `twice` | `/rf/twice/target.bin` | 8 KiB fsync, then 8 KiB appended and fsynced | recover 16 KiB, equal, 60 (two inode nodes in the chain) |
| `late` | `/rf/late/target.bin` | 8 KiB fsync, then 8 KiB appended with no fsync | recover the 8 KiB of the fsync, equal, 60 |
| `nofsync` | `/rf/nofsync/target.bin` | 20 KiB, no fsync | `absent` (no chain node names it), never a candidate |
| `append` | `/upd/append/target.bin` | 20 KiB in w; 8 KiB appended and fsynced in c | `live-update`, report-only; the live reader reads the 20 KiB of stage w |
| `appendpast` | `/upd/appendpast/target.bin` | 4 MiB in w; 8 KiB appended and fsynced in c (beyond the inode's address slots) | `live-update`, report-only; realised (the chain holds the inode and a direct node) |

Live files that stay live: `/live/indirect.bin` (12 MiB), `/live/holes.bin`, `/live/inline.txt`, `/live/small/` (inline
dentries). The oracle derives every block from the finished image and the replayed copy: placement is never assumed.
A family the kernel does not produce makes the generator exit 1 (`family <name> missing: ...; re-rule, do not edit the
ops`); `appendpast` alone would instead be listed under `unmeasured`. Bounds: the chain at most 64 nodes and a map at
most 4096 blocks; a count mismatch fails the generator, nothing is skipped.

### Oracle sources and what checks what

`f2fs_recover_oracle.py rollforward` (never Minutiae) is an independent Python decoder. It checks its superblock,
checkpoint, NAT and SIT against `dump.f2fs` on all three images (`CROSSCHECK` lines) and the live tree against
`fsck.f2fs -t/-M`. It walks the warm-node log with the kernel's rule, restates the replay rules (independent code, not an
independent specification) and derives each file's map; content comes from the guest's operation log (the bytes written
up to each file's last fsync) cross-checked against the kernel's replay of the copy (stage r).

- Checked by the oracle's raw decoder ONLY (no tool prints it): the chain itself (`fsck.f2fs -d 3` lists no chain, gate H3 of the probe, so `fsck_chain_crosscheck` is false); the node kinds, marks and `would_replay`; each file's map and `captured`; the kernel replay's hashes (`replayed_sha256`); that the indirect family's captured bytes are the prefix of the replayed file.
- Checked by the Go self-check with its own raw byte code, never the Minutiae roll-forward reader (`rollforward_fixture_test.go`): the image sha256 (first), strict JSON schema, the checkpoint fields, the chain walk node by node, `free_blocks` against `Unallocated()`, every family's outcome, the live files.

The 3D images were not touched: `git status` shows no change under `testdata/recover/`. As a check of the script's
default path, `f2fs_recover.sh <outdir> discard` was run again with the new
script: it completed and its oracle passed, but the regenerated image differs byte for byte from the committed one
(different `image_sha256`), as the 3D section below says (QEMU images are not byte-reproducible); so no
byte-identity claim is made.

`expect.json` schema notes: `footer_version` is a hex STRING (`"0x<16 digits>"`, `version | crc << 32`), because the
generator's `jq` merge rounds integers above 2^53; `unmeasured` lists a family the kernel did not produce (empty here, so
`appendpast` was realised); `base_checkpoint_version`, `checkpoint_flags` and `captured_sha256`/`cut` are additions to the
plan's sketch. The Go self-check decodes with `DisallowUnknownFields`.

### NOT produced by the kernel (builder tests only)

Bad chain checksums, cycles, forged footers, cut chains, `CP_NOCRC_RECOVERY_FLAG`, a parent that is not a live
directory, compressed inodes, encrypted inodes, two files sharing a block. The unfsynced content (`late`, `nofsync`) is
timing-dependent: only fsynced content is reproducible, and the oracle states what the image holds, not what ran.

## F2FS recovery fixtures (3D)

Two 128 MiB volumes written and deleted by the KERNEL f2fs driver (Debian `6.1.0-53-amd64`) inside the QEMU TCG
guest of `recover_guest.sh`, with an independent oracle. No kernel module on the host, no `--privileged`; the
host formats (`mkfs.f2fs -r -O extra_attr,inode_checksum,sb_checksum` under `faketime`, `f2fs_normalize.py`) and
only READS the finished images.

```bash
MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD:/work" -w /work minutiae-recover-fixtures bash tools/fixtures/gen.sh f2fs-recover
```

Not part of `all`; not byte-reproducible (QEMU images carry timestamps and checkpoint CRCs), so image and
`expect.json` are regenerated TOGETHER and the tests check `generator.image_sha256` first. A run takes about 3
minutes (the fill stage 1 minute). Output: `internal/filesys/f2fs/testdata/recover/f2fs-recover-nodiscard` (mount
`nodiscard,noatime`, 449,266 bytes gzipped) and `f2fs-recover-discard` (mount `discard,noatime`, QEMU
`discard=unmap`, 236,104 bytes); each at most 1 MiB gzipped (the script enforces it). `F2FS_RECOVER_KEEP=<dir>`
(development) keeps every stage image and its tool captures so the oracle can be run again without the guest.

Reproducibility of the `expect.json` files. They are the output of `f2fs_recover_oracle.py` over the STAGE images
(`w`, `m`, `n`, `f`, `d`; each 128 MiB raw), the per-stage tool captures (`fsck.f2fs`, `dump.f2fs`) and the expected
content tree the generator wrote. None of those inputs is committed: the stage snaps and captures are as large as the
volumes and are not byte-reproducible, and only the finished stage-`d` image is kept (gzipped, as `*.img.gz`). So an
`expect.json` can be re-derived only by regenerating image and oracle together with the command above (or by running
with `F2FS_RECOVER_KEEP=<dir>` and keeping that directory). What the committed files do support without Docker is the
check that the oracle's claims hold on the committed image: `TestF2FSRecoverFixturesHoldWhatTheyClaim` re-reads the
finished image and checks every stale-inode, extent, hole and footer claim, and `generator.image_sha256` ties the
oracle to its image. (In the 3D review the oracle's decoder was also run again over both committed images and
reproduced every deleted entry and live file.)

The Docker image `minutiae-recover-fixtures` is KEPT after a run (do not `docker rmi` it): it is the pinned
toolchain for every recovery fixture generator (FAT, exFAT, F2FS and the carving and ext4 plans), and regenerating
any of them needs it. Rebuild it from `Dockerfile.recover` only to change the pinned toolchain.

Stages, one guest boot each (the list is the seam 3H extends with a crash stage): `w` writes every family; `m`
(nodiscard only) `mv renamed/a renamed/b`, `rm nidreuse/target.bin`; `n` creates `nidreuse-w/new1.bin` and `new2.bin`
in a fresh boot; `f` creates `/fill`, removes `sac/` and `reuse/target.bin`, syncs and fills the volume to ENOSPC
(`GUEST_TIMEOUT=2400`); `d` only `rm` (`rm -r gone/gonedir`). Big files carry the per-block stamp
(`lib.sh stamp`: every 4 KiB block repeats the record `<seed>:<block>`), so any block found anywhere is traceable.
`sac/` holds 64 empty decoy files created BEFORE every other file: the fill's dnodes take the lowest free node
ids, and without the decoys they would take the inode number of `reuse/target.bin`.

| Family | Steps | Result (nodiscard image, oracle) |
|---|---|---|
| `contig` | 20 KiB | recover, equal to the source, 75 |
| `twofrag` | `a.bin` and `target.bin` appended alternately in 8 KiB steps with `sync` between | recover, equal (several runs), 75 |
| `direct` | 5 MiB, `i_nid[0]` | recover, equal, 75 |
| `indirect` | 12 MiB, `i_nid[2]` | recover, equal, 75 |
| `holes` | blocks 0 and 3 written | recover, prefix, `stale-chain-stop=hole@1`, 20 |
| `inline` | 100 B | skip `unsupported` |
| `empty` | 0 B | skip `unsupported`: the kernel stores a 0-byte file with the inline-data flag, so the `empty` skip is builder-only |
| `gone` | `gone/gonedir/inner.bin`, `rm -r gone/gonedir` | `gonedir` skip `not-a-file`; `inner.bin` is in the oracle with `listed: false` |
| `renamed` (G6) | `mv a b` in `m`, `rm b` in `d` | BOTH dentries recover (each name has a stale copy) and share their blocks: 30 |
| `nidreuse` (G6) | `rm target` in `m`, new files in the next boot | skip `reused` (the inode number is live: 3D-R34, which supersedes the plan table's `not-found`) |
| `reuse` (G6) | `rm target` then fill | skip `no-free-bytes`: every block of the file was written again, the stale inode is intact |
| live | `live/indirect.bin` 12 MiB, `live/holes.bin`, `live/inline.txt`, `live/small/` (inline dentries), `twofrag/a.bin`, `nidreuse-w/*`, `/fill` | read by the live reader (`TestF2FSRecoverFixtureLiveFilesMatchOracle`) |

The discard image runs `w` and `d` without the G6 families. Gate G5 comes out as `gone` on it: the kernel zeroed the
stale inode blocks as well as the data blocks, so every file family is skip `not-found` and the `uniform` skip is
builder-only (no real image holds a zeroed-but-found file). The `cut` branch (a free prefix, then taken blocks) is
not produced either: `reuse` overwrote the whole file.

### The oracle (`f2fs_recover_oracle.py`, never Minutiae)

`snap` after `w` and `m`: for every path the inode number (decoder == `fsck.f2fs -t`), the NAT address (decoder ==
`dump.f2fs -n`), the data extents in file order (decoder walk of `i_addr`/`i_nid` through the NAT == `fsck.f2fs -d 1
-M`), holes, node blocks and the bytes of the inode block; the content of every file against the expected tree the
generator wrote (`mk_sources`). `final` after `d`: free blocks (`dump.f2fs -s` == decoder, SIT popcount ==
`valid_block_count`), live files, every deleted dentry decoded from the dentry areas (the live ones == `fsck.f2fs
-t`), its stale inode (`intact` = the stage-D block at the stage-W NAT address equals the stage-W bytes) and the
expectation of the spec rules computed from the finished image: copies from the free node-segment blocks, identity
by structure (footer, offset, checksum, parent, name, type, version below the checkpoint), the NAT deciding
liveness, the map to the first hole, `captured` = the leading part free in the stage-D SIT, confidence 75, 20 for a
cut or prefix, at most 30 where captured ranges meet another listed entry's. The generator exits 1 with `family
<name> missing: ...; re-rule, do not edit the ops` for a missing or mis-shaped family, and on any non-zero
`fsck.f2fs -f --dry-run` exit after any stage (recorded per stage in `generator.fsck_exit`).

`expect.json`: `generator{image_sha256, variant, packages, commands, stages, fsck_exit}`, `checkpoint_version`,
`block_size`, `free_blocks`, `live[]{path, size, sha256, blocks, holes, indirect, inline}` (`blocks` are inclusive
absolute block ranges in file order, a hole always ends a range; `holes` are inclusive LOGICAL block ranges),
`deleted_entry_count`, `deleted[]{path, family, listed, dir_nid, ino, size, sha256, true_blocks, stale{addr,
cp_ver_low, intact}, expect{outcome, skip, method, captured, cut, prefix, stop, equal_source, uniform,
confidence}}`, `families`.

NOT produced by the kernel, builder tests only: encrypted inodes, compressed inodes, tied copies, foreign dnode
owners, SSA mismatches, forged node blocks, an index over its cap, a zero-size file that is not inline, the
`uniform` and `cut` outcomes, double-indirect nodes.

## SQLite fixtures

Committed under `internal/sqlitefile/testdata/` (plan 3I, Task 14), consumed by
`internal/sqlitefile/fixtures_test.go`. Each fixture is `<name>.db.gz`, plus
`<name>.db-wal.gz` and/or `<name>.db-journal.gz`, plus `<name>.expect.json`
(the oracle). The tests that read the fixtures need no engine and no Docker (`TestFixtureGeneratorIsDeterministic` and `TestGenerateFixtures` use `modernc.org/sqlite`, a test dependency, to generate and compare). The `expect.json` files are large because they list every cell (up to 1.7 MB for `hot-journal`, 8.6 MB in all); the images are small.

| Fixture | Class | Written by | Holds |
|---|---|---|---|
| `basic-utf8-4k` | A | engine | every value kind, an index, a view, 600 rows |
| `utf16le-1k`, `utf16be-512` | A | engine | non-ASCII text, small pages, multi-level trees |
| `overflow-wide` | A | engine | overflow chains of 1, 3 and 40 pages, a 120-column table |
| `without-rowid` | A | engine | WITHOUT ROWID with a composite key inserted out of order, a STRICT table |
| `addcolumn-short` | A | engine | rows written before `ALTER TABLE ADD COLUMN` (defaults) |
| `autovacuum-incr` | A | engine | incremental auto-vacuum, pointer-map pages, deleted rows, freelist |
| `freelist-dropped` | A | engine | dropped tables whose freelist leaves keep their rows (fit, guess and none tiers), `DELETE` residue |
| `secure-delete` | A | engine | the same with `secure_delete=ON` (negative control: nothing recoverable) |
| `builder-wal-generations` | A | `sqlitetest` | database + WAL: four commits over two generations, an uncommitted tail, stale frames |
| `builder-hot-journal`, `builder-journal-multiseg` | A | `sqlitetest` | database with spilled pages + hot journal; three segments and a page journaled twice |
| `encrypted-like` | A | generator | 8 KiB of sha256 counter-mode bytes (not SQLite) |
| `wal-uncheckpointed`, `wal-stale-generation` | B | engine | WAL with 4 transactions; WAL restarted after `wal_checkpoint(RESTART)` with stale frames beyond the new end |
| `hot-journal`, `persist-journal` | B | engine | database + journal copied in the middle of a transaction; `journal_mode=PERSIST` leftover (zeroed header) |
| `sqlite3-freelist`, `sqlite3-utf16` | C | Debian `sqlite3` (python) | the freelist and UTF-16 shapes from the container's engine |
| `sqlite3-wal-killed`, `sqlite3-hot-journal-killed` | C | Debian `sqlite3` (python) | a child process killed with `os._exit` leaves an uncheckpointed WAL / a hot journal, with no copy of open files |

### Regenerate

Class A and B (Go, no Docker; the engine is `modernc.org/sqlite`, a test
dependency only):

    MINUTIAE_REGEN_SQLITE_FIXTURES=1 go test ./internal/sqlitefile -run TestGenerateFixtures

Class C (Docker; the image's last layer installs the Debian `sqlite3` package,
whose libsqlite3 python's `sqlite3` module links; no `--privileged`):

    docker build -t minutiae-fixtures tools/fixtures
    docker run --rm -v "$PWD:/work" -w /work minutiae-fixtures bash tools/fixtures/gen.sh sqlite

Regenerating one class never touches the other: the Go generator writes only
the A and B names, `gen.sh sqlite` only the four C names. Regenerate a fixture
TOGETHER with its `expect.json`: every test checks the sha256 of each
uncompressed file against `generator.file_sha256` first, so a stale oracle (or
a stale image) fails before anything else.

Engine versions: the class C files are made by the Debian `sqlite3` and
`libsqlite3-0` packages pinned in the Dockerfile to 3.46.1-7+deb13u2 (SQLite
3.46.1; the base image `debian:stable-slim` is trixie), and their expect.json
record `libsqlite3 3.46.1; shell: 3.46.1`. The class A and B oracles use the
engine of `modernc.org/sqlite` (SQLite 3.53.4 at the pinned module version),
recorded in each expect.json. A version bump of either regenerates its class.

The pinned class C layer was built and verified on 2026-10-08: `dpkg-query` shows `sqlite3` and `libsqlite3-0` at 3.46.1-7+deb13u2, `sqlite3 --version` is 3.46.1 and the layer's own version tests passed; no fixture was regenerated.

The Dockerfile change is a NEW FINAL layer, so every earlier layer, and every
fixture generated from it, is as built; no other fixture was regenerated.
Note: Debian builds libsqlite3 with `SQLITE_SECURE_DELETE`, so a database made
there erases freed content unless `pragma secure_delete = OFF` is set; the
`sqlite3-freelist` scenario sets it.

### The oracles (never Minutiae)

`expect.json` is `{generator, header, schema, live, cells, info, freelist,
wal, journal, as_found, history, unreachable, warnings, extra}`; values are
typed (`{"t":"int","v":"7"}`, text, blob as base64, null, float as its bit
pattern in hex). It differs from `lib.sh generator_json` in that `file_sha256`
holds one hash per file (a fixture can have three files), not one image hash.

* The ENGINE answers for the schema (`sqlite_schema`), the live rows (a
  hot-journal fixture's `live` is the post-rollback state the engine returns;
  `as_found` is the raw file plus WAL, never a rollback), `integrity_check`,
  `freelist_count` and `page_count`, always on a COPY of the files. For the
  container family it also records the shell's `.dbinfo` and `dbstat` output
  (in `extra`).
* A small independent WALKER answers for bytes: the header, every cell
  (file, page, offset, length and the cell's bytes in `cells`), WAL frames
  (salts, checksum chain, state, generation), journal records and the
  freelist. It lives in `internal/sqlitefile/fixturewalk_test.go` (Go: class A
  and B) and `sqlite_oracle.py` (class C); the two share no code with
  `internal/sqlitefile` or with each other, and the class C files agree with
  the Go tests, which is a third reading.
* `history` is what the generator's own statements prove reachable: each
  version a statement wrote (or deleted) is searched for in the non-live page
  images (database pages under a committed frame, superseded, uncommitted and
  stale frames, journal before-images, database pages a hot journal hides,
  freelist leaves). Each place it is found is an entry, labelled by the rules
  of the plan: method, origin, table basis (schema; fit or guess with the
  identity-by-fit-only note and relation unknown; none), relation to live and
  confidence. A row identical to its live row is not an entry. The rows of a
  stale WAL generation have no as-of schema, so they carry the fit basis and
  `owner-changed` (rulings C44 and C46). `unreachable` lists deleted rows and
  `secure_delete` markers the library must not deliver.

### Determinism classes

* **A, byte-reproducible:** builder-written files (database, WAL, journal)
  and engine-written database-only files (the header holds no random data;
  the engine version is pinned by `go.mod`). `TestFixtureGeneratorIsDeterministic`
  runs the Go generator twice in one process and compares every byte.
* **B, not reproducible:** engine-written WAL and journal files. The engine
  draws salts and nonces from its PRNG and exposes no seed. Committed with
  their oracle; regenerate image and oracle together. The determinism test
  excludes exactly these four by name.
* **C, container family:** not guaranteed byte-reproducible. `sqlite.sh`
  generates twice and says which files differ; in the runs made the
  database-only fixtures and the databases next to a killed writer were
  identical and the WAL and journal files differed (class B behaviour), but
  the script tolerates a difference in the killed-writer family. Regenerate
  image and oracle together.

### Tags

`go test -tags sqlitematrix ./internal/sqlitefile` runs the large engine
matrix of Task 13 (45 live scenarios, 1448 WAL mutations); the fixtures do not
need it. One fuzz corpus seed is committed (`internal/sqlitefile/testdata/fuzz/FuzzCreateParse/d65cbe711e2fe660`, a CREATE INDEX statement found by fuzzing and kept as a regression input); the fuzz targets otherwise run only their in-code seeds.

## Casefold lookup oracle

`gen.sh casefold` (not part of `all`) asks a real Linux kernel which names a casefold directory
treats as the same name. A QEMU guest (TCG, no KVM, the 6.1 kernel of `minutiae-recover-fixtures`)
mounts an ext4 and an F2FS image whose directories are casefold, stores names in them and, for each
probe, answers "does this query resolve to that stored name". The answers are the independent oracle
for the `utf8fold` package (LX-7a Task 3): they come from the kernel's lookups, never from Minutiae.
Files: `casefold.sh` (host driver), `casefold_guest.sh` (self-contained guest library; it does not
source the recovery fixtures' guest library), `casefold_probes.py` (probe list; parses the Unicode
12.1.0 files itself and shares nothing with the Go generator).

Three outputs, committed together because the images are not byte-reproducible (see "QEMU images are
not byte-reproducible"):

- `internal/filesys/utf8fold/testdata/kernel-vectors.json.gz` (gzip, level 9, mtime 0, written by the Python gzip module; only the decompressed content is pinned) and
  `kernel-vectors.meta.json`: the probes and the verdicts (every measured row is kept), with
  `generator.image_sha256` pinning both images and `generator.fsck_exit` recording the checkers' exit
  statuses. The meta file pins the SHA-256 of the DECOMPRESSED JSON and the row count; the tests
  decompress the file and compare;
- `internal/filesys/ext4/testdata/ext4-casefold.img.gz` and `.expect.json`;
- `internal/filesys/f2fs/testdata/f2fs-casefold.img.gz` and `.expect.json`. The directory lists are read
  from the finished image by `debugfs ls -p` and `fsck.f2fs -t` / `dump.f2fs -i`, never by Minutiae. Each
  directory records `count` and `names_sha256` (SHA-256 over the sorted, de-duplicated lower-case hex
  names, each followed by a newline); the full `names_hex` list is kept only for `/plain` and `/ambig`.
  `TestExpectJSONWellFormed` derives each bucket's expected count and digest from the vectors' stored
  names, so the listing of the image and the vectors must agree.

The two images stay out of `TestExt4MatchesOracle` and `TestF2FSMatchesOracle` (their `fixturePaths`
skip `*-casefold.img.gz`): the casefold `.expect.json` has directory name lists only.

Size exception: the oracle commits about 2.0 MB in all (two images of 690 KB and 585 KB gzipped, the
vectors 121 KB gzipped, two expect files of about 90 KB, 450 KB of Unicode data), above the "few hundred
KiB" guideline of "Adding a fixture". The images are what the kernel wrote (they carry ~6000 inodes and
cannot be thinned without changing what the kernel produced), and the vectors keep every measured row
because Task 3's tables are checked against all of them. The vectors were 2.2 MB uncompressed before
they were gzipped.

A run that timed out, stopped early, or whose checker reported a problem is a FAILED run: the generator
exits non-zero (the guest log must end with `GUEST-DONE`, every probe needs a verdict, `fsck.ext4 -fn` and
`fsck.f2fs -f --dry-run` must exit 0) and nothing from it may be committed.

### Regenerate

```bash
docker build -f tools/fixtures/Dockerfile.recover -t minutiae-recover-fixtures tools/fixtures
MSYS_NO_PATHCONV=1 docker run --rm --shm-size=512m -v "C:/GIT/Minutiae:/work" -v "<scratch>:/scratch" -w /work \
  -e CASEFOLD_WORK=/scratch/work minutiae-recover-fixtures bash tools/fixtures/gen.sh casefold
```

No `--privileged`: every `mount`, module load and attribute change happens inside the guest (the host
segments of the scripts contain none of those words; the tripwire in `internal/archtest` checks it). The
images (a few tens of MiB each) live in `CASEFOLD_WORK`, a bind mount of a scratch folder, never in the
container's filesystem. The payload and the initramfs live on tmpfs (`--shm-size`): a Windows bind mount
is case-insensitive and would merge names that differ only in case. The guest run took 170-271 s of
wall time when the machine was idle and 630 s once under load (`timeout 1500` in `casefold_run`; a timeout
is a failed run).

### Probe protocol

`casefold_probes.py --payload` writes each probe as FILE NAMES (no name is escaped, hex-decoded or
`read` in the guest): `p/<bucket>/<id>/q/<query bytes>` and `.../s/<stored bytes>`, plus
`s/<bucket>/<stored bytes>`. One guest boot, two virtio drives (`vda` ext4, `vdb` F2FS), mount points
per filesystem (`/mnt/ext4-cf`, `/mnt/ext4-plain`, `/mnt/f2fs-cf`, `/mnt/f2fs-plain`; the plain ones are
bind mounts of the `/plain` directory). The guest copies the stored names into `/cf/<bucket>` and the
first bucket's names into `/plain`, then for each probe prints `V <id> abcd` with `a`/`c` = the stored
name exists and `b`/`d` = `[ query -ef stored ]` (ext4, F2FS). The host aborts unless every stored name
was present (`a` and `c` are 1; a refused stored name would record a false negative) and unless
`debugfs ls -p` / `fsck.f2fs -t` list every stored spelling byte for byte in its bucket directory.

Buckets: a bucket's stored names are pairwise distinct under the script's own fold, because a casefold
directory keeps one entry for two names the kernel calls equal. A stored name that is not valid UTF-8
gets a bucket of its own: the first run showed why (the kernel resolved `e` U+0301 0x80 to the entry
already stored for U+00C9 0x80, so the second spelling was never created). 222 bucket directories.
The probe list has one row per (stored, query) pair: the first category to produce a pair keeps it.

Probe categories (15988 probes): `casefold` (every `C`/`F` folding of `CaseFolding.txt`), `decomposition`
(every canonical decomposition), `ignorable` (every `Default_Ignorable_Code_Point`: stored `ab`, query
`a`+cp+`b`), `unmapped` (2000 assigned code points across all planes, identity, `x`/`X` and `x`/`y`
controls), `reorder` (combining-mark reordering, runs of 2 to 40 marks, Hangul syllables versus jamo),
`special` (U+0130, U+0131, U+1E9E, U+00DF, U+03C2/U+03C3/U+03A3, U+212A, U+2126, U+FB03, ...),
`post-12.1` (code points assigned after Unicode 12.1: U+A7C7/U+A7C8, U+A7C9/U+A7CA, U+A7F5/U+A7F6 from
13.0, U+A7C0/U+A7C1 and U+061D from 14.0, U+0CF3 from 15.0; the script asserts none is assigned in the
12.1.0 `UnicodeData.txt`) and `invalid` (611 rows: all 64 lone continuation bytes 0x80-0xBF after `x`,
each against its upper-case twin, against the bare prefix and against `x\x80`; every lead byte
0xC0-0xFF truncated at the end of a name; 0x80 at the start, between letters, doubled, after a
multi-byte character and after combining marks; overlong forms, a UTF-16 surrogate in UTF-8,
U+FFFE/U+FFFF, U+10FFFF, bytes beyond U+10FFFF). Every category also carries negative controls (the stored name with a trailing `z`, expected 0).
A name containing a newline, a slash or a NUL cannot be a file name here and is never generated.

### Routes and measurements (kernel `6.1.0-53-amd64`, Debian `6.1.187-1`, `Dockerfile.recover` pins)

- Kernel: `CONFIG_UNICODE=y` (built in; `unicode.ko`/`utf8data.ko` appear in `modules.builtin`),
  `CONFIG_EXT4_FS=m`, `CONFIG_F2FS_FS=m`, so no `Dockerfile.casefold` exists. Both mounts succeed;
  `/proc/filesystems` lists both; `crc32c-intel` and `crc32-pclmul` fail to insert under TCG (`rc=19`) and
  are not needed.
- ext4: `mke2fs -t ext4 -O casefold -E encoding=utf8` on the host under the fake clock; `dumpe2fs -h`
  prints `Character encoding: utf8-12.1`. The flag route is host-side `debugfs -w -R "sif /cf/NN flags
  <old|0x40000000>"` on empty directories (`Flags: 0x80000` becomes `0x40080000`); the kernel shows `F`
  in `lsattr`.
- F2FS: `mkfs.f2fs -O casefold -C utf8`; `dump.f2fs -d 1` prints only `superblock features = 1000 :
  casefold` (no encoding line). Route (a) does NOT hold: the root inode's `i_flags` is 0 after mkfs, and a
  directory made in the guest is not casefold. Route (b) works and is the one used: `chattr +F` (the
  e2fsprogs binary and its libraries copied into the initramfs) on each empty directory inside the guest;
  `i_flags` of a bucket directory is `0x40001000`. `/plain` is created the same way and has `i_flags` 0.
  Route (c) was not needed.
- F2FS superblock, by diffing `mkfs.f2fs` images with and without `-O casefold -C utf8` (with
  `-C utf8:strict` as a third): the feature word at superblock offset 2180 gains `0x1000`; `s_encoding`
  is a u16 at superblock byte offset 2758 (1 = utf8-12.1), `s_encoding_flags` a u16 at 2760 (bit 0 is
  strict). Absolute image offsets 3782 and 3784.
- Shared xattr blocks (ruling Z17): the image has no `setfattr`/`getfattr` and busybox has no `*fattr`
  applet, so this guest cannot create them (it would need the `attr` package or a static helper); they stay
  builder-only. Not attempted.
- ext4 and F2FS gave the same verdict on every one of the 15988 probes (`exceptions` is absent).
- Checker exit statuses of the committed images (recorded in `generator.fsck_exit`): `fsck.ext4 -fn` 0 and
  `fsck.f2fs -f --dry-run` 0. The gate was shown to bite on damaged copies: `fsck.ext4 -fn` exits 4 when the
  group descriptors are zeroed, `fsck.f2fs` exits 255 with both superblocks zeroed and 1 with 600 main-area
  blocks zeroed (the earlier `| tail || true` form would have recorded 0 for all of them). The F2FS gate
  has a known blind spot: `fsck.f2fs` exited 0 when the checkpoint area was zeroed, so the gate does not
  detect a zeroed checkpoint area.
- A small F2FS image has little user space: 64 MiB leaves 16 MiB and `-o 5` reserves 48 segments; the
  F2FS image is 128 MiB with the default overprovisioning (about 6000 inodes need ~24 MiB).
- `e2fsck -fn` was clean on the final ext4 image. An earlier run, with a different bucket layout, got
  `block #84 has bad max hash` for the 5000-name htree directory `/cf/00`: the image was kept as the
  kernel wrote it, never repaired.
- Fold-equal pair: the KERNEL refuses the second name. In a fresh casefold directory the guest created
  `Straße` and then `STRASSE` with `mkdir` on both filesystems: the second `mkdir` failed with status 1 and the
  directory held 1 entry (ext4 and F2FS). The pair in the ext4 image is therefore a HOST-TOOL state:
  after the guest unmounted, `debugfs write` (libext2fs 1.47.0, which does not refuse it) created
  `/ambig/Straße` and `/ambig/STRASSE` and `e2fsck -fn` accepts them. `ext4-casefold.expect.json` carries it in
  `ambiguous_pair` with `"origin": "host-tool (libext2fs debugfs), not kernel-written"` and the measured
  kernel behaviour in `kernel_behavior`. F2FS has no host-side writer, so its `ambiguous_pair` is `null`.

Verdicts the Go code must copy (the vectors are the authority; each is a measurement, not an assumption):

- every `Default_Ignorable_Code_Point` is ignored, including the unassigned ones (U+00AD, U+034F,
  U+061C, U+115F-U+1160, U+17B4-U+17B5, U+180B-U+180E, U+200B-U+200F, U+202A-U+202E, U+2060-U+206F,
  U+3164, U+FE00-U+FE0F, U+FEFF, U+FFA0, U+FFF0-U+FFF8, U+1BCA0-U+1BCA3, U+1D173-U+1D17A, U+E0000-U+E0FFF);
- every `C`/`F` folding and every canonical decomposition of 12.1.0 resolves; Hangul syllables equal their
  jamo; combining marks are reordered (runs of up to 40 marks included);
- no Turkic mapping (U+0131 is not `I`), full folding (U+00DF equals `ss`), U+212A equals `k`;
- a code point assigned after 12.1 has NO case mapping (U+A7C7 is not U+A7C8); it still takes part in
  mark reordering;
- invalid UTF-8, measured by 611 `invalid` rows (ext4 and F2FS agree on all of them):
  - a STRAY CONTINUATION BYTE (0x80-0xBF where a character should start) that comes after at least one
    byte of the name is an ordinary character that folds to itself: `x`+b equals `X`+b for all 64 bytes, the
    text before and after it is case-folded and normalized (`é`+0x80 equals `É`+0x80, `a`+U+0323+0x80 equals
    `A`+U+0323+0x80, `a`+0x80+`b` equals `A`+0x80+`B`, doubled stray bytes too), but it is never ignored
    (`x`+b differs from `x`) and different bytes differ (`x\x80` equals `x`+b only for b = 0x80);
  - the stray byte also behaves as text when the valid text after it is non-ASCII or a combining mark
    (`a\x80é` equals `A\x80É`, `a\x80e`+U+0301 equals `a\x80é`, `a\x80`+U+0323+U+0301 equals
    `a\x80`+U+0301+U+0323, a CJK or an emoji after it) and when several stray bytes have valid text between
    them (`a\x80b\x81c` equals `A\x80B\x81C` but differs from `a\x81b\x80c`; also `a\x80b\x80c`, with a
    non-ASCII or a combining mark between);
  - a stray continuation byte at the START of a name makes the whole name opaque: `\x80` equals itself,
    but `\x80x` differs from `\x80X`, and `\x80x` from `\x81x`; likewise `\x80\x80x` (doubled), `\x80é`,
    `\x80e`+U+0301 against `\x80é` and `\x81é` against `\x81É` are all different (opaque), while a
    CJK or identical name equals itself;
  - a stray byte mixed with another invalid form makes the whole name opaque: `x\x80\xff`, `x\x80\xc1\x81`,
    `x\x80\xe2\x82`, `x\x80`+ED A0 80, `x\x80`+F4 90 80 80 and `é\x80\xff` differ from their case twins;
    a stray byte AFTER an invalid lead (`x\xff\x80`, `x\xfe\x80`, `x\xc0\x80`, `x\xe2\x80`, `x\xf8\x80`,
    `é\xff\x80`) is likewise opaque, and `x\xff\x80` differs from `x\xff\x81`;
  - every other invalid form makes the whole name opaque (compared byte for byte, no case folding, no
    normalization): all 64 lead bytes 0xC0-0xFF truncated at the end of a name (`x`+lead differs from
    `X`+lead and from `x`), overlong forms (C0 AF, C1 81), a truncated sequence (E2 82), a UTF-16 surrogate
    (ED A0 80), code points above U+10FFFF (F4 90 80 80, F8 88 80 80 80), FF, FE FE;
  - an overlong form does not resolve to its character (`xA` differs from `x` C1 81), U+FFFD does not equal
    a bad byte;
  - U+FFFE, U+FFFF and U+10FFFF are ordinary valid names (folded and normalized like any other).
  The raw guest logs of each run are kept locally by whoever generated them (they are not committed); the
  committed vectors are the authority.

### Pins and licence

No new image: `minutiae-recover-fixtures` (`Dockerfile.recover`: Debian bookworm snapshot 20261003,
`linux-image-6.1.0-53-amd64 6.1.187-1`, `qemu-system-x86 1:7.2+dfsg-7+deb12u18+b3`, `busybox-static
1:1.35.0-4+deb12u1+b1`, `e2fsprogs 1.47.0-2+b2`, `f2fs-tools 1.15.0-1`). The Unicode 12.1.0 files
(`UnicodeData.txt`, `CaseFolding.txt`, `DerivedCoreProperties.txt`) are committed gzipped in
`internal/filesys/utf8fold/testdata/ucd-12.1.0/` with the Unicode licence (`LICENSE-unicode.txt`) and
`SOURCES` (URLs and SHA-256 of each file).

## Slack probe (3F)

`slack_probe.sh` measures what each route leaves in the TAIL of a file's last allocation unit (the
bytes after the logical end, inside the unit) before slack fixtures are built (plan 3F, Task 1; rulings
3F-R15, 3F-R16, 3F-R26). Plan 3F's Task 12 reuses `slack_guest.sh`, the guest library written here.

Files: `slack_probe.sh` (host driver and the measuring helper, embedded), `slack_guest.sh` (self-contained
guest library: `slack_initrd <rd> <payload> <ops>` and `slack_run <rd> <log> <img1..img4>`; modules
`virtio_blk virtio_pci fat vfat nls_cp437 nls_ascii nls_utf8 exfat ext4 f2fs` resolved on the host with
`modprobe --show-depends` and loaded by the guest's own `/init`; drives `vda`..`vdd` mounted on
`/mnt/fat`, `/mnt/exfat`, `/mnt/ext4`, `/mnt/f2fs`; the ops file is one shell command per line;
`GUEST-DONE` / `OP-FAIL` as in `recover_guest.sh`).

```bash
docker build -f tools/fixtures/Dockerfile.recover -t minutiae-recover-fixtures tools/fixtures   # if the image is missing
MSYS_NO_PATHCONV=1 docker run --rm -e SLACK_PROBE_WORK=/work/<scratch>/work -v "C:/GIT/Minutiae:/work" -w /work \
  minutiae-recover-fixtures bash tools/fixtures/slack_probe.sh
```

No `--privileged`, no FUSE, no loop device, no host mount; the tripwire in `internal/archtest` reads both
scripts. Pins: image `minutiae-recover-fixtures` (`Dockerfile.recover`: Debian bookworm snapshot
20261003, kernel `6.1.0-53-amd64` package 6.1.187-1, `qemu-system-x86` 7.2, e2fsprogs 1.47.0, f2fs-tools
1.15.0, exfatprogs 1.2.0, dosfstools 4.2, mtools 4.0.33). The guest is QEMU TCG with `-m 512`, one CPU and
four virtio drives. The whole probe (3 guest boots, 4 formats per variant, the host routes) took 3 min
16 s on an otherwise idle Docker Desktop VM (943 MB, 2 CPUs).

Method: four raw files are filled with the 64-byte sentinel
`SLACK-SENTINEL-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLM` at phase `offset % 64` (FAT16 16 MiB,
exFAT 16 MiB, ext4 8 MiB, F2FS 64 MiB), formatted under faketime `2023-11-14 22:13:20` with discard off.
Variant A: FAT16 `-s 4` (2048-byte clusters), exFAT `-c 32768`, ext4 `-b 1024`, F2FS. Variant B: FAT16
`-s 1` (512), exFAT `-c 4096`, ext4 `-b 4096`, F2FS again. The guest writes (with `head -c N` and
`truncate`, from one pattern file that is neither zero nor the sentinel) files of 1, 600, unit-1, unit,
unit+1, 3*unit+5 and 5000 bytes (`s1 s600 sum1 su sup1 s3u5 s5000`), `sgrow` (1000 bytes, `sync`, 1500
appended), `ssparse` (700 bytes, then `truncate -s 5000`) and `sgone` (1500 bytes; 5000 where the unit is
4096 or more), runs `sync` and unmounts. The host then locates each file's units with the filesystem's
own tools (`mshowfat`, the exFAT root entry sets read by the helper, `debugfs stat` extents,
`fsck.f2fs -d 1 -M`), reads the image raw and prints one `TAIL` line per file. Variant A has a second boot
that removes `sgone`; the same byte range is read again (`RETAIL`). `fsck.fat -n`, `fsck.exfat -n`,
`e2fsck -fn` and `fsck.f2fs -f --dry-run` (on a copy) accepted every finished image (exit 0, 12 runs).

`TAIL <fs> <variant> <path> <size> units=<n> unit_off=<last unit> tail_off=<EOF> tail=<bytes to the unit
end> zero=<0x00 bytes> lead0=<zero run right after EOF> sentinel=<bytes equal to the sentinel at that
phase> other=<rest> uniform=<1 if every tail byte equals the first> first=<first byte>`. `tail=0` is an
exact fit; a file whose last logical unit is not allocated is `HOLE-AT-LAST-UNIT`; one with no unit
listed (empty, F2FS inline) is `NO-UNITS`.

### Measured facts

| # | Fact | Measured |
|---|---|---|
| S1 | Sentinel cells (64-byte, aligned) of the data area still holding the sentinel after mkfs | FAT16 -s 4: 261344 of 261344. FAT16 -s 1: 259848 of 259848. exFAT 32 KiB: 227840 of 229376 (the missing 1536 cells are the bitmap, up-case table and root, 3 clusters). exFAT 4 KiB: 229120 of 229376. ext4 1 KiB: 104160 of 121312 (journal and directories zeroed). ext4 4 KiB: 55680 of 120704. F2FS: 786240 of 786432 (main area, both variants). The sentinel survives mkfs on all four |
| S2a | FAT16 `-s 4` tails (vfat) | 8 of 10 files have a non-uniform tail: `s1 s600 sup1 s3u5 s5000 sgrow ssparse sgone`. The driver zeroes the rest of the 512-byte sector that holds EOF and leaves the following sectors of the cluster as they were: e.g. `s1` tail 2047 = 511 zero + 1536 sentinel. `sum1` (EOF in the last sector) is a 1-byte uniform zero tail; `su` is an exact fit |
| S2b | FAT16 `-s 1` tails | every tail is uniform zero (one sector per cluster, so nothing is left over): 0 non-uniform tails. The 512-byte cluster size is NOT a residue route |
| S2c | exFAT tails (32 KiB and 4 KiB clusters) | 8 of 10 files have a non-uniform tail in both: `s1 s600 sup1 s3u5 s5000 sgrow ssparse sgone`; the driver zeroes the rest of the sector holding EOF, the remaining sectors of the cluster keep the sentinel (e.g. 32 KiB `s1`: 511 zero + 32256 sentinel). Every file is a single contiguous run (`nofatchain=1`). `ssparse` after `truncate -s 5000`: `ValidDataLength` = `DataLength` = 5000 (the kernel zero-fills, it leaves no `VDL < DL` range) |
| S2d | ext4 tails (1 KiB and 4 KiB blocks) | every tail is uniform zero (`sentinel=0 other=0`); `ssparse` ends in a hole (`HOLE-AT-LAST-UNIT`: logical block 4 of 1 KiB blocks, block 1 of 4 KiB blocks). The expectation "the tail is zero" holds |
| S2e | F2FS tails | every tail is uniform zero. Files up to at least 2500 bytes are INLINE (no data block: `s1 s600 sgrow` and a 1500-byte `sgone` are `NO-UNITS`); `ssparse` ends in a hole. `sgone` at 5000 bytes has two blocks and a 3192-byte zero tail |
| S2f | Deleted file | the tail range of the removed `sgone` is byte-identical after `rm` on FAT16 (36 zero + 512 sentinel), exFAT (120 zero + 27648 sentinel), ext4 and F2FS (zero): a delete does not touch the last unit (F2FS mounts with `discard` by default; the virtio drive ignores it) |
| S2g | Repeatability | a first full run (with a 1500-byte `sgone` everywhere) and the second gave identical `TAIL` lines for FAT, ext4 and F2FS wherever the file set was the same |
| S3 | Host-tool routes (fresh sentinel images, same file set) | `mcopy` on FAT16 `-s 4`: every tail is entirely sentinel (`zero=0`: 8 of 10 non-uniform); `mke2fs -d` (ext4 1 KiB): every tail zero; `sload.f2fs`: every tail sentinel (`zero=0`, nothing is zeroed) and its files are not sparse. All three exit 0 |
| S4 | `mkfs` with a size smaller than the device (16 MiB device, 8 MiB filesystem; F2FS 96 MiB device, 64 MiB filesystem) | `mkfs.fat -F 16 -s 1 <img> 8192`: rc 0, size 8388608, the 8 MiB past it stay 131072 of 131072 sentinel cells. `mke2fs <img> 8192`: rc 0, same. `mkfs.f2fs <img> 131072` (sectors): rc 0, same (524288 of 524288 cells). `mkfs.exfat` has no size argument (rc 1, usage only). 3F-R15 appends the volume tail to the finished image instead |

Other observations: the image's `dump.exfat` (exfatprogs 1.2.0) accepts only `-V` and `-h` (no `-c -d`
chain listing, which `exfat.sh`'s older toolchain has): the helper reads the root directory's entry sets
(0x85 / 0xC0 / 0xC1) itself, as `exfat_recover_oracle.py` does. `fsck.f2fs -d 1 -M` prints a trailing `0`
token after the last block of `su` (4096 bytes) and `ssparse` but not of `sum1` or `sup1`; its meaning was
not resolved (hole marker or terminator), so a block list of F2FS files should come from a source whose
logical positions are explicit. Loading `crc32c-intel` and `crc32-pclmul` fails in the guest (rc 19, no such
device); the generic modules load and every mount succeeds.

### Decision for Task 12 (3F-R16, 3F-R26)

- FAT (vfat): the 2048-byte cluster scenario (`-s 4`) leaves 8 non-uniform tails, 7 of them in files that are not deleted (at least 3 needed): go. A 512-byte cluster leaves none: do not use it.
- exFAT: 8 non-uniform tails with 32 KiB clusters (4 KiB gives the same count): go.
- ext4 and F2FS: tails are zero (uniform) as expected; they carry no residue, so their fixtures test the uniform path, exact-fit, `trailing-hole` (ext4, F2FS) and `no-runs` (F2FS inline). The F2FS deleted file must be at least 4 KiB (a 1500-byte `gone.txt` is inline and has no unit). A non-uniform ext4 or F2FS tail would need a different route and is not part of this plan.
- `TestSlackExcludesDeletedFiles` has non-uniform residue to exclude only on FAT and exFAT.

### Raw TAIL lines

```text
GEOM TAIL fat A data_start=51200 fs_size=16777216 unit=2048
TAIL fat A /s1 1 units=1 unit_off=53248 tail_off=53249 tail=2047 zero=511 lead0=511 sentinel=1536 other=0 uniform=0 first=0x00
TAIL fat A /s600 600 units=1 unit_off=55296 tail_off=55896 tail=1448 zero=424 lead0=424 sentinel=1024 other=0 uniform=0 first=0x00
TAIL fat A /sum1 2047 units=1 unit_off=57344 tail_off=59391 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat A /su 2048 units=1 unit_off=59392 tail_off=61440 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=-
TAIL fat A /sup1 2049 units=2 unit_off=63488 tail_off=63489 tail=2047 zero=511 lead0=511 sentinel=1536 other=0 uniform=0 first=0x00
TAIL fat A /s3u5 6149 units=4 unit_off=71680 tail_off=71685 tail=2043 zero=507 lead0=507 sentinel=1536 other=0 uniform=0 first=0x00
TAIL fat A /s5000 5000 units=3 unit_off=77824 tail_off=78728 tail=1144 zero=120 lead0=120 sentinel=1024 other=0 uniform=0 first=0x00
TAIL fat A /sgrow 2500 units=2 unit_off=81920 tail_off=82372 tail=1596 zero=60 lead0=60 sentinel=1536 other=0 uniform=0 first=0x00
TAIL fat A /ssparse 5000 units=3 unit_off=88064 tail_off=88968 tail=1144 zero=120 lead0=120 sentinel=1024 other=0 uniform=0 first=0x00
TAIL fat A /sgone 1500 units=1 unit_off=90112 tail_off=91612 tail=548 zero=36 lead0=36 sentinel=512 other=0 uniform=0 first=0x00
GEOM TAIL exfat A data_start=2097152 fs_size=16777216 unit=32768
TAIL exfat A /s1 1 units=1 unit_off=2195456 tail_off=2195457 tail=32767 zero=511 lead0=511 sentinel=32256 other=0 uniform=0 first=0x00 datalen=1 vdl=1 nofatchain=1
TAIL exfat A /s600 600 units=1 unit_off=2228224 tail_off=2228824 tail=32168 zero=424 lead0=424 sentinel=31744 other=0 uniform=0 first=0x00 datalen=600 vdl=600 nofatchain=1
TAIL exfat A /sum1 32767 units=1 unit_off=2260992 tail_off=2293759 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00 datalen=32767 vdl=32767 nofatchain=1
TAIL exfat A /su 32768 units=1 unit_off=2293760 tail_off=2326528 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=- datalen=32768 vdl=32768 nofatchain=1
TAIL exfat A /sup1 32769 units=2 unit_off=2359296 tail_off=2359297 tail=32767 zero=511 lead0=511 sentinel=32256 other=0 uniform=0 first=0x00 datalen=32769 vdl=32769 nofatchain=1
TAIL exfat A /s3u5 98309 units=4 unit_off=2490368 tail_off=2490373 tail=32763 zero=507 lead0=507 sentinel=32256 other=0 uniform=0 first=0x00 datalen=98309 vdl=98309 nofatchain=1
TAIL exfat A /s5000 5000 units=1 unit_off=2523136 tail_off=2528136 tail=27768 zero=120 lead0=120 sentinel=27648 other=0 uniform=0 first=0x00 datalen=5000 vdl=5000 nofatchain=1
TAIL exfat A /sgrow 2500 units=1 unit_off=2555904 tail_off=2558404 tail=30268 zero=60 lead0=60 sentinel=30208 other=0 uniform=0 first=0x00 datalen=2500 vdl=2500 nofatchain=1
TAIL exfat A /ssparse 5000 units=1 unit_off=2588672 tail_off=2593672 tail=27768 zero=120 lead0=120 sentinel=27648 other=0 uniform=0 first=0x00 datalen=5000 vdl=5000 nofatchain=1
TAIL exfat A /sgone 5000 units=1 unit_off=2621440 tail_off=2626440 tail=27768 zero=120 lead0=120 sentinel=27648 other=0 uniform=0 first=0x00 datalen=5000 vdl=5000 nofatchain=1
GEOM TAIL ext4 A data_start=624640 fs_size=8388608 unit=1024
TAIL ext4 A /s1 1 units=1 unit_off=7341056 tail_off=7341057 tail=1023 zero=1023 lead0=1023 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /s600 600 units=1 unit_off=7342080 tail_off=7342680 tail=424 zero=424 lead0=424 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /sum1 1023 units=1 unit_off=7343104 tail_off=7344127 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /su 1024 units=1 unit_off=7344128 tail_off=7345152 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=-
TAIL ext4 A /sup1 1025 units=2 unit_off=7346176 tail_off=7346177 tail=1023 zero=1023 lead0=1023 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /s3u5 3077 units=4 unit_off=7350272 tail_off=7350277 tail=1019 zero=1019 lead0=1019 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /s5000 5000 units=5 unit_off=7355392 tail_off=7356296 tail=120 zero=120 lead0=120 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /sgrow 2500 units=3 unit_off=7358464 tail_off=7358916 tail=572 zero=572 lead0=572 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 A /ssparse 5000 units=1 HOLE-AT-LAST-UNIT (index 4)
TAIL ext4 A /sgone 1500 units=2 unit_off=7361536 tail_off=7362012 tail=548 zero=548 lead0=548 sentinel=0 other=0 uniform=1 first=0x00
GEOM TAIL f2fs A data_start=16777216 fs_size=67108864 unit=4096
TAIL f2fs A /s1 1 NO-UNITS (inline, empty or not listed)
TAIL f2fs A /s600 600 NO-UNITS (inline, empty or not listed)
TAIL f2fs A /sum1 4095 units=1 unit_off=23072768 tail_off=23076863 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs A /su 4096 units=1 unit_off=23076864 tail_off=23080960 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=-
TAIL f2fs A /sup1 4097 units=2 unit_off=23085056 tail_off=23085057 tail=4095 zero=4095 lead0=4095 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs A /s3u5 12293 units=4 unit_off=23101440 tail_off=23101445 tail=4091 zero=4091 lead0=4091 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs A /s5000 5000 units=2 unit_off=23109632 tail_off=23110536 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs A /sgrow 2500 NO-UNITS (inline, empty or not listed)
TAIL f2fs A /ssparse 5000 units=1 HOLE-AT-LAST-UNIT (index 1)
TAIL f2fs A /sgone 5000 units=2 unit_off=23126016 tail_off=23126920 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
RETAIL fat A /sgone tail_off=91612 tail=548 zero=36 lead0=36 sentinel=512 other=0 uniform=0 first=0x00
RETAIL exfat A /sgone tail_off=2626440 tail=27768 zero=120 lead0=120 sentinel=27648 other=0 uniform=0 first=0x00
RETAIL ext4 A /sgone tail_off=7362012 tail=548 zero=548 lead0=548 sentinel=0 other=0 uniform=1 first=0x00
RETAIL f2fs A /sgone tail_off=23126920 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
GEOM TAIL fat B data_start=146944 fs_size=16777216 unit=512
TAIL fat B /s1 1 units=1 unit_off=147456 tail_off=147457 tail=511 zero=511 lead0=511 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /s600 600 units=2 unit_off=148480 tail_off=148568 tail=424 zero=424 lead0=424 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /sum1 511 units=1 unit_off=148992 tail_off=149503 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /su 512 units=1 unit_off=149504 tail_off=150016 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=-
TAIL fat B /sup1 513 units=2 unit_off=150528 tail_off=150529 tail=511 zero=511 lead0=511 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /s3u5 1541 units=4 unit_off=152576 tail_off=152581 tail=507 zero=507 lead0=507 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /s5000 5000 units=10 unit_off=157696 tail_off=158088 tail=120 zero=120 lead0=120 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /sgrow 2500 units=5 unit_off=160256 tail_off=160708 tail=60 zero=60 lead0=60 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /ssparse 5000 units=10 unit_off=165376 tail_off=165768 tail=120 zero=120 lead0=120 sentinel=0 other=0 uniform=1 first=0x00
TAIL fat B /sgone 1500 units=3 unit_off=166912 tail_off=167388 tail=36 zero=36 lead0=36 sentinel=0 other=0 uniform=1 first=0x00
GEOM TAIL exfat B data_start=2097152 fs_size=16777216 unit=4096
TAIL exfat B /s1 1 units=1 unit_off=2113536 tail_off=2113537 tail=4095 zero=511 lead0=511 sentinel=3584 other=0 uniform=0 first=0x00 datalen=1 vdl=1 nofatchain=1
TAIL exfat B /s600 600 units=1 unit_off=2117632 tail_off=2118232 tail=3496 zero=424 lead0=424 sentinel=3072 other=0 uniform=0 first=0x00 datalen=600 vdl=600 nofatchain=1
TAIL exfat B /sum1 4095 units=1 unit_off=2121728 tail_off=2125823 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00 datalen=4095 vdl=4095 nofatchain=1
TAIL exfat B /su 4096 units=1 unit_off=2125824 tail_off=2129920 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=- datalen=4096 vdl=4096 nofatchain=1
TAIL exfat B /sup1 4097 units=2 unit_off=2134016 tail_off=2134017 tail=4095 zero=511 lead0=511 sentinel=3584 other=0 uniform=0 first=0x00 datalen=4097 vdl=4097 nofatchain=1
TAIL exfat B /s3u5 12293 units=4 unit_off=2150400 tail_off=2150405 tail=4091 zero=507 lead0=507 sentinel=3584 other=0 uniform=0 first=0x00 datalen=12293 vdl=12293 nofatchain=1
TAIL exfat B /s5000 5000 units=2 unit_off=2158592 tail_off=2159496 tail=3192 zero=120 lead0=120 sentinel=3072 other=0 uniform=0 first=0x00 datalen=5000 vdl=5000 nofatchain=1
TAIL exfat B /sgrow 2500 units=1 unit_off=2162688 tail_off=2165188 tail=1596 zero=60 lead0=60 sentinel=1536 other=0 uniform=0 first=0x00 datalen=2500 vdl=2500 nofatchain=1
TAIL exfat B /ssparse 5000 units=2 unit_off=2170880 tail_off=2171784 tail=3192 zero=120 lead0=120 sentinel=3072 other=0 uniform=0 first=0x00 datalen=5000 vdl=5000 nofatchain=1
TAIL exfat B /sgone 5000 units=2 unit_off=2179072 tail_off=2179976 tail=3192 zero=120 lead0=120 sentinel=3072 other=0 uniform=0 first=0x00 datalen=5000 vdl=5000 nofatchain=1
GEOM TAIL ext4 B data_start=663552 fs_size=8388608 unit=4096
TAIL ext4 B /s1 1 units=1 unit_off=4759552 tail_off=4759553 tail=4095 zero=4095 lead0=4095 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /s600 600 units=1 unit_off=4763648 tail_off=4764248 tail=3496 zero=3496 lead0=3496 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /sum1 4095 units=1 unit_off=4767744 tail_off=4771839 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /su 4096 units=1 unit_off=4771840 tail_off=4775936 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=-
TAIL ext4 B /sup1 4097 units=2 unit_off=4780032 tail_off=4780033 tail=4095 zero=4095 lead0=4095 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /s3u5 12293 units=4 unit_off=4796416 tail_off=4796421 tail=4091 zero=4091 lead0=4091 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /s5000 5000 units=2 unit_off=4804608 tail_off=4805512 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /sgrow 2500 units=1 unit_off=4808704 tail_off=4811204 tail=1596 zero=1596 lead0=1596 sentinel=0 other=0 uniform=1 first=0x00
TAIL ext4 B /ssparse 5000 units=1 HOLE-AT-LAST-UNIT (index 1)
TAIL ext4 B /sgone 5000 units=2 unit_off=4820992 tail_off=4821896 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
GEOM TAIL f2fs B data_start=16777216 fs_size=67108864 unit=4096
TAIL f2fs B /s1 1 NO-UNITS (inline, empty or not listed)
TAIL f2fs B /s600 600 NO-UNITS (inline, empty or not listed)
TAIL f2fs B /sum1 4095 units=1 unit_off=23072768 tail_off=23076863 tail=1 zero=1 lead0=1 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs B /su 4096 units=1 unit_off=23076864 tail_off=23080960 tail=0 zero=0 lead0=0 sentinel=0 other=0 uniform=0 first=-
TAIL f2fs B /sup1 4097 units=2 unit_off=23085056 tail_off=23085057 tail=4095 zero=4095 lead0=4095 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs B /s3u5 12293 units=4 unit_off=23101440 tail_off=23101445 tail=4091 zero=4091 lead0=4091 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs B /s5000 5000 units=2 unit_off=23109632 tail_off=23110536 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
TAIL f2fs B /sgrow 2500 NO-UNITS (inline, empty or not listed)
TAIL f2fs B /ssparse 5000 units=1 HOLE-AT-LAST-UNIT (index 1)
TAIL f2fs B /sgone 5000 units=2 unit_off=23126016 tail_off=23126920 tail=3192 zero=3192 lead0=3192 sentinel=0 other=0 uniform=1 first=0x00
```

## Slack fixtures (3F)

Four kernel-written volumes with sentinel-filled free space, for the slack export of plan 3F (Task 12;
rulings 3F-R15, 3F-R16, 3F-R26): the bytes after a file's end inside its last allocation unit are what the
driver left there, and an independent oracle states them. Files: `slack.sh` (driver; `gen.sh slack`),
`slack_oracle.py` (scenario, tool readers, expectation), `slack_guest.sh` (the guest library of the probe).

```bash
MSYS_NO_PATHCONV=1 docker run --rm -v "C:/GIT/Minutiae:/work" -w /work minutiae-recover-fixtures \
  bash tools/fixtures/gen.sh slack
```

Image `minutiae-recover-fixtures` (pins in "Slack probe (3F)"), no `--privileged`, no loop device, no FUSE, no
host mount; the kernel drivers run only in the QEMU TCG guest (`-m 512`, one CPU, four virtio drives). The run
takes about 2 minutes (two guest boots). `SLACK_WORK=<dir>` (and `SLACK_KEEP=1`) keeps the working images.

| Fixture (in `internal/filesys/<fs>/testdata/slack/`) | Volume | Unit | Image (raw) | `.img.gz` |
|---|---|---|---|---|
| `fat16-slack` | FAT16, `mkfs.fat -F 16 -s 4`, 16 MiB | 2048 | 17,829,988 | 53,076 bytes |
| `exfat-slack` | exFAT, `mkfs.exfat -c 32768`, 16 MiB | 32768 | 17,829,988 | 61,871 bytes |
| `ext4-slack` | ext4, `mke2fs -t ext4 -b 1024`, 8 MiB | 1024 | 9,441,380 | 28,896 bytes |
| `f2fs-slack` | F2FS, `mkfs.f2fs -t 0`, 64 MiB | 4096 | 68,161,636 | 197,416 bytes |

Each `.expect.json` is 13 to 14 KiB; every `.img.gz` is under the 200 KiB budget (the generator fails above
it; F2FS is close to it). FAT needs 2048-byte clusters: 512-byte clusters leave no residue (probe fact S2b).
FAT32 is builder-only (a 4 KiB-cluster FAT32 needs 256 MiB raw).

### Docker images (3F)

Plan 3F built no image of its own. It uses `minutiae-recover-fixtures` (`Dockerfile.recover`) for `slack_probe.sh` and
`gen.sh slack`, and that image is KEPT: the regeneration command above needs it, a rebuild needs the network and the
pinned snapshot, and the fixtures are regenerated only with its kernel and tools (the images are not byte-reproducible). Do not
remove it after a slack run.

### How the volumes are made

1. Four raw files are filled with the 64-byte sentinel (`SLACK-SENTINEL-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLM`
   at phase `offset % 64`) and formatted under faketime with discard off.
2. Guest boot 1 writes the scenario on all four (`slack_oracle.py ops`): files of 1, 600, unit-1, unit, unit+1,
   3*unit+5 and 5000 bytes, an empty file, a 100-byte file (inline on F2FS), a 777-byte file with a 43-character
   name in `/dir1`, a fragmented file (`frag`: unit bytes, then `fragsep`, then unit+300 bytes appended, with
   `sync` between), on ext4 and F2FS a sparse tail (`sparse`: 700 bytes, `truncate -s 5000`) and a hole in the
   middle (`sparsemid`: 300 bytes, then 500 bytes at 3*unit), and `/gone.txt` (1500 bytes; 5000 on F2FS).
   All content is a prefix of one payload: 201 copies of a 997-byte pseudo-random block (never zero, never the
   sentinel; repeating it keeps the committed images small).
3. The host reads every file's units with the filesystems' tools (below), checks them against the bytes (each
   mapped logical unit holds the payload bytes that were written, each unmapped one is a hole of zeros, no unit
   belongs to two files) and states `/gone.txt`'s last unit.
4. Guest boot 2 removes `/gone.txt`. `fsck.fat -n`, `fsck.exfat -n`, `e2fsck -fn` and `fsck.f2fs -f --dry-run`
   (on a copy) must accept the images; the units are read again and must equal those of boot 1 for every live
   file.
5. The volume tail of 3F-R15 is appended on the host: 512 KiB of sentinel, 512 KiB of zeros, then 4196 bytes of
   sentinel (one whole 4096-byte chunk and a 100-byte partial chunk). The filesystem never addresses these
   bytes (`image_size` = `fs_size` + 1,052,772).
6. `slack_oracle.py expect` writes the expectation (schema below). It reads the image bytes at every range it
   states, and exits 1 unless the scenario produced what the fixture needs: FAT and exFAT at least 3
   non-uniform slack tails, every filesystem at least one `exact-fit` and one uniform tail, ext4 and F2FS at
   least one `trailing-hole`, F2FS at least one `no-runs`, no non-uniform tail on ext4 and F2FS, the volume
   tail's 128 uniform chunks.

### The oracle (`slack_oracle.py`, never Minutiae)

| Filesystem | Where the units come from | Geometry |
|---|---|---|
| FAT16 | `mshowfat` chains (cluster numbers, 2-based) | `fsck.fat -v`: data start, sectors |
| exFAT | the oracle's own parse of the boot sector, FAT and the directory entry sets (0x85 / 0xC0 / 0xC1, sub-directories included): `dump.exfat` of exfatprogs 1.2.0 has only `-V`/`-h`, no `-c -d` | `dump.exfat`: heap offset, volume length |
| ext4 | `debugfs -R "stat <path>"` extents (`(lo-hi):phys-phys`), with their logical positions; `debugfs blocks` gives none for sparse files | `dumpe2fs` |
| F2FS | `fsck.f2fs -t` (inode numbers) and `dump.f2fs -i <ino>`: `i_addr[idx]` is the block of logical block `idx`, `i_size` and `i_inline` (bit 2: inline data, whose `i_addr` area holds bytes, not addresses). The `fsck.f2fs -M` map is not used: it prints a trailing `0` token after the last block of a 4096-byte and of the sparse file whose meaning is unresolved (probe) | `fsck.f2fs -l` |

`outcome` is decided from the logical map: no unit at all -> `no-runs` (empty, F2FS inline); the last logical
unit unmapped -> `trailing-hole`; `size % unit == 0` -> `exact-fit`; otherwise `slack`, with
`fs_offset = image_offset = unit offset + bytes used` (the volume starts at offset 0 of the image) and
`length = unit - used`, its sha256 and whether every byte is equal (`uniform`). `volume.segments` come from
the 4096-byte chunks of the volume tail merged by 3F-R8/3F-R20 (adjacent non-uniform chunks merge; uniform
chunks merge only with the same fill byte): sentinel 524288 bytes (not uniform), zeros 524288 bytes (uniform,
`fill` 0), sentinel 4196 bytes (not uniform); `uniform_chunks` 128, `uniform_bytes` 524288. Image offsets in
`volume.segments` are absolute. Schema (beyond the plan's): each file also carries `extents`
(`[logical unit, first unit, count]`), the top level `counts` and, for uniform volume segments, `fill`.

Measured expectations (this generation):

| | slack (non-uniform / uniform) | exact-fit | no-runs | trailing-hole |
|---|---|---|---|---|
| FAT16 | 9 (8 / 1) | 2 (`su`, `fragsep`) | 1 (`empty`) | 0 |
| exFAT | 9 (8 / 1) | 2 | 1 | 0 |
| ext4 | 10 (0 / 10) | 2 | 1 | 1 (`sparse`) |
| F2FS | 6 (0 / 6) | 2 | 5 (`empty`, `s1`, `s600`, `inline100`, the 777-byte file) | 1 (`sparse`) |

`/gone.txt` is recorded under `deleted` with the image offset of its last unit. Non-uniform residue to exclude
exists only on FAT and exFAT (probe fact S2f: a delete leaves the unit untouched); ext4 and F2FS tails are zero.

### Deviations from the plan text (the probe's facts bind)

1. `dump.exfat -c -d` does not exist in exfatprogs 1.2.0: the oracle parses the exFAT root and sub-directory
   entry sets itself, independent of the Go exfat reader.
2. `gone.txt` is 1500 bytes on FAT, exFAT and ext4 but 5000 bytes on F2FS: 1500 bytes are inline there and have
   no unit.
3. ext4 units come from `debugfs stat` extents, not `debugfs blocks` (no logical positions for sparse files).
4. F2FS units come from `dump.f2fs -i` (explicit logical positions), not from the `fsck.f2fs -M` map (trailing `0`).
5. The exFAT driver never writes `ValidDataLength < DataLength` (it zero-fills on a truncate-extend), so the
   exFAT trailing-hole path (3F-R2) has no kernel-written fixture: it stays builder-only (the exfat package's
   builder tests) and `docs/limitations.md` says so. On FAT and exFAT the "sparse" file would be fully
   allocated and zero-filled, so the scenario has no sparse file there; only ext4 and F2FS give a real hole.
6. FAT uses 2048-byte clusters (`-s 4`), as the probe required.

### Determinism

The images are not byte-reproducible (QEMU guest clock and allocation, as for the other kernel-written
fixtures): image and oracle are regenerated together and every test checks `generator.image_sha256` first.
A second run (checked at the time of writing) gave different image hashes, the same paths, sizes, outcomes,
counts and even the same unit numbers for every file, and `.img.gz` sizes within a few bytes (exFAT 61,873 /
61,871, ext4 28,895 / 28,896, F2FS 197,432 / 197,416, FAT16 53,076 both). The committed set is the second run.

## Carving fixtures (3E)

Signature carving (plan 3E) needs whole contiguous objects of the twelve spec 7.2 families, produced by real
encoders, sitting in free space that a filesystem tool reports as free. `carve_gen.sh` builds them in the
`minutiae-carve-fixtures` image (`Dockerfile.carve`); `gen.sh carve` runs it. No QEMU and no guest kernel: carving
reads free bytes and never consults deleted metadata, so how a deletion happened does not matter, and `mdel` and
`debugfs rm` free clusters and blocks without erasing them. Nothing is privileged and no volume is attached to the
host (the archtest fixture-script guard covers `Dockerfile.carve` and both Python files).

```bash
docker build -f tools/fixtures/Dockerfile.carve -t minutiae-carve-fixtures tools/fixtures
docker run --rm --memory 768m --network none -v "$PWD:/work" -w /work minutiae-carve-fixtures bash tools/fixtures/gen.sh carve
```

`gen.sh` stops, naming the image to build, when `heif-enc` or `ffmpeg` is missing. The build itself needs the network
(the pinned snapshot); the generation run does not. The Docker VM is assumed to have 1 GiB; the run needs far less.

### Toolchain probe (2026-10-24)

`Dockerfile.carve` is `debian:bookworm-slim` (the digest `Dockerfile.recover` pins) with apt reading
`snapshot.debian.org` at `20261003T000000Z`; every package is pinned to the version the snapshot resolves (found with
`apt-cache policy` in a throwaway container): `python3 3.11.2-1+b1`, `python3-pil 9.4.0-1.1+deb12u1`,
`ffmpeg 7:5.1.9-0+deb12u1`, `libheif-examples 1.15.1-1+deb12u1`, `e2fsprogs 1.47.0-2+b2`, `dosfstools 4.2-1`,
`mtools 4.0.33-1+really4.0.32-1`, `fdisk 2.38.1-5+deb12u3`, `faketime 0.9.10-2.1`, `sqlite3 3.40.1-2+deb12u2`,
`zip 3.0-13+deb12u1`, `gzip 1.12-1`, `tar 1.34+dfsg-1.2+deb12u1`, `jq 1.6-2.1+deb12u2`. Probed inside that image
with the first snapshot (no fallback of ruling 3E-R27 was needed):

| Capability | Result |
|---|---|
| Pillow WebP | `PIL.features.check('webp')` is `True` (Pillow 9.4.0) |
| HEIC | `heif-enc` encodes a 64x48 PNG to HEIC (exit 0); `heif-info` reports `main brand: heic`, `compatible brands: mif1, heic, miaf`; `carve_objects.py` fails unless the brand is `heic` |
| MP4, MOV, 3GP | `ffmpeg -c:v libx264`: `major_brand` `isom`, `qt  `, `3gp6` (`ffprobe`) |
| WAV | `ffmpeg -c:a pcm_s16le` |
| Ogg | `ffmpeg -c:a libvorbis` |

`heif-enc` (x265) prints `set_mempolicy: Operation not permitted` under Docker's default seccomp profile; it is
harmless and the output is unaffected.

### Objects (`carve_objects.py`, `internal/carve/testdata/objects/`)

22 files, 73,542 bytes in all (plus `objects.expect.json`, 11.5 KiB), each from a real encoder, 64x48 where it is an
image: `jpeg-baseline.jpg`, `jpeg-progressive.jpg` (a seeded noise layer, 4:4:4, quality 100, so that it spans three
4 KiB clusters and can be fragmented), `png-rgb.png`, `png-palette.png`, `gif89a.gif` (two frames), `gif87a.gif`,
`webp-lossy.webp`, `webp-lossless.webp`, `heic.heic`, `mp4-h264.mp4`, `mov-h264.mov`, `3gp.3gp` (1 s of `testsrc`,
`-threads 1`, `-fflags +bitexact`, no metadata), `sqlite.sqlite` (two tables, 5 pages of 4096 bytes), `bplist.plist`,
`zip-mixed.zip` (one stored, one deflated entry), `apk-like.zip` (refined type `apk`), `docx-like.zip` (refined type
`docx`), `pdf-single.pdf` (Pillow), `pdf-incremental.pdf` (that file plus an appended update: a new object, a new xref
section and a trailer with `/Prev`, written by `carve_objects.py`), `gzip.gz` (`gzip -n`), `wav-pcm.wav`,
`ogg-vorbis.ogg`. The whole script runs under a frozen clock (`faketime`), because Pillow stamps the PDF.

`objects.expect.json`: `{"generator":{packages, pillow, commands},"objects":[{file, family, type, ext, size, sha256,
expect, width, height, brand, facts}]}`. `type` and `ext` are the refined names of spec 7.2 (`apk`, `docx`, `mp4`,
`heic`, ...). `expect` is the outcome the 3E rulings give a built-in object: `validated`, `footer` for every PDF and
`bounded` for the gzip (no end can be found without inflating). `facts` are what a separate tool reports about the
finished bytes: Pillow (format, mode, size, `progressive`, GIF version and frames, WebP `lossless`), `ffprobe`
(`format_name`, `major_brand`, `compatible_brands`, codec, duration, frame count), `heif-info` (brand, MIME type,
compatible brands), the `sqlite3` PRAGMAs (`page_size`, `page_count`, `integrity_check` is `ok`; the generator also
asserts size = page size x page count), `zipfile` (`namelist()`, `testzip()` is `None`, the compression types),
`plistlib` (round trip), the PDF `startxref` values and `%%EOF` offsets (a pure-Python check that every `startxref`
points at `xref`), Python `gzip.decompress` (inflates), Python `wave` (channels, rate, frames) and `ffprobe` for the
Ogg. Minutiae computes none of it.

### Images (`carve_place.py`, `internal/examine/testdata/carve/`)

Each image is pre-filled with the ASCII pattern `MINUTIAE-CARVE-FILL-` repeated; the generator asserts that no header
of the twelve families occurs in it and, afterwards, that every free cluster or block nothing wrote still holds it
(`carve-ext4`: or zeros, because `mke2fs` zeroes the last blocks of the device). Every object is also asserted from the
tools: one contiguous run of ceil(size / cluster) clusters or blocks (`mshowfat`, `debugfs blocks`), every one free after
deletion (`fsck.fat -v` used-cluster count against the live chain, `dumpe2fs` free ranges through `ext4_freeblocks.py`),
and the bytes at `image_offset` hash to the object. The generator exits 1 on any failure or missing family.

| Image | Size | Layout | Objects |
|---|---|---|---|
| `carve-fat12` | 4 MiB, 83,618 bytes gzipped | MBR (`sfdisk`, id `0x4d494e55`), one FAT12 partition at 1 MiB (3 MiB), `mkfs.fat -F 12 -s 8` (4 KiB clusters; the data area starts at byte 19,968 of the partition, so cluster starts are 512-aligned and not 4096-aligned in the image) under `faketime` | all 22 objects, `deleted` with `mdel`; `live.jpg` (a copy of `jpeg-baseline.jpg`, `live`); `archive.tar` and `true.elf` (a copy of `/usr/bin/true`, both `not-in-set`); `nested-outer.mp4` and `nested-inner.gif` (below); `unaligned-png-palette.png` |
| `carve-ext4` | 8 MiB, 51,432 bytes gzipped | no table, `mke2fs -t ext4 -b 4096 -O ^has_journal`, fixed UUID and hash seed, `E2FSPROGS_FAKE_TIME` | `jpeg-baseline.jpg`, `png-rgb.png`, `heic.heic`, `mp4-h264.mp4`, `webp-lossy.webp`, `sqlite.sqlite`, `apk-like.zip`, `pdf-single.pdf`, `ogg-vorbis.ogg`, written with `debugfs -w write`, removed with `debugfs -w rm` |
| `carve-raw` | 2 MiB, 54,127 bytes gzipped | no table, no filesystem | all 22 objects at 512-aligned offsets (`placed`), plus `unaligned-png-palette.png` and three controls |

`carve.expect.json`: `{"generator":{packages, fill_pattern, objects_expect_sha256, commands},"images":[{name,
image_sha256, size, table, partition_start, fs, block_size, objects, controls}]}` (`carve-fat12` also has
`fragmented_chain`, the `mshowfat` chain of `fragmented.jpg`). `table` is `mbr` or `none`; `fs` is `fat`, `ext4` or
`none`; `block_size` is the cluster or block size, `0` where there is no filesystem. An `objects` row is `{name, family,
type, image_offset, length, sha256, state, expect, nested_in}`: `state` `deleted` (freed by the tool), `live`
(allocated) or `placed` (written with no filesystem entry); `expect` is `validated`, `footer`, `bounded`, `nested`,
`unaligned` or `not-in-set` (a type the carver does not know: tar, ELF); `nested_in` is the image offset of the outer
object for `nested`. `live.jpg` is `validated` but allocated, so a scan of free space must not find it and a raw-scope
scan finds it with allocation `allocated`. `expect` is the outcome of the object at its position under the default
alignment; `--unaligned` and `--nested` also find headers that sit inside objects (a ZIP's later local headers, the
Ogg pages, the JPEG stream inside a PDF), which are not objects and are not listed. A `controls` row is `{kind, name,
image_offset, length, first_fragment_length, sha256}`:

- `random`: 16 KiB of seeded random data; the generator re-seeds until no built-in header sits at a 512-aligned
  position (a scan at every byte finds none either).
- `text`: 8 KiB of prose that quotes `GIF89a`, the PNG signature, `RIFF....WEBP`, `....ftypisom` (at offsets 0, 512,
  1024 and 1536 of its first cluster) and `FF D8 FF` (at the start of its second cluster).
- `truncated`: the first 60% of `png-rgb.png`, at a cluster start, followed by fill.
- `fragmented`: `fragmented.jpg`, a copy of `jpeg-progressive.jpg` written into a hole (a and b are written, a is
  deleted, the file then takes a's cluster and continues after b), so its chain is two pieces; `first_fragment_length` is
  the length of the first. A carver that reads on past the first piece reads fill. The generator asserts the chain is
  NOT contiguous.

Two more rows are objects, not controls: `unaligned-png-palette.png` is `png-palette.png` at a cluster start plus 7 bytes
(`unaligned`, found only with `--unaligned`), and `nested-outer.mp4` is `mp4-h264.mp4` followed by a top-level `free` box
whose payload holds 13 bytes of padding and then `gif89a.gif` (so the GIF starts 21 bytes into the box). The outer MP4
is `validated` with the free box included; `nested-inner.gif` is `nested` with `nested_in` = the outer offset.

Controls are placed in clusters or blocks that no object ever occupied, with one unused cluster between them, from the
end of the volume downward.

### Licence note and open items

`true.elf` in `carve-fat12` is a byte copy of `/usr/bin/true` from the `coreutils 9.1` package of Debian bookworm (GPL).
It is a negative control for the carver (an ELF is not in the signature set),
and is kept as the only real ELF binary in the fixtures. Anyone redistributing the images owes the coreutils source
offer for that file; if that is unwanted, replace it with a seeded random ELF-looking header (regenerate image and
oracle together).

Open generator items, not done because they change the committed images' oracle and need Docker to regenerate and
verify: `carve_place.py` should record `data_start` (partition-relative) and `cluster_size` of the FAT12 image in
`carve.expect.json` (the tests derive the data area start from `partition_start` meanwhile), `build_ext4` should allow
zero blocks only among the trailing blocks (about 16) instead of anywhere, and `nested-outer.mp4` could be checked with
`ffprobe` like the other MP4 files.

### Determinism

Two generation runs, each in a fresh container, give byte-identical objects, images and oracles (compared with
`diff -r` on the whole output on 2026-10-24); the recorded commands name `<objects>` and `<work>`, not the real
directories. The tests still check `image_sha256` first. How: the clock is frozen (`faketime` absolute date), x264 runs
with one thread and `bitexact` flags, the Ogg muxer's serial number is fixed by `bitexact`, `tar --sort=name` and
`gzip -n` carry no names or times. Sizes: each `.img.gz` is at most 250 KiB (83,618, 51,432 and 54,127 bytes), the
objects directory is 85 KiB with its oracle.

### Self-checks

`TestObjectsFixtureIntact` and `TestCarveFixturesIntact` (internal/examine): every object file's size and SHA-256 equal
`objects.expect.json`, nothing else is in the objects directory, each decompressed image hashes to `image_sha256`, and
the bytes at `image_offset` hash to the row's `sha256` for every object of every image. The 250 KiB budgets are
tested too.

## Carving fixtures, image formats (3E2)

Plan 3E2 adds BMP, TIFF/BigTIFF, ICO/CUR, AVIF and the JPEG XL container to the carving set. Their real-encoder
objects and one ground-truth image are built in the SAME image as the 3E fixtures (`minutiae-carve-fixtures`), whose
`Dockerfile.carve` gained `imagemagick 8:6.9.11.60+dfsg-1.6+deb12u13`, `libtiff-tools 4.5.0-6+deb12u4`,
`icoutils 0.32.3-4`, `libavif-bin 0.11.1-1+deb12u1` and `libjxl-tools 0.7.0-10+deb12u1` at the unchanged `SNAPSHOT`
(versions found with `apt-cache policy` in a throwaway container; every existing pin is unchanged). The 3E and 3E2
fixtures are regenerated together only when the image changes; `gen.sh carve-images` (NOT part of `all`) writes none
of the 3E files and `gen.sh carve` writes none of the 3E2 files.

```bash
docker build -f tools/fixtures/Dockerfile.carve -t minutiae-carve-fixtures tools/fixtures
docker run --rm --memory 600m --network none -v "$PWD:/work" -w /work minutiae-carve-fixtures bash tools/fixtures/gen.sh carve-images
```

### Probe (2026-10-30)

| Capability | Result |
|---|---|
| ImageMagick `BMP2:` / `BMP3:` / `BMP:` | DIB header 12 / 40 / 124 bytes. A 256-colour `BMP3:` is RLE8 unless `-compress None`; `-compress RLE` gives compression 1. A `BMP:` of an image with alpha is 32 bits per pixel |
| ImageMagick `-endian MSB` for TIFF | ignored: the file starts `II*\0`. The big-endian file therefore comes from `tiffcp -B` |
| `tiffcp -B`, `-8`, `-t -w 32 -l 32` | big-endian (`MM\0*`), BigTIFF (`II+\0`), tiled (`tiffinfo` lists Tile Width) |
| Pillow 9.4 TIFF | `save_all` writes three directories; `tiffinfo=` an `ImageFileDirectory_v2` with tags 0x8769 and 0x8825 set to dicts writes an Exif IFD and a GPS IFD (`tiffinfo -D` lists both). `exif=` fails on 9.4 (`'Exif' object has no attribute 'fp'`) |
| Pillow ICO | PNG entries (`icotool -l` reports the entries; Pillow keeps the aspect, so 16x12 and 32x24) |
| `icotool -c` / `icotool -c --cursor` | DIB entries, ICO (type 1) and CUR (type 2) |
| `avifenc` (libavif 0.11.1, aom/rav1e/svt) | still: major brand `avif`; two inputs with `--fps 2`: major brand `avis` |
| `cjxl` 0.7.0 | a JPEG input is transcoded into a container with `jbrd`; a PNG with `--container=1` also yields a container but is not shipped (the plan lists only the transcode) |

No variant failed, so nothing falls under ruling 3E-R27. DNG, CR2, ORF, RW2 and CR3 are not attempted: they are
builder-only (ruling Q3), with a limitation clause.

### Objects (`carve_images_objects.py`, `internal/carve/testdata/objects/`)

18 files, 129,674 bytes in all (plus `images.expect.json`, 11.9 KiB), 64x48 where an image, under the frozen clock of
`carve_images_gen.sh`: `bmp-core24.bmp` (12-byte DIB), `bmp-v3-24.bmp`, `bmp-v3-8pal.bmp`, `bmp-v3-1bit.bmp`,
`bmp-v5-32.bmp` (124-byte DIB, 32 bits), `bmp-rle8.bmp`; `tiff-le.tif`, `tiff-le-pages.tif` (three pages), `tiff-be.tif`,
`bigtiff.tif`, `tiff-tiled.tif`, `tiff-exif.tif` (Exif and GPS IFDs); `ico-png.ico`, `ico-dib.ico`, `cur.cur`;
`avif.avif`, `avis.avif`, `jxl-container.jxl` (from `jpeg-baseline.jpg`, read from the 3E objects, with a `jbrd` box).

`images.expect.json` has the schema of `objects.expect.json`; every row has `expect` `validated`; `family`/`type` are
`bmp`/`bmp`, `tiff`/`tiff`, `ico`/`ico`, `cur`/`cur`, `isobmff`/`avif` and `isobmff`/`jxl`. The facts are what a separate
tool reports about the finished bytes, never Minutiae: `identify` and Pillow (BMP format, size, mode) plus the header
fields read here (`bfSize`, DIB size, bits per pixel, compression); `tiffdump` (magic, byte order, classic or BigTIFF),
`tiffinfo` (directory count, tiled, size) and `tiffinfo -D` (Exif and GPS directories); `icotool -l` (entry kind, size,
bit depth) with the payload kind of each entry (`png` or `dib`); `avifdec --info` (resolution) with a pure-Python
top-level box lister written in the generator (it asserts the boxes tile the file exactly) and the major brand;
`jxlinfo` (container, JPEG reconstruction data) and the box lister for the JPEG XL container. `width`/`height` are those
of the tools (an icon: its largest entry). The generator exits 1 on any mismatch.

### Image (`carve_images_place.py`, `internal/examine/testdata/carve/carve-images.*`)

`carve-images`: 1 MiB raw (no partition table, no filesystem), pre-filled with `MINUTIAE-CARVE-FILL-`, 71,763 bytes
gzipped. The 18 objects sit at 512-aligned offsets (state `placed`); the generator asserts the fill carries none of the
3E and 3E2 magics, the bytes at every `image_offset` hash to the object, every expected family is present, and no header
of the extended set sits at any other 512-aligned offset than an object start, a control start or a quote. Controls
(`carve-images.expect.json`, same schema as `carve.expect.json` with one image):

- `text`: `quoted-signatures.txt`, 12 blocks of prose that quote `BM`, the eight TIFF magics, `00 00 01 00`, `00 00 02 00`
  and the 12-byte JPEG XL signature at 512-aligned starts, each followed by prose;
- `truncated`: the first 60% of `bmp-v3-24.bmp`, `tiff-le.tif`, `ico-dib.ico` and `jxl-container.jxl`;
- `random`: 4 KiB of seeded random data starting with `BM` and another starting with `00 00 01 00`; the generator
  re-seeds until no other header of the extended set (its `HEADERS` table holds the 3E and 3E2 magics) sits at a
  512-aligned position inside them.

### Reproducibility

`gen.sh carve-images` run twice gave byte-identical objects, image and oracles (every file compared with `cmp`), so the
class is "regenerate together" only for the image-and-oracle pair. `gen.sh carve` in the extended image writes the same
objects and the same `carve-fat12` and `carve-raw` as committed, but `carve-ext4` differs from the committed file (the
oracle's `image_sha256` too): blocks 34 and 35 (35 bytes) of the 8 MiB image. The same happens in the unextended
3E image rebuilt from the committed `Dockerfile.carve`, and two runs of the extended image agree with each other, so the
3E ext4 image is not reproducible across hosts or Docker runs (a pre-existing property, probably the lazily
initialised inode table; see the open 3E carry-over m3). The committed 3E files were therefore left as they are.

## Adding a fixture

1. Add `<name>.sh` taking the output directory as `$1`; source `lib.sh` and
   wrap commands whose invocation belongs in the oracle with `run`.
2. Register it in `gen.sh`.
3. Keep images small: a few hundred KiB compressed at most. The raw size is set by
   the filesystem (the smallest FAT32 image is 34 MiB, see above; every other fixture
   is at most 16 MiB raw).

## DDL provenance (Android telephony, plan 4D)

The eight snapshots in `tools/fixtures/schemas/android-telephony/*.sql` are cross-checked by
`tools/fixtures/ddl_crosscheck.py` against the public provider sources at AOSP tag
`android-14.0.0_r1` (the nearest `android-14.0.0_r*` tag present in every repository; the
script is run with `py -3 -I <sourcedir> <schemasdir> --write-report ...`). Commits:
`platform/packages/providers/TelephonyProvider` a1e5ac7164cbb4556226279de386518c5814c115,
`platform/packages/providers/ContactsProvider` 224cfeaf5f85106b1ca7d323403d6764b78920f0,
`platform/frameworks/base` 299fe6f5d6fc6f1af7c3411dcf4e5efdf7217368,
`platform/packages/apps/Messaging` d921817eec79a8ca2354254d9e0771a8740c5867 (only `PduHeaders.java`, see below).
The fetched files (untrusted text, kept outside the repository, never executed) and their SHA-256 are listed in
`schemas/android-telephony/CROSSCHECK.md`, which also holds one verdict row per snapshot table:

- `verified`: the snapshot is the CREATE TABLE the tag builds (`mmssms-aosp-baseline`, `calllog-features-subid`,
  `contacts-aosp-baseline`, `contacts-deleted-contacts`; generated with `--emit`, compared column by column on name,
  order and whole definition text). These replaced the earlier from-memory text, which lacked columns the tag creates
  (for example `sub_id`, `creator`, `text_only`, `error_code DEFAULT -1`, `raw_contacts.account_id` instead of
  `account_name`/`account_type`, `data.hash_id`, 36 `raw_contacts` and 54 `calls` columns) and so did not match it.
  `data15` is declared TEXT by the source although it holds BLOB values.
- `historical`: older or reduced variants (`mmssms-aosp-subid-alter`, `mmssms-oem-extended`,
  `calllog-pre-presentation`, `calllog-in-contacts2`) that only use columns a CREATE TABLE of the same sources defines
  or that the upgrade code adds with ALTER TABLE ADD COLUMN (each with its file:line in CROSSCHECK.md). The three
  `mmssms-oem-extended` vendor columns are invented on purpose. `ContactsDatabaseHelper.java` no longer creates a
  `calls` table at this tag (line 2687 says it was extracted), so `calllog-in-contacts2` is the layout of older
  releases built from the call log columns, not a definition of the tag.
  A historical snapshot is checked on column names only: the historical definitions (column affinity, the
  `DEFAULT` values such as `error_code DEFAULT 0`, `AUTOINCREMENT` on the key) are not compared with the tag's
  text, which differs from them.
- `no-public-source`: none.

Constants, checked by reading the fetched files (file:line at the tag): `Telephony.java` `Sms.MESSAGE_TYPE_*` lines
139-157 (0 all, 1 inbox, 2 sent, 3 draft, 4 outbox, 5 failed, 6 queued); `Telephony.java` `BaseMmsColumns.MESSAGE_BOX_*`
lines 1477-1487 (0 all, 1 inbox, 2 sent, 3 drafts, 4 outbox, 5 failed); `CallLog.java` `Calls.*_TYPE` lines 862-878
(1 incoming, 2 outgoing, 3 missed, 4 voicemail, 5 rejected, 6 blocked, 7 answered externally), `PRESENTATION_*` lines
936-944 (1 allowed, 2 restricted, 3 unknown, 4 payphone, 5 unavailable), `FEATURES_VIDEO` line 888 (1 << 0);
`ContactsContract.java` `CommonDataKinds.Im.PROTOCOL_*` lines 6940-6985 (-1 custom, 0 AIM, 1 MSN, 2 Yahoo, 3 Skype,
4 QQ, 5 Google Talk, 6 ICQ, 7 Jabber, 8 NetMeeting); `Phone.TYPE_*` lines 6332-6351 (1 home, 2 mobile, 3 work,
4 fax work, 5 fax home, 6 pager, 7 other, 8 callback, 9 car, 10 company main, 11 ISDN, 12 main, 13 other fax,
14 radio, 15 telex, 16 TTY/TDD, 17 work mobile, 18 work pager, 19 assistant, 20 MMS); `Email.TYPE_*` lines 6606-6609
(1 home, 2 work, 3 other, 4 mobile); `StructuredPostal.TYPE_*` lines 6757-6759 (1 home, 2 work, 3 other);
`Website.TYPE_*` lines 7667-7673 (1 homepage, 2 blog, 3 profile, 4 home, 5 work, 6 FTP, 7 other).
The MMS address types come from `PduHeaders.java`, which is not in `frameworks/opt/mms` at this tag (no such
repository) nor in `frameworks/opt/telephony`; the copy in `packages/apps/Messaging`
(`src/com/android/messaging/mmslib/pdu/PduHeaders.java`, same tag) gives FROM 0x89 = 137 (line 38), TO 0x97 = 151
(line 54), CC 0x82 = 130 (line 31) and BCC 0x81 = 129 (line 30). The plan brief had CC and BCC swapped (written from
memory); the public source wins (ruling T42), and the mapper and the oracle of the owning task follow it.

## DDL provenance (Chromium history, plan 4F)

The four snapshots in `tools/fixtures/schemas/chromium/*.sql` are cross-checked by
`tools/fixtures/ddl_crosscheck_chromium.py` against the public Chromium sources at release tag
`154.0.8037.100` (the newest Stable release at least 14 days old on 2026-10-24, picked from the Chromium release
dashboard; it resolves to chromium/src commit `81ab43db91f352ce9134362efe32529b9761c4eb`). The fetched files (untrusted
text, kept outside the repository, never executed or imported; the script tokenises them as text) and their SHA-256 are
listed in `schemas/chromium/CROSSCHECK.md`. To re-run, fetch each listed path with
`curl -fsS "https://chromium.googlesource.com/chromium/src/+/refs/tags/154.0.8037.100/<path>?format=TEXT" | base64 -d > <basename>`
into one empty directory, then:

```
py -3 -I tools/fixtures/ddl_crosscheck_chromium.py <srcdir> tools/fixtures/schemas/chromium \
  --tag 154.0.8037.100 --commit 81ab43db91f352ce9134362efe32529b9761c4eb --taken 2026-10-24 \
  --subst name=urls --rename visits_tmp=visits --write-report tools/fixtures/schemas/chromium/CROSSCHECK.md
```

(`--emit TABLE[:LINE]` prints a table's one-line CREATE from the sources; `--subst` gives the temporary-table name
parameter of `urls`; the report keeps its hand-written notes from the `<!-- notes -->` marker on.) Snapshots are named
by role, and each header carries `-- verdict`, `-- source chromium <tag> <file>:<line>, ...` and `-- meta.version`:

- `chromium-current.sql`: `verified`, version 70 (`kCurrentVersionNumber`): `urls`, `visits`, `keyword_search_terms`,
  `downloads`, `downloads_url_chains`, `meta` and `visit_source` (never read by the parsers), each equal to one CREATE
  TABLE statement of the sources.
- `chromium-minimal.sql`: `verified`, version 70: the current `urls`, `visits`, `meta` only.
- `chromium-mid.sql`: `historical`, `-- @phase 1` = the label for version 48 (the `visits` table as the migration builds it before
  adding `opener_visit`), `-- @phase 2` = the ALTER that migration runs (version 49). Statements are source text of
  migration code under a temporary table name; phase 1 combines the `visits_tmp` shape with the tag's current downloads
  text and matches no real file (never a real version 48 database); deviations are in the notes of CROSSCHECK.md.
- `chromium-old.sql`: `historical`, `-- @phase 1` alone, without the downloads tables (a synthetic omission, stated in
  the notes).

`verified` means the statement equals the tag's source text after whitespace collapse; `historical` means it equals
migration-code text and describes an older shape. The Constants table of CROSSCHECK.md (header
`| enum | int | name | source |`) is written by the script from the enums and macros: the page transition core values
and qualifier masks, the history database integers of download state, danger type and interrupt reason (the history
database stores plain casts of its own enums, which differ from the in-memory danger enum at 18, 24 and 25), the
history version numbers and the migration that adds `visits.opener_visit` (48 to 49).

## Browser fixtures (plan 4F)

`tools/fixtures/browser_chromium.py` is a family module of `telephony_gen.py` (same driver, same shared helpers, host
Python `sqlite3` only, no Docker):

```
py -3 tools/fixtures/telephony_gen.py --family chromium --out internal/parsers/chromium/testdata \
    --pins-go internal/parsers/chromium/pins_test.go --pins-package chromium_test
```

The oracle restates the plan's Chromium mapping rules in Python, takes the transition, download state, danger and
interrupt names from the Constants table of `schemas/chromium/CROSSCHECK.md` at generation time, and reads every stored
value back from the engine on a copy of the finished files. Databases are byte-reproducible; the `-wal` of
`current-wal` holds salts that differ on every run. The synthetic scenario rows are literal in the module.

| Variant (`internal/parsers/chromium/testdata/`) | DDL snapshot | Remote path (browser, profile) | Holds |
|---|---|---|---|
| `current` | `chromium-current.sql` | `/data/data/com.android.chrome/app_chrome/Default/History` (chrome, Default) | 11 `urls` (visitless, sentinel time, 100 KiB data URL, invalid UTF-8 and NUL, empty and missing titles, bidi and ZWJ, empty url, wrong storage class, `hidden` 2), 22 `visits` (typed with qualifiers, negative server-redirect transition, invalid and sentinel times, unknown core, out-of-range transition, dangling and empty-url visits, synced, durations, TEXT time, opener, external referrer, unknown qualifier bits), 5 `keyword_search_terms`, 8 `downloads` with `downloads_url_chains` (out-of-order, gaps, no chain, no target and no chain, unknown state and danger, obsolete interrupt 32, 5000-byte path) and `meta` |
| `current-wal` | `chromium-current.sql` | as `current` | the `current` rows, then a killed writer commits 3 visits and 1 download that exist only in the `-wal` and edits the title of URL 1 there |
| `mid-upgraded` | `chromium-mid.sql` | `/data/data/com.microsoft.emmx/app_chrome/Default/History` (edge, Default) | rows before and after the phase 2 `ALTER` (`opener_visit` absent on the old visits); phase 1 matches no real file and the variant is synthetic data, not a real version 48 or 49 database |
| `old` | `chromium-old.sql` | `/data/user/10/com.brave.browser/app_chrome/Profile 1/History` (brave, Profile 1) | synthetic: no `downloads` tables |
| `minimal` | `chromium-minimal.sql` | `/data/data/com.example.reader/app_webview/Default/History` (webview, Default) | `urls`, `visits`, `meta` only; the REAL `visit_count` cells 1.25 (URL 1, joined by its visits) and 2.5 (visitless URL 2) give the Chromium `_ieee` path an independent oracle (4H; only this variant was regenerated, with the 3.53.4 host SQLite, the others keep their committed bytes) |
| `chromium-deleted` | `chromium-current.sql` | chrome, Default; 45 visits with `urls` rows (a 240-byte external referrer each), 24 search terms, 18 downloads; page 1024, `secure_delete = OFF`; visits 31 to 45, terms 13 to 24 and downloads 10 to 18 deleted, `urls` 31 to 40 with their visits, the chain rows of the odd deleted downloads | whole freed pages: the typed recovery oracle lists the freelist rows (`fit`, 60): visits 41 to 45 typed, the visits of 31 to 40 whose page was freed under `unmapped` (`urls`: their `urls` rows are gone, 4F-R4), the terms (13 to 18 with a live URL, 19 to 24 without) and the downloads (with the chain of the even ids only); the live join is read from the final `urls` and `downloads_url_chains` rows (4G-R8). 4.4 KiB gzipped, oracle 53 KiB |

Facts of the scenario: `downloads_url_chains` has `PRIMARY KEY (id, chain_index)`, so no conforming file holds a repeated
chain index (the oracle states `duplicate-index` for a hostile file; Go tests build one in memory). The oracle chooses
(and the parser of Tasks 3 and 4 follows) the raw vocabulary and the schema-note column order listed in the module
docstring.

## Safari fixtures (plan 4F)

`tools/fixtures/browser_safari.py` is a family module of `telephony_gen.py` (host Python `sqlite3` only, no Docker).
There is no public source for Safari's `History.db`: `schemas/safari/safari-current.sql` and
`safari-no-tombstones.sql` are written from memory (`-- verdict no-public-source`, `-- source memory`), and
`schemas/safari/CROSSCHECK.md` says so per table. The fixtures prove that the parser reads the remembered layout, not
that a real database has it (`docs/limitations.md`).

```
py -3 tools/fixtures/telephony_gen.py --family safari --out internal/parsers/safari/testdata \
    --pins-go internal/parsers/safari/pins_test.go --pins-package safari_test
```

The oracle states the scenario rules in Python and reads every stored value back from the engine on a copy of the
finished files. A Safari fixture is bundled as an iOS artifact (`parsertest.BundleIOS`) at
`/private/var/mobile/Library/Safari/History.db` (logical `ios:HomeDomain/Library/Safari/History.db`). Databases are
byte-reproducible except the `-wal` of `current-wal`, whose salts differ on every run: a WAL pin never regenerates
byte-for-byte, so a regeneration rewrites the pins with the files.

| Variant (`internal/parsers/safari/testdata/`) | DDL snapshot | Holds |
|---|---|---|
| `current` | `safari-current.sql` | all four tables; 6 items, 17 visits (sentinel and out-of-range times, the year 2100, nanosecond rounding, a dangling visit, wrong storage classes), 5 tombstones, a 100 KiB data URL |
| `current-wal` | `safari-current.sql` | the `current` rows, then three visits and one tombstone that exist only in the `-wal` |
| `no-tombstones` | `safari-no-tombstones.sql` | the older shape without `history_tombstones` (the schema note `table.history_tombstones = absent`) |
| `deleted` | `safari-current.sql` | 45 visits on 45 items (a 240-byte title each, fractional visit times so a REAL stays a REAL), page 1024, `secure_delete = OFF`; visits 31 to 45 deleted, items 31 to 40 with them | whole freed pages: the typed recovery oracle lists visits 41 to 45 typed (`fit`, 60) and the visits of 31 to 40 whose page was freed under `unmapped` (`history_item`: their item is gone, 4F-R4). 2.8 KiB gzipped, oracle 12 KiB |

The unmapped `history_items` columns (`domain_expansion`, `daily_visit_counts`, `weekly_visit_counts`,
`autocomplete_triggers`, `should_recompute_derived_visit_counts`, `visit_count_score`) are stated as the schema note
`unmapped_columns.history_items`. Both oracles (Chromium and Safari) state a `summary` only for a plain ASCII text of
at most 80 characters; the other summaries are pinned against the shared summarizer by a Go unit test.

## Telephony fixtures (plan 4D)

`tools/fixtures/telephony_gen.py` builds the Android telephony databases with the host Python's bundled `sqlite3`
(Python 3 only: no Docker, no kernel, no mounts; `py -3` on Windows, `python3` on Linux and macOS):

```
py -3 tools/fixtures/telephony_gen.py --family mmssms --out internal/parsers/androidmms/testdata \
    --pins-go internal/parsers/androidmms/pins_test.go --pins-package androidmms_test
py -3 tools/fixtures/telephony_gen.py --family mmssms --out <dir> --variant utf16 hot-journal   # some variants
py -3 tools/fixtures/telephony_gen.py --family mmssms --check                                  # generate, discard
py -3 tools/fixtures/telephony_gen.py --family calllog --out internal/parsers/androidcalllog/testdata \n    --pins-go internal/parsers/androidcalllog/pins_test.go --pins-package androidcalllog_test
```

`--pins-go` writes the complete, already formatted `fixturePins` table (the SHA-256 of every decompressed file) and needs
every variant. `telephony_common.py` holds the shared helpers, `telephony_mmssms.py` the scenario rows and the oracle.

The oracle is the scenario oracle of spec 10.3: Python restates the mapping rules and reads the stored values back
from the engine on a COPY of the finished files (a WAL or hot journal is applied to the copy, never to the shipped
bytes), so a record is expected from what the engine says is in the database, not from what the generator meant to
write. It shares no code with the Go parsers. `expect.json` names the engine (`generator.sqlite`) and the SHA-256 of
each file; the database header differs between SQLite versions, so a fixture is regenerated together with its oracle
and its pin. Databases are byte-reproducible; a WAL or journal holds salts drawn from the engine's PRNG and differs on
every run. MMS address types follow the public `PduHeaders.java` (137 from, 151 to, 129 bcc, 130 cc; ruling T42); the
fixture rows keep the raw type codes.

| Variant | DDL snapshot | Database state | What it exercises |
|---|---|---|---|
| `aosp-baseline` | `mmssms-aosp-baseline.sql` | plain database | 22 `sms` and 6 `pdu` rows: every `type`, sentinel, seconds-in-ms and year-2100 dates, NUL and invalid UTF-8, 300 KiB body, address kinds, missing thread and recipient rows, MMS parts, attachments (one present, others unresolved), roles `from,to,to,cc,bcc,member` |
| `aosp-subid-alter` | `mmssms-aosp-subid-alter.sql` | rows written before and after `ALTER TABLE ADD COLUMN` (`@phase 1`) | `sub_id`, `creator`, `text_only` appear mid-history |
| `oem-extended` | `mmssms-oem-extended.sql` | plain | three invented vendor columns: `unmapped_columns.sms` |
| `utf16` | `mmssms-aosp-baseline.sql` | page size 1024, UTF-16LE text | the text decoding path |
| `av-freelist-512` | `mmssms-aosp-baseline.sql` | page size 512, `auto_vacuum=2`, 151 rows deleted | freelist pages |
| `wal-uncheckpointed` | `mmssms-aosp-baseline.sql` | WAL left by a killed writer (`os._exit`) | rows only in the WAL; an edited row (`file: wal`) |
| `hot-journal` | `mmssms-aosp-baseline.sql` | rollback journal left by a killed writer | the `journal-hot` reader warning; the oracle shows the rolled-back rows |
| `mmssms-pdu-deleted` | `mmssms-aosp-baseline.sql` | page size 512, `secure_delete = OFF`: 40 `sms` and 40 `pdu` (with `addr` and `part`) rows, `pdu` 11 to 30 and `sms` 10 to 30 deleted whole-page, a decoy table of exactly the `sms` shape filled with 30 rows and dropped | freelist rows of `pdu` whose addresses are gone from live (`participants_unknown`); the decoy's rows, which a strict fit can only attribute to `sms` (4G-R23); at most 64 KiB gzipped (3.7 KiB) |

### Typed recovery oracle (plan 4G, `--recover-oracle`)

```
py -3 tools/fixtures/telephony_gen.py --family mmssms --recover-oracle --out internal/parsers/androidmms/testdata
py -3 tools/fixtures/telephony_gen.py --family calllog --recover-oracle --out internal/parsers/androidcalllog/testdata
py -3 tools/fixtures/telephony_gen.py --family contacts --recover-oracle --out internal/parsers/androidcontacts/testdata
py -3 tools/fixtures/telephony_gen.py --family chromium --recover-oracle --out internal/parsers/chromium/testdata
py -3 tools/fixtures/telephony_gen.py --family safari --recover-oracle --out internal/parsers/safari/testdata
py -3 tools/fixtures/telephony_gen.py --family ios_calls --recover-oracle --out internal/parsers/ioscalls/testdata
py -3 tools/fixtures/telephony_gen.py --family ios_sms --recover-oracle --out internal/parsers/iossms/testdata
```

writes `<variant>.recover.expect.json` for every variant that has a scenario (`av-freelist-512`, `wal-uncheckpointed`,
`hot-journal`, `mmssms-pdu-deleted`; `calllog-deleted`, `calllog-wal-edit`; `contacts-deleted`, `contacts-wal-edit`; `chromium-deleted`; Safari `deleted`; `ios_calls` `coredata-deleted`, `legacy-deleted`; `ios_sms` `ios17-deleted`, `ios17-wal`; `ios_addressbook` `deleted`, see its section below): what the typed recovery pass must make of the fixture. It is computed from the
COMMITTED files of the variant, never from Go output: `sqlite_oracle.build_history` (the independent page walker of the
SQLite fixtures) finds in the page images the versions the scenario says should be history (`wants`: deleted rows,
pre-update versions, interrupted versions) and gives method, relation, basis (`fit` with the claimed table as label on
the freelist, `schema` otherwise), origin, confidence (`min(method base, basis cap)`) and the cell; the scenario oracle
(`expect_sms`, `expect_pdu`) then states the typed record for those values, with its joins read from the LIVE view
(4G-R8). `written` lists the versions the scenario stored that occur in some history page image: a typed record may carry
only such a version. The variant is regenerated in a scratch directory only to obtain the scenario; the committed files
are never rewritten and their SHA-256 must equal the one in `<variant>.expect.json`. `--check` also builds the oracle of
the freshly generated files. Sizes: `av-freelist-512` 194 KiB, `hot-journal` 160 KiB (every interrupted version is a want, checked by digest; every 14th keeps a full record
), `mmssms-pdu-deleted` 67 KiB, `wal-uncheckpointed` 5 KiB, `calllog-deleted` 51 KiB, `calllog-wal-edit` 4 KiB, `contacts-deleted` 26 KiB, `contacts-wal-edit` 5 KiB, each at most 200 KiB. A scenario with a WAL or a journal is a separate variant from one with freelist pages: the page walker reads the freelist only of a lone database (with a companion the free pages are not known to be free), so `calllog-deleted` (100 calls, 21 to 80 deleted, 1024-byte pages) and `calllog-wal-edit` (call 3 edited, call 7 deleted, call 13 added in an uncheckpointed WAL) are two fixtures, and so are `contacts-deleted` and `contacts-wal-edit`. `contacts-deleted` (30 raw contacts on 512-byte pages with their `data` rows, contacts 7 to 30 deleted; contact 12 has no name, no source id and no data) lists the nameless contact under `unmapped` (`identifies nobody`); it also frees 100 tombstones, which are deliberately not wanted: a freed `[rowid, integer]` record fits several live tables, so the library cannot name its table and they stay generic `db_row` records. The typed tombstone case is `contacts-wal-edit` (raw contact 2 renamed, tombstone 1001 re-timed and tombstone 1002 deleted in an uncheckpointed WAL: basis `schema`, 75). Each new fixture is at most 64 KiB gzipped.

`WITHOUT ROWID` tables (plan 4I6c Task 3, the first one claimed being Telegram iOS `t4`): `Scenario(claimed, ...,
without_rowid={table: (primary-key column, ...)})` makes `snap` return `[(None, row)]` for such a table and stamps its
wants with `without_rowid` and `pk` (the record indexes of the primary-key columns). The record of such a table holds
its key first, in the engine's key order, so `pk_of` refuses a declared key that is not the engine's primary-key
index in its order (`pragma index_list`/`index_xinfo`, read by `snap`), a key that does not lead the columns, and a
table with the rowid alias column. `build_history` then also reads index-leaf (`0x0A`) images and matches only those
wants there (and only the other wants on table leaves, `0x0D`); such a version has `rowid` `null`, and its relation
is decided by the primary-key values against the live rows, keyed by that value tuple. Only BINARY key columns are
modelled: `build_history` reads each key column's collation from the engine (the same pragmas, on a copy of the
files) and refuses any other. `written` keys such versions by `(table, key values)` and finds them on index leaves;
`engine_view` returns such a table's rows without a `rowid`. A history version on an interior page (`0x02`) of such a
table is not looked for, as the Go reader skips index-interior images and counts their cells
(`internal/sqlitefile/rows.go:220-221`, `InteriorSkipped`). `py -3 -I tools/fixtures/telephony_common.py --self-test`
(exit 0, or 1 with the failed checks) builds on 1024-byte pages a store with a rowid table and `WITHOUT ROWID` tables
(an overflowing index-leaf value, a two-column key, a NOCASE column outside the key), deletes and rewrites rows in a
WAL and checks the history, `written`, that an unflagged want is never taken from an index leaf, and the refusals (a
NOCASE key, a reordered key, an alias column, a key that does not lead); `TestRecoverOracleModelsWithoutRowid` runs it.

Residue expectations (plan 4I6d Task 7, ruling BC2): `<variant>.residue.expect.json` is the oracle of the host's
residue runner (`resrun`), compared by `parsertest.AssertResidueMapsLiveRows`. The scenario oracle states, per residue
version, a finding `{"table", "rowid", "blob_offset", "relation", "method", "notes", "record"}` whose record is the
expected record or `Unmapped(reason)`; `telephony_common.residue_expect(variant, files, mappings, findings, notes,
warnings)` adds to each record the live cell of its row (`live_cells(files, table)`: the rowid table walked through
`sqlite_oracle.State` and `walk`, giving `file`, `page`, the cell's file `offset` and `length`, and `frame`, the
1-based WAL slot of the page, 0 in the database file), the method's base confidence (`RESIDUE_BASE`, restating
`resrun.BaseConfidence`: `fts5-segment-residue` 50), origin `live-structure`, basis `schema` and `record_digest`; an
`Unmapped` finding becomes an `unmapped` entry `{"table", "rowid", "blob_offset", "file", "frame", "contains"}`, at
the file and frame of the same live cell, so the kit matches its report by the exact locator. Refused: a finding
whose row is not live, whose live cell lies in a hot journal (`live-structure` facts name a cell of the database file
or the WAL only) or whose method is not in `RESIDUE_BASE` (the host would skip it), and two findings at one locator
(table, rowid, blob offset), which one emitted version would satisfy. `write_residue_expect(out_dir, variant, obj)`
writes it in the canonical form of `write_recover_expect` (both through `write_oracle`). The self-test case
(`--self-test`, run by `TestRecoverOracleModelsWithoutRowid`) builds a WAL-mode store with
`d(id INTEGER PRIMARY KEY, block BLOB)`: a checkpointed row is `file db`, `frame 0`; a row only in the WAL is
`file wal` with the frame whose page image holds its cell. It also builds a hot-journal store (a killed writer with a
spilling cache) and requires a finding in a cell of the journal to be refused.

`telephony_calllog.py` holds the call log scenario rows and oracle. Its first three variants are lone databases (no WAL, no
journal), so the oracle states the db path as `source_path` of every row (rulings T48, T51): `in-contacts2` states the
`contacts2.db` path, the other two the `calllog.db` path. `calllog-deleted` is a lone database too; `calllog-wal-edit` has a WAL, so the oracle states no path and the comparer derives it from the file role.

| Variant | DDL snapshot | Database state | What it exercises |
|---|---|---|---|
| `features-subid` | `calllog-features-subid.sql` | plain, 31 `calls` rows | every `type` 1 to 7 and 99, outgoing calls with duration 0, NULL and negative, hidden numbers (`presentation` 2, 3, 4), sentinel and year-2100 dates, a 4e9 s duration, `features` video, an ICCID-length and a decimal `subscription_id`, invalid UTF-8 in `number` and `name`, a BLOB `subscription_id`, a duration of 2^53+1 (not exactly a float64), and `subscription_id` text that Python `int()` accepts but `ParseInt` refuses (a non-ASCII digit, an underscore, 34 bytes) and a negative one; every refused text is flagged `unknown_columns.subscription_id = "unparseable"` (T66) |
| `pre-presentation` | `calllog-pre-presentation.sql` | plain, 16 rows | a table without `presentation`, `features`, `is_read`, `countryiso`, `geocoded_location` and `subscription_id` |
| `in-contacts2` | `calllog-in-contacts2.sql` | plain, 9 rows, path `contacts2.db` | the call log inside the older contacts database |
| `calllog-deleted` | `calllog-features-subid.sql` | 100 rows, page 1024, `secure_delete = OFF`, calls 21 to 80 deleted (40 live) | whole freed pages: the typed recovery oracle lists the freelist rows (`fit`, 60) |
| `calllog-wal-edit` | `calllog-features-subid.sql` | 12 rows plus a `-wal` that is never checkpointed (call 3 edited, call 7 deleted, call 13 added) | the database-file versions under the WAL: call 3 `superseded-version`, call 7 `absent-from-live` (75) |

`telephony_contacts.py` holds the contacts provider scenario rows and oracle (`py -3 tools/fixtures/telephony_gen.py --family contacts
--out internal/parsers/androidcontacts/testdata --pins-go internal/parsers/androidcontacts/pins_test.go --pins-package androidcontacts_test`).
Its eight variants are lone databases (the sixth, `duplicate-keys`, carries an empty `-wal`, so the oracle states no path for its
rows and the comparer derives it from the file role), so the oracle states the `contacts2.db` path as `source_path` of every row
(rulings T48, T51). The oracle also pins the summary (display name and first phone through the summarizer's rules, a bidi or
format character shown as `<U+XXXX>`; a name it does not restate is left unpinned, T81). The oracle restates the `contact` mapping of spec 9.3 (one record per `raw_contacts` row, `data` rows typed through
`mimetypes`, every `dataN` read as text, `deleted_contacts` tombstones) and reads every stored value back from the engine. The
snapshot declares `COLLATE PHONEBOOK`, which the platform registers; the generator registers a stand-in collation (no index uses it).
The pinned tag's `raw_contacts` has no `account_name`, `account_type` or time column, so the two contacts snapshots carry the
tag's `accounts` and `contacts` tables too (verbatim, CROSSCHECK.md; ruling T68) and the oracle follows the joins (T69): the
account comes only from `accounts` through `raw_contacts.account_id` (inline `account_name`/`account_type` count only on a
schema that has them); a NULL `account_id` is no account, an `account_id` with no `accounts` row is stated
(`raw.account_state = "no-accounts-row"`), never "no account". The time is the AGGREGATE contact's
`contacts.contact_last_updated_timestamp` through `raw.contact_id`: it is stated as `times.aggregate_last_updated` with
`raw.contact_last_updated_source`, never as `Record.Time` (it is not the raw contact's own modification time); a NULL
`contact_id` is `raw.aggregate_state = "no-contact-id"`, a dangling one `"no-contacts-row"`, never zero (T72). A join that cannot be
decided (a missing `accounts` or `contacts` table, or unreadable pages) puts the table name in `raw.join_undecided`; a fixture cannot
force that, so the parser's own tests build such databases in memory (as they do for a joined cell of the wrong storage class,
`raw.joined_unknown_columns`, and for a variant without `account_id` or `contact_id`, `raw.account_state = "no-account-id-column"` /
`raw.aggregate_state = "no-contact-id-column"`; the oracle states these branches too, though no fixture reaches them). The scenario's dangling aggregate id and the cut-off below
which `Builder.contact` creates a `contacts` row are the named constants `DANGLING_CONTACT_ID` and `FIRST_DANGLING_CONTACT` (T74).

| Variant | DDL snapshot | Database state | What it exercises |
|---|---|---|---|
| `aosp-baseline` | `contacts-aosp-baseline.sql` | plain, 13 `raw_contacts` (12 records plus 1 warning for the contact that identifies nobody), 20 `data` rows for contact 1, 3 `accounts`, 11 `contacts` | accounts: two distinct, a NULL `account_id` (no account) and a dangling one (`no-accounts-row`); aggregate times: valid, zero (sentinel), year 2100 (invalid), a NULL `contact_id` (`no-contact-id`) and a dangling one (`no-contacts-row`); every mimetype, labels (named, custom, unknown type), a skipped empty value, a second name and organization row, an IM with the custom marker and AIM, a photo, a dangling `mimetype_id`, a `group_membership` row, a deleted contact, a tombstone-shaped contact (no name, source id), a contact that identifies nobody (a warning), NUL and invalid UTF-8 (`raw.text_flags`), a 400-digit number |
| `deleted-contacts` | `contacts-deleted-contacts.sql` | plain, 2 contacts and 2 `deleted_contacts` rows | the tombstones (a valid and a zero deletion time) |
| `multi-account` | `contacts-aosp-baseline.sql` | plain, 3 raw contacts of one person (one aggregate contact) | three distinct accounts (google, samsung, whatsapp with a `data_set`), one record per raw contact, one aggregate time |
| `unicode-rtl` | `contacts-aosp-baseline.sql` | plain, 4 contacts | Hebrew, Arabic with a right-to-left override, CJK and emoji names and labels |
| `huge-contact` | `contacts-aosp-baseline.sql` | plain, 1 contact with 1200 phones, 1100 e-mails and 130 notes | the list cap of 1000 and the note cap of 100 with their `_total` and `_truncated` counters |
| `contacts-deleted` | `contacts-deleted-contacts.sql` | 512-byte pages, `secure_delete = OFF`, 30 raw contacts with `name` and `phone` data rows and 130 tombstones; raw contacts 7 to 30 (with their data rows) and tombstones 1030 to 1129 deleted | the typed recovery oracle: freelist rows of `raw_contacts` (`fit`, 60), recovered contacts without phones (their data is gone from the live view), the nameless contact 12 unmapped, freed tombstones left generic |
| `contacts-wal-edit` | `contacts-deleted-contacts.sql` | 4 raw contacts, 3 tombstones, plus a `-wal` never checkpointed (contact 2 renamed, tombstone 1001 re-timed, tombstone 1002 deleted) | the database-file versions under the WAL for both claimed tables (`schema`, 75) |
| `duplicate-keys` | `contacts-aosp-baseline.sql`, with `accounts` and `contacts` re-created with a plain `_id integer` column (T79) | plain plus an empty `-wal`, 3 raw contacts, 3 `accounts` rows (key 1 twice), 4 `contacts` rows (key 1 three times) | a join key naming several rows: `raw.join_undecided = ["accounts","contacts"]` with `raw.join_duplicate = {"accounts":2,"contacts":3}`, no account and no time; a unique key and a dangling one beside it. The empty `-wal` makes the probe (which refuses a table without the rowid alias) defer to Parse |

The DDL snapshots and their public sources: `schemas/android-telephony/CROSSCHECK.md` (see "DDL provenance" above).

## iOS formats provenance (plan 4E)

The nine snapshots in `tools/fixtures/schemas/ios/*.sql` (the iOS backup `Manifest.db`, `sms.db` in three variants,
`CallHistory.storedata`, the legacy `call_history.db`, `AddressBook.sqlitedb` in two variants and
`AddressBookImages.sqlitedb`) are written from memory. No public source defines these schemas, so every header says
`-- Source: memory (...) (verdict no-public-source)` and every table has a `no-public-source` row in
`schemas/ios/CROSSCHECK.md`. Nothing was compared with a definition, and no real device database was used; the fixtures
generated from them prove only that a parser reads the remembered layout (real data is plan 4H). Each snapshot is
listed by name in `docs/limitations.md` ("iOS schemas and backup formats are from memory").

What was checked, and against what (fetched 2026-10-25 into the scratch directory, untrusted text, never built or run):

- `IsEncrypted` of `Manifest.plist`: `verified` against libimobiledevice, tag `1.3.0` (commit
  `15f8652126664e3a4b980e5d1c039b9053ce8566`), `tools/idevicebackup2.c` (SHA-256
  `41472f454209082f1c02469b04f25261d70c19f03124710efb6950f7876365cf`): the key is looked up in the top-level
  dictionary and used only when it is a boolean. That tool reads no `Manifest.db`, so `backup-manifest.sql` stays
  `no-public-source`. The tool treats an absent or non-boolean value as "not encrypted"; Minutiae reports it as unknown.
- The typedstream layout of `attributedBody` (plan 4E Task 4b): header, integer tags `0x81` and `0x82`, the class-record length byte and the NSString `+` encoding are `verified` against the MIT-licensed Ruby library uetchy/typedstream (commit `9a7fe5af785cd43c97f99e31da8f6784ba277ef5`, fetched 2026-10-25, never built or run); `0x83` and the NSMutableString and NSAttributedString layouts have `no-public-source`. One public sample, an NSString archive made by Apple's NSArchiver, is `internal/decode/typedstream/testdata/public-sample.typedstream` (`PROVENANCE.md`, MIT, `TestExtractTextOnAPublicSample`).

Command line: `curl -fsS https://raw.githubusercontent.com/libimobiledevice/libimobiledevice/1.3.0/tools/idevicebackup2.c
> idevicebackup2.c`, then `grep -n IsEncrypted idevicebackup2.c`. The guard is `TestIOSDDLSnapshotsStateTheirProvenance`
(`internal/archtest/ios_ddl_test.go`).

## iOS fixtures (plan 4E)

`ios_common.py` holds what the iOS generators (`ios_sms.py`, `ios_calls.py`, `ios_addressbook.py`, loaded by
`telephony_gen.py` when present) share: Cocoa conversions to RFC 3339 (seconds and nanoseconds, 1970..2100, the
sentinels), the backup file ID and remote path (`sha1(domain + "-" + relativePath)`), the canonical-path rule of
4E-R42, a typedstream encoder written from the layout in `internal/decode/typedstream/typedstream.go` (not from the Go
test builder), binary-plist and minimal NSKeyedArchiver writers, and `real_cells` (a non-finite REAL is stated as
`<col>_ieee` plus `<col>_status` `invalid`). Self-checks: `py -3 -I tools/fixtures/ios_common.py`. The `images` and
`images_wal` roles write `<name>.images.db.gz` and `<name>.images.db-wal.gz`.

### ios-calls (plan 4E, Task 11)

`ios_calls.py` is a family module of `telephony_gen.py` (host Python `sqlite3` only, no Docker; the family name is
`ios_calls`). The layouts of `CallHistory.storedata` and `call_history.db` are written from memory (4E-R13), so the
fixtures prove that the parser reads the remembered layout and nothing about a real database. The oracle restates
rulings 4E-R21, R22 and R35 and the "Mapping contract ios.calls" in Python from what the generator wrote; it shares no
code with the Go parser. The `coredata-wal` WAL carries a random salt, so it differs on every regeneration: regenerate
the files, the oracle and the pins together.

```
py -3 tools/fixtures/telephony_gen.py --family ios_calls --out internal/parsers/ioscalls/testdata \
    --pins-go internal/parsers/ioscalls/pins_test.go --pins-package ioscalls_test
py -3 tools/fixtures/telephony_gen.py --family ios_calls --check
```

| Variant (`internal/parsers/ioscalls/testdata/`) | DDL snapshot | Holds |
|---|---|---|
| `coredata-current` | `callhistory-coredata.sql` | 20 rows: in answered and missed, out answered, out unanswered (outcome `unknown`), `ZORIGINATED` 2; `ZCALLTYPE` 1, 8, 16, 99; three providers; `ZADDRESS` TEXT, BLOB, BLOB with trailing garbage, NULL, empty; `ZDATE` REAL, integral REAL (stored INTEGER), 0, -1, year 2100; `ZDURATION` 0, 12.5, -3, `+Inf`, 2e9, NULL; `ZREAD` 0/1/NULL |
| `coredata-wal` | `callhistory-coredata.sql` | 8 rows in the database, 3 calls only in the `-wal` (a killed writer) |
| `legacy-call-history` | `callhistory-legacy.sql` | 8 rows: Unix-seconds dates, `flags` 4, 5, 8, 1769472 (kept raw, direction unknown), a fractional REAL date, date 0, negative duration, NULL and empty address |
| `coredata-deleted` | `callhistory-coredata.sql` | page size 1024, `secure_delete = OFF`: 60 `ZCALLRECORD` rows (a 130-byte caller name, fractional `ZDURATION` so a REAL stays a REAL), rows 21 to 50 deleted; the typed recovery oracle lists the 22 typed calls (Z_PK 29 to 50) of the freed whole leaf pages (`fit`, 60), none unmapped. 1.8 KiB gzipped |
| `legacy-deleted` | `callhistory-legacy.sql` | the same on `call`: 60 rows, rows 21 to 50 deleted; the oracle lists the 20 typed calls (ROWID 31 to 50) of the freed pages. 1.5 KiB gzipped |

The `*-deleted` variants were generated with `--variant coredata-deleted legacy-deleted` on a host whose SQLite (3.53.4) differs from the one that wrote the three older variants (3.49.1); regenerating all five there changes the older files, so only the new ones were written and pinned by hand. The oracle lists fewer than the 30 deleted rows because the rebalance after the delete rewrites the page that keeps live cells, which loses the stale cells of the first deleted rows.

### ios-addressbook (plan 4E, Task 13)

`ios_addressbook.py` is a family module of `telephony_gen.py` (host Python `sqlite3` only, no Docker; the family name
is `ios_addressbook`). The layouts of `AddressBook.sqlitedb` and `AddressBookImages.sqlitedb` are written from memory
(4E-R13), so the fixtures prove that the parser reads the remembered layout and nothing about a real database. The
oracle restates the "Mapping contract ios.addressbook" and rulings 4E-R23, R24, R25 and R41 in Python from what the
generator wrote (the engine's read-back of its files; photo presence from the images database it wrote); it shares no
code with the Go parser. All variants are plain databases, so regeneration is byte-identical.

```
py -3 tools/fixtures/telephony_gen.py --family ios_addressbook --out internal/parsers/iosaddressbook/testdata \
    --pins-go internal/parsers/iosaddressbook/pins_test.go --pins-package iosaddressbook_test
py -3 tools/fixtures/telephony_gen.py --family ios_addressbook --check
py -3 tools/fixtures/telephony_gen.py --family ios_addressbook --recover-oracle --variant deleted --out internal/parsers/iosaddressbook/testdata
```

`--recover-oracle` (plan 4H) writes `deleted.recover.expect.json` from the committed `deleted.db.gz`; regenerating the
one variant is `--variant deleted --out internal/parsers/iosaddressbook/testdata` (no `--pins-go`: it needs every
variant, and the host SQLite would rewrite the other fixtures).

| Variant (`internal/parsers/iosaddressbook/testdata/`) | DDL snapshot | Holds |
|---|---|---|
| `current` | `addressbook-current.sql` | 13 persons, 12 records and one warning: names with phonetics, a stored and a composed display name, an empty stored one, organization only; phones with `_$!<Mobile>!$_`, `_$!<Home>!$_`, a custom and a dangling label; e-mails, a URL, property 13 (to `raw.other_values`); two structured addresses with `CountryCode` and an unknown key; two stores and a dangling one; three groups and non-person members; Creation/Modification dates REAL, INTEGER, 0, year 2100 and `+Inf`; a birthday kept raw; a Note with NUL; invalid UTF-8; Hebrew/Arabic with U+202E, CJK, emoji; wrong storage classes in `Kind` and `CreationDate`; a person who identifies nobody |
| `with-images` | `addressbook-current.sql` + `addressbookimages.sql` (role `images`, `with-images.images.db.gz`) | 3 persons: a thumbnail only, a full-size image only, neither (`photo.present` true, true, false) |
| `older-schema` | `addressbook-older.sql` | 4 persons without `DisplayName`, `StoreID`, `guid`, `ExternalUUID`, `ABStore`: composed names, no accounts |
| `huge-contact` | `addressbook-current.sql` | one person with 1200 phones and 1100 e-mail addresses: lists cut at 1000 with `_total` and `_truncated` |
| `deleted` (plan 4H Task 3) | `addressbook-current.sql` | 35 persons (a first and last name, a 120-byte note, one phone and one e-mail each; person 20 has none of name, organization or multi-value), 1024-byte pages, `secure_delete = OFF`; persons 11 to 35 deleted with their multi-values (the multi-values first, so the freelist trunk is not a person page; no live person follows, or the balance would overwrite the first freed page): the typed recovery oracle lists 24 typed `ABPerson` records (`fit`, 60; no phones or e-mails, the live multi-values are gone) and person 20 `unmapped` (`identifies nobody`). 2.5 KiB gzipped, oracle 31 KiB. Its `.db.gz` was written by the host SQLite of 2026-10-30; the older variants were not regenerated (a new SQLite version changes their header bytes) |

### ios-sms (plan 4E, Task 7)

`ios_sms.py` is a family module of `telephony_gen.py` (host Python `sqlite3` only, no Docker; the family name is
`ios_sms`). The layout of `sms.db` is written from memory (4E-R13), so the fixtures prove that the parser reads the
remembered layout and nothing about a real database. The oracle restates the "Mapping contract ios.sms" and rulings
4E-R14 to R20, R31 and R41 in Python from what the generator wrote: the engine's read-back of its own files on a
copy, and, for each `attributedBody`, `message_summary_info` and `payload_data` blob, the generator's own record of
what it put in (the typedstream bytes come from the Python encoder of `ios_common.py`, never from the Go test
builder). It shares no code with the Go parser and takes no value from Go output. Every variant is bundled as a
backup of `UDID1` (`BundleIOSBackup`), so a record's `source_path` is the hashed backup path of the file holding the
cell (`UDID1/3d/3d0d7e5f...`, the `-wal` for a row only in the WAL). The `ios17-wal` WAL carries a random salt, so
it differs on every regeneration: regenerate the files, the oracle and the pins together.

```
py -3 tools/fixtures/telephony_gen.py --family ios_sms --out internal/parsers/iossms/testdata \
    --pins-go internal/parsers/iossms/pins_test.go --pins-package iossms_test
py -3 tools/fixtures/telephony_gen.py --family ios_sms --check
py -3 tools/fixtures/telephony_gen.py --family ios_sms --out internal/parsers/iossms/testdata --variant ios17-deleted   # one variant, then --recover-oracle
```

| Variant (`internal/parsers/iossms/testdata/`) | DDL snapshot | Holds |
|---|---|---|
| `ios17-nanos` | `sms-ios17.sql` | 45 messages: SMS 1:1, an iMessage to a 3-member titled group, `attributedBody`-only text (emoji, ZWJ, skin tones), equal and differing `text` and `attributedBody`, invalid UTF-8 and a truncated stream, NULL/NULL with and without attachment, reactions 2001 (`p:0/<GUID>`), 3001 (`bp:<GUID>`) and a malformed `x:abc`, a system rename, dates 0 / seconds / nanoseconds (non-zero last digit) / year 2100, read / delivered / played / edited / retracted times, a recently-deleted message, a message in two chats and in none, `handle_id` 0 and dangling, one number under two handles, `is_from_me` 2, `error` 22, services `RCS` and NULL, NUL in text, a 300 KiB text, RTL text, five attachments (present `~/` and `/var/mobile/`, missing, present only in the backup of `UDID2`, `*` in the name), a NULL `item_type` and a TEXT `associated_message_type`, a two-edit `message_summary_info`, an `LPLinkMetadata` `payload_data` and a corrupt one, two identical messages |
| `ios14-attributed` | `sms-ios14.sql` | 12 messages: six with `attributedBody` only, no edit or recently-deleted columns |
| `ios10-seconds` | `sms-ios10.sql` | 10 messages: seconds dates only (one fractional REAL), no `attributedBody` column; three short records written before an `ALTER TABLE ADD COLUMN` |
| `ios17-wal` | `sms-ios17.sql` | 8 messages in the database; three new messages and one edit only in the `-wal` (a killed writer). Its recover oracle (`ios17-wal.recover.expect.json`) lists the four stored versions of message 5 as `superseded-version` records (the original in the database file and in three earlier WAL frames) |
| `ios17-deleted` | `sms-ios17.sql` | page 1024, `secure_delete = OFF`: 50 messages (a 100-byte text each) with chat joins, from handles 1 and 2; messages 46 to 50 deleted first (their whole leaf page becomes the freelist trunk page, whose cells are lost, so it must not hold a claimed row), then 21 to 45 with their joins, and handle 3 deleted (messages 41 to 45 were from it). The recover oracle lists the 25 messages 21 to 45 as typed `message` records (`fit`, `sqlite-freelist`, 60): 41 to 45 are `participants_unknown` (`handle_state` `no-handle-row`), all have `thread_state` `no-chat-join`. 4.4 KiB gzipped, oracle 39 KiB. Generated alone: the other pins are of the SQLite build that wrote them (`--variant ios17-deleted`) |

### End to end over a backup (plan 4E, Task 16)

`internal/cli/parse_ios_e2e_test.go` (`TestIOSBackupEndToEnd`) combines the committed iOS fixtures into backup acquisitions: `ios17-nanos` (with its
attachment extra files), `coredata-current` and `with-images` (with its images database) under backup directory `UDID1`, and
`ios17-wal` (database and `-wal`) under `UDID3`, each named by a `sqlitetest` `Manifest.db` (fileID = the sha1 rule) and an
unencrypted `Manifest.plist`; a second acquisition is encrypted. No new fixture is generated: the oracles of the three
families are the expected records.

## WhatsApp Android fixtures (plan 4I)

`tools/fixtures/whatsapp_gen.py` is a family module of `telephony_gen.py` (`--family whatsapp-android`). It needs Python 3
with its bundled `sqlite3` only (no Docker) and is not part of `gen.sh all`. The databases are written by the engine; the WAL
variants by a child process that dies without closing (`telephony_common.kill_child`). The oracle restates the spec's mapping
rules (spec 6.4, 7) over the stored values read back from the engine on a copy of the finished files. It is an implementation in
another language that shares no Go code with the parser, written from the spec; it restates the purge and attachment logic, so
it is a second reading of the spec, checked against literal spec facts in `oracle_facts_test.go`, not an independent truth. The module also holds the helpers `jid`, `ms` and `vcard` that the `wa.db` generator imports (plan 4I task 12).

```
py -3 tools/fixtures/telephony_gen.py --family whatsapp-android --out internal/parsers/androidwhatsapp/testdata \
    --pins-go internal/parsers/androidwhatsapp/pins_test.go --pins-package androidwhatsapp_test
py -3 tools/fixtures/telephony_gen.py --family whatsapp-android --check
```

The DDL snapshots are in `schemas/whatsapp-android/` with a `CROSSCHECK.md` of one verdict row per table (`quoted`,
`retyped` or `from-memory`; `TestWhatsAppDDLSnapshotsCiteTheirSource`). `transition-2021.sql` is quoted from a source under the
MIT licence; the other msgstore snapshots are retyped from published column lists because their sources carry no licence, and
the `wa.db` snapshots are constructed from reported column lists (from memory).

The core scenario is one set of messages encoded in each generation's own columns: ids 2 to 17 (text, media of every mapped
type, a contact card, a location, group, channel, status and system rows, an unknown type, a seconds value in a millisecond
column and a zero time) and, in modern stores only, ids 18 (a channel) and 19 (a chat whose `jid.raw_string` is NULL).
`android-legacy-2.11` also holds ids 21 to 25, hostile `media_wa_type` values.

| Variant (`internal/parsers/androidwhatsapp/testdata/`) | DDL snapshot | Bundled at | Holds |
|---|---|---|---|
| `android-legacy-2.11` | `legacy-2.11.sql` | `/data/data/com.whatsapp/databases/msgstore.db` | the sentinel row and the core in `messages`, plus rows 21 to 25 |
| `android-transition-legacydata` | `transition-2021.sql` | same, with `-wal` | the core and rows 45 and 46 (a quote, `edit_version` 7, a revoke) in `messages`; `message` empty; rows 100 to 109 and a legacy sentinel 150 are in the database file only and a committed WAL deletes them (the typed recovery scenario of `messages`) |
| `android-transition-moderndata` | `transition-2021.sql` | same | `messages` holds only the sentinel; the core in `message` |
| `android-transition-both` | `transition-2021.sql` | same | the core in both tables, dual-written rows sharing `_id` and `key_id` |
| `android-transition-walonly` | `transition-2021.sql` | same, with `-wal` | the core in `messages`; the first `message` row only in a committed WAL frame; one more row in frames written without a commit |
| `android-transition-empty` | `transition-2021.sql` | same | the sentinel only |
| `android-modern-2021` | `transition-2021.sql` minus the legacy tables | same | the modern core; `message_revoked` without `admin_jid_row_id` and `revoke_timestamp`; no `jid_map` |
| `android-modern-2026` | `modern-2026.sql` | `/data/user/10/com.whatsapp/databases/msgstore.db`, with `-wal` | the modern core and rows 30 to 44 (revokes, a quote, an edit, system rows, a call notice, locations, LIDs, extras); rows 16 to 19 only in a committed WAL transaction |
| `android-modern-business` | `modern-2026.sql` | `/data/data/com.whatsapp.w4b/databases/msgstore.db` | the modern core |
| `android-modern-migrated` | `modern-2026.sql`, 1024-byte pages | `/data/data/com.whatsapp/databases/msgstore.db` | the modern core; a legacy `messages` table created, filled with 20 rows (a sentinel included) and dropped; `message` rows 100 to 159 and `call_log` rows 100 to 129 deleted: their pages are on the freelist (typed recovery: `message` and `call_log` rows only, R9) |
| `android-neither` | none | the live path | one table `foo(x)` |
| `android-crypt14`, `android-crypt15` | none | `/sdcard/WhatsApp/Databases/msgstore.db.crypt14`; `/storage/emulated/0/Android/media/com.whatsapp/WhatsApp/Databases/msgstore-2026-11-01.1.db.crypt15` | 64 KiB of a SHA-256 counter stream (synthetic: no header of a real format is claimed) |
| `android-backup-notsqlite` | none | `/sdcard/WhatsApp Business/Databases/msgstore.db.crypt14` | 4 KiB of repeated ASCII text |
| `android-backup-plain` | `modern-2026.sql` | `/sdcard/WhatsApp/Databases/msgstore.db` | a plain database at a backup path (never parsed as live) |
| `android-other-location` | `modern-2026.sql` | `/storage/emulated/0/Android/data/com.whatsapp/databases/msgstore.db` | a plain database outside the app's live `databases/` directory |

Typed recovery (plan 4I task 14): `android-modern-2026` (messages 90 and 91 and call 90, deleted in the WAL), `android-transition-legacydata` and
`android-modern-migrated` have a `<variant>.recover.expect.json`, written with `--recover-oracle` from the committed files by an independent
page walker. A freelist cannot attribute a legacy `messages` row (`messages_quotes` has the same columns), so the legacy scenario is a
WAL scenario, whose pages the schema owns.

Message records of a variant with a WAL state no source path (the harness derives it from the role of the cell). The
oracle states, from the spec's rules, every record of `messages` and `message` (the one builder of plan 4I task 6): the
raw columns as stored, the labels, the app, the join states (`chat_state`, `sender_state`, `chat_list_state`,
`vcard_state`), the address parts of a jid row with no `raw_string`, the notes the detector writes (generation, row counts,
the view source, the absent tables, the unmapped tables, the view digests) and the warnings in the order the parser raises
them (the `sqlite:schema` warnings, then the rows', then the reader's). Later tasks of plan 4I add their features.

### WhatsApp wa.db fixtures (plan 4I task 12)

`tools/fixtures/whatsapp_wadb.py` is the family `whatsapp-wadb` (it imports `whatsapp_gen` for `jid`, `app_of`, `stored` and the
cell readers). The DDL snapshots `wa-2.11.sql` and `wa-current.sql` are from memory: no source holds the DDL of `wa.db`, so
the oracle states what the parser does with the reported column set.

```
py -3 tools/fixtures/telephony_gen.py --family whatsapp-wadb --out internal/parsers/androidwacontacts/testdata \
    --pins-go internal/parsers/androidwacontacts/pins_test.go --pins-package androidwacontacts_test
py -3 tools/fixtures/telephony_gen.py --family whatsapp-wadb --out internal/parsers/androidwacontacts/testdata --recover-oracle
py -3 tools/fixtures/telephony_gen.py --family whatsapp-wadb --check
```

| Variant (`internal/parsers/androidwacontacts/testdata/`) | DDL snapshot | Bundled at | Holds |
|---|---|---|---|
| `wa-2.11` | `wa-2.11.sql` | `/data/data/com.whatsapp/databases/wa.db` | rows 1, 2, 3, 4, 6, 11 and 13 of the scenario |
| `wa-current` | `wa-current.sql` | `/data/user/0/com.whatsapp/databases/wa.db`, with `-wal` | rows 1 to 14 (users, a LID, a group, broadcast, status, newsletter, `other` and unparseable JIDs, a JID-only user, a user with only `given_name`/`family_name`/`company`/`title`, a 300 KiB status); row 15 and the first status of row 13 are in the database file only: the WAL edits row 13 and deletes row 15 |
| `wa-business` | `wa-current.sql` | `/data/data/com.whatsapp.w4b/databases/wa.db` | rows 1, 2, 3, 5 and 13 |
| `wa-no-table` | none | the live path | one table `foo(x)` |
| `wa-backup-plain` | `wa-current.sql` | `/sdcard/WhatsApp/Databases/wa.db` | a plain database at a backup path (never parsed) |
| `wa-crypt15` | none | `/sdcard/WhatsApp/Databases/wa.db.crypt15` | 64 KiB of a SHA-256 counter stream (synthetic) |
| `wa-other-location` | `wa-current.sql` | `/storage/emulated/0/Android/data/com.whatsapp/databases/wa.db` | a plain database outside the live `databases/` directory |
| `wa-deleted` | `wa-current.sql` | the `wa-current` path | 100 contacts on 1024-byte pages, 21 to 80 deleted, whole leaf pages on the freelist (the typed recovery scenario of a lone database) |

A WAL companion disables the freelist read, so the freelist scenario is its own lone variant; `wa-current` holds the
superseded-version scenario (`wa-current.recover.expect.json`, `wa-deleted.recover.expect.json`). The oracle states one
record per person row (spec 6.6) and one warning per JID-only, nameless or non-person row (R2).

## WhatsApp iOS fixtures (plan 4I2)

`tools/fixtures/whatsapp_ios_chats.py` is the family `whatsapp-ios-chats` of `telephony_gen.py` (it builds on the shared module
`whatsapp_ios_common.py`, which also serves the call-history and contacts generators of plan 4I2). It needs Python 3 with its
bundled `sqlite3` only (no Docker) and is not part of `gen.sh all`. The databases are written by the engine; the WAL variant by a
child process that dies without closing. The DDL snapshots in `schemas/whatsapp-ios/` are constructed from memory (one
`from-memory` verdict per table in `CROSSCHECK.md`, `TestWhatsAppIOSDDLSnapshotsCiteTheirSource`): a fixture proves what the
parser does with the column set the sources report, not what an installed app writes. The oracle is a second reading of the spec
by the author of the Go design, written without the Go code; it is not independent of the design, which `oracle_facts_test.go`
(literal facts written from the spec) checks it against. Z_PRIMARYKEY's `Z_MAX` is the real maximum `Z_PK` of each entity
(`whatsapp_ios_common.set_z_max`).

```
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-chats --out internal/parsers/ioswhatsapp/testdata \
    --pins-go internal/parsers/ioswhatsapp/pins_test.go --pins-package ioswhatsapp_test
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-chats --out internal/parsers/ioswhatsapp/testdata --recover-oracle
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-chats --check
```

| Variant (`internal/parsers/ioswhatsapp/testdata/`) | Bundled at | `Z_PRIMARYKEY` | Holds |
|---|---|---|---|
| `ios-chatstorage` | backup domain `AppDomainGroup-group.net.whatsapp.WhatsApp.shared`, with `-wal` | WAChatSession 4, WAGroupInfo 5, WAGroupMember 6, WAMediaItem 8, WAMessage 9, WAMessageInfo 11 | the CORE-iOS scenario: messages 1 to 44 (text, every mapped type, groups, status, broadcast, revokes, unmapped types, odd times, media joins, hostile paths, a chat JID with a NUL, a 300 KiB text, a receipt blob), 45 in a committed WAL frame, 46 in an uncommitted one; two extra files (`IMG-0004.jpg` of the same device, `STK-0043.webp` of another) |
| `ios-chatstorage-business` | backup domain `...WhatsAppSMB.shared` | as above | session 1, messages 1 to 3 |
| `ios-chatstorage-extract` | an app group of an extraction (`BundleIOS`, no extras) | as above | session 1, messages 1 to 3 |
| `ios-chatstorage-renumbered` | consumer domain | WAMessage 2, WAChatSession 3, the others 4 to 7 | session 1, messages 1 to 3 |
| `ios-chatstorage-nomodel` | consumer domain | the table is absent | session 1, messages 1 to 3 (the parser refuses it) |
| `ios-chatstorage-othermodel` | consumer domain | only `CallRecord` 2 | session 1, messages 1 to 3 (the parser refuses it) |
| `ios-chatstorage-otherapp` | an app group of an extraction | none | one table `ZMESSAGE(Z_PK, ZTEXT)` (another app's database of the same name) |
| `ios-chatstorage-nooptional` | consumer domain | as above | messages 1 to 4, 10 and 44 without the optional tables `ZWAGROUPMEMBER`, `ZWAMESSAGEINFO` and `ZWAMEDIAITEM`: their absence is an undecided join (plan 4I2 PF3), never "no row" |
| `ios-chatstorage-deleted` | consumer domain, with `-wal` | as above | session 1, messages 1 to 3 and the odd ones of 100 to 159 live; messages 90, 91 and the even ones of 100 to 159 in the file and 92, 93 in a first WAL frame, all deleted by a committed WAL transaction, so that every leaf keeps live cells and no page is freed (an emptied page is stated relation `unknown` with `owner-changed` by the engine, which the oracle walker does not model; typed recovery scenario, plan 4I2 PF2; `ios-chatstorage-deleted.recover.expect.json`) |
| `ios-chatstorage-deleted-freelist` | consumer domain, no `-wal` | as above | 1024-byte pages; messages 1 to 3 live, 100 to 159 deleted so that whole leaf pages are on the freelist, among them an image (150) and a revoke (151) whose media rows stay (typed recovery scenario, basis fit; `...recover.expect.json` lists the rows the page walker finds: it is a lower bound, 10 rows on a partly used page are not in it and the typed pass may type more, never fewer) |

Messages of the oracle: one record per `ZWAMESSAGE` row, with the raw columns as stored, the labels, the chat and sender states,
the media join (the exactly-one same-source rule at `<container>/Message/<path>`) and its counters, and the app label from the
backup domain (an extraction names no app: `unknown`, `no-container-metadata`). Notes: `container`, `app`, `app_basis` or
`app_state`, `entity.WAMessage`, `entity.WAChatSession`. The warnings and the notes that depend on the mapping's column list are
stated by the task that writes the parser.

### WhatsApp iOS call-history fixtures (plan 4I2 task 7)

`tools/fixtures/whatsapp_ios_calls.py` is the family `whatsapp-ios-calls` of `telephony_gen.py`, built like the chats family over
`whatsapp_ios_common.py` with the DDL snapshot `schemas/whatsapp-ios/callhistory.sql` (from memory). The same honesty applies: the
oracle is a second reading of the spec by the author of the Go design, checked against the text by the literal facts of
`internal/parsers/ioswacalls/oracle_facts_test.go`.

```
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-calls --out internal/parsers/ioswacalls/testdata \
    --pins-go internal/parsers/ioswacalls/pins_test.go --pins-package ioswacalls_test
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-calls --check
```

| Variant (`internal/parsers/ioswacalls/testdata/`) | Bundled at | `Z_PRIMARYKEY` | Holds |
|---|---|---|---|
| `ios-callhistory` | backup domain `AppDomainGroup-group.net.whatsapp.WhatsApp.shared`, with `-wal` | WACDCallEvent 1, WAAggregateCallEvent 2, WACDCallEventParticipant 3 | calls 1 to 14 and 17 and aggregates 1 to 11 in the file, call 15 and aggregate 12 in a committed WAL frame, call 16 in an uncommitted one; two participant rows of aggregate 1. Call 1 is the only call of A1 (incoming, answered, 61.5 s); 2 the only call of A2 (outgoing); 3 to 5 share A3 (no direction, but A3's stored columns are in `raw.aggregate`, 4I2-A4); 6 an aggregate with `ZINCOMING` 7; 7 no aggregate; 8 an aggregate with no row; 9 and 10 outcome codes 2 and 4; 11 incoming missed; 12 a group call (the JIDs on the call row are raw only); 13 no date and a negative duration; 14 `ZVIDEO` 2; 15 outcome code 99; 17 a TEXT `Z1CALLEVENTS` (`direction_state` `undecided`, the stored text in raw, no key). `ZVIDEO` is not mapped (the kind is `unknown`), no record has an address |
| `ios-callhistory-extract` | an app group of an extraction (`BundleIOS`, no extras) | as above | calls 1 and 2 |
| `ios-callhistory-otherapp` | an app group of an extraction | none | one table `ZCALL(Z_PK)` (another app's database of the same name) |
| `ios-callhistory-deleted` | consumer domain, with `-wal` | as above | aggregates A1 and A2 and calls 1 and 2 live, with the odd ones of 100 to 159; calls 90, 91 and the even ones of 100 to 159 in the file and 92, 93 in a first WAL frame, all deleted by a committed WAL transaction, so that every leaf keeps live cells and no page is freed (the generator asserts a freelist count of 0: an emptied page is stated relation `unknown` with `owner-changed` by the engine, which the oracle walker does not model). Call 90 is on aggregate A1, whose one live call is call 1 (Review Focus 4: a recovered call never borrows that direction); every deleted row has a fractional `ZDURATION` (a whole-number REAL is read back as an integer by the page walker). Recovered rows carry only fractional durations, so a whole-number REAL duration is not covered by the recover oracle (Task 8 adds a Go-built case). Typed recovery scenario, plan 4I2 PF2: `ios-callhistory-deleted.recover.expect.json`, a lower bound |

Notes of the oracle: `container`, `app`, `app_basis` or `app_state`, `unmapped_tables` (`ZWACDCALLEVENTPARTICIPANT`) and `aggregates`
(the number of distinct non-zero INTEGER `Z1CALLEVENTS` keys; a TEXT, REAL or BLOB cell is no key that was read as one and is not counted). The one warning of `ios-callhistory` is the reader's `wal-frames-not-applied`.

### WhatsApp iOS contacts fixtures (plan 4I2 task 9)

`tools/fixtures/whatsapp_ios_contacts.py` is the family `whatsapp-ios-contacts` of `telephony_gen.py`, built like the chats and calls
families over `whatsapp_ios_common.py` with the DDL snapshot `schemas/whatsapp-ios/contactsv2.sql` (from memory). The same honesty
applies: the oracle is a second reading of the spec by the author of the Go design, checked against the text by the literal facts of
`internal/parsers/ioswacontacts/oracle_facts_test.go`.

```
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-contacts --out internal/parsers/ioswacontacts/testdata \
    --pins-go internal/parsers/ioswacontacts/pins_test.go --pins-package ioswacontacts_test
py -3 -I tools/fixtures/telephony_gen.py --family whatsapp-ios-contacts --check
```

| Variant (`internal/parsers/ioswacontacts/testdata/`) | Bundled at | `Z_PRIMARYKEY` | Holds |
|---|---|---|---|
| `ios-contactsv2` | backup domain `AppDomainGroup-group.net.whatsapp.WhatsApp.shared`, with `-wal` | WAAddressBookContact 1 | rows 1 to 13, 15 and 17 in the file, row 14 in a committed WAL frame, row 16 in an uncommitted one (never a record). 10 records, 6 counted warnings and the reader's `wal-frames-not-applied` after them (PF13a: the mapping's warnings, then those `rowrun.Run` forwards). Row 1 every column (the `_$!<Mobile>!$_` label decoded, the row's own `ZLID` in `raw.lid_map`); 2 a phone with a plain label; 3 a name and a JID; 4 a JID only (warning); 5 a group JID (warning); 6 a given name only (warning); 7 no JID (`whatsapp_id_state` `absent`); 8 a JID with a NUL (`altered`); 9 a `@lid` JID that is its own `ZLID` (`lid_state` `jid-not-a-phone`, no `lid_map`, the LID kept in `raw.ZLID`); 10 a 300 KiB about text (cut in the Body); 11 the JID of row 1 on another name (two records, never merged); 12 JID `-1` (warning, unparseable); 13 a BLOB name (warning, damaged); 14 an over-long JID (`too-long`); 15 a JID cell that is a BLOB (`not-text`, its blob marker in `raw.ZWHATSAPPID`); 17 a NULL JID and no naming text (warning `ZWAADDRESSBOOKCONTACT row has no name, number or JID`, PF16c) |
| `ios-contactsv2-nolid` | backup domain, no `-wal` | as above | rows 1 to 3 in a table with no `ZLID` column (S7 saw it absent on some images): no `lid_map`, no `lid_state`; the note `ZLID` = `absent` (PF16a) |
| `ios-contactsv2-nofullname` | backup domain, no `-wal` | as above | rows 1, 3 and 4 in a table with no `ZFULLNAME` column (PF16b): a name or number column the table lacks is unreadable, never absent, so rows 3 and 4 are the `no readable name or number` warning, never `JID only`; row 1 (a phone) stays a record. Task 10 tests the same rule for the other name columns with a Go-built store |
| `ios-contactsv2-extract` | an app group of an extraction (`BundleIOS`, no extras) | as above | rows 1 to 3 |
| `ios-contactsv2-otherapp` | an app group of an extraction | none | one table `ZCONTACT(Z_PK)` (another app's database of the same name) |
| `ios-contactsv2-deleted` | consumer domain, with `-wal` | as above | contacts 1 and 2 and the odd 100 to 159 live; deleted through the WAL (no page is freed, asserted): 90 a full person (wrapped label, `ZLID`), 91 a name, 92 a phone and a highlighted name, 93 a group row (reported unmapped, never typed) and the even 100 to 159. `--recover-oracle` writes the `.recover.expect.json`, a lower bound (plan 4I2 PF2) |

Notes of the oracle: `container`, `app` and `app_basis` or `app_state`, and `ZLID` = `absent` when the table has no such column. The
warnings are the row warnings in rowid order, then the reader's (`ios-contactsv2`'s uncommitted frame). The 1024-byte JID limit is the
message contract's `maxAddr` (Android wa.db's `maxJID`); the contact contract has none, so the parser restates it.

### Calendar fixtures (plan 4I3)

`tools/fixtures/calendar_android.py` is the family `calendar-android` of `telephony_gen.py`. Its databases are built from
the DDL snapshots of `schemas/calendar-android/` (`601.sql`, `600.sql`, `502.sql`, `403.sql` and `403-upgraded-601.sql`),
each with the `PRAGMA user_version` its header states. The snapshots are emitted by `ddl_crosscheck.py --family calendar
--emit <table>` from the AOSP calendar provider's `CalendarDatabaseHelper.java` (column names from `CalendarContract.java`)
and checked by four runs, one per tag, each limited to its snapshots with `--snapshot`:

```
py -3 -I tools/fixtures/ddl_crosscheck.py <src>/android-14.0.0_r1 tools/fixtures/schemas/calendar-android --family calendar \
    --tag android-14.0.0_r1 --snapshot 601.sql --snapshot 600.sql --snapshot 403-upgraded-601.sql --commit <repo>=<sha>... \
    --write-report <scratch>/android-14.0.0_r1.md
# the same with --tag android-9.0.0_r1 --snapshot 600.sql, --tag android-4.2_r1 --snapshot 502.sql,
# and --tag android-4.1.1_r1 --snapshot 403.sql
```

The four reports, concatenated under one heading per tag, are `schemas/calendar-android/CROSSCHECK.md`, which also pins
every fetched file (repository, commit, SHA-256; the files are never committed), the facts of spec §2 with `file:line`
and every `CalendarContract` constant the parser maps. `--family calendar` takes the first `CREATE TABLE` outside a method
named after a version (the helper keeps `createCalendarsTable303` before the current `createCalendarsTable`); without the
new flags the 4D output is unchanged. `_sync_state` and `_sync_state_metadata` are not in the snapshots: the helper does not
define them (ruling F06).

```
py -3 -B -I tools/fixtures/telephony_gen.py --family calendar-android --out internal/parsers/androidcalendar/testdata \
    --pins-go internal/parsers/androidcalendar/pins_test.go --pins-package androidcalendar_test
py -3 -B -I tools/fixtures/telephony_gen.py --family calendar-android --recover-oracle --out internal/parsers/androidcalendar/testdata
py -3 -B -I tools/fixtures/telephony_gen.py --family calendar-android --check
```

It needs Python 3 with its bundled `sqlite3` only, needs no Docker and is not part of `gen.sh all`. A WAL or journal never
regenerates byte for byte (salts, nonce), so a regeneration rewrites the images, the oracles and the pins together. The
oracle states the AOSP constants and the provider's end rule literally; it is a second reading of the spec, not
independent of the design: it shares no code with the parser, and `internal/parsers/androidcalendar/oracle_facts_test.go`
(`TestAndroidCalendarOracleStatesTheSpecRules`, literal facts written from the spec) checks it against the text. Its time
strings carry the basis: a utc instant ends in `Z`, a local-unknown reading (an all-day date at 00:00 "as if UTC") has no
zone suffix. Every variant is bundled at `/data/data/com.android.providers.calendar/databases/calendar.db`.

| Variant (`internal/parsers/androidcalendar/testdata/`) | DDL | Holds |
|---|---|---|
| `calendar-601` | `601.sql`, with `-wal` | the CORE scenario (rows 1 to 41: timed, recurring with `PT1H`/`P3600S`/`P1D`/`P2W` and RRULE/EXDATE, all-day single and multi-day, all-day off midnight, exceptions, soft delete, a deleted calendar, last-synced copies, a numeric `organizer`, attendees of every code, reminders, alerts, extended properties, the edge rows), `Instances`, `CalendarMetaData`, `CalendarCache`; row 42 in a committed WAL frame, row 43 in an uncommitted one (never a record). The warnings: the reader's `wal-frames-not-applied`, then one `calendar-flag-undecided` per column (rows 32, 34 and calendar 5) |
| `calendar-600` | `600.sql`, with a hot `-journal` | rows 1 to 6; an interrupted rewrite of row 6's title spilled into the file and is rolled back (the reader's `journal-hot`) |
| `calendar-502` | `502.sql` | rows 1 to 6 and freelist pages (a dropped scratch table) |
| `calendar-403` | `403.sql` | rows 1 to 6 (no `uid2445`, `isOrganizer`, `mutators`, `isPrimary`) |
| `calendar-403-upgraded-601` | `403-upgraded-601.sql` | rows 1 to 3 written before the 501, 502 and 600 `ALTER`s (short records: row 1 has no uid), rows 4 to 6 after |
| `calendar-otherversion` | `601.sql`, user version 307 | rows 1 to 3; outside the band 400-699 (B4), so no record is expected |
| `calendar-noevents` | only `Calendars` of `601.sql`, user version 601 | one calendar, no `Events` table, no record |
| `calendar-deleted` | `601.sql` on 512-byte pages, with `-wal` | rows 1 to 6 live; rows 50 to 59 deleted onto freelist leaves (a dropped one-page table is the trunk); an `Attendees` and a `Reminders` row of event 50 written after the delete, so they survive in the live view (F17); row 6 edited twice in a WAL never checkpointed (the file and the first frame hold older images). `--recover-oracle` writes `calendar-deleted.recover.expect.json`, a lower bound: the page walker reads freelist leaves only for a lone database, so `recover_expect` walks the database file alone for rows 50 to 59 and merges that answer with the WAL one |

Notes of the oracle: `database_version`, and when they apply `rows.Instances`, `meta.localTimezone`, `meta.minInstance`,
`meta.maxInstance`, the three `cache.*` zone notes and the counts `soft_deleted` and `lastsynced_copies` (a zero
count is not stated): exactly the notes spec §7.3 lists whose content it fixes. The tables-present, `unmapped_tables` and
`unmapped_columns` notes are left to the parser task (spec §7.3 names them but not their order or form). The oracle's recovered rows join nothing (B2): every join state is
`not-joined-recovered`; their digests use the `Z` form of every time, as the Go kit renders a time whatever its basis.

#### iOS (`calendar-ios`)

`tools/fixtures/calendar_ios.py` is the family `calendar-ios` of `telephony_gen.py` (it imports `ios_common.py`, and
`go_text`, the per-byte text rule of the parsers' `validText`, from `calendar_android.py`). Its databases are built from
`schemas/calendar-ios/calendar.sql`, which is written **from memory** (`-- from memory`, `-- verdict no-public-source`;
`CROSSCHECK.md` gives each of its eleven tables that verdict, and the format is listed in the from-memory table of
`docs/limitations.md`): nothing about the layout is checked against a public definition or a real database, so the
fixtures prove that the parser reads the remembered layout and nothing more. `TestCalendarIOSDDLSnapshotCitesItsSource`
(`internal/archtest`) checks the header, the verdict rows, the URL ban and that the snapshot loads in the engine.

```
py -3 -B -I tools/fixtures/telephony_gen.py --family calendar-ios --out internal/parsers/ioscalendar/testdata \
    --pins-go internal/parsers/ioscalendar/pins_test.go --pins-package ioscalendar_test
py -3 -B -I tools/fixtures/telephony_gen.py --family calendar-ios --recover-oracle --out internal/parsers/ioscalendar/testdata
py -3 -B -I tools/fixtures/telephony_gen.py --family calendar-ios --check
```

The oracle states spec §5, §6.2, §6.4 and §8.2 and the rulings B1, B2, B5, B6 and B8 literally, with the time encoding
of the Android oracle (a utc instant ends in `Z`, a local-unknown reading, an all-day date or a floating wall-clock
time, has no zone suffix); `internal/parsers/ioscalendar/oracle_facts_test.go` (`TestIOSCalendarOracleStatesTheSpecRules`)
checks it against facts written from the spec. A branch the scenario never reaches is not restated: the generator stops
with an `AssertionError` there instead of guessing. Every record is a file `any` row with no stated source path, so one
oracle serves a backup and an extraction alike. Notes of the oracle: `tables`, `unmapped_tables`, `occurrence_cache_rows`,
`change_tables`, `entity_type_values` (`none` when the column exists and no row holds an INTEGER kind) and
`non_event_rows` (a zero count is not stated), or `entity_type` `absent`, and rowrun's `unmapped_rows.CalendarItem` (the
non-event rows); the `schema.CalendarItem` and `unmapped_columns.<table>` notes are left to the parser task (their order is
the mapping's), and `TestIOSCalendarMatchesOracle` reads the oracle's notes as a subset in exactly those two cases. An
`end_tz` that cannot be read or is over 256 bytes on a timed or floating start is `end-zone-undecided` (B10). A recovered row joins nothing (B2):
the Get joins whose key is stored (`location_state`, `calendar_state`, `organizer_state`) and the four Match joins
(`participants_state`, `recurrence_state`, `exception_dates_state`, `alarms_state`) are `not-joined-recovered`.

| Variant (`internal/parsers/ioscalendar/testdata/`) | Placed as | Holds |
|---|---|---|
| `calendar-ios` | backup, `HomeDomain` `Library/Calendar/Calendar.sqlitedb`, with `-wal` | the CORE-iOS scenario (rows 1 to 26: timed with a zone, floating, all-day at and off midnight, a 23:59:59 all-day end, a NULL `start_tz`, an exception, a series with two rules and two exception dates, participants and identities, alarms, a task row 11, `entity_type` NULL and 7, two zones of one class, a timing mismatch, coordinates out of range, dangling keys, the edge rows), three `OccurrenceCache` and two `CalendarItemChanges` rows; row 27 in a committed WAL frame, row 28 in an uncommitted one (the dying writer also fills a scratch table so the row's leaf spills; never a record). The warnings (4I2 PF13a): the non-event row 11 raised during the run, then the reader's `wal-frames-not-applied` forwarded at its end |
| `calendar-ios-extract` | extraction, `/private/var/mobile/Library/Calendar/Calendar.sqlitedb` (logical `ios:HomeDomain/Library/Calendar/Calendar.sqlitedb`) | rows 1 to 3 |
| `calendar-ios-noentitytype` | backup | rows 1 to 3 in a `CalendarItem` without `entity_type` (note `entity_type` `absent`) |
| `calendar-ios-oldlayout` | backup | one table `Event(ROWID, summary, start_date)`, no `CalendarItem`: no record |
| `calendar-ios-participant-owner` | backup | rows 1 to 3 in a store whose `Participant` has the columns of a real iOS 13 store (`owner_id` and `entity_type`, no `item_id`; the `entity_type` value is invented; spec B12): the attendee join is undecided on every record (note `join_undecided.Participant`, a `sqlite:schema` warning and the count `Participant: 3 records`), never joined by `owner_id`; the organizer (a Get by `ROWID`) is still joined |
| `calendar-ios-deleted` | backup | rows 1 to 3 live; rows 40 to 44 deleted onto freelist leaves of 512-byte pages (a dropped one-page table is the trunk); row 40's `Location`, `Calendar` and `Participant` rows survive in the live view (F17); row 44 is a task. `--recover-oracle` writes `calendar-ios-deleted.recover.expect.json` (a lower bound): rows 40 to 43 typed, row 44 unmapped with the non-event text. The scenario rows are given to the page walker in their on-page form (an integral REAL is stored as an INTEGER); its `written` versions are stated as the reader reads them (`reader_form`: an integral value of a REAL column is a REAL), because the Go recover kit compares them by storage class |

The generator, like the other families of `telephony_gen.py`, writes its work files under the system temporary directory
and removes them; set `TMP` (or `TMPDIR`) to a project scratch directory to keep them inside the project.

## Telegram Android fixtures (plan 4I4)

- Telegram facts (plan 4I4): `schemas/telegram-android/constructors.tsv` (the TL constructor table: header
  `type id class body pin source fields`, one row per constructor ID with its class, its body `full`, `prefix` or
  `opaque` (a constructor that reads no field, such as `TL_messageMediaEmpty`, is `full` with an empty field
  list, Task 5 review ruling M3), its pin and `<File>.java:<line>`, and its field order in the 4I4-P4 notation) and `facts.tsv` (the other
  pinned facts: the message write verbs, the time units, the dialog-id predicates and cast, the v85 line, the v64
  `messages` columns and the class of every inline id, each with `key value pin source note`), checked by
  `TestTelegramFactsCiteTheirSource` (`internal/archtest`). Their source is the app repository
  TelegramMessenger/Telegram-Android at four pins: A-HEAD `21f7d109da6ab3506c9e9577f98c6a38771ab335`, A-11.4.2
  (`release-11.4.2-5469`, `fb2e545101f41303f1e2712de2e7611a9335f1c3`), `release-8.1.1_2431`
  (`58aded63e9713ef796d76f3e29a60a5254f803b4`) and `release-5.14.0_1851` (`7d6fa267c13bacd48f8d8f10d31a61f38b77bfe4`);
  a tag's commit is confirmed with `git ls-remote <repository> refs/tags/<tag> refs/tags/<tag>^{}`. Fetch into a
  scratch directory per pin, one file at a time, these files below `TMessagesProj/src/main/java/org/telegram/` where
  they exist at the pin: `tgnet/TLRPC.java`, `tgnet/tl/legacy/TL_legacy_message.java`, `tgnet/SerializedData.java`,
  `tgnet/NativeByteBuffer.java`, `tgnet/Vector.java`, `tgnet/TLObject.java`, `ui/Stories/MessageMediaStoryFull.java`,
  `ui/Stories/MessageMediaStoryFull_old.java`, `messenger/MessagesStorage.java`, `messenger/DatabaseMigrationHelper.java`,
  `messenger/MessagesController.java`, `messenger/MessageObject.java`, `messenger/DialogObject.java`,
  `messenger/SecretChatHelper.java`, `messenger/LocaleController.java`, `ui/Cells/ChatMessageCell.java` (the
  `edit_date` route, plan 4I4b ruling B3), every `tgnet/tl/*.java` and `tgnet/tl/legacy/*.java` of the pin (listed with
  the repository's contents API, directory listings only) and, at A-HEAD, `tgnet/VectorLegacy.java` (their SHA-256 are
  in `CROSSCHECK.md`; plan 4I4 fetched LocaleController at A-HEAD only and no other `tgnet/tl` file). The table holds
  629 rows (plan 4I4c Task 2; 535 in plan 4I4b Task 1), each identified by (type, ID): `0x77608b83` is a row of
  `TL_keyboard.KeyboardButtonRow` and of `TL_keyboard.KeyboardInlineButtonRow`, no other ID of two types. The selection
  mode `all-full-except` reads every class of a switch whole except the listed client-to-server forms (`opaque`). A
  button reader that tries the other button family first reads a union `vec<A|B>` in the app's order (`--check`
  reports it `MANUAL`, read by hand); an older pin's button ID held by the other button type is `in-table through the
  union` (`narrowing` when a field of its type is no union with that type: informational); each older report ends with
  the union check, and where it holds the older readings of `0x48a30254` and `0x77608b83` are a `compatible widening
  (union)`. The script
  `tools/fixtures/telegram_tl_facts.py` reads the sources as untrusted text with regular expressions (it never runs,
  imports or opens a path from them) and has these modes (`<scratch>` is `.claude/scratch/<plan>-<task>-<role>/`):

  ```
  py -3 -I tools/fixtures/telegram_tl_facts.py --emit <src>/A-HEAD > <scratch>/rows.tsv
  py -3 -I tools/fixtures/telegram_tl_facts.py --emit <src>/<pin> --pin <pin> \
      --absent-from tools/fixtures/schemas/telegram-android/constructors.tsv > <scratch>/absent-<pin>.tsv
  py -3 -I tools/fixtures/telegram_tl_facts.py --check tools/fixtures/schemas/telegram-android/constructors.tsv \
      --pin A-HEAD <src>/A-HEAD --commit <commit> --write-report <scratch>/A-HEAD.md
  py -3 -I tools/fixtures/telegram_tl_facts.py --check tools/fixtures/schemas/telegram-android/constructors.tsv \
      --pin <older pin> <src>/<older pin> --head <src>/A-HEAD --commit <commit> --write-report <scratch>/<pin>.md
  py -3 -I tools/fixtures/telegram_tl_facts.py --assemble tools/fixtures/schemas/telegram-android \
      <scratch>/A-HEAD.md <scratch>/A-11.4.2.md <scratch>/release-8.1.1_2431.md <scratch>/release-5.14.0_1851.md       --ddl <scratch>/master.md <scratch>/release-11.4.2-5469.md <scratch>/release-8.1.1_2431-ddl.md       <scratch>/release-5.14.0_1851-ddl.md
  py -3 -I tools/fixtures/telegram_tl_facts.py --hand tools/fixtures/schemas/telegram-android <scratch>/hand.md
  py -3 -I tools/fixtures/telegram_tl_facts.py --go internal/parsers/androidtelegram/tables.go \
      tools/fixtures/schemas/telegram-android/constructors.tsv
  ```

  `--emit` writes the rows the plan's selection asks for at a pin (with `--absent-from`, only the IDs the table lacks:
  the rows of IDs an older pin reads and A-HEAD no longer does) and lists on stderr every row it could not reduce
  (`MANUAL`), which is completed by hand. `--check` verifies every row pinned at that pin (`verified`, `MISMATCH` or
  `MANUAL, read by hand at <file>:<line>` with its reason: the builder reads that row there), at A-HEAD that every ID
  each type's switch reads is a row, and at an older pin that every ID the pinned types' switches read is a row
  (`in-table` or `missing`); it exits 1 on any `MISMATCH` or `missing`. Plan 4I4b Task 1: at A-HEAD it also checks the
  closure (every object type a `full` or `prefix` row names is a type of the table, design D3); an older pin needs
  `--head` and its report ends with the body comparison (every row the pin reads, what it reads there against its
  A-HEAD reading: `equal`, `equal on the wire (spelling differs: ...)` with the field names or inline-id class
  annotations spelled differently, `compatible widening`, a pin conflict
  of an opaque row, or `membership-only` where the reduction cannot read it; any other `CONFLICT` exits 1). `--hand`
  writes a hand-read notes file (its first line the section heading) into `CROSSCHECK.md`, replacing the section of
  that heading or appending it last; run it after `--assemble`, whose output it extends. Each report names the SHA-256 of the
  `constructors.tsv` and `facts.tsv` it checked, which the test recomputes, so any edit of either file needs the four
  runs again. `--assemble` writes `schemas/telegram-android/CROSSCHECK.md` (the fixed text in the script, the four
  reports, the docs cross-check, one row per `facts.tsv` row and, after `--ddl`, the section "# DDL cross-check
  (plan 4I4)" of the next bullet); the file is its output byte for byte. Facts only, GPLv2: no code is copied, and no
  committed file holds a URL.
  `--go` (plan 4I4 Task 7, F27) needs no sources: it writes the parser's Go constructor table from `constructors.tsv` alone,
  one `tl.Constructor` per row in ID order (the 4I4-P4 notation reduced to `tl.Field`s; a token outside the grammar stops
  the run), aligned as gofmt aligns it, so `golangci-lint fmt` leaves its output unchanged (`TestTelegramTablesGoIsGofmtClean`). Rerun it whenever `constructors.tsv` changes;
  `TestTelegramConstructorTableMatchesFacts` fails on a stale `tables.go`.
- Telegram cache4.db DDL snapshots (plan 4I4 Task 4): `schemas/telegram-android/{v181,v159,v84,v64}.sql` (user versions
  181, 159, 84 and 64: `verified`, the CREATE TABLE statements of A-HEAD, A-11.4.2, release-8.1.1_2431 and
  release-5.14.0_1851, each table only where its pin defines it) and `v84-upgraded-v181.sql` (`historical`: the v84
  statements, then the `ALTER TABLE ... ADD COLUMN` statements of the upgrade code at A-HEAD that reach 181). There is
  no v85 snapshot: no sampled tag has user_version 85, and `media_v4` is covered by `v159.sql`. The sources are
  `messenger/MessagesStorage.java` and, from A-11.4.2 on, `messenger/DatabaseMigrationHelper.java` at the same four
  pins, fetched into scratch (one file at a time, each SHA-256 equal to the one in the per-pin file tables of
  `CROSSCHECK.md`) and never committed. Four runs, one per pin, plus `--emit` for the snapshot text:

  ```
  py -3 -I tools/fixtures/ddl_crosscheck.py <src>/<pin> tools/fixtures/schemas/telegram-android --family telegram       --snapshot <file>... --tag <tag> --commit TelegramMessenger/Telegram-Android=<sha> --write-report <scratch>/<tag>.md
  py -3 -I tools/fixtures/ddl_crosscheck.py <src>/<pin> tools/fixtures/schemas/telegram-android --family telegram       --snapshot none.sql --emit <table>
  ```

  A-HEAD checks `v181.sql` and `v84-upgraded-v181.sql` (`--tag master`), the others one snapshot each. `--emit` prints
  the pin's own CREATE TABLE text (a table the pin does not define raises `KeyError`). `TestTelegramDDLSnapshotsCiteTheirSource`
  and `TestTelegramDDLSnapshotColumns` (`internal/archtest`) pin the headers, the report rows and the columns later tasks
  rely on. Without `--family` the script's output for the 4D snapshots is unchanged.
- Telegram TL encoder (plan 4I4 Task 4): `telegram_tl_encode.py` writes the TL blobs of the later Telegram fixtures from
  `constructors.tsv` (never from `facts.tsv`): `encode(type, value)`, `field_offsets(type, value)` (where each field
  starts, for the truncation rows) and `trailer(path, params, fwd_msg_id)`. Flags words come from the present fields
  unless the value gives `flags`/`flags2`; a `_raw` value replaces any field's bytes (hostile blobs); a `secret` field
  accepts only bytes that start with an obviously synthetic marker. `py -3 -I tools/fixtures/telegram_tl_encode.py
  --self-test` prints `ok` (the framing, the boxed bool, the empty vector, a Peer, a Message round trip, flag handling).
  Task 5 tightened it: a string or bytes value of 2^24 bytes or more raises `ValueError` (never cut); `i32`/`i64`
  fields take the signed range only and the unsigned range is for flags words and ids alone (both pinned by the
  self-test). Plan 4I4b Task 4: `field_offsets(type, value, deep=True)` also lists every nested object, vector and
  vector element by its dotted path (`media.photo.sizes[0].type`) at the offset where its own bytes begin, in wire
  order; the self-test pins it against the blob and the shallow form.
- Telegram fixtures (plan 4I4 Task 5): `telegram_android.py` (family `telegram-android`) writes twelve variants into
  `internal/parsers/androidtelegram/testdata`:

  ```
  py -3 -I tools/fixtures/telephony_gen.py --family telegram-android --out internal/parsers/androidtelegram/testdata \
      --pins-go internal/parsers/androidtelegram/pins_test.go --pins-package androidtelegram_test
  py -3 -I tools/fixtures/telephony_gen.py --family telegram-android --recover-oracle --out internal/parsers/androidtelegram/testdata --variant telegram-deleted
  py -3 -I tools/fixtures/telephony_gen.py --family telegram-android --check      # one "wrote" line per variant, nothing kept
  py -3 -I tools/fixtures/telegram_tl_oracle.py --self-test                         # prints ok
  ```

  Variants: `telegram-v181` (the CORE scenario R1-R59, U1-U10, C1-C5, two `enc_chats` rows; R51 in a committed WAL
  frame, R52 in an uncommitted one), `telegram-v159`, `telegram-v84` (old-layer blobs), `telegram-v84-upgraded-v181`
  (short records written before the `ALTER`s), `telegram-v64` (the pre-84 `messages` rows P1-P6), `telegram-both` (both
  generations), `telegram-otherversion` (182) and `telegram-oldversion` (63) and `telegram-nomessages` (refused: no
  record), `telegram-layers` (one row per Message, forward header, peer, reply header and entity ID, each full media
  wrapper and one opaque one, a phone-call reason carrying a secret-kind `encrypted_key`, one `users` row per User ID and one `chats` row per Chat ID), `telegram-hostile` (unknown
  top ID, R31 cut at every field offset, bad bool, bad vector, a capped count, a long string past the end, a 255
  prefix, non-zero padding, NULL/REAL/NaN/TEXT `uid`, NULL `mid`, REAL `date`, TEXT `data`, `out` 7, two secret documents cut inside their key and inside their iv, and the two `enc_chats` key rows) and
  `telegram-deleted` (rows deleted in the WAL, an edit and a rewrite by `REPLACE INTO`, with its typed recovery
  oracle; plan 4I4 Task 14 added the live `users`, `chats`, `enc_chats` (key rows), `contacts` and `users_data` rows a
  recovered row must not join, and to the deleted rows a secret message with a secret document, a group message and a
  `users` row; it was regenerated alone with `--variant telegram-deleted --pins-go ...`, which rewrites only its own
  pins, so the other variants' WAL salts and pins stand). `--pins-go` with `--variant` keeps the pins of the variants
  it does not regenerate and fails when the pins file lacks one of them. Only `telegram-v181` and `telegram-deleted` keep a `-wal`; every database is written with
  `secure_delete = ON` and WAL as the app writes. A NaN cell is written as a REAL marker whose bytes are then replaced
  (SQLite never stores a NaN); a TEXT `uid` is written while the column has no declared type and the declaration is
  restored. Secret fields hold the synthetic marker plus a SHA-256 chain of the scenario seed; the `enc_chats` key
  columns hold SHA-256 chains of their seeds (the targets of the key-material test). The independent TL oracle
  `telegram_tl_oracle.py` reads `constructors.tsv` with `csv` and imports only standard modules
  (`TestTLOracleIsIndependent`); the generator decodes every blob with it and restates the mapping rules of the spec
  in Python, over the values read back from the engine on a copy of the finished files. The oracle, the encoder and the
  Go table derive from the same facts; their independent check is the cross-check against the app source. Plan 4I4
  Task 8 amended two of the oracle's open choices to the spec (only `telegram-hostile.expect.json` changed; the WAL
  variants were not regenerated, so their random WAL salts and pins stand): a NULL `mid`, `uid`, `date` or `out` is
  `unknown_columns` `null`, never a stored NULL (spec 12), and a vector's bad count stops at the offset where the
  vector starts, as every failed read of `decode/tl`. Not part of `gen.sh all`; no Docker. Plan 4I4b Task 4 restated
  the 4I4b mapping in the oracle (the media summary with its lists at the top of raw, the attachment name from exactly
  the document's filename attributes, the tail objects, `replies_data` decoded as `MessageReplies`, the fourteen tail
  names in `MESSAGE_MAPPED`) and added the scenario rows of its plan: `telegram-v181` R60-R80 (a document with a file
  name and every plain tail field, a forward-count conflict, reactions of every kind, replies with an agreeing and a
  disagreeing `replies_data` cell, restriction reason, fact check and suggested posts, a reply quoting a photo, a
  sticker, a custom emoji, a voice note, a round video, a dice with its game outcome, three file-name states, a live
  photo with every size kind, a web page with a document, alternative documents, an opaque cached page and a secret
  document read to its key and iv), `telegram-v64` P7, P8 (the 5.14.0 media path), `telegram-v84` V5-V8 (legacy photo
  caption, video, audio, an old document), `telegram-hostile` H2401-H2468 and H2601-H2651 (R76's and R60's blob cut at
  every boundary of `field_offsets(deep=True)`) and H2801-H2814 (every cap of the raw lists, a count over the vector
  bound, unknown flag bits in a video size and a video attribute, a NaN duration, `0x6fb250d1` in both readings), and
  `telegram-layers` rows from 1701: one per full row of the 4I4b types no other row reads (an object field of a
  layers row now holds its type's smallest full row, so the layers rows read past their objects). Every new
  `access_hash` and `FileLocation.secret` is an int64 `0x7E575EC2E7A10000 + n` (`secret_i64`), every new file
  reference, key and iv a literal `secret("4i4b-<site>", 24)`, and thumbnail, waveform and seed content the ASCII
  `SYNTHETIC-THUMB-nn-`, `SYNTHETIC-WAVE-nn-` and `SYNTHETIC-SEED-0001`. `TestTelegramFixturesReadEveryStageAFullRow`
  requires every full row of the 4I4b types to be read by some committed cell. The 4I4b final review restated in the oracle the `replies_conflict` comparison over the full decoded replier lists (F1) and a mention's `user_class` for an InputUser object read in place of an id (F2; only `telegram-layers.expect.json` changed), and added to the WAL of `telegram-deleted` the deleted row 208, a document whose `access_hash` and thumbnail `FileLocation.secret` are `secret_i64` credentials with its file references (F3); the two variants were regenerated alone with `--variant telegram-layers telegram-deleted --pins-go ...` and the recover oracle of `telegram-deleted` rewritten, so the other variants' WAL salts and pins stand. Plan 4I4c Task 4 keyed the oracle's table and the generator's reads by (type, ID) (`row_of` by the key alone; an object entry carries the `type` it was read as) and taught the oracle and the encoder the union, classed id and string vectors; a mention's `user_class` of `TL_inputUser` or `TL_inputUser_layer132` is `user` (ruling C4). The rows of the 4I4b types it made full (the four InputUser classes and `TL_messageMediaPoll_layer223`, `STAGE_B_FULL`) take the layers rowids after every 4I4b one (1770-1774), so no 4I4b row moves, and row 1515 (`TL_messageMediaPoll`) now holds a full `Poll` and is read whole. Only `telegram-layers` changed; the other variants' WAL salts and pins stand. Plan 4I4c Task 5 restated the Stage B mapping of its plan's "Raw shapes" in the oracle (`map_markup`, `button_entry`, `map_poll`, `poll_answer`, `option_into`, `mention_user`; `reply_markup` follows `media` in `MESSAGE_MAPPED`; the choices it states where the contract leaves the detail: a button's `row` and `column` and an answer's `index` are 0-based in wire order; a button whose class has a `type` object takes that type's label; an admin-rights object read with no right set is `""`; a list's total stands beside a cut list of scalars) and added the scenario rows of its plan: `telegram-v181` R81-R96 (reply keyboards of every button type with a style and a request-peer button with admin rights, inline keyboards of `0x19420af6` and `0x77608b83` rows, the 5.14.0-era `0x48a30254`, a force reply and a hide, quiz and multi-answer polls in each Poll and PollResults class, `TL_messageMediaPoll_layer223`, mentions through each InputUser class and every InputPeer class), `telegram-hostile` H2901-H2912 (a union ID of neither button type, id and string vectors over `MaxVector` and past the end, an inline button in an older reply keyboard read through the union (ruling T2a), 65 buttons, 33 answers, an input-only button class, a 65-byte option, 9 peer types, 17 recent voters, 65 option voters), H3001-H3044 and H3301-H3380 (R83's and R88's blob cut at every boundary of `field_offsets(deep=True)`), and `telegram-layers` rows from 2101 (asserted below 2401): one per full row of `STAGE_B_TYPES` no scenario or earlier layers row reads, embedded by type (`embed_b`). The 4I4b layers rows keep their rowids: their `seen` set is computed from R1-R80 only, and the generator asserts that every full row of a 4I4b type beyond the 4I4b set (`STAGE_A_FULL_4I4B`) is listed in `STAGE_B_FULL`. Bot callback data is `cb(n, k)`, the ASCII `SYNTHETIC-CALLBACK-nn-` repeated and cut to `k` bytes; every new `access_hash` is a literal `secret_i64(n)` with `n` from 4401 (`STAGE_B_SECRETS`; the generator asserts each is named once). Regenerated with `--variant telegram-v181 telegram-hostile telegram-layers --pins-go ...`; the other variants' expectations, WAL salts and pins stand.
- Google Messages facts and DDL (plan 4I5 Task 1): `schemas/google-messages/facts.tsv` (header `key value constant contract pin
  source note`: the AOSP Messaging `message_protocol` and `message_status` codes with their constant names and the
  channel or direction each maps to, the self-participant, time, trigger, URI, deletion and path facts, each with its pin
  and `<File>:<line>`), `aosp-v2.sql` (`verified`, user_version 2) and `aosp-v1.sql` (`historical`, user_version 1: v2
  without `conversations.IS_ENTERPRISE`), the five `bugle_db` tables and the two `parts`/`messages` triggers of
  `DatabaseHelper.java`, and `proprietary-shaped.sql` (`from-memory`, user_version 9000: v2 plus two UNVERIFIED `parts`
  columns and synthetic `fixture_extra_*` columns, no RCS name; it is never given to `ddl_crosscheck.py`).
  `CROSSCHECK.md` holds the pins, the SHA-256 of every fetched file and a row per fact and per table. The pins are
  `platform/packages/apps/Messaging` at `de315b762312dd1a5d2bbd16e62ef2bd123f61e5` (M; `src/com/android/messaging/`
  `datamodel/DatabaseHelper.java`, `DatabaseUpgradeHelper.java`, `BugleDatabaseOperations.java`, `MessagingContentProvider.java`,
  `data/MessageData.java`, `data/ParticipantData.java`, `action/SyncMessageBatch.java`, `action/DeleteMessageAction.java`,
  `action/UpdateDestinationBlockedAction.java`, `sms/DatabaseMessages.java`, `sms/MmsUtils.java`, plus
  `res/values/versions.xml` and `AndroidManifest.xml`), `platform/packages/providers/TelephonyProvider` at
  `android-10.0.0_r1` (T10; `MmsSmsDatabaseHelper.java`) and `platform/frameworks/base` at `android-10.0.0_r1` (F10;
  `telephony/java/android/provider/Telephony.java`). All are fetched into scratch, one file at a time, and never
  committed. The cross-check and the snapshot text:

  ```
  py -3 -I tools/fixtures/ddl_crosscheck.py <src>/M tools/fixtures/schemas/google-messages --family google-messages --snapshot aosp-v2.sql --snapshot aosp-v1.sql --tag main --commit platform/packages/apps/Messaging=de315b762312dd1a5d2bbd16e62ef2bd123f61e5 --manual "participants=<reason citing File.java:LINES>" --write-report <scratch>/ddl.md
  py -3 -I tools/fixtures/ddl_crosscheck.py <src>/M tools/fixtures/schemas/google-messages --family google-messages --emit <table>
  ```

  `--family google-messages` evaluates the SDK constant `BaseColumns._ID` as `_id` and writes the heading
  "# DDL cross-check (plan 4I5)"; the `participants` statement uses a constant of a library that no fetched source defines
  (`MmsManager.DEFAULT_SUB_ID`), so its two rows are stated by the explicit `--manual TABLE=REASON` input (the reason
  cites `File.java:LINES`; the row is `MANUAL, read by hand at <file:lines>` and does not fail the run), and the report in
  `CROSSCHECK.md` is the unedited output of the one command stated there (exit status 0). Facts only, Apache-2.0: no code is copied, and the files hold no URL. Without `--family` the script's
  output for the other families is unchanged. `TestGoogleMessagesFactsCiteTheirSource`,
  `TestGoogleMessagesDDLSnapshotsCiteTheirSource` and `TestGoogleMessagesProprietaryShapeIsMarkedFromMemory`
  (`internal/archtest`) pin the files.
- Google Messages fixtures (plan 4I5 Task 2): `google_messages.py` (family `google-messages`) writes eleven variants into
  `internal/parsers/androidgooglemessages/testdata` from the DDL snapshots and `facts.tsv` of `schemas/google-messages`
  (Python 3 and its bundled `sqlite3` only; no Docker; not part of `gen.sh all`):

  ```
  py -3 -I tools/fixtures/telephony_gen.py --family google-messages --out internal/parsers/androidgooglemessages/testdata \
      --pins-go internal/parsers/androidgooglemessages/pins_test.go --pins-package androidgooglemessages_test
  py -3 -I tools/fixtures/telephony_gen.py --family google-messages --recover-oracle --out internal/parsers/androidgooglemessages/testdata --variant gm-deleted gm-rebuilt
  py -3 -I tools/fixtures/telephony_gen.py --family google-messages --check      # one "wrote" line per variant, nothing kept
  ```

  Variants (all bundled at `/data/data/com.google.android.apps.messaging/databases/bugle_db`; foreign keys stay off as on a
  device): `gm-aosp-v2` (the CORE scenario: participants P1-P7, conversations C1-C5, messages M1-M36 and the orphan parts
  900 and 901, rollback mode), `gm-aosp-v1` (`aosp-v1.sql`, P1-P3, C1, C2, M1, M2, M4; `IS_ENTERPRISE` missing),
  `gm-aosp-v2-wal` (M40 in a committed WAL frame, M41 in an uncommitted one), `gm-journal` (M42 in a hot journal),
  `gm-proprietary-shaped` (`proprietary-shaped.sql`, user version 9000, every `fixture_extra_*` cell filled),
  `gm-no-members` (the v2 scenario without `conversation_participants`, the one join table the signature does not require: every members join is undecided, never "none"), `gm-other-kind` and `gm-not-sqlite` (no signature, no record), `gm-deleted` (deleted messages and parts and a rewritten
  part text in the page images a killed writer leaves under and in its WAL), `gm-rebuilt` (every table dropped and
  recreated: old parts in freed pages whose `message_id` names a different live message) and `gm-hostile` (H1-H15: codes as
  TEXT, REAL, NaN and BLOB, 1,001 parts, a 4 MiB text part, NUL, invalid UTF-8 and a bidi override, 10 KiB `uri` and
  `content_type`, a conversation of 1,001 members, a 2 KiB destination, a self row with a destination). The oracle
  (`oracle`, `message_record`, `part_record`, `recovered_record`) restates spec 6 to 8 and the plan's state vocabularies over
  the values read back from the engine on a copy of the finished files (`engine_view`), every code, label, contract value,
  the self rule, the sentinel and the URI authorities read from `facts.tsv`; it shares no code with Go. Independence (spec
  10): the oracle, the generator and the Go table derive from the same facts; their independent check is `facts.tsv` against
  the pinned AOSP source (`CROSSCHECK.md`). `TestAndroidGoogleMessagesOracleStatesTheSpecRules` pins literal facts written
  from the spec, `TestFixturesArePinnedByHash` the bytes. `--recover-oracle` is computed from the committed files by the
  page walker of `sqlite_oracle.py`, and fails when a row the scenario says should be history is in no page image.

## Telegram iOS fixtures (plan 4I6)

- Telegram iOS facts (plan 4I6 Task 1; design §4, §8, §12; rulings Q15, B1, B11): `schemas/telegram-ios/typehashes.tsv`
  (header `class hash rendering status tags source`: every class a `declareEncodable(` or `engineDeclareEncodable(` line
  declares at any of the six commits, its Postbox type hash, MurmurHash3 x86-32 of the type name with seed 0xF7CA7FD2
  written from the published algorithm, its rendering `top-level`, `nested-unverified` or `generic-unverified`, its
  status `declared`, `historical`, `sealed` or `ambiguous`, the commits declaring it and `<path>.swift:<line>@<pin>`),
  `keys.tsv` (header `class key type source` plus one column per tag: the design §4.8 keys, TelegramCommunity's from
  `community.keys`, the value type the reading decode call implies, the reading line at the pin and at each tag,
  `absent` or `differs: ...`) and `facts.tsv` (header `key value pin source note`: table compaction, the Postbox version
  and the message entry layout at all six commits, the DDL forms, the units of ruling Q15 with their consumer lines, the
  sealed encode sites of ruling B11, the user flag bits, call reasons, action raw values, namespaces and TelegramCommunity's
  keys). Plan 4I6b Task 2 (design §4, §6.3, §7.1; P3; rulings A1, A3, A5, F1, F8, F22, Q11, Q15, Q16, Q18) adds:
  `sites.tsv` (header `container key element source` plus one column per tag: each container key read through
  `decodeObjectArrayWithDecoderForKey`, the element type its site builds, the site line at the pin and at each tag,
  `absent` or `differs: ...`); `typehashes.tsv` rows of status `site` (tags `-`) for an element class no declare line
  registers, cited at its first site, which never enter the generated registry table; the §4.8-§4.9 keys in `keys.tsv`;
  and in `facts.tsv` the ids of `t4`, `t6`, `t14` and `ft41`, the compaction and key type of `t4`, `t6` and `t14` and
  the `secure` flag of every remove site of `t4`, `t6`, `t7`, `t14` and the text index at all six commits, and at the
  pin the `t4` key and MediaId layouts, the `MessageIndex` order, the entity, poll, image-flag and webpage-content
  labels, the read-state predicates, the typed lookup and its Nil rule, the Q16 units and the entity offset unit, every
  (class, key) a pinned writer writes twice (`dupkey.*`, recomputed by `--check`, never a `keys.tsv` row) and the rows
  of the first hand read (`layout.t6.*`, `layout.t14.*`, `layout.t4.value`, `lookup.typed`). Plan 4I6c Task 1 (design
  §4, §7.1; P5; rulings Q7, Q9, Q18) adds: the last `sites.tsv` column `form` (`array` for a
  `decodeObjectArrayWithDecoderForKey` site, `field` for a `decodeObjectForKey(<key>, decoder: { <T>(decoder: $0) })`
  site; `--go` leaves `field` rows out of `newSiteTable` until the parser reads them) with the poll's `kn` and `rs` field
  rows and the results' `solent` array row; the poll keys of design §4.4 and `CachedUserData a` in `keys.tsv`; and in
  `facts.tsv` the three `t4` write paths (`t4.*`) and the id, compaction and key type of `t18` at all six commits, and at
  the pin `layout.t4.flags`, `lookup.closure`, the poll units, `cached_user.photo_key`, and the facts for 4I6d
  (`ddl.fts5.*` and `fts5.version` from `submodules/sqlcipher/Sources/sqlite3.c`, `fts.*`, `secure.fts.remove`,
  `am.*`). Plan 4I6d Task 1 (design §4.1-§4.3, §7.1, §14 D1; rulings Q8, Q14, BC4) adds in `facts.tsv`, at the pin only
  and each read by hand at one line range: the `fts5.*` family from `sqlite3.c` (the `%_data` rowids, the structure,
  leaf, term, doclist and poslist layouts, the delete flag, the split poslist, the `%_idx` interior nodes, the doclist
  index threshold, the varint, the defaults, `fts5.version.securedelete`, newest-wins, annihilation, the empty and the
  age order of segments, `fts5.source_id`), `fts.tokenizer`, `fts.write.insert`, `fts.write.remove`,
  `fts.remove.paths`, `fts.config_commands` and the stored forms `ddl.fts.stored` and
  `ddl.fts5.{content,config,data}.stored`; it corrects the `fts5.version` note (version 5 follows a removal under the
  `secure-delete` option) and adds no fetched file. All are checked by `TestTelegramIOSFactsCiteTheirSource`
  (`internal/archtest`). Their source is the app repository TelegramMessenger/Telegram-iOS at the pin
  `24638bc69bd083981b178dd1e7f921eebbf7fc46` and the tags `release-5.11` (`97eca304f8cee20fad75185bce2189cdb3e98005`),
  `release-7.3.1` (`42a48b83602fecc6ba2d2173d14b4f0116404b30`),
  `release-9.4.1` (`5bb8089449f1dbd1558a6cf3501fe05f9d3cf6ae`), `release-11.5` (`8b6389e2a8a5aacba7971fc2fc7cace7fba937f2`)
  and `release-12.6` (`b3d4c97da45b8932dbbfdde498138bf6fb152f27`); a tag's commit is confirmed with
  `git ls-remote <repository> refs/tags/<tag> refs/tags/<tag>^{}`. Fetch with a blobless clone
  (`git clone --filter=blob:none --no-checkout`) into `.claude/scratch/<plan>-<task>-<role>/tg` and read each file with
  `git show <commit>:<path>` into `<scratch>/src/<pin>/<path>`, the directory named after its pin (`24638bc` or the tag).
  The files: every file holding a `declareEncodable(` or `engineDeclareEncodable(` call outside test directories, the
  Postbox files `Coding`, `MessageHistoryTable`, `PeerTable`, `ContactTable`, `MetadataTable`, `Postbox`,
  `SqliteValueBox`, `ValueBox`, `ValueBoxKey`, `Peer`, `Message`, `PreferencesEntry`, `PeerOperationLogTable`,
  `PeerChatStateTable` and `Utils/Encoder/*.swift`, the files declaring the classes of design §4.8 and §12 (and
  `SecretFileMediaResource`, `TelegramMediaImage`, `Namespaces`, `UserInfoFlags`, `PhoneCallDiscardReason`),
  `StoreMessage_Telegram.swift`, `EnqueueMessage.swift`, and at the pin the consumer files the unit rows of `facts.tsv`
  cite and `MurMurHash32.m`; plan 4I6b Task 2 adds the Postbox files `MessageMediaTable`, `MessageHistoryReadStateTable`,
  `PeerReadState`, `MessageHistoryIndexTable`, `MessageHistoryTextIndexTable` and `Media` and the files declaring the
  classes of design §4.8-§4.9 at each commit (a shallow blobless fetch of the six commits is enough:
  `git fetch --depth=1 --filter=blob:none origin <commit>...`); plan 4I6c Task 1 adds, at every commit holding them,
  `CachedPeerDataTable`, `SeedConfiguration`, the cached user data, account manager (`AccountManagerImpl`,
  `AccountManagerAtomicState`, `AccountRecord`) and account backup files, `Account.swift`, the file defining
  `telegramPostboxSeedConfiguration` (`SyncCore_StandaloneAccountTransaction.swift` at the pin) and
  `submodules/sqlcipher/Sources/sqlite3.c`; `CROSSCHECK.md` lists each with its SHA-256. Modes:

      py -3 -I tools/fixtures/telegram_ios_facts.py --emit [--kind typehashes|keys|facts|sites] <src>/24638bc <src>/release-5.11 ... <src>/release-12.6
      py -3 -I tools/fixtures/telegram_ios_facts.py --check tools/fixtures/schemas/telegram-ios --pin <pin> <src>/<pin> --write-report <scratch>/<pin>.md
      py -3 -I tools/fixtures/telegram_ios_facts.py --assemble tools/fixtures/schemas/telegram-ios <scratch>/24638bc.md <scratch>/release-5.11.md ... <scratch>/release-12.6.md
      py -3 -I tools/fixtures/telegram_ios_facts.py --self-test

  `--emit` writes each TSV from the sources (the hand-read unit and sealed-site rows are the script's `HAND_FACTS`, each
  citing the line it was read at); `--check` recomputes every row naming that pin and writes `verified`, `MISMATCH`,
  `MANUAL, read by hand at <file>:<line>` per row (exit 1 on a mismatch); `--assemble` writes `CROSSCHECK.md`;
  `--self-test` (plan 4I6c Task 2) runs the dupkey scan over fictional encode bodies, which pin when two writes of one key
  are branches of one if/else (`TestTelegramIOSFactsDupkeySelfTest` runs it). Sources are
  untrusted text read by regular expressions, never executed or imported. Facts only, GPL: no code is copied, and no URL
  is written.

- Telegram iOS encoder and generator (plan 4I6 Task 4): `telegram_postbox_encode.py` writes PostboxEncoder values, the
  message entry, message keys and PeerIds from design §4.4-§4.7, with class hashes and key types read from
  `schemas/telegram-ios/typehashes.tsv` and `keys.tsv` (a field whose type disagrees with `keys.tsv` is refused, and
  every table hash is recomputed from its name); `telegram_ios.py` (family `telegram-ios`) writes the variants
  `tgios-main`, `-deleted`, `-v24`, `-noversion`, `-nosig`, `-sigmismatch`, `-walonly` and `-hostile` into
  `internal/parsers/iostelegram/testdata/`, with tables created from the `ddl.*` forms of `facts.tsv`, and the synthetic
  header shapes into `testdata/headers/` (ruling B14: outside the engine loop's `*.db.gz` glob; no real SQLCipher is
  used). Its `SCENARIOS` hold the literal rows (M, C, U, G/CH/CM/S peers, K key material, X hostile) that Task 5's
  oracle states. Every random byte comes from `random.Random(4006)`. A WAL the engine writes holds random salts, so each
  WAL is rewritten with fixed salts and recomputed checksums (the routine is first verified against the engine's own
  checksums); the output is byte-reproducible on one SQLite version. Plan 4I6 Task 5 made the user peers the scenario's
  (1000002-1000009: Task 4 had written the short ids 2-9 as t2 keys and t7 peers while each row's `i` held the full id)
  and regenerated every variant; M17's fourth attribute is a plain declared attribute (the Codable adapter writes the
  same keyed form, and no fact names a class that goes through it; the encode-codable form is U2's `cd` and `ci`).

      py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --out internal/parsers/iostelegram/testdata
      py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --recover-oracle --out internal/parsers/iostelegram/testdata --variant tgios-deleted
      py -3 -I tools/fixtures/telegram_ios.py --headers internal/parsers/iostelegram/testdata/headers
      py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --check
      py -3 -I tools/fixtures/telegram_ios.py --check     # every variant and header generated twice, byte-compared
      py -3 -I tools/fixtures/telegram_ios.py --self-test   # the oracle's self-test, then the generator's guards

- Telegram iOS Stage B fixtures (plan 4I6b Task 4; design §7.2; rulings Q2, A1, A4, B4, F7, F9, F23, F25, PL2, T2a,
  T2b, T2d): the encoder adds the `t6` Direct and Reference entries, the `t14` read states of both kinds, the `t4` key
  and value and the MediaId (`facts.tsv` `layout.*` at the pin), an element hash chosen apart from its class (`"hash"`
  in an object spec) and a field written in a type `keys.tsv` does not give it (a fourth item `"unchecked"`). The
  generator adds the plan's "Fixture scenario additions": M30-M37 and M40-M57 (their `t7` rows follow M22-M24 and C6 in
  the `-wal` of `tgios-main`, so the plan 4I6 rowids stay), `t6` rows MR1-MR8 and `t14` rows RS1-RS5 in place of the
  filler rows of every variant built from `base_store` (`t14` is created with `ddl.int64` and the packed peer as key,
  `facts.tsv` `table.keytype.t14`), key material K9-K14 in keys never read, `tgios-hostile`'s X40-X51 (its `t6` holds
  X40-X45 until the final review; its `t14` holds RS1-RS5 and X46; plan 4I6b Task 9 adds X52-X54, webpages with a 4-byte MediaId and
  no `ct`, with `ct` 2, two differing `im` copies and a string `du`, and with `ct` written as 0 and as 1; ruling T8d adds X55-X57, an image whose `r` holds a sealed element, one whose representation writes `r` twice with two values, and a map whose venue is a sealed object, each sealed object written with no body; the final review (ruling FR1) adds X58-X88, so that every Stage B state a SQLite row can reach is oracle-compared: a message naming one `t6` row and one key with no row (`media_ref_state` `partial`), an 11-byte image MediaId, a NaN `acc`, venues of another decided class and of a class the table does not name, two differing `ReactionsMessageAttribute` and `PendingReactionsMessageAttribute` copies, a reaction writing `cord` twice, attributes of the three site-typed classes that do not read, an entity with no `_rawValue`, TextMentions of a non-canonical, a `.max`, an unnamed-namespace, an unjoined namespace-2 peer and X76-X78's peers, an `entities` key beside a copy of another type, differing `i`, `acc` and `ve` copies, a `t6` Direct medium of an unnamed class, References whose index peer is non-canonical, `.max`, of an unnamed namespace and namespace-2 peers with no `t2` row and with `t2` rows X76-X78 (a TelegramUser, an unnamed class, a TelegramChannel whose read stops), a phone call naming a `t6` row, a `t6` row whose value is NULL and `t6` Direct media that do not read (sealed, malformed, past the depth cap, cut) and a Direct entry of negative length; its `t6` then holds X40-X45, X58, X65, X66, X70-X72, X79-X81 and X83-X88) and U2's `ci` image with its representations as an object array
  (`keys.tsv` `TelegramMediaImage.r`). The poll rows (M48, M49, X50) stay media whose detail is not mapped (ruling T2a),
  and the map `adr` and pending-reaction `val` are generated but not mapped (ruling T2d). `STAGE_B` names the oracle
  features switched on (empty until Task 5). The variant `tgios-securedelete` (user 1000005, SD1-SD6, text
  `TGIOS-SD-<n>`, each with its `t4` row; `t4` exists in this variant only, `WITHOUT ROWID`; it has no `t14`, so its
  messages are the oracle-compared `read_state` `no-read-state-table`, plan 4I6b Task 10) deletes as the app does
  (design §4.4): `SecureDelete` keeps the connection's `secure_delete` cache, false at open, and sets the pragma before a
  remove only when the remove site's flag differs (`facts.tsv` `secure.pragma`; `secure.t4.*`, `secure.t6.*`,
  `secure.t14.*` false, `secure.t7.*`, `secure.ft41.*` true); an insert or an upsert calls no remove. `t4` removes run
  before `t7` removes. SD1 and SD2 are deleted and checkpointed, so the main file keeps their freed `t4` keys and none of
  their text; after the checkpoint, in the WAL only, SD5's medium changes (its `t6` row deleted with the pragma off, the
  new connection's cache) and its entry is rewritten in place, so the main file still holds its earlier entry as a live
  cell under the WAL's newer frame (Task 5 fix round 1); SD3 (with its own `t6` Direct row, which its entry refers to)
  and SD4 are inserted after the last checkpoint and deleted in the WAL only; SD6 stays live. `tgios-deleted` is a
  non-app-faithful stress variant: `secure_delete` off for every delete.

- Telegram iOS oracle (plan 4I6 Task 5; design §4.4-§4.7, §5, §10, §15; rulings B5, F8, F13): `telegram_postbox_oracle.py`
  is a second Postbox reader written from the design and the facts (`typehashes.tsv`, `facts.tsv` at the pin), not from
  the encoder or the Go decoder; it imports only `argparse`, `hashlib`, `json`, `math`, `os`, `sqlite3`, `struct`,
  `sys` and (plan 4I6d) `fts5_oracle` (`TestPostboxOracleIsIndependent`). It applies the WAL's committed frames itself (checksums and salts checked)
  and reads the live image through the engine in memory (`deserialize`, bytes 18-19 set to the rollback form on its copy
  only), decodes every `t7` entry and `t2` value, gates every page-1 image by the eleven rules of §5, and maps the
  records by §10 and the plan's vocabularies; its docstring states the raw shapes Tasks 7-10 implement. The generator
  writes through it: `<variant>.expect.json` (the four refused variants `tgios-v24`, `-noversion`, `-nosig`,
  `-sigmismatch` keep an empty record list, F8), `tgios-deleted.recover.expect.json` (the typed recovery of `t7`, the
  only claimed table; the registry is `RECOVER_SCENARIOS`, since `SCENARIOS` is keyed by row; `telephony_gen` takes a
  family's `RECOVER_SCENARIOS` before its `SCENARIOS`) and `testdata/headers/headers.expect.json` (`{name: {verdict,
  failed, reserved}}`; the entropy hint of `random` and `text` is the generator's `ENTROPY_HINT`, F13, checked against
  the oracle's own estimate). `check_scenario` asserts every row of the plan's scenario table against the oracle's
  records of `tgios-main` and that no key-material pattern reaches them. The records name the account `9876543210`:
  the Go tests bundle each store under `account-9876543210`.

- Telegram iOS oracle, Stage B (plan 4I6b Task 5; design §6.3-§6.8, §7.3; P2, P5; ruling B3): the oracle gains
  independent readers of the `t6` entry, the `t14` read states, the app's typed lookup and the site-typed arrays
  (`sites.tsv`), with the same import list, and the mappings of the five features `media-refs`, `site-elements`,
  `media-detail-1`, `media-detail-2` (webpage only; poll detail is 4I6c's, ruling T2a) and `read-state`.
  `expect(db, wal, account, features)` and `recovered(..., features)` map a feature only when it is named; the
  generator's `STAGE_B` names the ones whose expectations are committed (empty after Task 5, one name added by each of
  Tasks 6-10), and `check_scenario` checks each scenario row in the form its features give. `tgios-securedelete` gets
  its typed recovery oracle (`RECOVER_SCENARIOS`; rowids SD1, SD2, SD5, SD6 1-4, SD3 5, SD4 6). The self-test writes the
  expectations of the committed fixtures with any features to a scratch directory (nothing committed is written):

      py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --recover-oracle --out internal/parsers/iostelegram/testdata --variant tgios-deleted tgios-securedelete
      py -3 -I -B tools/fixtures/telegram_ios.py --features media-refs,site-elements,media-detail-1,media-detail-2,read-state --out <scratch>/oracle

- Telegram iOS Stage C fixtures (plan 4I6c Task 5; design §4.1-§4.6, §7.2): the generator writes the polls M48 and M49
  with every key the pin reads (`i` a MediaId, `pb`, `kn`, `t`, `te`, `os` with `t`, `et`, `i`, `md`, `d`, `ab`, the
  quiz's `ca`, `rs` with `v`, `t`, `rv`, `sol`, `solent`, `solmd`, `uns`, `cvs`, then `ic`, `dt`, `dd`, `ph`, `oa`,
  `rd`, `sa`, `hr`, `cr`, `am`, `sub`, `cnt`), an older-shape poll (M60), voters matched by opaque id (M61, M62) and a
  message whose ref names MR9, a `t6` Direct poll (M64); the `t18` rows CU1-CU6 (`CachedUserData` with `a`, without, `a`
  Nil, `a` Nil then a string, a `CachedGroupData` root, an unknown class; CU1 also holds the photo key `facts.tsv`
  `cached_user.photo_key` names) in `tgios-main`, `-deleted`, `-v24`, `-noversion`, `-nosig`, `-sigmismatch` and
  `-walonly` (`tgios-hostile`'s `t18` holds X120-X124 only; `tgios-securedelete`, `tgios-indextrace` and the header
  source, which keeps the plan 4I6 store, have no `t18`); and `tgios-hostile`'s X89 (a Reference whose index peer is a
  secret chat: `embedding_peer_namespace_label`), X110-X119 (polls: hashes of other classes, unknown values, caps, an
  opaque id twice, a results entry whose `i` is an Int32, a 4-byte `i`, `kn` twice), X125 (message id 86, ruling T6c: an
  option whose `i` is an Int32 beside one whose `i` the one results entry carries) and X120-X124 (`t18` rows: a TEXT
  value, a cut root, a sealed root, an empty and a 5,000-byte `a`). K12 moves to the option and voter ids, `ca` and
  `ph`; K15 (image resources) and K16 (three `t4` tail bytes) are new key material. The app-faithful variant
  `tgios-indextrace` (self 1000001, user 1000007, secret chat 4000002, group 2000017 with no `t2` row; `t0`, `t2`, `t4`,
  `t6`, `t7` and `t14` only) holds IT1-IT17 (IT17, ruling T6d: an incoming group message, deleted as IT8): IT7 deleted
  and checkpointed (its `t4` key stays in the main file's free space, its entry is zeroed); then in the WAL IT1 inserted
  and its cells written again by IT2's timestamp update (two committed frames), IT3 removed and re-inserted with another
  timestamp, IT4's id change (namespace 1 to namespace 0 id 5001), IT5's `t4` row removed with its `t7` row left live,
  IT1, IT8, IT9, IT14, IT15, IT17 and the malformed `t4` rows IT10-IT13 and IT16 deleted (`t4` first), and IT6's `t4`
  row inserted in a transaction that spills to the WAL and never commits (its expectation states the reader's
  `wal-frames-not-applied` warning, which the oracle, reading committed frames only, does not model). Its recover
  scenario declares `t4` `WITHOUT ROWID` (`Scenario(without_rowid={"t4": ("key",)})`) and is built with
  `recover_oracle(with_relation=True)`; `t4` is claimed only once `STAGE_C` names `index-traces`. Its
  `recover.expect.json` `written` registry, which holds K16 among the bytes it records, is fixture input (the record of
  the bytes the generator wrote, as the `.db` holding them is), not an emitted expectation (ruling T5b).
  `telegram_ios.py --self-test` checks the generator's `secure_delete` model guards
  (`TestTelegramIOSGeneratorSelfTest`).

      py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --recover-oracle --out internal/parsers/iostelegram/testdata --variant tgios-deleted tgios-securedelete tgios-indextrace
      py -3 -I tools/fixtures/telegram_ios.py --self-test

- FTS5 segment oracle (plan 4I6d Task 4; design §7.3; ruling Q8; preflight F6): `fts5_oracle.py` is an independent
  reader of the FTS5 `%_data` records (structure, segment leaves, doclists, poslists split across leaves, empty
  segments) and of the engine's newest-wins rule, written from `sqlite3.c` at the pin (its second hand read is in
  `schemas/telegram-ios/CROSSCHECK.md`) and the plan, before any Go reader. It reads `<table>_data` by a plain `SELECT
  id, block` from a copy of the store (the copy in a new directory under `TMPDIR`, `TEMP` or `TMP`, removed after the
  read), never through the module's query path, and imports only `argparse`, `json`, `os`, `sqlite3`, `struct` and
  `sys` (`TestFTS5OracleIsIndependent`). `--resolve` prints the structure, the current entries, the residue versions
  (superseded entries with positions, grouped by segment and rowid, newest first) and the count of marker-only groups
  as JSON; `"state": "undecided"` with the reason when the store, the structure or a leaf does not read, and
  `"no-text-index"` when the store has no `<table>_data` (each exits 0; its docstring states the format).
  `--self-test` runs hand-written vectors of every record kind and the refusals of design §6.7 and checks `--resolve`
  on a database without the table and on a file that is not a database, on every host; then it builds stores by
  plain statements (residue before an annihilating merge and none after, an edit, a split poslist, a doclist index, a
  merge stopped part-way that leaves an empty segment, a marker-only group), each checked against its rows' own
  tokens, and prints `self-test ok` (`TestFTS5OracleSelfTest`). When the host's `sqlite3` has no FTS5 it builds no
  store, and with passing vectors exits 3, which the Go test skips (ruling T4b: the pinned-engine guard is the
  generator's, ruling Q8). `--keep-stores DIR` keeps those stores, for the decoder's comparison with `--resolve`:

      py -3 -I tools/fixtures/fts5_oracle.py --self-test [--keep-stores <scratch>/stores]
      py -3 -I tools/fixtures/fts5_oracle.py --resolve <db> [--wal <wal>] [--table ft41]

- Telegram iOS text-index variants (plan 4I6d Task 8; design §7.2; rulings Q8, T1a, T4a; plan call P16):
  `telegram_ios.py` writes five stores whose `ft41` the pinned FTS5 built (`TextStore`: the app's statements, one
  transaction per change, `secure_delete` set per remove site). `create_db` refuses to run unless the running Python's
  `fts5_source_id()` is `facts.tsv` `fts5.source_id` (`fts_guard`): FTS5 bytes are reproducible from one check-in only.
  Each row is compared with the independent `fts5_oracle.py` and logged, and the oracle's current postings must be the
  engine's (`fts5vocab`).
  - `tgios-fts` (main file, checkpointed): F1-F10. Two merges of 16 segments decide what is left: the first leaves
    nothing of F6, the second keeps F7's delete markers and drops its positions, and a later row under F7's rowid
    supersedes those markers. F8 is a word with a doclist index, F9 a 3,000-word message whose positions run over the
    end of a leaf. Every leaf fits its 4096-byte page.
  - `tgios-fts-sd`: S1, one removal before and one after the index's `secure-delete` option is set (config `version` 5;
    the pin never sets it). Its pages are 2048 bytes, so a full leaf overflows its page. That the app's own leaves
    overflow, because its cipher reserves bytes in each page, is UNVERIFIED.
  - `tgios-fts-undecided`: U1, a config `version` 6, which the engine refuses.
  - `tgios-fts-wal`: W1-W6, removals, an edit, a tag change and a reused rowid in the WAL, and an index row in a frame
    after the last commit (W5).
  - `tgios-fts-hostile`: H1-H12, not app-faithful: item identifiers, collections and tags the app never writes, an
    `automerge` option, and a message whose index row alone was removed.

  Regenerate them with the Telegram iOS `--out` command above, then every recover and residue expectation
  (`<variant>.residue.expect.json`, plan 4I6d Task 11: `tgios-main` and these five):

      py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --recover-oracle --out internal/parsers/iostelegram/testdata

## Photo gallery fixtures (plan 4K1)

### Android (`gallery-android`)

`gallery_android.py` is the family `gallery-android` of `telephony_gen.py` (Python 3 and `sqlite3` only, no Docker, not part
of `gen.sh all`). Its databases are built from the DDL snapshots of `schemas/gallery-android/`; `CROSSCHECK.md` there pins
the sources. Regenerate with:

```
py -3 -B -I tools/fixtures/telephony_gen.py --family gallery-android --out internal/parsers/androidgallery/testdata \
    --pins-go internal/parsers/androidgallery/pins_test.go --pins-package androidgallery_test
py -3 -B -I tools/fixtures/telephony_gen.py --family gallery-android --recover-oracle --out internal/parsers/androidgallery/testdata
```

`gallery-1307` changes with every run, because SQLite salts its WAL at random; commit it together with its pin and oracle.
The others are byte-identical. The expected records are written by the generator, which shares no code with the parser.

| Variant (`internal/parsers/androidgallery/testdata/`) | DDL | Holds |
|---|---|---|
| `gallery-900`, `gallery-1023` | `900.sql`, `1023.sql` | the rows at the path of the old provider |
| `gallery-1307` | `1307.sql`, with `-wal` | the rows at the path of the current provider, a part of them only in the WAL |
| `gallery-1023-upgraded-1307` | `1023-upgraded-1307.sql` | rows written before the upgrade (short records) and after it |
| `gallery-1506` | `1506.sql` | the rows of an Android 16 store |
| `gallery-deleted` | `1307.sql` on 1024-byte pages | live rows and deleted rows on free pages, for the recovery oracle |
| `gallery-nofiles` | no table `files` | no record |

The rows: image, video, audio, folder, playlist, an image the provider hides, trashed and pending items, absent, zero and
negative capture times, positions south, west and at 0, 0, and a row whose type cannot be decided.

### iOS (`photos-ios`)

`photos_ios.py` is the family `photos-ios` (it uses `ios_common.py` and the text rule of `gallery_android.py`). Its databases
are built from the reduced snapshots of `schemas/photos-ios/`, whose `CROSSCHECK.md` says what they rest on. Regenerate with:

```
py -3 -B -I tools/fixtures/telephony_gen.py --family photos-ios --out internal/parsers/iosphotos/testdata \
    --pins-go internal/parsers/iosphotos/pins_test.go --pins-package iosphotos_test
py -3 -B -I tools/fixtures/telephony_gen.py --family photos-ios --recover-oracle --out internal/parsers/iosphotos/testdata
```

`photos-17` changes with every run (WAL salts), the others do not.

| Variant (`internal/parsers/iosphotos/testdata/`) | DDL | Holds |
|---|---|---|
| `photos-12`, `photos-13`, `photos-15` | the snapshot of the same name | the rows, placed as in a backup |
| `photos-17` | `photos-17.sql`, with `-wal` | the rows; one asset and the trashing of another only in the WAL |
| `photos-deleted`, `photos-deleted-12` | `photos-17.sql`, `photos-12.sql` on 1024-byte pages | two live assets and eight deleted ones on free pages, for the recovery oracle |
| `photos-noasset` | no asset table | no record |

The rows: photo, live photo, screenshot, video, screen recording, an unknown kind, Recently Deleted, hidden, favourite, no
position, half of it, positions south, west and at 0, 0, whole and fractional dates, an asset in the cloud folder, attributes
that point to another asset, and folders that lead out of the Media folder.

## Photo and video files (plan 4K2)

`media_files.py` (Python 3 only, no Docker, not part of `gen.sh all`) builds small JPEG, HEIF, PNG, TIFF, MP4 and QuickTime
files byte by byte, with metadata structures and no real picture, and writes them with the literal record each must give.
Its encoders share no code with the Go decoder, and every value is fictional. The output is byte-identical with every run;
its SHA-256 is pinned in `internal/parsers/mediafiles/mediafiles_test.go`. Regenerate with:

```
py -3 -B -I tools/fixtures/media_files.py internal/parsers/mediafiles/testdata/files.json
```

## Encrypted databases (plans 10A, 4L1 and 4L2)

`sqlcipher.py` (Python 3.13, no Docker, not part of `gen.sh all`) has the real SQLCipher library write one database for each
supported set of settings, with its write-ahead log, and records what the library itself reads back. It needs the wheel
`sqlcipher3-0.7.0-cp313-cp313-win_amd64.whl` from PyPI (SHA-256
`63d5ea7d713d6ed69ff3e5cfb042b7350c4947e4c1b5faca5fd405250015cc8c`; SQLCipher 4.22.0 community), unpacked into a scratch
directory. The keys are counting bytes and protect nothing.

```
python -B tools/fixtures/sqlcipher.py --module-dir <unpacked wheel> --out internal/decode/sqlcipher/testdata
```

With `--encrypt` the same library encrypts a plain fixture and stops if the copy does not hold the same rows. The message
bodies reach their final values only in the log, so a reader that drops the log is noticed (plan 4L1, the test
`TestSignalFromTheEncryptedDatabaseToRecords` of `internal/cli`). `--text` names the
column whose texts change in the log. Regenerate the files whenever `signal-333` or `signal-ios-new` changes:

```
python -B tools/fixtures/sqlcipher.py --module-dir <unpacked wheel> --out internal/cli/testdata --encrypt internal/parsers/androidsignal/testdata/signal-333.db.gz --profile passphrase-v3
python -B tools/fixtures/sqlcipher.py --module-dir <unpacked wheel> --out internal/cli/testdata --encrypt internal/parsers/iossignal/testdata/signal-ios-new.db.gz --profile rawkey-v4 --text model_TSInteraction.body
```

## Encrypted iOS backup (plan 10B)

`ios_backup_encrypted.py` (Python 3.13, no Docker, not part of `gen.sh all`) writes one encrypted backup with a cipher of its
own, which checks itself against FIPS 197 and RFC 3394 first, and `expect.json`, the hashes of the plain contents. It holds
the `ios17-wal` messages database with its log, and one file for each thing that can go wrong (padding, a cut end, a key
bound to the device, no key, an empty file without a key, no row, a damaged row, another size). Its `keychain-backup.plist`
(plan 10C) has one item for each state: versions 0, 2 and 3, bound to the device, a changed check value, cut, an unknown
version; AES-GCM is written from SP 800-38D and checked against the test cases of its specification. The password and the keys protect nothing. No real backup
was used. The tests of `internal/decode/{backupcrypt,iosbackup}`, `internal/examine`, `internal/artparse` and `internal/cli`
share the file. Regenerate it whenever `ios17-wal` changes:

```
python -B -I tools/fixtures/ios_backup_encrypted.py --sms internal/parsers/iossms/testdata/ios17-wal --out internal/decode/backupcrypt/testdata/backup.zip
```

## Signal for Android (plan 4L1)

`signal_android.py` (family `signal-android`) builds six variants from `schemas/signal-android/{215,333}.sql`, whose headers
name the source commit; the statements are written from facts, no code is copied. Values that stand for keys start with
`NOT-A-KEY-`, which `TestKeysAreNeverEmitted` looks for. Regenerate the databases, the pins and then the recovery oracles:

```
python -B -I tools/fixtures/telephony_gen.py --family signal-android --out internal/parsers/androidsignal/testdata --pins-go internal/parsers/androidsignal/pins_test.go --pins-package androidsignal_test
python -B -I tools/fixtures/telephony_gen.py --family signal-android --recover-oracle --out internal/parsers/androidsignal/testdata
```

## Signal for iOS (plan 4L2)

`signal_ios.py` (family `signal-ios`) builds six variants from `schemas/signal-ios/{first-v2,head}.sql` in the same way. It writes
the archived objects of the app itself, so the parser's reader is checked against an independent writer:

```
python -B -I tools/fixtures/telephony_gen.py --family signal-ios --out internal/parsers/iossignal/testdata --pins-go internal/parsers/iossignal/pins_test.go --pins-package iossignal_test
python -B -I tools/fixtures/telephony_gen.py --family signal-ios --recover-oracle --out internal/parsers/iossignal/testdata
```

## Instagram (plan 4M1)

`instagram.py` (family `instagram`) builds six variants from `schemas/instagram/{android-10,android-11,ios}.sql`, which are the
schemas of real stores; every name, number and text in the rows is invented. `chat_common.py` holds the rules every messaging
application shares:

```
python -B -I tools/fixtures/telephony_gen.py --family instagram --out internal/parsers/instagram/testdata --pins-go internal/parsers/instagram/pins_test.go --pins-package instagram_test
python -B -I tools/fixtures/telephony_gen.py --family instagram --recover-oracle --out internal/parsers/instagram/testdata
```

## Snapchat (plan 4M2)

`snapchat.py` (family `snapchat`) builds ten variants of three stores from `schemas/snapchat/*.sql`, which are the schemas of real
stores without their comments; every name, number, key and text in the rows is invented:

```
python -B -I tools/fixtures/telephony_gen.py --family snapchat --out internal/parsers/snapchat/testdata --pins-go internal/parsers/snapchat/pins_test.go --pins-package snapchat_test
python -B -I tools/fixtures/telephony_gen.py --family snapchat --recover-oracle --out internal/parsers/snapchat/testdata
```

## Facebook Messenger (plan 4M3)

`messenger.py` (family `messenger`) builds seven variants of two stores from `schemas/messenger/*.sql`, which are the schemas of real
stores without their comments; every name, number, key and text in the rows is invented. The building of a store and the recovery
oracle are in `chat_common.py` (`Kit`), shared with `snapchat.py`:

```
python -B -I tools/fixtures/telephony_gen.py --family messenger --out internal/parsers/messenger/testdata --pins-go internal/parsers/messenger/pins_test.go --pins-package messenger_test
python -B -I tools/fixtures/telephony_gen.py --family messenger --recover-oracle --out internal/parsers/messenger/testdata
```
