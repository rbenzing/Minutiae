"""Independent FTS5 segment oracle (plan 4I6d Task 4; design 7.3; ruling Q8, as amended by BC4; preflight F6).

A second reader of the FTS5 %_data records, written from the format comment and the merge rules of the SQLite
amalgamation the app vendors (submodules/sqlcipher/Sources/sqlite3.c at the pin 24638bc, SQLite 3.53.4, public domain;
facts.tsv fts5.*) and from the plan, before and apart from any Go reader. It reads the blobs of <table>_data by a plain
SELECT of the table store, never through the FTS5 module's query path, and imports only argparse, json, os, sqlite3,
struct and sys (TestFTS5OracleIsIndependent).

Usage:
    py -3 -I tools/fixtures/fts5_oracle.py --self-test [--keep-stores DIR]
    py -3 -I tools/fixtures/fts5_oracle.py --resolve DB [--wal WAL] [--table ft41]

--self-test runs the hand-written vectors of every record kind, then builds stores by plain statements (CREATE
VIRTUAL TABLE, INSERT, DELETE and the module's own commands) and checks the resolver on them: residue present before an
annihilating merge and absent after. It prints "self-test ok" and exits 0, or prints each failing line and exits 1.
The vectors and the --resolve file checks run on every host. When this sqlite3 has no FTS5 the stores cannot be built:
a self-test whose vectors pass then prints why and exits 3, and the Go test skips on 3. Pinning the engine is the
generator's job (ruling Q8), not this oracle's: each store is checked against its own rows, on any FTS5 build.
With --keep-stores the stores are kept in DIR (created; it must not exist) for plan 4I6d Task 6, which compares its
resolver with --resolve over each DIR/*.db; without it they are built in a new directory under TMPDIR, TEMP or TMP and
removed.

--resolve copies DB (and WAL as the copy's -wal) into a new directory under TMPDIR, TEMP or TMP, reads
<table>_data from the copy, removes the copy, and prints one JSON object:
    {"table": t, "state": "read", "structure": {"cookie", "write_counter", "levels": [{"merge", "segments":
     [[segid, first, last], ...]}]}, "current": [[term_hex, rowid, col, off], ...], "residue": [{"segment", "level",
     "age_rank", "rowid", "entries": [{"term": term_hex, "delete", "pos": [[col, off], ...], "leaf", "offset"}]}],
     "marker_only": n}
or, when the structure or a leaf does not read, {"table": t, "state": "undecided", "error": "<why, naming the rowid
and offset>"}; when the store cannot be read at all (not a database, say), {"table": t, "state": "undecided", "error":
"the store could not be read: <engine error>"}; when it holds no <table>_data table, {"table": t, "state":
"no-text-index", "error": "<why>"}. Each still exits 0: an unreadable or absent index is a result, not an oracle
failure. Terms are the index terms with their leading '0' byte, hex-encoded. The source store is never opened.

Definitions (what Task 6 compares):
- Segment order (fts5MultiIterNew, sqlite3.c:260912-260937): level 0 is the newest level; within a level the last
  listed segment is the newest. "level" is the level index and "age_rank" the segment's rank within its level, 0 for
  the newest (last listed) one.
- For each (term, rowid) key the entry of the newest segment holding it is current; every older entry of that key is
  superseded (fts5MultiIterDoCompare, :259988-260021). "current" lists every position of every current entry, a
  current delete-flagged entry included (its positions are live), sorted by (term, rowid, col, off).
- Superseded entries are grouped by (segment, rowid). A group with at least one positioned entry is a residue version
  whose "entries" are its positioned entries in term order; a group of entries without positions only (delete markers)
  adds 1 to "marker_only".
- "leaf" is the rowid of the leaf page where the entry starts and "offset" the byte offset in that leaf's blob of the
  entry's rowid varint (a literal rowid or a delta).
- A segment listed with first == last == 0 is empty and reads nothing (fts5TrimSegments, :261628-261633); its leaves
  are never looked up.
- Only leaf rowids (segid << 37 | pgno) of the listed page ranges are read; a doclist-index row (bit 36 set) or any
  other row is never decoded.
"""

import argparse
import json
import os
import sqlite3
import struct
import sys

STRUCTURE_ROWID = 10                 # sqlite3.c:257194
AVERAGES_ROWID = 1                   # sqlite3.c:257193
V2_MARKER = b"\xff\x00\x00\x01"      # sqlite3.c:256997: contentless_delete tables only
MAX_SEGMENT = 2000                   # FTS5_MAX_SEGMENT, sqlite3.c:248293: bound of nLevel and nSegment
MAX_SEGID = 65535                    # 16-bit segment id, sqlite3.c:257207-257221
MAX_PGNO = (1 << 31) - 1             # 31-bit page number, sqlite3.c:257210
MAX_BLOB = 1 << 20                   # plan: a record larger than 1 MiB is refused before it is read
MAX_TERM = 32769                     # FTS5_MAX_TOKEN_SIZE (sqlite3.c:248281) plus the '0' prefix byte
MAX_OFFSET = 0x7FFFFFFF              # a position is 31 bits (sqlite3Fts5PoslistNext64, sqlite3.c:251673-251705)
COLUMNS = 4                          # ft41: collectionId, itemId, contents, tags
MAIN_PREFIX = b"0"                   # FTS5_MAIN_PREFIX, sqlite3.c:256973
NO_FTS5_EXIT = 3                     # --self-test: the vectors passed, but this sqlite3 has no FTS5 to build stores


def leaf_rowid(segid, pgno):
    """The %_data rowid of leaf pgno of segment segid (FTS5_SEGMENT_ROWID, sqlite3.c:257212-257219)."""
    return (segid << 37) + pgno


def varint(b, i, end):
    """Reads SQLite's big-endian varint at b[i] without reading at or past end: eight 7-bit groups with the high bit
    set to continue, then a ninth byte of 8 bits (sqlite3.c:274228-274232). Returns (value, next offset)."""
    v = 0
    for k in range(8):
        if i + k >= end:
            raise ValueError("varint past the end at offset %d" % i)
        c = b[i + k]
        v = (v << 7) | (c & 0x7F)
        if c < 0x80:
            return v, i + k + 1
    if i + 8 >= end:
        raise ValueError("varint past the end at offset %d" % i)
    return (v << 8) | b[i + 8], i + 9


