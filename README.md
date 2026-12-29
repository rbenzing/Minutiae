# Minutiae

<div align="center">

[![Release](https://img.shields.io/github/v/release/rbenzing/Minutiae?style=for-the-badge)](https://github.com/rbenzing/Minutiae/releases/latest)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey?style=for-the-badge)](https://github.com/rbenzing/Minutiae/releases)
[![License](https://img.shields.io/badge/license-AGPL--3.0--or--later-blue?style=for-the-badge)](LICENSE)
[![CGO](https://img.shields.io/badge/cgo-optional-success?style=for-the-badge)](#-building-from-source)
[![Buy Me A Coffee](https://img.shields.io/badge/Buy%20Me%20A%20Coffee-FFDD00?style=for-the-badge&logo=buymeacoffee&logoColor=black)](https://buymeacoffee.com/russellbenzing)

**Forensically sound acquisition and analysis for mobile devices — finding the smallest details, including hidden and deleted data**

🔐 **Hash-Chained Audit Log** • 📱 **Android · iOS · USB Serial** • 🧾 **Verifiable Evidence** • 🐹 **Go**

[Features](#-features) • [Installation](#-installation) • [Usage](#-usage) • [Security](#-security-model) • [Roadmap](docs/ROADMAP.md)

</div>

---

**Minutiae** is a mobile-device forensics tool written in Go. It acquires
evidence from Android phones (ADB), iPhones/iPads (usbmuxd) and USB serial ports
into a **case** where every byte is hashed, every action is recorded in a
tamper-evident audit log, and the whole case can be re-verified at any time. It
then reads disk images, recovers deleted data, turns app databases into
searchable records, and shows the case in a report or a window.

> Evidence integrity is the product. If a convenient shortcut weakens it, it's a bug.

> ⚠️ **v1.0.0 status:** the device backends have been tested extensively against
> protocol-faithful fakes but have **not yet been validated on real hardware**.
> Run the [hardware acceptance steps](#-hardware-acceptance) on authorized test
> devices before relying on Minutiae in casework.

Use Minutiae only on devices you are authorized to examine.

---

## ✨ Features

- **Tamper-evident audit log** — every action is an append-only, SHA-256 hash-chained JSON line; editing, deleting or reordering any entry is detected
- **Hashed, never-overwritten artifacts** — every acquired file is streamed through SHA-256 + MD5, created with `O_EXCL`, and recorded in `manifest.jsonl`, `artifacts.db` and the audit log
- **`case verify`** — re-hashes every artifact and cross-checks files ↔ manifest ↔ database ↔ audit chain (including each artifact's recorded provenance); any discrepancy exits with code `4`
- **Partial evidence is kept, never hidden** — a cancelled (Ctrl-C), interrupted or short transfer keeps its bytes and is flagged `incomplete`
- **Read-only by default** — writing to a device (`android push`, serial transmit, DTR/RTS) requires `--allow-device-write` and is audited *before* any byte is sent
- **Android over ADB** — native pure-Go ADB client: device info, file listing/pull, logical acquisition of `/sdcard` (plus `getprop` and package list), and partition imaging on rooted devices with exact size verification
- **iOS over usbmuxd** — device info, AFC media listing/pull, and full logical backups via an in-house mobilebackup2 (DeviceLink) implementation hardened against hostile devices
- **USB serial** — port enumeration with VID/PID, receive-only raw console capture (`rx.bin` + timestamped transcript), modem lines de-asserted on open
- **Image analysis** — import disk images (raw/dd, split raw, **E01/EWF** with multiple segments) into a case, read MBR/EBR and GPT partition tables, browse filesystems read-only, extract files and export unallocated space as new hashed artifacts that record their full provenance (parent image, partition, filesystem entry, byte runs). **ext2/ext3/ext4** (extents or block maps, htree and inline directories, inline data, metadata checksums), **FAT12/16/32** (long names, 2-second local times) and **exFAT** (entry sets, validated checksums, `ValidDataLength`), **F2FS** (checkpoint packs, NAT/SIT journals, inline data and dentries, encrypted names), **HFS+/HFSX** (classic-HFS wrapper, B-tree catalog with extents overflow, hard links, zlib-compressed files, per-file data-protection flag) and **APFS** (checkpoint ring, object maps, B-trees, extents with holes and clones, hard links, extended-attribute names, name hashes with normalization-insensitive lookup, read-only snapshots as views, space-manager free space; encrypted volumes are detected and refused, compressed files are listed but not extracted) filesystems are readable, with deleted-entry flagging where the format keeps deleted names (names only; HFS+ and APFS keep none) and exact unallocated-space export; each reader is verified against real images built by the standard filesystem tools with independent expected results (tree, hashes, times, cluster chains or data extents, free space; the populated HFS+ and APFS images are written by Linux kernel drivers under QEMU, with nothing loaded into the host kernel) and fuzzed against hostile input; E01 images are verified against the hashes the acquirer stored (`image info --verify`, audited) and an unreadable chunk is an error, never zeros; see [Known limitations](docs/limitations.md)
- **SQLite file library** — `internal/sqlitefile`, the one reader every SQLite evidence file goes through (messages, calls, browser data and app databases are mostly SQLite): pure Go on `io.ReaderAt`, never an engine or driver, never a write and never a file created next to the evidence. `Live()` is the state the SQLite engine would show: the database plus the committed WAL frames and, when a valid hot journal exists, the rolled-back pages, all in memory; `History()` lists the older versions the files still hold (rows of freelist pages, superseded and uncommitted WAL frames, journal before-images, pages a hot journal hides) as leads with their method, origin, table label, relation to the live data and an ordinal confidence, each with the exact file, page, cell, offset and frame it lies at. It is compared against the real SQLite engine on engine-made files (reduced matrix by default, 45 scenarios and 1448 WAL mutations behind the `sqlitematrix` build tag), against committed fixtures with independent oracles, and fuzzed against hostile input; a structure that cannot be trusted is skipped with a warning or fails closed, never zero-filled. The parsers and the recovery passes build on it; see [Known limitations](docs/limitations.md)
- **Unified records database** — parsed records (messages, calls, contacts, web visits, files, events ...) live in `artifacts.db` with full provenance (artifact, source path, locator, byte range, parser identity and version, deleted/recovered flags, microsecond timestamps with their time-zone basis). Every batch of records is announced in the hash-chained audit log with a digest *before* any row is written, the record tables are immutable (triggers) and `case verify` recomputes every digest, run, supersession and range, so an altered, deleted, injected or repointed record exits `4`. A newer complete run of a parser supersedes an older one without deleting it. Existing cases are moved to the new schema only by the explicit, audited `case upgrade`. Read it with `records list|show|stats` (filters, stable keyset pagination, terminal-safe output) and search it with `records search` (a verified full-text index). The parsers below fill it; see [Known limitations](docs/limitations.md)
- **Artifact parser host** — `parse list` shows the registered parsers, `parse plan` shows which parser would run on which artifact (nothing is parsed or stored), and `parse run` runs them in the same process, one job at a time, re-hashing every input against the manifest before and after the job, recovering panics, abandoning a parser that ignores cancellation, and writing every record through the audited records writer with the parser's name, version and a hash of its source. Parsers are trusted, reviewed code held to purity rules by tests (no case-write API, no clock, no goroutines); the isolation is mechanical, not an operating-system sandbox. The contract, the registry, the validators of the eight core record types and the host are in place; thirty parsers ship: Android SMS/MMS, call log and contacts (`android.mmssms`, `android.calllog`, `android.contacts`), iOS messages, call history and address book (`ios.sms`, `ios.calls`, `ios.addressbook`), browser history (`chromium.history`, `safari.history`) and WhatsApp on Android (`android.whatsapp.msgstore`, `android.whatsapp.contacts`) and on iOS (`ios.whatsapp.chats`, `ios.whatsapp.calls`, `ios.whatsapp.contacts`), calendars on Android and iOS (`android.calendar`, `ios.calendar`), the photo gallery on Android and iOS (`android.gallery`, `ios.photos`: the photos and videos the phone lists, with trash and hidden state, position and linked file), the photo and video files themselves (`media.files`: the capture time, camera and position stored inside the file), Telegram on iOS (`ios.telegram`) and on Android (`android.telegram`, through the pure TL decoder `decode/tl`) and Google Messages on Android (`android.googlemessages`: `bugle_db` by the AOSP core signature, a transport that no cited code decides is `unknown`, never merged with `android.mmssms`) and Signal on Android and iOS (`android.signal`, `ios.signal`: messages, reactions, calls and contacts of the copy `sqlite decrypt` writes) and Instagram on Android and iOS (`android.instagram`, `ios.instagram`: direct messages, calls and contacts) and Snapchat on both (`snapchat.messages`, `android.snapchat`, `ios.snapchat`: messages and accounts) and Facebook Messenger on both (`messenger.messages`, `android.messenger`: messages, encrypted ones too, reactions, calls and contacts); `parse list` prints them. See [Known limitations](docs/limitations.md)
- **Reports** — `report create` writes a case as HTML pages, CSV tables and, with `--pdf`, PDF files that open anywhere: every record with its source, hashes and audit entry, the chain of custody and a hash list; deleted, recovered, incomplete and unchecked data is always called that, and text from a device can neither run nor hide anything; see [Known limitations](docs/limitations.md)
- **Case window** — `gui` opens a case in a window: overview, records with filters and text search, each record with its source and hashes, the timeline, conversations, who shares them with whom, a map of the stored positions (drawn here: no map server is asked), photos and videos to look at and play, and the artifacts down to their bytes; it only reads, except that it keeps what you ask a language model in it, and no other program or web page can read the case through it
- **Questions in plain words** — `ask` lets a language model on your own computer search a case and answer: Minutiae does the searching and counting, takes out citations of records the model was not shown, and marks numbers it cannot trace; a lead, never evidence. The window of `gui` can ask the same way
- **Windows-safe evidence names** — device file names that are illegal on Windows (`:`, `?`, `CON`, case/8.3 collisions, names over 200 bytes) are stored under safe local names while the original remote path is preserved
- **Single static binary** — pure Go by default (static, no C dependency; decryption is pure Go too, and no cgo package exists today); one cross-platform `go run ./tools/check` gate (tidy, vet, lint, build, cross-builds, tests)

---

## 📋 Requirements

| Requirement | Notes |
|---|---|
| Windows 10/11, Linux or macOS (x64 / arm64) | Primary development platform is Windows 11 |
| [Go 1.26+](https://go.dev/dl/) | Only to build from source; `go.mod` pins `toolchain go1.26.8` and auto-downloads it |
| [Android SDK Platform-Tools](https://developer.android.com/tools/releases/platform-tools) | For Android: provides the `adb` server (`adb start-server`) |
| Apple Mobile Device Service | For iOS on Windows: installed with [iTunes](https://www.apple.com/itunes/) or the Apple Devices app |
| [usbmuxd](https://github.com/libimobiledevice/usbmuxd) | For iOS on Linux (built in on macOS) |
| USB serial driver | For serial: the vendor driver for your adapter (FTDI, CP210x, CH340, Qualcomm, …); check it with `minutiae drivers check` |
| Chrome, Edge or Chromium | Only for `report create --pdf` and `gui` |
| [llama.cpp](https://github.com/ggml-org/llama.cpp/releases) and a model file (GGUF) | Only for `ask` and for questions in the window of `gui`; a graphics card with 8 GB is advised |

---

## 📦 Installation

### 1. Download the release binary

Grab the binary for your platform from the
[latest release](https://github.com/rbenzing/Minutiae/releases/latest) — or
[build from source](#-building-from-source).

### 2. Install the device services you need

- **Android:** install Platform-Tools, then `adb start-server`. On the phone, enable USB debugging and accept the RSA prompt.
- **iOS:** install iTunes / Apple Devices (Windows) or usbmuxd (Linux). Unlock the device and tap **Trust**.
- **Serial:** get the driver from its maker, check the file with `minutiae drivers check FILE` before you install it, and note the port (`COM3`, `/dev/ttyUSB0`, …).

### 3. Check what Minutiae can see

```bash
minutiae devices
```

Backends that are unavailable are reported as warnings; the others still list
their devices.

---

## 🚀 Usage

### Create a case

```bash
minutiae case new --dir ./cases --id CASE01 --examiner "Jane Doe" --description "Seized handset"
```

### Acquire

```bash
# Android
minutiae android info    --case ./cases/CASE01
minutiae android logical --case ./cases/CASE01 --root /sdcard
minutiae android pull    --case ./cases/CASE01 /sdcard/DCIM/IMG_0001.jpg
minutiae android partitions                                  # rooted devices
minutiae android image   --case ./cases/CASE01 --partition userdata
minutiae android push    --case ./cases/CASE01 --allow-device-write local.apk /sdcard/local.apk   # writes to the device; audited first

# iOS
minutiae ios info   --case ./cases/CASE01
minutiae ios ls     /DCIM
minutiae ios pull   --case ./cases/CASE01 /DCIM/100APPLE/IMG_0001.HEIC
minutiae ios backup --case ./cases/CASE01

# USB serial (receive-only unless --allow-device-write)
minutiae serial list
minutiae serial console --port COM3 --baud 115200 --case ./cases/CASE01

# Ask a phone on a serial port for maker, model, revision and IMEI (five fixed AT commands, each audited; not yet tried on a real phone)
minutiae serial identify --port COM7 --case ./cases/CASE01 --allow-device-write

# Ask the chip of a Qualcomm phone in emergency mode for its serial number, hardware ID and key hash (no program is loaded; not yet tried on a real phone)
minutiae serial identify --protocol sahara --port COM9 --case ./cases/CASE01 --allow-device-write

# Drivers of this computer: who signed them, and is a downloaded file the one its maker published (Windows)
minutiae drivers list
minutiae drivers check ./qud-win-v1.00.95.10_64bit_signed.zip
minutiae drivers check ./driver.exe --sha256 <hash from the maker's page>
```

Device selection: `--serial` (Android) or `--udid` (iOS) is optional when
exactly one device of that kind is connected.

### Analyse images

Images are imported into the case first, so every analysis works on a hashed,
read-only copy and every result is tied back to it. `<ref>` is the image's
artifact path in the case (printed by `import`; for a split image, any one of its
segments) or its artifact id (`import --json`).

```bash
# Import one image: the files are its segments 1..N, in the order given (nothing is sorted)
minutiae image import --case ./cases/CASE01 --device seized-sd disk.img
minutiae image import --case ./cases/CASE01 disk.001 disk.002 disk.003

# Container, partition table and filesystems
minutiae image info    --case ./cases/CASE01 <ref>

# E01 only: recompute MD5/SHA-1 of the media and compare with the hashes the acquirer stored
# (one audited image.verify entry; match/absent exit 0, mismatch exit 4, unverified exit 1)
minutiae image info    --case ./cases/CASE01 <ref> --verify

# Browse a filesystem (-p picks the partition; optional when only one holds a recognized filesystem)
minutiae image ls      --case ./cases/CASE01 <ref> -p 1 -r /Users
minutiae image ls      --case ./cases/CASE01 <ref> -p 1 --deleted /
minutiae image stat    --case ./cases/CASE01 <ref> -p 1 /Users/jane/notes.txt

# APFS only: read a volume as it was in a snapshot (xid:<n>, name:<name>, or a bare value that matches exactly one)
minutiae image ls      --case ./cases/CASE01 <ref> -p 1 --snapshot xid:261 /Data/docs

# Copy files out of the image into the case (new hashed artifacts with provenance)
minutiae image extract --case ./cases/CASE01 <ref> -p 1 -r /Users/jane
minutiae image extract --case ./cases/CASE01 <ref> -p 1 -r --snapshot name:snap1 /Data/docs   # APFS snapshot

# Export unallocated space: a filesystem's free space, or the gaps outside every partition
minutiae image unalloc --case ./cases/CASE01 <ref> -p 1
minutiae image unalloc --case ./cases/CASE01 <ref> --volume

# F2FS roll-forward: data fsync'd after the last checkpoint (the kernel would replay it at mount)
minutiae image journal ls     --case ./cases/CASE01 <ref> -p 1          # the chain, read-only
minutiae image journal show   --case ./cases/CASE01 <ref> <seq> -p 1    # its nodes
minutiae image journal report --case ./cases/CASE01 <ref> -p 1          # reports/p1-f2fs/rollforward.jsonl
minutiae image journal blocks --case ./cases/CASE01 <ref> <seq> -p 1    # node blocks as journal-block artifacts
minutiae image recover --case ./cases/CASE01 <ref> -p 1 --rollforward --all

# ext4 journal (jbd2): the transactions still in the log, read-only (never replayed, never shown by image ls)
minutiae image journal ls     --case ./cases/CASE01 <ref> -p 1 [--no-stale]    # live and stale transactions
minutiae image journal show   --case ./cases/CASE01 <ref> <seq> -p 1 [--region live|stale]
minutiae image journal report --case ./cases/CASE01 <ref> -p 1 [--no-stale]    # reports/p1-ext4/journal.jsonl
minutiae image journal blocks --case ./cases/CASE01 <ref> <seq> -p 1 [--region live|stale]   # log slots as journal-block artifacts
minutiae image recover --case ./cases/CASE01 <ref> -p 1 --use-journal none|committed|stale --all
```

The roll-forward chain is reported, never applied: `image ls` never shows it. `image recover
--rollforward` recovers the files the replay would create as class `post-checkpoint-file`
(not deleted, never live, confidence at most 60; a file that needs an indirect node is a
prefix) and takes only `--all` or `id:rollforward:<ino>`. A chain that is cut is flagged
`INCOMPLETE`; `case verify` recomputes the reports, block copies and files.

On ext2, ext3 and ext4, `image journal` reads the jbd2 journal and never applies it. A transaction
is `live` (the kernel would replay it at mount) or `stale` (left in the log by earlier use);
`--stale` spells out the default and `--no-stale` leaves the stale ones out, and a sequence that
names both needs `--region`. Every transaction states its commit and checksum state, and that
it is unknown whether it was applied. `image recover --use-journal committed` adds the inode copies
of committed live transactions as a source (method `ext4-journal-inode`), and `stale` also the
committed stale ones; the confidence is at most 40 on a real image, and a journal-sourced file is
history, never live. A journal that is cut (a fast-commit area, a cap, an image that ends) is
flagged `INCOMPLETE`; `case verify` recomputes the reports, block copies and files.

Deleted-data recovery (every command writes new hashed artifacts with provenance; `--list` writes nothing but the `case.open` audit entry):

```bash
minutiae image recover --case ./cases/CASE01 <ref> -p 1 --list           # what a recovery would write
minutiae image recover --case ./cases/CASE01 <ref> -p 1 --all            # recover every deleted file (FAT, exFAT, ext4, F2FS)
minutiae image carve   --case ./cases/CASE01 <ref> -p 1                  # signature carving of the unallocated space (default scope)
minutiae image carve   --case ./cases/CASE01 <ref> -p 1 --raw --types jpeg,sqlite   # the whole partition, only these types
minutiae image slack   --case ./cases/CASE01 <ref> -p 1                  # file and volume slack as slack artifacts
minutiae ios backup-decrypt --case ./cases/CASE01 --password-file pw.txt <Manifest.db id>   # decrypted copy of an encrypted iOS backup, with the password you have
minutiae ios backup-keychain --case ./cases/CASE01 --password-file pw.txt <Manifest.db id>  # then: every keychain item of it; passwords and keys are withheld without --include-secrets
minutiae sqlite decrypt --case ./cases/CASE01 --key-file key.txt <id>     # decrypted copy of an SQLCipher database (Signal), with a key you have
minutiae sqlite recover --case ./cases/CASE01 <artifact id>              # deleted, WAL and journal rows of a database artifact
minutiae case verify   --case ./cases/CASE01                             # recomputes recovered files, carves, slack and rows
```

Recovered data is never shown as live, its confidence is capped by its provenance, and `case verify` reproduces it.

One `import` call imports exactly one image; run it once per image. Deleted
entries are listed and flagged, and extraction skips them (only `image recover` recovers them, with
capped confidence), and encrypted files are
extracted as ciphertext. ext2, ext3 and ext4 are read as found (the journal is
not replayed), FAT12/16/32 and exFAT likewise (a FAT file whose cluster chain
ends early is extracted as an `incomplete` partial artifact), and F2FS is read as
of its last checkpoint (fsync'd data written after it is not applied; compressed
files are not supported), HFS+ and HFSX are read as found (the journal is not replayed, and a volume with pending journal transactions refuses unallocated-space export; decmpfs-compressed files are decompressed only for the zlib types), and anomalies a
reader notices are written to the audit log as `analysis.warning` entries. E01 sets
are read like raw images (an incomplete set opens with a warning, and a corrupt
chunk fails the read instead of returning zeros; a file that reaches one is
extracted as an `incomplete` partial artifact up to that chunk). APFS is read
as of its newest valid checkpoint (older checkpoints and deleted data are not
interpreted), each volume shows its snapshots under a synthetic `.snapshots`
directory that recursive `ls` and `extract` do not enter and say so in the audit
log (read a snapshot with `--snapshot <xid:N|name:NAME>` on `image ls` and
`image extract`, which record the snapshot in each artifact's provenance), an
encrypted APFS volume is reported but not read, and decmpfs-compressed APFS
files are listed but not extracted.

### Parse

```bash
minutiae parse list                                                # the parsers of this build
minutiae parse plan    --case ./cases/CASE01                       # which parser would run on which artifact; nothing is parsed
minutiae parse plan    --case ./cases/CASE01 --scan                # also look for databases kept under another name
minutiae parse run     --case ./cases/CASE01                       # parse everything that was found
minutiae parse run     --case ./cases/CASE01 --parser ios.sms --artifact <id>
minutiae parse recover --case ./cases/CASE01                       # deleted rows of the same databases, as typed records
```

`parse run` skips what a parser already parsed (`--reparse` parses it again).
Recovered and carved files, and files from snapshots, are parsed only with
`--include-recovered` and `--include-snapshots`. A job that is incomplete, unparsed
or refused gives exit code 1, an input that does not match the evidence 4.

### Records

Parsed records are stored in the case database. A case created before the records
database existed is upgraded explicitly (audited, never automatic):

```bash
minutiae case upgrade --case ./cases/CASE01

# Newest first, 50 per page; text lines show id, time, type, markers and summary
minutiae records list  --case ./cases/CASE01 --type message --from 2026-10-01T00:00:00Z --sort -ts --limit 50
minutiae records list  --case ./cases/CASE01 --deleted only --recovered any --parser sms-parser@1.2
minutiae records list  --case ./cases/CASE01 --limit 50 --cursor <next cursor of the previous page>

# One record with its artifact, source, parser, batch and run (--payload adds the structured payload)
minutiae records show  --case ./cases/CASE01 1234 --payload

# Counts, overall and by type | parser | artifact | deleted | run
minutiae records stats --case ./cases/CASE01 --by parser

# Timeline: every time of the selected records (main time, and named times such as sent, read, created) in one order
minutiae records timeline --case ./cases/CASE01 --from 2026-10-04T00:00:00Z --to 2026-10-05T00:00:00Z
minutiae records timeline --case ./cases/CASE01 --type message --kind time:read --sort -ts
minutiae records timeline --case ./cases/CASE01 --zone unknown      # the times of unknown zone, on their own

# Communications: who the messages and calls are with, and who shares conversations
minutiae records comms --case ./cases/CASE01                       # the busiest 100 addresses
minutiae records comms --case ./cases/CASE01 --links --limit 0     # every pair of addresses that share a conversation

# Locations: the positions messages, calendar entries and photos hold
minutiae records locations --case ./cases/CASE01 --limit 0

# Keyword lists: every term of a list (one per line) counted, and its first hits listed with their state
minutiae records keywords --case ./cases/CASE01 --list words.txt --hits 20
minutiae records keywords --case ./cases/CASE01 --list fragments.txt --substring --json
```

`records timeline` prints one line per event: its time, its kind (`time` for a
record's main time, with its end; `time:KIND` for a named time), the record id,
type, markers and summary. Its `--from`/`--to` select events by their own time.
A time of unknown zone (`~local`) is never placed among the others: it is left
out, counted at the end, and listed by `--zone unknown`. The records with no time
at all are counted too.

`records comms` prints one line per address: the address exactly as stored and
its shape (phone, email, ...), its messages by role (and those that name it only
as a thread member) and its calls by direction,
its first and last time, how many of its records are not live, and the names
the evidence gives it (from messages, calls and contact cards that hold exactly
that address). Nothing is merged: two spellings of a number, or one person in
two apps, are two addresses, and the device owner is not detected. `--links`
lists the pairs of addresses that share conversations (threads, kept apart per
artifact), with how many of those conversations have no live record; a
conversation of more than 256 members gives no links and is counted. An address
or a name longer than 512 bytes is clipped on a line and kept whole in `--json`.

`records locations` prints one line per position: its record's time, its kind (a
sent place, a live share and its last position, a venue, the point an app keeps
with a photo, the position the gallery stores with one or the photo file holds,
a calendar place), latitude and longitude with every stored digit, name, address, and the record with its state when it is not live. **A position is
what an app stored: it does not show where the device or a person was.** One
without usable coordinates is listed with the reason, and `0, 0` is marked: it is
a place, and also what programs write for none. Positions in message text and in
links are not read. Messages parsed before this command
existed are counted as `NOT LIFTED`: parse their artifacts again to see theirs.
Photos of an Android gallery that stores no positions (Android 10 to 15) are
counted as `NOT INDEXED`: their files may hold one, which `media.files` reads.
`report create` lists the same positions of its records (`locations/`,
`csv/locations.csv`).

`records keywords` reads a keyword list (UTF-8, one term per line, blank lines
skipped, no comment syntax, at most 1,000 terms) and searches the selected
records for every term in one snapshot of the full-text index. No line is
query syntax. A line is a word or phrase, matched without regard to case,
accents, punctuation, symbols or emoji (`C++` finds every `c`), and a word inside
a run written without spaces (Thai, or Korean with an ending) is missed: 0 hits is
not proof that a text is absent. With `--substring` a line is a piece of text of
at least 3 characters, found anywhere. Each term gets its exact hit count; `--hits N` (at most 1,000) lists
its first hits, lowest record id first, with their state and how many of them
are not live. A line the index cannot search refuses the whole list, naming the
lines (search such a term alone with `records search --scan`). The list's name,
SHA-256 and line count are printed with the results.

A cursor only continues the listing (filters, `--sort`, case) that produced it.
Records of a superseded run are hidden unless you pass `--all-runs`. Text output
escapes every control, escape-sequence and bidirectional character a record
carries; `--json` keeps the strings as stored.

These commands read the database as it is and do not verify it: run
`case verify` first if the listing matters (a forged row, or a forged
supersession pair that hides a run, is only found by `case verify`). They do
refuse a database whose tables, indexes, views or triggers are not the ones this
build defines (exit 4). Hiding a superseded run uses the stored supersession
table, which `case verify` proves equal to its recomputation from the runs.

#### Full-text search

`records search` finds records whose summary or body contains your words. The
index is derived data (it never replaces a record) and `case verify` proves it
equals what the records say. A case created before full-text search is moved in
two explicit steps, both audited:

```bash
minutiae case upgrade   --case ./cases/CASE01     # schema v3; records are kept
minutiae records reindex --case ./cases/CASE01    # builds the index from the records

minutiae records search --case ./cases/CASE01 'meeting "second floor" -cancelled'
minutiae records search --case ./cases/CASE01 --in body --type message --from 2026-10-01T00:00:00Z invoice OR receipt
minutiae records search --case ./cases/CASE01 --substring 'ab-12'     # literal text, 3+ characters
minutiae records search --case ./cases/CASE01 --rank --limit 20 password   # best matches first, no paging
minutiae records search --case ./cases/CASE01 -- -x                       # a query that starts with -
```

| Query | Meaning |
|---|---|
| `foo bar` or `foo AND bar` | both words (AND is optional; upper case only) |
| `foo OR bar` | either (`OR` in upper case; lower-case `or` is a word) |
| `"foo bar"` | the words next to each other, in this order |
| `foo*` | words starting with `foo` (2 or more letters or digits before the star) |
| `-foo` or `-"foo bar"` | records without it (every group needs a positive term) |
| anything else | plain text: `*` inside a word, `:`, parentheses, `NEAR`, `^` mean nothing special |

Text is matched without case, accents, width or compatibility differences
(`Straße` finds `STRASSE`, `café` finds `cafe`). Punctuation separates words, so
`c++` searches the word `c` and `a-b` the phrase `a b`; use `--substring` to
match punctuation. A run of CJK characters is one word, and emoji are not words
(a term with no letter or digit is refused). Hits come in the order of
`records list`, with a snippet per matching column (the match is shown between
`⟦` and `⟧`; a snippet line without one means that column did not match);
`--no-snippets` omits them. `--timeout` (default 30 s) bounds a search. Search
reads only: it never changes the case.

If the index is not current (a case just upgraded, or a build with a newer
normalization), `records search` and ingesting refuse until `records reindex`
has run; `case verify` says so in a notice (exit 0: the index content is then not
compared until the reindex). A state that the audit log does not explain, such as an
edited or deleted index state, is a problem (exit 4) and the content is still compared.

### Verify

```bash
minutiae case info   --case ./cases/CASE01
minutiae case verify --case ./cases/CASE01
```

`case verify` also recomputes the full-text index from the records (its temporary
files live under `<case>/tmp/`, removed when it ends). It prints each problem as a `PROBLEM:` line and each notice (an
upgrade announced but not concluded, a recovered ingest) as a `NOTICE:` line,
with case text escaped, and exits 4 when it found a problem.

An audit log cannot prove by itself that its end was not rewritten. Store an anchor
outside the case, and check the log against it later:

```bash
minutiae case anchor-keygen --out ./anchor.pem                                           # optional: a key to sign anchors with
minutiae case anchor --case ./cases/CASE01 --out ./CASE01.anchor --sign-key ./anchor.pem
minutiae case verify --case ./cases/CASE01 --anchor ./CASE01.anchor --anchor-key ./anchor.pem.pub
```

The private key is not encrypted: keep it off the computer that holds the evidence.

### Hash sets

```bash
minutiae case hashes --case ./cases/CASE01 --known-hashes rds.csv --notable-hashes interest.txt
minutiae case hashes --case ./cases/CASE01 --known-hashes rds.csv --unmatched --verify
```

`case hashes` says which artifacts of the case are in a list of hashes: known files
(`--known-hashes`, such as a reference set of published software) or files of
interest (`--notable-hashes`); both can be repeated. A list is a text file with one
SHA-256 or MD5 per line, with or without a name after it (the output of
`sha256sum`), or a CSV whose header names a `sha256` or `md5` column. It can be of
any size. A list with a line that is no entry is refused whole and exits 2, naming
the lines. An entry with a SHA-256 is compared by it alone; a match by MD5 is marked,
because MD5 can be forged; an entry with only a SHA-1 cannot be compared and is
counted. An artifact that is incomplete, recovered, encrypted or read across
acquisition gaps, or a file of a device backup (which can be encrypted), is
`undecided` when no list holds it, never "in no set".
**Known does not mean harmless**, and only artifacts are compared: a file inside an
image is compared once it is extracted.

The NSRL reference data set (RDSv3) is a SQLite database. Export its hashes with the
`sqlite3` program; the older `NSRLFile.txt` also works, by its MD5 only:

```bash
sqlite3 -csv -header RDS.db ".output rds.csv" "SELECT sha256, md5 FROM FILE;"
```

### Report

```bash
minutiae report create --case ./cases/CASE01 --out ./CASE01-report --verify
minutiae report create --case ./cases/CASE01 --out ./messages --type message --from 2026-10-01T00:00:00Z
minutiae report create --case ./cases/CASE01 --out ./CASE01-pdf --verify --pdf
minutiae report create --case ./cases/CASE01 --out ./CASE01-words --keywords words.txt
minutiae report create --case ./cases/CASE01 --out ./CASE01-hashes --known-hashes rds.csv --notable-hashes interest.txt
```

Writes a new folder another person can read without Minutiae and without a
network: `report.html` (start there), a page and a CSV table for each record type,
a timeline of every time of those records (`timeline/`, `csv/timeline.csv`; the
times of unknown zone apart, in `csv/timeline-unplaced.csv`),
the artifacts with their hashes, the parse jobs, the audit log, and `SHA256SUMS`
over every file. The filters are those of `records list`, and the report prints
them. With `--verify` the full `case verify` runs first and its result opens the
report (a problem exits 4, whether or not the report can be written); without it the report says
that integrity was not checked. A folder that holds `INCOMPLETE.txt` is a report
that did not finish. The folder must not exist and must be outside the case.

`--pdf` also writes every page as a PDF into `pdf/`, a long page as numbered parts (`-part-0001.pdf` and on). The Chrome, Edge or Chromium browser
installed on the computer prints them, without a window and told to use no network; `--browser`
names another one. The report says which program printed them, and `SHA256SUMS` covers them.

`--keywords FILE` (and `--keywords-substring`) adds a keyword section: the list's
name, size, SHA-256 and mode on the first page, one row per term with its exact
hit count (`keywords/terms-0001.html`, `csv/keywords-terms.csv`), and for every
term with hits its first 1,000 hits with their state, each linked to its record
(`keywords/term-LLLL-0001.html`, `csv/keywords-hits.csv`). The list is searched
before anything is written: a bad list or an index that is not current stops the
report before the audit log says it started.

`--known-hashes FILE` and `--notable-hashes FILE` add the comparison of
[`case hashes`](#hash-sets): each set with its SHA-256, the artifacts in a set and those without a match
(`hashes/`, `csv/hashes-*.csv`). It covers every artifact, whatever the filter of the records.

Every command accepts `--json` for machine-readable output.

### Look through a case in a window

```bash
minutiae gui --case ./cases/CASE01
```

Opens a window with an overview of the case, its records (filters and text search),
each record with its source, hashes and audit entry, the timeline, the
conversations, the photos and videos, and the artifacts with their bytes. Photos
show and videos and sound play in the window, also inside the conversation they were
sent in; the whole file is compared with its hash first, and a file that does not
match is not shown. Which formats show depends on the browser: the common ones do,
and HEIC photos and HEVC videos need an HEVC decoder on the computer. Where a file
cannot be shown the window says why. It only reads: nothing in the window changes the case, unless you open it with a language model
([below](#ask-a-case-a-question)). The window is
one of the Chrome, Edge or Chromium browser installed on the computer (`--browser`
names another one); its pages come from Minutiae itself and need no network. The
command ends when the window is closed, and until then no other command can use the
case. If a page meets damaged data it says so, and the command then exits 4.
The page of people leads to a drawing of who shares conversations with whom, and the map
shows the positions that apps stored. Behind them are the coasts of the world and, for the
United States, borders, highways and towns down to views of about 11 km. All of it is
built in and there are no streets: no map server is asked, as it would learn the places of the case
([limitations](docs/limitations/gui.md)).

### Ask a case a question

```bash
minutiae ask --case ./cases/CASE01 --server ./llama/llama-server --model ./Qwen3.5-9B-Q4_K_M.gguf \
  --model-sha256 03b74727a860a56338e042c4420bb3f04b2fec5734175f4cb9fa853daf52b7e8 "How many calls came from Dana in March 2026?"
```

A language model on your computer chooses the searches and words the answer. Minutiae runs the searches, counts, and prints
the records the answer cites. A citation of a record the model was not shown is taken out, and a number or date that Minutiae
did not count and that no cited record holds is marked. **An answer is a lead, not evidence**: that a sentence follows from its
record is yours to check. Without a question the command reads one from each line and keeps the model loaded.

To ask in the window instead, give `gui` the same `--model`, `--model-sha256` and `--server`: its page Ask then takes questions, and
the records an answer cites are links.

Minutiae downloads nothing. Install [llama.cpp](https://github.com/ggml-org/llama.cpp/releases) and a model that can call tools
yourself. Tried was `Qwen3.5-9B-Q4_K_M.gguf` (5.7 GB, from
[unsloth/Qwen3.5-9B-GGUF](https://huggingface.co/unsloth/Qwen3.5-9B-GGUF), the hash above) with llama.cpp build b13758 for Vulkan.
Without `--model-sha256` the command prints the hash of the file and stops, so that you can compare it with the publisher's.
The server is open to that command alone and is told to use no network; a firewall rule that forbids it the network is still
advised. Questions and answers are kept in the folder `ai` of the case, apart from the artifacts, and `case verify` checks them
([limitations](docs/limitations/ask.md)).

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | General error (also a search that ran past `--timeout`, and a reindex or an ingest refused because another ingest or reindex is active) |
| `2` | Usage error (bad flag, missing argument, unknown command, a bad filter, cursor, page or search query, a case that needs `case upgrade`, or a full-text index that is not current: run `records reindex`) |
| `3` | Device error (not found, unauthorized, not rooted, unsupported, write not allowed) |
| `4` | Integrity failure (`case verify` found a problem, such as a full-text index that does not equal the records; the audit log/database is missing or corrupt, or the records database schema is not the one this build defines; also a damaged full-text structure met by a search) |

### Case layout

```
cases/CASE01/
  case.json        id, examiner, created, tool version, host
  audit.jsonl      append-only, SHA-256 hash-chained action log
  manifest.jsonl   one record per artifact (path, size, sha256, md5, source, incomplete)
  artifacts.db     SQLite index (schema v3: artifacts, unified records tables, full-text index)
  case.lock        held while a command has the case open
  artifacts/<device>/<acquisition>/...
```

---

## 🏗️ Architecture

Minutiae is a single Go binary. Every byte from a device flows through one
choke point — `evidence.Case` — which hashes, records and audits it.

```
device ──► backend (android | ios | serial) ──► evidence.Case.Capture ──► artifact + manifest + db + audit
                                                         ▲
                              cli (cobra) ───────────────┘
```

| Layer | Package | Role |
|---|---|---|
| CLI | `internal/cli` | Thin cobra layer: flags, progress, exit codes |
| Evidence | `internal/evidence` | Case, hash-chained audit log, manifest, `artifacts.db`, verify, case lock |
| Device | `internal/device` | Backend-neutral interfaces, registry, audited acquisition helpers |
| Serial | `internal/transport/serial` | Port enumeration and configuration (`go.bug.st/serial`) |
| Host drivers | `internal/hostdriver` | Which driver serves a port, its hash and signature, the files makers published |
| Protocol | `internal/protocol` | Raw console with audited, gated transmit; identity questions (AT, Sahara) |
| ADB | `internal/android/adb` | Native ADB host + sync protocol client (no Minutiae imports) |
| Android | `internal/android` | Info, pull/push, logical acquisition, root detection, imaging |
| mobilebackup2 | `internal/ios/mb2` | DeviceLink host, binary-plist validator, staging handlers |
| iOS | `internal/ios` | go-ios adapter (usbmuxd, lockdown, AFC), backup → staging → artifacts |
| Image | `internal/image` | Disk-image containers (raw, split raw, E01) as read-only `io.ReaderAt`; `ewf` reads EWF v1 (E01) segment sets with chunk-table trust rules and stored-hash verification, `ewftest` is its builder |
| Volume | `internal/volume` | MBR/EBR and GPT partition tables; unallocated gaps between partitions |
| Filesystem | `internal/filesys` | Filesystem interface, entries and byte runs, block cache; `detect` probes drivers, `f2fs` reads F2FS, `ext4` reads ext2/3/4, `fat` reads FAT12/16/32, `exfat` reads exFAT, `hfsplus` reads HFS+/HFSX, `apfs` reads APFS (volumes, snapshots as views), `fstest` is the test filesystem |
| Examine | `internal/examine` | The only bridge from parsers to the case: import, sessions, extract, unallocated export, provenance |
| SQLite | `internal/sqlitefile` | Pure-Go read-only SQLite file library: pages, freelist, WAL, rollback journal, `Live()` (engine semantics, hot journal rolled back in memory) and `History()` (recovered-row leads with provenance); imports no Minutiae package and no engine; `sqlitetest` is its independent test builder |
| Recovery | `internal/carve`, `internal/dbrecover` | Signature carving; deleted, WAL and journal rows of SQLite databases |
| Parsers | `internal/parse`, `internal/artparse`, `internal/parsers`, `internal/decode`, `internal/recordtypes` | The parser contract, the host that runs the parsers, one package per parser, the decoders they share, and the payload of each record type |
| Records | `internal/records` | Unified record database: record model and type registry, the audited batch writer and ingest lifecycle (the only code that writes the record tables), supersession, and the read-only reader behind `records list\|show\|stats`; `recordstest` holds its fixtures and tamper helpers |
| Analytics | `internal/comms`, `internal/locations`, `internal/keywords`, `internal/hashsets` | The communication graph, positions, keyword lists and hash sets, each used by a command and by the report |
| Report | `internal/report`, `internal/browserpdf` | A case as HTML pages, CSV tables, PDF files printed by an installed browser, chain of custody and hash list; reads the case, writes only its own folder |
| Window | `internal/gui`, `internal/present`, `internal/draw` | The pages of a case for one browser window on the same computer, read-only but for the questions to a language model; `present` is how a record is shown, shared with the report; `draw` is where the shapes of the map and the graph stand |
| Questions | `internal/ask`, `internal/llm`, `internal/childproc` | The searches a language model may choose and the check of its answers; its server, run on 127.0.0.1 for one command; running a program that leaves nothing behind |
| Arch test | `internal/archtest` | Enforces the package dependency rule and the single-writer rule for the record tables |

Image analysis follows the same rule: the parsers (`image`, `volume`,
`filesys`) read an `io.ReaderAt` and import no Minutiae package, so they cannot
write to a case; only `examine` turns their results into artifacts, through
`evidence.Case`.

```
image import ──► artifact (hashed segments) ──► examine.Open ──► image ► volume ► filesystem
                                                      │
                                   extract / unalloc ─┴──► derived artifacts (parent id + sha256, runs)
```

### Acquisition lifecycle

```
acquire.start ──► artifact.create (× N, each hashed) ──► acquire.end
      │                         │
      └──── error / Ctrl-C ─────┴──► partial artifacts kept (incomplete) ──► acquire.error
```

---

## 🔨 Building from source

```bash
# Prerequisites: Go 1.26+ (git clone, then the pinned toolchain auto-downloads)
git clone https://github.com/rbenzing/Minutiae.git
cd Minutiae
go build -o bin/minutiae.exe ./cmd/minutiae
```

Release build with version stamping:

```bash
go build -ldflags "-X github.com/rbenzing/minutiae/internal/version.Version=v1.0.0 -X github.com/rbenzing/minutiae/internal/version.Commit=$(git rev-parse --short HEAD)" -o bin/minutiae.exe ./cmd/minutiae
```

Run the full verification gate (tidy, vet, golangci-lint incl. gofumpt, build,
CGO_ENABLED=0 host and cross-builds, tests; `CGO_ENABLED=0 go run ./tools/check` is the fast form without `-race`, plain `go run ./tools/check` adds `-race` and is required before merging a plan):

```bash
go run ./tools/check
```

---

## 🧪 Hardware acceptance

The default test suite uses fakes (an in-process ADB server, an in-memory
serial port, a scripted iOS device) and never needs hardware. To validate on
real, authorized devices:

```bash
go test -tags hardware ./... -v
minutiae case new --dir ./cases --id HW1 --examiner "<name>"
minutiae android logical --case ./cases/HW1
minutiae ios backup      --case ./cases/HW1
minutiae case verify     --case ./cases/HW1
```

---

## 🔒 Security model

- **Read-only acquisition by default** — no command writes to a device unless `--allow-device-write` is given; every write is audited before it happens, and the bytes actually sent are hashed and compared
- **Fail closed** — a missing, empty, corrupt or torn audit log or database makes every command refuse the case (exit `4`); they are never silently recreated
- **Exclusive case lock** — two processes can't interleave writes into one case's audit chain
- **Hostile-device hardening** — device-supplied lengths are capped, binary plists are validated against expansion bombs and integer overflow before decoding, device paths are confined to the staging directory, and shell commands only ever contain validated values
- **Known limitations** are documented in [`docs/limitations.md`](docs/limitations.md) (e.g. ADB sync v1 32-bit sizes, encrypted iOS backups readable only with their password)

---

## 🗺️ Roadmap

v1.0.0 completes **Sub-project 1: Foundation + Acquisition**. **Sub-project 2:
Image & filesystem layer** is complete: the image, partition-table and
analysis foundation is in place, APFS, F2FS, ext2/3/4, FAT12/16/32, exFAT and HFS+/HFSX can be read and E01 images can be
read and verified, which completes sub-project 2. **Sub-project 3: Deleted-data recovery**
is complete: deleted-file recovery on FAT/exFAT/ext4/F2FS, signature carving, slack, the ext4 journal
and F2FS roll-forward, and SQLite record recovery, each verified by `case verify` (see
[docs/ROADMAP.md](docs/ROADMAP.md)). The unified
artifact database, the artifact parsers, analytics, reporting and encrypted
backups are done, and so is the desktop GUI. So is AI-assisted
search over the artifact collection (offline by default, every answer cites
its source records). In progress: protocol drivers (AT/EDL/BROM); then
automatic artifact classification. See
[docs/ROADMAP.md](docs/ROADMAP.md).

---

## 📄 License

Minutiae is free software under the [GNU Affero General Public License](LICENSE), version 3
or, at your option, any later version (`AGPL-3.0-or-later`). Copyright © 2026 Russell Benzing.

You may use, study, change and share it, also commercially. If you pass on a changed version,
or let others use one over a network, you have to offer them its source under the same
license. It comes without any warranty. Your cases, reports and exports are not covered by it.

Contributions are taken under the same license. The libraries and data it uses keep their own
licenses: `minutiae licenses` prints them in full.
Why this one: [ADR-0010](docs/adr/0010-the-program-is-under-the-gnu-agpl.md).

---

## 👤 About the Author

Built by **Russell Benzing**. Minutiae is an auditable, open-development
alternative for mobile-device forensic acquisition.

---

## 🆘 Support

- **Issues**: [GitHub Issues](https://github.com/rbenzing/Minutiae/issues)
- **Releases**: [github.com/rbenzing/Minutiae/releases](https://github.com/rbenzing/Minutiae/releases)

If Minutiae is useful to you, you can support the work:

<div align="center">

[![Buy Me A Coffee](https://img.shields.io/badge/Buy%20Me%20A%20Coffee-FFDD00?style=for-the-badge&logo=buymeacoffee&logoColor=black)](https://buymeacoffee.com/russellbenzing)

</div>
