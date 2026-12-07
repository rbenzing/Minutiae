// Package fts5 reads the %_data records of an SQLite FTS5 table: the structure record and the
// segment leaves (plan 4I6d design section 6.1; the text index ft41 of the iOS Telegram store).
//
// It imports no Minutiae package, never writes anywhere and is never driven by a declared size:
// every size, count and offset read from a record is checked against the bytes that remain
// before it is used, slices grow only with the bytes actually read, and the term and position
// buffers are charged to the caller's Budget before they grow. Records come as byte slices from
// a caller-supplied page source (Pages); the package never imports the SQLite reader.
//
// The format is written from the SQLite amalgamation the app vendors
// (submodules/sqlcipher/Sources/sqlite3.c at the pin 24638bc, SQLite 3.53.4, public domain;
// short form sqlite3.c:<line>; the rows fts5.* of tools/fixtures/schemas/telegram-ios/facts.tsv
// and CROSSCHECK.md). No code is copied, and it is not the case verifier's reader
// (internal/evidence/fts5seg.go, plan 4I6d ruling P12, ADR 0004): the two are kept apart.
//
//   - %_data rowids (rowid.go): the averages record is rowid 1, the structure record rowid 10
//     (sqlite3.c:257193-257194); a segment leaf is segid<<37 | pgno, a doclist-index page sets
//     bit 36 and a height in bits 31-35, a tombstone page uses segid+65536
//     (sqlite3.c:257207-257221). Doclist-index pages hold page numbers and rowids only
//     (:257127-257154) and are never decoded; tombstone pages belong to contentless_delete
//     tables, whose V2 structure is refused.
//   - The structure record (structure.go, sqlite3.c:257010-257039, decoded by the engine's
//     fts5StructureDecode :258042-258140): a 4-byte big-endian cookie, the varints nLevel,
//     nSegment and the write counter, then per level nMerge, nSeg and nSeg times (segid,
//     pgnoFirst, pgnoLast), oldest to newest (:257030). Level 0 is the newest level and within
//     a level the last-listed segment is the newest (sqlite3.c:260921-260922). A segment listed
//     0,0 is empty (sqlite3.c:261628-261633).
//   - A leaf (leaf.go, segment.go): two big-endian u16, the offset of the first rowid when it
//     precedes the first term (else 0) and the footer offset; the footer holds one varint per
//     term on the page, the first absolute and each next a delta (sqlite3.c:257093-257110).
//     Terms: the first on each leaf whole (varint size, bytes), each next one as a shared-prefix
//     length, a new-byte count and the new bytes (sqlite3.c:257050-257064, :257121-257125); each
//     starts with '0' (sqlite3.c:256973) and is at most MaxTerm bytes (sqlite3.c:248281). A
//     doclist is a first rowid, its poslist, then (rowid delta above 0, poslist) pairs
//     (sqlite3.c:257066-257073); a doclist that goes on past a leaf continues at the next
//     leaf's first rowid, stored as a literal (sqlite3.c:257112-257125).
//   - A poslist (sqlite3.c:257075-257091): a varint of the byte count times 2, plus 1 for the
//     delete flag (fts5GetPoslistSize :258786-258794); a delete marker has the flag and no
//     position (:256713-256716). Positions of column 0, then for each next column 0x01, the
//     column and its positions; a position is stored as its delta plus 2. A poslist that does
//     not fit its leaf continues at offset 4 of the next one (fts5PoslistPrefix
//     sqlite3.c:262019-262031, :262676-262697; a merge copies it the same way, :261511-261539),
//     and a merged leaf may pass the page size by a few bytes, so a leaf is bounded by its own
//     length, never by pgsz.
//   - Varints are SQLite's: big-endian groups of 7 bits, nine bytes at most, the ninth of 8 bits
//     (sqlite3.c:274228-274232, :274494-274502). Structure counts, segment ids and pages, term,
//     prefix and poslist sizes and footer deltas are 32-bit fields to the engine; a larger value
//     is ErrVarint. A poslist column is bounded by Opts.Columns and a position by 31 bits.
//
// The refusals are those of the independent oracle tools/fixtures/fts5_oracle.py (plan 4I6d
// ruling T4a): every one is an *Error wrapping one sentinel of errors.go, naming the %_data
// rowid and the offset where the failed read began. One difference is stated: a poslist size
// field above 2^31-1 (a poslist of 1 GiB or more) is ErrVarint here, where the oracle reads the
// size and refuses only when the leaves do not hold it.
//
// Resolution (resolve.go, plan 4I6d design 6.2): Resolve merges one cursor per non-empty
// segment, newest first (level 0 first and, within a level, the last-listed segment first,
// sqlite3.c:260912-260937), and applies the engine's newest-wins rule (fts5MultiIterDoCompare,
// sqlite3.c:259981-260022): for each (term, rowid) the newest entry is current and every older one
// is superseded. Superseded entries with positions are grouped by (segment, rowid) into Versions;
// groups of delete markers only are counted, never returned. Current entries are live data,
// returned only as rowids (Result.Current) and by CurrentEntries. Any error leaves no result: the
// merge cannot tell superseded from current once a segment stops reading. Each kept entry is
// copied out of the reader and charged (EntryOverhead, budget.go) until the caller releases it;
// more superseded entries (delete markers included) than the entry limit is ErrLimit, a cap
// rather than hostile input.
//
// Bounds (errors.go) are constants: Opts may narrow the step and entry limits, never widen them.
// Leaves are visited by strictly increasing page number within [First, Last], every read
// advances its offset, and every page, term, rowid and position read is a step against
// MaxSteps. A panic of the decoder is recovered as ErrInternal; a panic of a caller's callback
// is the caller's. Entry.Term and Entry.Pos carry no spare capacity, so a caller's append never
// writes into the reader's buffers, and a reader's error is terminal.
package fts5