def signed64(v):
    return v - (1 << 64) if v >= (1 << 63) else v


# ---- structure (sqlite3.c:257010-257039, fts5StructureDecode :258042-258140) -----------------------------------------

def parse_structure(b):
    """The structure record: {"cookie", "write_counter", "levels": [{"merge", "segments": [(segid, first, last)]}]},
    segments oldest to newest as stored. Every bound of design 6.7 row 1 and the V2 marker raise ValueError naming the
    offset."""
    if not isinstance(b, bytes):
        raise ValueError("structure: the record is not a BLOB")
    if len(b) > MAX_BLOB:
        raise ValueError("structure: %d bytes, larger than %d, at offset 0" % (len(b), MAX_BLOB))
    end = len(b)
    if end < 4:
        raise ValueError("structure: truncated at offset 0: no configuration cookie")
    cookie = struct.unpack(">I", b[0:4])[0]
    if b[4:8] == V2_MARKER:
        raise ValueError("structure: V2 marker at offset 4 (a contentless_delete table, not the pinned form)")
    i = 4
    at = i
    n_level, i = varint(b, i, end)
    if n_level > MAX_SEGMENT:
        raise ValueError("structure: %d levels at offset %d, more than %d" % (n_level, at, MAX_SEGMENT))
    at = i
    n_segment, i = varint(b, i, end)
    if n_segment > MAX_SEGMENT:
        raise ValueError("structure: %d segments at offset %d, more than %d" % (n_segment, at, MAX_SEGMENT))
    write_counter, i = varint(b, i, end)
    left = n_segment
    levels = []
    seen = set()
    for lvl in range(n_level):
        at = i
        if i >= end:
            raise ValueError("structure: truncated at offset %d: level %d is missing" % (i, lvl))
        merge, i = varint(b, i, end)
        n_seg, i = varint(b, i, end)
        if n_seg < merge:
            raise ValueError("structure: level %d at offset %d merges %d of %d segments" % (lvl, at, merge, n_seg))
        if n_seg > left:
            raise ValueError("structure: level %d at offset %d lists %d segments, past the total %d"
                             % (lvl, at, n_seg, n_segment))
        left -= n_seg
        segs = []
        for _ in range(n_seg):
            at = i
            if i >= end:
                raise ValueError("structure: truncated at offset %d in level %d" % (i, lvl))
            segid, i = varint(b, i, end)
            first, i = varint(b, i, end)
            last, i = varint(b, i, end)
            if segid < 1 or segid > MAX_SEGID:
                raise ValueError("structure: segment id %d at offset %d is not 1..%d" % (segid, at, MAX_SEGID))
            if segid in seen:
                raise ValueError("structure: segment id %d at offset %d is listed twice" % (segid, at))
            seen.add(segid)
            if first > MAX_PGNO or last > MAX_PGNO:
                raise ValueError("structure: segment %d at offset %d names a page past %d" % (segid, at, MAX_PGNO))
            if last < first:
                raise ValueError("structure: segment %d at offset %d ends at page %d before its first page %d"
                                 % (segid, at, last, first))
            if first == 0 and last != 0:
                raise ValueError("structure: segment %d at offset %d starts at page 0 and ends at page %d"
                                 % (segid, at, last))
            segs.append((segid, first, last))
        if lvl > 0 and levels[-1]["merge"] and n_seg == 0:
            raise ValueError("structure: level %d at offset %d is empty below a merge in progress" % (lvl, at))
        if lvl == n_level - 1 and merge:
            raise ValueError("structure: the last level %d at offset %d has a merge in progress" % (lvl, at))
        levels.append({"merge": merge, "segments": segs})
    if left != 0:
        raise ValueError("structure: the levels list %d segments at offset %d, not the total %d"
                         % (n_segment - left, i, n_segment))
    return {"cookie": cookie, "write_counter": write_counter, "levels": levels}


# ---- leaves (sqlite3.c:257048-257125) --------------------------------------------------------------------------------

def leaf_blob(rows, rowid):
    if rowid not in rows:
        raise ValueError("leaf rowid %d: the structure names it and the table does not hold it" % rowid)
    b = rows[rowid]
    if not isinstance(b, bytes):
        raise ValueError("leaf rowid %d: the record is not a BLOB" % rowid)
    if len(b) > MAX_BLOB:
        raise ValueError("leaf rowid %d: %d bytes, larger than %d, at offset 0" % (rowid, len(b), MAX_BLOB))
    return b


def page_layout(b, rowid):
    """The page header and footer: (first rowid offset or 0, footer offset szLeaf, [term offsets])."""
    if len(b) < 4:
        raise ValueError("leaf rowid %d: truncated at offset 0: no page header" % rowid)
    first_rowid, sz = struct.unpack(">HH", b[0:4])
    if sz < 4 or sz > len(b):
        raise ValueError("leaf rowid %d: footer offset %d at offset 2 is outside the %d-byte blob"
                         % (rowid, sz, len(b)))
    terms = []
    i, off = sz, 0
    while i < len(b):
        at = i
        try:
            d, i = varint(b, i, len(b))
        except ValueError as e:
            raise ValueError("leaf rowid %d: footer: %s" % (rowid, e))
        off += d
        if (terms and d == 0) or off < 4 or off >= sz:
            raise ValueError("leaf rowid %d: footer term offset %d at offset %d is not inside the page data"
                             " after the last" % (rowid, off, at))
        terms.append(off)
    if first_rowid and (first_rowid < 4 or first_rowid >= sz or (terms and first_rowid >= terms[0])):
        raise ValueError("leaf rowid %d: first rowid offset %d at offset 0 is not before the first term inside"
                         " the page data" % (rowid, first_rowid))
    return first_rowid, sz, terms


def decode_poslist(p, where, columns):
    """The positions of one poslist body (sqlite3.c:257075-257091): [(col, off)]."""
    out = []
    col, prev, need, marked = 0, 0, False, False
    j = 0
    while j < len(p):
        v, j = varint(p, j, len(p))
        if v == 1:
            if need:
                raise ValueError("%s: column %d has no position" % (where, col))
            c, j = varint(p, j, len(p))
            if c <= col and (out or marked or c == 0):
                raise ValueError("%s: column %d does not follow column %d" % (where, c, col))
            if c >= columns:
                raise ValueError("%s: column %d, the table has %d" % (where, c, columns))
            col, prev, need, marked = c, 0, True, True
            continue
        if v == 0:
            raise ValueError("%s: a zero position varint" % where)
        off = prev + (v - 2)
        if off > MAX_OFFSET:
            raise ValueError("%s: position %d past %d" % (where, off, MAX_OFFSET))
        out.append((col, off))
        prev, need = off, False
    if need:
        raise ValueError("%s: column %d has no position" % (where, col))
    return out


def postings(rows, seg, columns=COLUMNS):
    """Every entry of segment seg = (segid, first, last), in term then rowid order:
    [(term, rowid, delete, [(col, off)], leaf_rowid, offset)]. Leaves first..last are read in order; a doclist that
    goes on past a leaf continues at the next leaf's first rowid offset, and a poslist cut at a page end continues at
    offset 4 of the next leaf. An empty segment (first == last == 0) reads nothing."""
    segid, first, last = seg
    if first == 0 and last == 0:
        return []
    out = []
    term = None           # the current term, '0' byte included
    prev_rowid = None     # the last rowid of the current term's doclist
    pending = 0           # bytes of the current poslist still on later leaves
    cur = None            # the entry whose poslist is cut: [term, rowid, delete, body bytes, leaf, offset]
    bare = None           # the offset of a term that ended its leaf before any rowid of its doclist

    def finish(entry):
        where = "leaf rowid %d offset %d" % (entry[4], entry[5])
        out.append((entry[0], entry[1], entry[2], decode_poslist(bytes(entry[3]), where, columns), entry[4],
                    entry[5]))

    def doclist(b, i, end, sz, rid, literal):
        """Reads (rowid, poslist) pairs of b[i:end]; returns the offset reached, which is end."""
        nonlocal prev_rowid, pending, cur, bare
        if i < end:
            bare = None
        while i < end:
            at = i
            v, i = varint(b, i, end)
            if literal:
                rowid = signed64(v)
                if prev_rowid is not None and rowid <= prev_rowid:
                    raise ValueError("leaf rowid %d: rowid %d at offset %d does not follow rowid %d"
                                     % (rid, rowid, at, prev_rowid))
            else:
                if v == 0:
                    raise ValueError("leaf rowid %d: rowid delta 0 at offset %d" % (rid, at))
                rowid = prev_rowid + v
                if rowid > (1 << 63) - 1:
                    raise ValueError("leaf rowid %d: rowid delta at offset %d passes the largest rowid" % (rid, at))
            literal = False
            prev_rowid = rowid
            size, i = varint(b, i, end)
            n, delete = size >> 1, bool(size & 1)
            if i + n <= end:
                finish([term, rowid, delete, b[i:i + n], rid, at])
                i += n
                continue
            if end != sz:
                raise ValueError("leaf rowid %d: the poslist at offset %d runs past the next term or rowid at %d"
                                 % (rid, at, end))
            cur = [term, rowid, delete, bytearray(b[i:end]), rid, at]
            pending = n - (end - i)
            return end
        return i

    for pgno in range(first, last + 1):
        rid = leaf_rowid(segid, pgno)
        try:
            b = leaf_blob(rows, rid)
            first_rowid, sz, terms = page_layout(b, rid)
            i = 4
            end = first_rowid or (terms[0] if terms else sz)
            if pending:
                take = min(pending, end - i)
                cur[3] += b[i:i + take]
                pending -= take
                i += take
                if pending == 0:
                    finish(cur)
                    cur = None
                elif end != sz:
                    raise ValueError("leaf rowid %d: the poslist cut at leaf %d ends at a rowid or term at offset %d"
                                     % (rid, cur[4], end))
            if i < end:
                raise ValueError("leaf rowid %d: bytes at offset %d belong to no entry" % (rid, i))
            if first_rowid:
                if term is None:
                    raise ValueError("leaf rowid %d: a rowid at offset %d before any term of the segment"
                                     % (rid, first_rowid))
                i = doclist(b, first_rowid, terms[0] if terms else sz, sz, rid, True)
            for k, off in enumerate(terms):
                if pending:
                    raise ValueError("leaf rowid %d: the poslist runs into the term at offset %d" % (rid, off))
                if bare is not None:
                    raise ValueError("leaf rowid %d: the term before offset %d has no doclist" % (rid, off))
                i = off
                if k == 0:
                    n, i = varint(b, i, sz)
                    if n > MAX_TERM:
                        raise ValueError("leaf rowid %d: term of %d bytes at offset %d, more than %d"
                                         % (rid, n, off, MAX_TERM))
                    new = b[i:i + n]
                else:
                    keep, i = varint(b, i, sz)
                    n, i = varint(b, i, sz)
                    if keep > len(term):
                        raise ValueError("leaf rowid %d: prefix length %d at offset %d, past the previous term of %d"
                                         " bytes" % (rid, keep, off, len(term)))
                    if keep + n > MAX_TERM:
                        raise ValueError("leaf rowid %d: term of %d bytes at offset %d, more than %d"
                                         % (rid, keep + n, off, MAX_TERM))
                    new = term[:keep] + b[i:i + n]
                nxt = terms[k + 1] if k + 1 < len(terms) else sz
                if i + n > nxt:
                    raise ValueError("leaf rowid %d: the term at offset %d runs past offset %d" % (rid, off, nxt))
                i += n
                if new[:1] != MAIN_PREFIX:
                    raise ValueError("leaf rowid %d: the term at offset %d does not start with the '0' byte"
                                     % (rid, off))
                if term is not None and new <= term:
                    raise ValueError("leaf rowid %d: the term at offset %d does not follow the previous term"
                                     % (rid, off))
                term, prev_rowid = new, None
                if i >= nxt and nxt != sz:
                    raise ValueError("leaf rowid %d: the term at offset %d has no doclist" % (rid, off))
                # a term that ends its leaf may have its first rowid on the next leaf (fts5WriteAppendRowid flushes
                # a full page before the rowid, sqlite3.c:261484-261486)
                bare = off
                i = doclist(b, i, nxt, sz, rid, True)
        except ValueError as e:
            if str(e).startswith("leaf rowid"):
                raise
            raise ValueError("leaf rowid %d: %s" % (rid, e)) from None
    if pending:
        raise ValueError("leaf rowid %d: the poslist of the entry at leaf %d offset %d is cut at the segment's"
                         " last leaf" % (leaf_rowid(segid, last), cur[4], cur[5]))
    if bare is not None:
        raise ValueError("leaf rowid %d: the term at offset %d has no doclist" % (leaf_rowid(segid, last), bare))
    return out


# ---- resolution (fts5MultiIterNew :260912-260937, fts5MultiIterDoCompare :259988-260021) -----------------------------

def resolve(rows, structure, columns=COLUMNS):
    """The engine's newest-wins rule over every listed segment: {"current": [(term, rowid, col, off)], "residue":
    [{"segment", "level", "age_rank", "rowid", "entries"}], "marker_only": n}, newest first."""
    order = []
    for li, lvl in enumerate(structure["levels"]):
        for rank, seg in enumerate(reversed(lvl["segments"])):
            order.append((li, rank, seg))
    seen = set()
    current = []
    groups = {}
    for idx, (li, rank, seg) in enumerate(order):
        for e in postings(rows, seg, columns):
            key = (e[0], e[1])
            if key in seen:
                groups.setdefault((idx, e[1]), []).append(e)
                continue
            seen.add(key)
            current.extend((e[0], e[1], c, o) for c, o in e[3])
    current.sort()
    residue, marker_only = [], 0
    for idx, rowid in sorted(groups):
        li, rank, seg = order[idx]
        entries = [e for e in groups[(idx, rowid)] if e[3]]
        if not entries:
            marker_only += 1
            continue
        residue.append({"segment": seg[0], "level": li, "age_rank": rank, "rowid": rowid, "entries": entries})
    return {"current": current, "residue": residue, "marker_only": marker_only}


# ---- store access ----------------------------------------------------------------------------------------------------

def temp_parent():
    for k in ("TMPDIR", "TEMP", "TMP"):
        if os.environ.get(k):
            return os.environ[k]
    raise ValueError("none of TMPDIR, TEMP and TMP is set: the oracle writes its copies there")


def new_dir(parent):
    for n in range(10000):
        d = os.path.join(parent, "fts5-oracle-%d-%d" % (os.getpid(), n))
        try:
            os.mkdir(d)
            return d
        except FileExistsError:
            continue
    raise ValueError("no free scratch directory name under %s" % parent)


def remove_tree(d):
    for name in os.listdir(d):
        p = os.path.join(d, name)
        if os.path.isdir(p):
            remove_tree(p)
        else:
            os.remove(p)
    os.rmdir(d)


def copy_file(src, dst):
    with open(src, "rb") as f, open(dst, "xb") as g:
        while True:
            chunk = f.read(1 << 20)
            if not chunk:
                return
            g.write(chunk)


class NoTextIndex(Exception):
    """The store holds no <table>_data table."""


def check_table(table):
    if not (table.isascii() and table.isidentifier()):
        raise ValueError("table name %r is not a plain identifier" % table)


def read_rows(path_db, path_wal=None, table="ft41"):
    """{rowid: block} of <table>_data, read by a plain SELECT from a copy of the store (and of its WAL); the copy is
    removed afterwards and the source is never opened by the engine."""
    check_table(table)
    d = new_dir(temp_parent())
    try:
        db = os.path.join(d, "copy.db")
        copy_file(path_db, db)
        if path_wal:
            copy_file(path_wal, db + "-wal")
        con = sqlite3.connect(db)
        try:
            if not con.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?",
                               (table + "_data",)).fetchall():
                raise NoTextIndex("the store has no table %s_data" % table)
            return {r[0]: r[1] for r in con.execute('SELECT id, block FROM "%s_data"' % table)}
        finally:
            con.close()
    finally:
        remove_tree(d)


def resolve_store(path_db, path_wal=None, table="ft41", columns=COLUMNS):
    """The --resolve object of one store (module docstring)."""
    try:
        rows = read_rows(path_db, path_wal, table)
    except NoTextIndex as e:
        return {"table": table, "state": "no-text-index", "error": str(e)}
    except sqlite3.Error as e:
        return {"table": table, "state": "undecided", "error": "the store could not be read: %s" % e}
    try:
        if STRUCTURE_ROWID not in rows:
            raise ValueError("rowid %d: no structure record" % STRUCTURE_ROWID)
        try:
            st = parse_structure(rows[STRUCTURE_ROWID])
        except ValueError as e:
            raise ValueError("rowid %d: %s" % (STRUCTURE_ROWID, e))
        r = resolve(rows, st, columns)
    except ValueError as e:
        return {"table": table, "state": "undecided", "error": str(e)}
    return {
        "table": table,
        "state": "read",
        "structure": {"cookie": st["cookie"], "write_counter": st["write_counter"],
                      "levels": [{"merge": lv["merge"], "segments": [list(s) for s in lv["segments"]]}
                                 for lv in st["levels"]]},
        "current": [[t.hex(), rowid, c, o] for t, rowid, c, o in r["current"]],
        "residue": [{"segment": v["segment"], "level": v["level"], "age_rank": v["age_rank"], "rowid": v["rowid"],
                     "entries": [{"term": e[0].hex(), "delete": e[2], "pos": [list(p) for p in e[3]], "leaf": e[4],
                                  "offset": e[5]} for e in v["entries"]]}
                    for v in r["residue"]],
        "marker_only": r["marker_only"],
    }


# ---- self-test -------------------------------------------------------------------------------------------------------

def page(first_rowid, data, terms):
    """A leaf blob: the 4-byte header, data (the bytes after the header) and the footer of term offsets."""
    sz = 4 + len(data)
    foot = bytearray()
    prev = 0
    for t in terms:
        foot += put_varint(t - prev)
        prev = t
    return struct.pack(">HH", first_rowid, sz) + bytes(data) + bytes(foot)


def put_varint(v):
    """SQLite's varint (the writer's form; used to lay the hand vectors out, never to read)."""
    if v > 0x00FFFFFFFFFFFFFF:
        out = [v & 0xFF]
        v >>= 8
        for _ in range(8):
            out.append((v & 0x7F) | 0x80)
            v >>= 7
        return bytes(reversed(out))
    out = [v & 0x7F]
    v >>= 7
    while v:
        out.append((v & 0x7F) | 0x80)
        v >>= 7
    return bytes(reversed(out))


def vectors():
    """Hand-written record vectors: (name, function returning a failure text or None)."""
    cases = []

    def case(name):
        def add(fn):
            cases.append((name, fn))
            return fn
        return add

    # structure: cookie 7, 2 levels, 3 segments, write counter 300 (a 2-byte varint); level 0 merges none of
    # segments 1 (pages 1-1) and 3 (pages 1-2); level 1 holds segment 2 (pages 1-4)
    good = bytes.fromhex("00000007" "02" "03" "822c" "00" "02" "010101" "030102" "00" "01" "020104")

    @case("structure")
    def _():
        want = {"cookie": 7, "write_counter": 300,
                "levels": [{"merge": 0, "segments": [(1, 1, 1), (3, 1, 2)]}, {"merge": 0, "segments": [(2, 1, 4)]}]}
        got = parse_structure(good)
        return None if got == want else "got %r" % got

    bad_structures = [
        ("truncated cookie", bytes.fromhex("000000")),
        ("truncated level", bytes.fromhex("00000007" "02" "03" "00" "00" "02" "010101")),
        ("V2 marker", bytes.fromhex("00000007" "ff000001" "00" "00" "00")),
        ("2001 levels", bytes.fromhex("00000007") + put_varint(2001) + bytes.fromhex("00" "00")),
        ("2001 segments", bytes.fromhex("00000007" "00") + put_varint(2001) + bytes.fromhex("00")),
        ("totals not summing", bytes.fromhex("00000007" "01" "02" "00" "00" "01" "010101")),
        ("segment id 0", bytes.fromhex("00000007" "01" "01" "00" "00" "01" "000101")),
        ("segment id 65536", bytes.fromhex("00000007" "01" "01" "00" "00" "01") + put_varint(65536)
         + bytes.fromhex("0101")),
        ("last before first", bytes.fromhex("00000007" "01" "01" "00" "00" "01" "010201")),
        ("merge past the level", bytes.fromhex("00000007" "02" "02" "00" "02" "01" "010101" "00" "01" "020101")),
        ("last level merging", bytes.fromhex("00000007" "01" "01" "00" "01" "01" "010101")),
        ("empty level below a merge", bytes.fromhex("00000007" "02" "01" "00" "01" "01" "010101" "00" "00")),
        ("segment listed twice", bytes.fromhex("00000007" "01" "02" "00" "00" "02" "010101" "010202")),
        ("page 0 then a last page", bytes.fromhex("00000007" "01" "01" "00" "00" "01" "010002")),
    ]
    for name, blob in bad_structures:
        def bad(blob=blob):
            try:
                parse_structure(blob)
            except ValueError as e:
                return None if "offset" in str(e) else "error names no offset: %s" % e
            return "accepted"
        cases.append(("structure refuses: " + name, bad))

    @case("empty segment")
    def _():
        got = postings({}, (5, 0, 0))
        return None if got == [] else "got %r" % got

    # one leaf: term "0ab" (rowid 3: col 0 off 0, col 2 offs 1 and 4; rowid 5 delete marker), then "0ac"
    # (prefix 2, new "c"; rowid 2: col 1 off 0). The poslist of rowid 3 is 02 01 02 03 05 (5 bytes: size 0a).
    d1 = (bytes.fromhex("03") + b"0ab" + bytes.fromhex("03" "0a" "02" "01" "02" "03" "05") + bytes.fromhex("02" "01")
          + bytes.fromhex("02" "01") + b"c" + bytes.fromhex("02" "06" "01" "01" "02"))
    one = page(0, d1, [4, 4 + 1 + 3 + 7 + 2])

    @case("leaf: terms, poslists, a delete marker")
    def _():
        got = postings({leaf_rowid(1, 1): one}, (1, 1, 1))
        want = [(b"0ab", 3, False, [(0, 0), (2, 1), (2, 4)], leaf_rowid(1, 1), 8),
                (b"0ab", 5, True, [], leaf_rowid(1, 1), 15),
                (b"0ac", 2, False, [(1, 0)], leaf_rowid(1, 1), 20)]
        return None if got == want else "got %r" % got

    # a doclist continued on a rowid-first page: leaf 1 holds "0x" rowid 4; leaf 2 starts with the literal rowid 9
    # (first rowid offset 4), then the term "0y" stored whole
    two_a = page(0, bytes.fromhex("02") + b"0x" + bytes.fromhex("04" "04" "02" "03"), [4])
    two_b = page(4, bytes.fromhex("09" "02" "04") + bytes.fromhex("02") + b"0y" + bytes.fromhex("01" "02" "02"), [7])

    @case("leaf: a rowid-first page and a whole first term")
    def _():
        rows = {leaf_rowid(2, 1): two_a, leaf_rowid(2, 2): two_b}
        got = postings(rows, (2, 1, 2))
        want = [(b"0x", 4, False, [(0, 0), (0, 1)], leaf_rowid(2, 1), 7),
                (b"0x", 9, False, [(0, 2)], leaf_rowid(2, 2), 4),
                (b"0y", 1, False, [(0, 0)], leaf_rowid(2, 2), 10)]
        return None if got == want else "got %r" % got

    # a poslist split across three leaves: "0z" rowid 6 with 5 positions in column 2 (body 01 02 02 03 03 03 03, 7
    # bytes, size 0e): leaf 1 holds the first 3 body bytes, leaf 2 (termless) 2, leaf 3 the last 2, then rowid 8 as the
    # literal rowid of that page (first rowid offset 6)
    split_a = page(0, bytes.fromhex("02") + b"0z" + bytes.fromhex("06" "0e" "01" "02" "02"), [4])
    split_b = page(0, bytes.fromhex("03" "03"), [])
    split_c = page(6, bytes.fromhex("03" "03" "08" "02" "02"), [])

    @case("leaf: a poslist split across leaves")
    def _():
        rows = {leaf_rowid(3, 1): split_a, leaf_rowid(3, 2): split_b, leaf_rowid(3, 3): split_c}
        got = postings(rows, (3, 1, 3))
        want = [(b"0z", 6, False, [(2, 0), (2, 1), (2, 2), (2, 3), (2, 4)], leaf_rowid(3, 1), 7),
                (b"0z", 8, False, [(0, 0)], leaf_rowid(3, 3), 6)]
        return None if got == want else "got %r" % got

    # a term that ends its leaf with no rowid: "0q" fills leaf 1, its doclist starts at leaf 2's first rowid (7)
    bare_a = page(0, bytes.fromhex("02") + b"0q", [4])
    bare_b = page(4, bytes.fromhex("07" "02" "02"), [])

    @case("leaf: a term whose doclist starts on the next leaf")
    def _():
        got = postings({leaf_rowid(4, 1): bare_a, leaf_rowid(4, 2): bare_b}, (4, 1, 2))
        want = [(b"0q", 7, False, [(0, 0)], leaf_rowid(4, 2), 4)]
        return None if got == want else "got %r" % got

    @case("leaf refuses: a term with no doclist at the segment's end")
    def _():
        try:
            postings({leaf_rowid(4, 1): bare_a}, (4, 1, 1))
        except ValueError as e:
            return None if "offset" in str(e) else "error names no offset: %s" % e
        return "accepted"

    @case("leaf refuses: a term with no doclist before the next leaf's term")
    def _():
        try:
            postings({leaf_rowid(4, 1): bare_a, leaf_rowid(4, 2): page(0, bytes.fromhex("02") + b"0r" + bytes.fromhex(
                "01" "02" "02"), [4])}, (4, 1, 2))
        except ValueError as e:
            return None if "offset" in str(e) else "error names no offset: %s" % e
        return "accepted"

    @case("leaf: a dlidx rowid is never read")
    def _():
        rows = {leaf_rowid(1, 1): one, (1 << 37) | (1 << 36) | 1: b"\xff\xff\xff", 3 << 37 | 1: b"x"}
        got = postings(rows, (1, 1, 1))
        return None if len(got) == 3 else "got %r" % got

    @case("leaf: a structure-named leaf the table lacks")
    def _():
        try:
            postings({leaf_rowid(1, 1): one}, (1, 1, 2))
        except ValueError as e:
            return None if str(leaf_rowid(1, 2)) in str(e) else "error names no rowid: %s" % e
        return "accepted"

    def mutate(blob, at, value):
        b = bytearray(blob)
        b[at:at + len(value)] = value
        return bytes(b)

    bad_leaves = [
        ("larger than 1 MiB", bytes(4) + bytes(MAX_BLOB)),
        ("no header", b"\x00\x00"),
        ("footer offset past the blob", mutate(one, 2, struct.pack(">H", len(one) + 1))),
        ("footer offset 3", mutate(one, 2, struct.pack(">H", 3))),
        ("first rowid offset past the first term", mutate(one, 0, struct.pack(">H", 5))),
        ("a term offset outside the page data", one[:-2] + bytes.fromhex("7f" "0b")),
        ("prefix length past the previous term", mutate(one, 4 + 1 + 3 + 7 + 2, b"\x05")),
        ("a term without the '0' byte", mutate(one, 5, b"x")),
        ("terms out of order", mutate(one, 4 + 1 + 3 + 7 + 2 + 2, b"a")),
        ("rowid delta 0", mutate(one, 4 + 1 + 3 + 7, b"\x00")),
        ("column 4", mutate(one, 4 + 1 + 3 + 2 + 2, b"\x04")),
        ("poslist size past the next term", mutate(one, 4 + 1 + 3 + 1, b"\x10")),
        ("varint past the end", page(0, bytes.fromhex("02") + b"0x" + bytes.fromhex("84"), [4])),
        ("bytes before any term", page(0, bytes.fromhex("0202") + bytes.fromhex("02") + b"0x"
                                       + bytes.fromhex("0100"), [6])),
        ("two equal term offsets", one[:-2] + bytes.fromhex("04" "00")),
        # a column marker with no position before the next marker: column 2 empty, then column 3
        ("an empty column before the next column", page(0, bytes.fromhex("02") + b"0x" + bytes.fromhex(
            "01" "0a" "01" "02" "01" "03" "02"), [4])),
        # column 2 empty, then column 1: the columns go backwards before any position
        ("a column going backwards after an empty one", page(0, bytes.fromhex("02") + b"0x" + bytes.fromhex(
            "01" "0a" "01" "02" "01" "01" "02"), [4])),
        ("a term with no doclist before the next term", page(0, bytes.fromhex("02") + b"0x" + bytes.fromhex("0101")
                                                              + b"y" + bytes.fromhex("0102" "02"), [4, 7])),
        ("a term longer than the cap", page(0, put_varint(MAX_TERM + 1) + b"0" * 8, [4])),
    ]
    for name, blob in bad_leaves:
        def bad(blob=blob):
            try:
                postings({leaf_rowid(1, 1): blob}, (1, 1, 1))
            except ValueError as e:
                return None if "offset" in str(e) and str(leaf_rowid(1, 1)) in str(e) else \
                    "error names no rowid and offset: %s" % e
            return "accepted"
        cases.append(("leaf refuses: " + name, bad))

    @case("leaf refuses: a poslist cut at the last leaf")
    def _():
        try:
            postings({leaf_rowid(3, 1): split_a, leaf_rowid(3, 2): split_b}, (3, 1, 2))
        except ValueError as e:
            return None if "offset" in str(e) else "error names no offset: %s" % e
        return "accepted"

    # resolution: segment 1 (level 1) holds "0ab" rowid 3 with positions; segment 4 (level 0, newest) holds the
    # delete marker of rowid 3 and a marker of rowid 5 that segment 1 does not hold; segment 6 (level 0, older than
    # segment 4) holds the marker of rowid 5 again (superseded, no positions: marker-only)
    seg1 = page(0, bytes.fromhex("03") + b"0ab" + bytes.fromhex("03" "04" "02" "03"), [4])
    seg4 = page(0, bytes.fromhex("03") + b"0ab" + bytes.fromhex("03" "01" "02" "01"), [4])
    seg6 = page(0, bytes.fromhex("03") + b"0ab" + bytes.fromhex("05" "01"), [4])

    @case("resolve: newest wins, residue and marker-only")
    def _():
        rows = {leaf_rowid(1, 1): seg1, leaf_rowid(4, 1): seg4, leaf_rowid(6, 1): seg6}
        st = {"cookie": 0, "write_counter": 0,
              "levels": [{"merge": 0, "segments": [(6, 1, 1), (4, 1, 1)]}, {"merge": 0, "segments": [(1, 1, 1)]}]}
        got = resolve(rows, st)
        want = {"current": [],
                "residue": [{"segment": 1, "level": 1, "age_rank": 0, "rowid": 3,
                             "entries": [(b"0ab", 3, False, [(0, 0), (0, 1)], leaf_rowid(1, 1), 8)]}],
                "marker_only": 1}
        return None if got == want else "got %r" % got

    return cases


# ---- self-test stores (built by plain statements through the host's FTS5) --------------------------------------------

DDL = "CREATE VIRTUAL TABLE ft41 USING fts5(collectionId, itemId, contents, tags)"
INSERT = "INSERT INTO ft41 (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)"
REMOVE = "DELETE FROM ft41 WHERE itemId=?"

# fictional items: (collectionId, itemId, contents, tags); every token is lower-case ASCII letters and digits, so the
# default unicode61 tokenizer gives each word as one token at its index
ITEMS = [
    ("p4000002", "p4000002a0b1", "alpha bravo charlie", "t1"),
    ("p4000002", "p4000002a0b2", "delta echo uniquefoxtrot echo", "t1"),
    ("p4000002", "p4000002a0b3", "golf hotel alpha", "t2"),
]


# a row whose every term sorts before the others: in the stopped merge of "mid-merge" its segment is read whole and is
# left listed empty (fts5TrimSegments)
EARLY = ("a1", "a2", "a3", "a4")


def expected_current(live):
    """The (term, rowid, col, off) set the live rows give, by the tokenizer's rule for these ASCII words."""
    out = []
    for rowid, cells in live.items():
        for col, text in enumerate(cells):
            for off, tok in enumerate(text.split()):
                out.append((MAIN_PREFIX + tok.lower().encode("ascii"), rowid, col, off))
    return sorted(out)


def live_rows(con):
    return {r[0]: tuple(r[1:]) for r in con.execute("SELECT rowid, collectionId, itemId, contents, tags FROM ft41")}


def build(path, steps):
    """A store built by plain statements in autocommit (one row per transaction, as the app writes); returns its live
    rows."""
    con = sqlite3.connect(path, isolation_level=None)
    try:
        con.execute(DDL)
        for s in steps:
            s(con)
        return live_rows(con)
    finally:
        con.close()


def store_scenarios():
    """(name, steps, check(result, rows, live) -> failure text or None)."""
    def insert(item):
        return lambda con: con.execute(INSERT, item)

    def remove(item_id):
        return lambda con: con.execute(REMOVE, (item_id,))

    def command(*args):
        if len(args) == 1:
            return lambda con: con.execute("INSERT INTO ft41(ft41) VALUES(?)", args)
        return lambda con: con.execute("INSERT INTO ft41(ft41, rank) VALUES(?, ?)", args)

    removed = ITEMS[1]

    def removed_terms():
        return sorted((MAIN_PREFIX + tok.encode("ascii"), col, off)
                      for col, text in enumerate(removed) for off, tok in enumerate(text.split()))

    def residue_present(res, rows, live):
        got = [v for v in res["residue"] if v["rowid"] == 2]
        if len(got) != 1:
            return "%d residue versions of rowid 2, want 1: %r" % (len(got), res["residue"])
        terms = sorted((e[0], c, o) for e in got[0]["entries"] for c, o in e[3])
        if terms != removed_terms():
            return "residue of rowid 2 is %r, want %r" % (terms, removed_terms())
        if any(e[2] for e in got[0]["entries"]):
            return "a residue entry of rowid 2 carries the delete flag"
        return None

    def residue_absent(res, rows, live):
        if res["residue"] or res["marker_only"]:
            return "residue %r and %d marker-only groups after the annihilating merge" % (res["residue"],
                                                                                         res["marker_only"])
        if any(isinstance(b, bytes) and b"uniquefoxtrot" in b for b in rows.values()):
            return "the removed row's unique word is still in a %_data blob"
        return None

    def edited(res, rows, live):
        got = [v for v in res["residue"] if v["rowid"] == 2]
        if len(got) != 1:
            return "%d residue versions of the edited row, want 1" % len(got)
        if not any(e[0] == b"0uniquefoxtrot" for e in got[0]["entries"]):
            return "the edited row's old word is not residue"
        return None

    def multi_page(res, rows, live):
        st = parse_structure(rows[STRUCTURE_ROWID])
        if not any(s[2] > s[1] for lv in st["levels"] for s in lv["segments"]):
            return "no segment spans more than one leaf"
        termless = 0
        for rowid, b in rows.items():
            if rowid >> 37 and not rowid & (1 << 36) and isinstance(b, bytes) and len(b) > 4:
                fr, sz, terms = page_layout(b, rowid)
                termless += not terms and not fr
        if not termless:
            return "no leaf is a termless poslist continuation"
        return None

    def has_dlidx(res, rows, live):
        if not any(rowid >> 37 and rowid & (1 << 36) for rowid in rows):
            return "the store holds no doclist-index row"
        return None

    def mid_merge(res, rows, live):
        st = parse_structure(rows[STRUCTURE_ROWID])
        if not any(lv["merge"] for lv in st["levels"]):
            return "no level has a merge in progress: %r" % st
        if (0, 0) not in [s[1:] for lv in st["levels"] for s in lv["segments"]]:
            return "no input segment is left empty (first == last == 0) by the merge: %r" % st
        return None

    def marker_only(res, rows, live):
        if res["marker_only"] < 1:
            return "no marker-only group"
        if not any(v["rowid"] == 3 for v in res["residue"]):
            return "the removed row 3 left no residue"
        return None

    long_text = " ".join("w%d" % (k % 50) for k in range(3000))
    many = [("p4000002", "p4000002a0b%d" % (10 + k), "common " * 20 + "word%d" % k, "t1") for k in range(40)]
    return [
        ("residue-before", [insert(it) for it in ITEMS] + [remove(removed[1])], residue_present),
        ("residue-after", [insert(it) for it in ITEMS] + [remove(removed[1]), command("optimize")], residue_absent),
        ("edit", [insert(it) for it in ITEMS] + [remove(removed[1]),
                                                 insert((removed[0], removed[1], "delta echo kilo", "t1"))], edited),
        ("split-poslist", [command("pgsz", 64), insert(ITEMS[0]),
                           insert(("p4000002", "p4000002a0b9", long_text, "t1"))], multi_page),
        ("dlidx", [command("pgsz", 64), command("automerge", 0)] + [insert(it) for it in many]
         + [command("optimize")], has_dlidx),
        ("mid-merge", [command("pgsz", 64), command("automerge", 0)] + [insert(it) for it in many]
         + [insert(EARLY), command("merge", 1)], mid_merge),
        ("marker-only", [insert(it) for it in ITEMS] + [command("optimize"), remove(ITEMS[2][1]),
                                                       insert(("p4000002", "p4000002a0b4", "golf india", "t2"))],
         marker_only),
    ]


def fts5_missing():
    """None when this sqlite3 has FTS5, else why not."""
    con = sqlite3.connect(":memory:")
    try:
        con.execute("CREATE VIRTUAL TABLE temp.probe USING fts5(a)")
        return None
    except sqlite3.Error as e:
        return str(e)
    finally:
        con.close()


def run_stores(store_dir, fail):
    for name, steps, check in store_scenarios():
        path = os.path.join(store_dir, name + ".db")
        try:
            live = build(path, steps)
            rows = read_rows(path)
            res = resolve(rows, parse_structure(rows[STRUCTURE_ROWID]))
            want = expected_current(live)
            if res["current"] != want:
                missing = sorted(set(want) - set(res["current"]))[:5]
                extra = sorted(set(res["current"]) - set(want))[:5]
                fail("store %s: current entries differ from the live rows: missing %r, extra %r"
                     % (name, missing, extra))
                continue
            msg = check(res, rows, live)
            if msg:
                fail("store %s: %s" % (name, msg))
        except (ValueError, sqlite3.Error) as e:
            fail("store %s: %s" % (name, e))


def file_checks(work, fail):
    """--resolve on files that hold no readable text index (no FTS5 needed): a database without <table>_data is
    "no-text-index", a file that is not a database is "undecided" with the engine's error."""
    plain = os.path.join(work, "plain.sqlite")
    con = sqlite3.connect(plain)
    try:
        con.execute("CREATE TABLE t(a)")
        con.commit()
    finally:
        con.close()
    junk = os.path.join(work, "junk.bin")
    with open(junk, "xb") as f:
        f.write(b"not a database " * 300)
    for path, state in ((plain, "no-text-index"), (junk, "undecided")):
        try:
            got = resolve_store(path)
        except (ValueError, sqlite3.Error) as e:
            fail("resolve %s: raised %s: %s" % (os.path.basename(path), type(e).__name__, e))
            continue
        if got.get("state") != state or (state == "undecided" and not got.get("error")):
            fail("resolve %s: got %r, want state %s" % (os.path.basename(path), got, state))


def self_test(keep):
    bad = []
    for name, fn in vectors():
        try:
            msg = fn()
        except ValueError as e:
            msg = "ValueError: %s" % e
        if msg:
            bad.append("vector %s: %s" % (name, msg))
    d = new_dir(temp_parent())
    try:
        file_checks(d, bad.append)
    finally:
        remove_tree(d)
    missing = fts5_missing()
    if missing is None:
        if keep:
            os.mkdir(keep)
            run_stores(keep, bad.append)
        else:
            d = new_dir(temp_parent())
            try:
                run_stores(d, bad.append)
            finally:
                remove_tree(d)
    for b in bad:
        print("self-test: FAIL %s" % b)
    if bad:
        return 1
    if missing is not None:
        print("self-test: vectors ok; stores not built: this sqlite3 has no FTS5 (%s)" % missing)
        return NO_FTS5_EXIT
    print("self-test ok")
    return 0


def main(argv):
    ap = argparse.ArgumentParser(description="independent FTS5 segment oracle (plan 4I6d Task 4)")
    ap.add_argument("--self-test", action="store_true")
    ap.add_argument("--keep-stores", metavar="DIR")
    ap.add_argument("--resolve", metavar="DB")
    ap.add_argument("--wal", metavar="WAL")
    ap.add_argument("--table", default="ft41")
    a = ap.parse_args(argv)
    if a.self_test == bool(a.resolve) or (a.keep_stores and not a.self_test) or ((a.wal or a.table != "ft41")
                                                                                and not a.resolve):
        ap.error("give --self-test [--keep-stores DIR] or --resolve DB [--wal WAL] [--table NAME]")
    if a.self_test:
        return self_test(a.keep_stores)
    out = resolve_store(a.resolve, a.wal, a.table)
    sys.stdout.write(json.dumps(out, sort_keys=True) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
