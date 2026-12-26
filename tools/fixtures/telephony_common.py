"""Shared pieces of the Android telephony fixture generators (plan 4D).

The generators build schema-accurate synthetic databases with Python's sqlite3,
read the stored values back from the engine on a COPY of the finished files, and
state the expected parser output literally (the scenario oracle of spec 10.3). The
oracle restates the spec's mapping rules in Python; it shares no code with the Go
parsers. Nothing here touches the kernel, mounts or Docker.
"""
import base64
import contextlib
import datetime
import gzip
import hashlib
import json
import os
import platform
import shutil
import sqlite3
import struct
import sys
import tempfile

if __name__ == "__main__":  # --self-test: python -I does not put the script's directory on the path
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import sqlite_gen  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
SCHEMAS = os.path.join(HERE, "schemas", "android-telephony")
UTC = datetime.timezone.utc
EPOCH = datetime.datetime(1970, 1, 1, tzinfo=UTC)
I64_MAX = 2**63 - 1
SENTINELS = {0, -1, I64_MAX, -(2**63)}
MAX_SECONDS = 4102444800  # 2100-01-01T00:00:00Z, exclusive


class Raw:
    """Bytes stored as TEXT without any validation (CAST(x AS TEXT)): invalid UTF-8 and NUL survive."""

    def __init__(self, b):
        self.b = b


class Blob(bytes):
    """A BLOB cell as the engine reads it back (engine_view reads TEXT as plain bytes)."""


def classify(v, unit):
    """decode/ts restated: unit 'ms' or 's'. 'valid', 'sentinel' or 'invalid'."""
    if v in SENTINELS:
        return "sentinel"
    limit = MAX_SECONDS * (1000 if unit == "ms" else 1)
    return "valid" if 0 <= v < limit else "invalid"


def classify_sms_date(v):
    """Spec 9.1 / D6: a Unix-ms value below 1e11 is invalid, not guessed."""
    st = classify(v, "ms")
    return "invalid" if st == "valid" and v < 100_000_000_000 else st


def iso(v, unit):
    if unit == "ms":
        t = EPOCH + datetime.timedelta(milliseconds=v)
    else:
        t = EPOCH + datetime.timedelta(seconds=v)
    s = t.strftime("%Y-%m-%dT%H:%M:%S")
    if t.microsecond:
        s += (".%06d" % t.microsecond).rstrip("0")
    return s + "Z"


def utf8_rune(raw, i):
    """The valid UTF-8 character at raw[i:], or None (Go's utf8.DecodeRune: one invalid byte at a time)."""
    for n in (1, 2, 3, 4):
        try:
            ch = raw[i:i + n].decode("utf-8")
        except UnicodeDecodeError:
            continue
        if len(ch) == 1:
            return ch, n
    return None


class Cleaned:
    pass


def clean(raw, limit=256 << 10):
    """common.CleanText restated for bytes: invalid bytes and NUL become U+FFFD, flags, raw kept, cut at limit."""
    out, i, invalid, nul = [], 0, False, False
    while i < len(raw):
        r = utf8_rune(raw, i)
        if r is None:
            invalid = True
            out.append("\ufffd")
            i += 1
            continue
        ch, n = r
        if ch == "\x00":
            nul = True
            ch = "\ufffd"
        out.append(ch)
        i += n
    text = "".join(out)
    c = Cleaned()
    c.flags, c.truncated, c.total = [], False, 0
    enc = text.encode("utf-8")
    if len(enc) > limit:
        cut = limit
        while cut > 0 and (enc[cut] & 0xC0) == 0x80:
            cut -= 1
        text, c.truncated, c.total = enc[:cut].decode("utf-8"), True, len(raw)
    c.text, c.rawlen = text, len(raw)
    if invalid:
        c.flags.append("invalid_utf8")
    if nul:
        c.flags.append("nul")
    if c.truncated:
        c.flags.append("truncated")
    c.b64, c.sha = None, None
    if invalid or nul:
        if len(raw) <= 64 << 10:
            c.b64 = base64.b64encode(raw).decode()
        else:
            c.sha = hashlib.sha256(raw).hexdigest()
    return c


def addr_kind(a):
    """common.AddressKind restated for the shapes the fixtures use."""
    if a.count("@") == 1:
        local, dom = a.split("@")
        if local and "." in dom.strip(".") and not any(c.isspace() or ord(c) < 32 for c in a):
            return "email"
    digits = sum(c.isdigit() and c.isascii() for c in a)
    body = a[1:] if a.startswith("+") else a
    if body and all(c in "0123456789 -()." for c in body) and 7 <= digits <= 15:
        return "phone"
    if a.isascii() and a.isdigit() and 3 <= len(a) <= 6:
        return "shortcode"
    if 1 <= len(a) <= 11 and all(c.isascii() and (c.isalnum() or c == " ") for c in a) and any(c.isalpha() for c in a):
        return "alnum"
    return "unknown"


def mark(raw, field):
    """Lists field in raw.text_flags (sorted): its text was altered by cleaning."""
    raw["text_flags"] = sorted(set(raw.get("text_flags", [])) | {field})


def phases(sql_text):
    """Splits a DDL snapshot on '-- @phase N' lines; text before the first marker is phase 0."""
    out, cur = {0: []}, 0
    for line in sql_text.splitlines():
        s = line.strip()
        if s.startswith("-- @phase "):
            cur = int(s.split()[2])
            out.setdefault(cur, [])
            continue
        out[cur].append(line)
    return {k: "\n".join(v) for k, v in out.items()}


def load_ddl(name, schemas=SCHEMAS):
    with open(os.path.join(schemas, name), encoding="utf-8") as f:
        return phases(f.read())


def connect(path, page_size=4096, encoding="UTF-8", auto_vacuum=0):
    con = sqlite3.connect(path, isolation_level=None)
    con.execute("pragma page_size = %d" % page_size)
    con.execute("pragma encoding = '%s'" % encoding)
    con.execute("pragma auto_vacuum = %d" % auto_vacuum)
    con.execute("pragma secure_delete = OFF")  # some builds turn it ON by default
    return con


@contextlib.contextmanager
def batch(con):
    con.execute("begin")
    try:
        yield
    except BaseException:
        con.execute("rollback")
        raise
    con.execute("commit")


def columns(con, table):
    return [r[1] for r in con.execute("pragma table_info(%s)" % table)]


def insert(con, table, row):
    """Inserts the columns of row that the table has (a variant without a column drops it)."""
    cols = columns(con, table)
    keys = [k for k in row if k in cols]
    marks = ["cast(? as text)" if isinstance(row[k], Raw) else "?" for k in keys]
    vals = [row[k].b if isinstance(row[k], Raw) else row[k] for k in keys]
    con.execute("insert into %s(%s) values (%s)" % (table, ",".join(keys), ",".join(marks)), vals)


def lit(v):
    """A SQL literal, for statements a killed child process runs."""
    if v is None:
        return "NULL"
    if isinstance(v, int):
        return str(v)
    if isinstance(v, Raw):
        return "cast(x'%s' as text)" % v.b.hex()
    return "'" + str(v).replace("'", "''") + "'"


def read(path):
    with open(path, "rb") as f:
        return f.read()


def engine_view(files, tables):
    """The engine's view of finished files: copies them to a temporary directory (a WAL
    or hot journal is then applied to the COPY, never to the shipped bytes) and returns
    {table: [dict with 'rowid' and every column; TEXT as bytes]} in rowid order. A WITHOUT ROWID table's rows
    have no 'rowid' and come in key order (plan 4I6c Task 3)."""
    work = tempfile.mkdtemp(prefix="telephony-view-")
    try:
        path = os.path.join(work, "v.db")
        for role, suffix in (("db", ""), ("wal", "-wal"), ("journal", "-journal")):
            if role in files:
                with open(path + suffix, "wb") as f:
                    f.write(files[role])
        con = sqlite3.connect(path)
        con.text_factory = bytes
        out = {}
        for t in tables:
            try:  # the column names only (limit 0); the values and their types come from one statement below
                cur = con.execute("select rowid, * from %s limit 0" % t)
                names = ["rowid"] + [d[0] for d in cur.description][1:]
                cols, head, order = names[1:], "rowid, *", "order by rowid"
            except sqlite3.OperationalError:
                sql = con.execute("select sql from sqlite_master where type = 'table' and name = ? collate nocase", (t,)).fetchone()
                if sql is None or b"without rowid" not in (sql[0] or b"").lower():
                    continue
                names = [d[0] for d in con.execute("select * from %s limit 0" % t).description]
                cols, head, order = names, "*", "not indexed"
            rows = []
            for r in con.execute("select %s, %s from %s %s" % (head, ",".join('typeof("%s")' % n for n in cols), t, order)):
                row = dict(zip(names, r[:len(names)]))
                for n, k in zip(cols, r[len(names):]):
                    if k == b"blob":  # text_factory=bytes also returns typeof() as bytes
                        row[n] = Blob(row[n])
                rows.append(row)
            out[t] = rows
        con.close()
        return out
    finally:
        shutil.rmtree(work, ignore_errors=True)


def kill_child(path, statements):
    """Runs the statements in a child that dies with os._exit without closing: the WAL or
    journal it leaves is what a killed writer leaves (no copy of open files)."""
    sqlite_gen.run_child(path, statements)


def generator_block():
    return {"tool": "tools/fixtures/telephony_gen.py", "python": platform.python_version(),
            "sqlite": sqlite3.sqlite_version, "files": {}}


SUFFIX = {"db": ".db.gz", "wal": ".db-wal.gz", "journal": ".db-journal.gz",
          "images": ".images.db.gz", "images_wal": ".images.db-wal.gz"}


def write_outputs(out_dir, name, files, expect):
    """Writes <name>.{db,db-wal,db-journal}.gz (deterministic gzip) and <name>.expect.json;
    returns {role: sha256} for the Go pin table."""
    os.makedirs(out_dir, exist_ok=True)
    hashes = {role: hashlib.sha256(data).hexdigest() for role, data in files.items()}
    expect["generator"]["files"] = hashes
    for role, data in files.items():
        with open(os.path.join(out_dir, name + SUFFIX[role]), "wb") as raw:
            with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0, compresslevel=9) as z:
                z.write(data)
    with open(os.path.join(out_dir, name + ".expect.json"), "w", encoding="utf-8", newline="\n") as f:
        json.dump(expect, f, ensure_ascii=False, sort_keys=True, separators=(",", ":"))  # compact: one line (ruling T49)
        f.write("\n")
    return hashes


def expect_header(family, variant, ddl):
    return {"generator": generator_block(), "family": family, "variant": variant, "ddl": ddl,
            "notes": {}, "records": [], "warnings": [], "extra_files": []}


def note_columns(con_cols, mapped, table, notes, alias="_id"):
    """The notes rowrun writes: schema.<t> and unmapped_columns.<t>. mapped is [(name, required)] in
    the Go mapping's order; the rowid alias is never reported unmapped."""
    names = [n for n, _ in mapped]
    opt = [n for n, req in mapped if not req and n.lower() in [c.lower() for c in con_cols]]
    v = "columns:%d" % len(con_cols)
    if opt:
        v += ";optional:" + ",".join(opt)
    notes["schema." + table] = v
    un = [c for c in con_cols if c.lower() not in [n.lower() for n in names] and c != alias]
    if un:
        notes["unmapped_columns." + table] = ",".join(un)
    return notes


# ---------------------------------------------------------------- typed recovery oracle (plan 4G, ruling 4G-R14)
#
# The recover oracle states what the typed recovery pass must make of a fixture. It is computed from the
# COMMITTED files of the variant: sqlite_oracle.build_history (an independent page walker that shares no code
# with the Go reader) finds each version the scenario says should be history in the page images and gives its
# method, relation, basis, origin, confidence and cell; the scenario oracle (expect_sms, expect_pdu, ...) then
# states the typed fields of that version. The scenario's own record of what it wrote is the only other input.
# Nothing here reads Go output.

import sqlite_oracle as O  # noqa: E402


class Scenario:
    """What a variant's generator wrote and deleted in the claimed tables: every version it stored
    (written) and the versions that should be history (wants), as engine values."""

    def __init__(self, claimed, alias="_id", full=None, without_rowid=None):
        # alias: the rowid alias column of the claimed tables, or {table: alias} when they differ (a table not listed uses "_id")
        # full(table, rowid) -> bool: which wants get a full expected record in "records" (default all); every want
        # gets a digest of its canonical expected record in "digests" (the kit checks every emitted record with it)
        # without_rowid: {table: (primary-key column, ...)} for the WITHOUT ROWID tables (plan 4I6c Task 3): their rows
        # have no rowid (None everywhere) and are told apart by their primary-key values
        self.claimed, self.alias, self.full = tuple(claimed), alias, full
        self.without_rowid = {t: tuple(pk) for t, pk in (without_rowid or {}).items()}
        self.columns, self.keys, self.written, self.wants = {}, {}, [], []

    def alias_of(self, table):
        return self.alias.get(table, "_id") if isinstance(self.alias, dict) else self.alias

    def pk_of(self, table):
        """The record indexes of a WITHOUT ROWID table's primary-key columns, or None for a rowid table. The record
        of such a table holds its primary-key columns first, in the engine's key order, so the oracle models only a
        table whose declared key is the engine's (snap reads it), in that order, leading its column list (record order
        is then column order), and that has no rowid alias column (vals would blank it); any other raises."""
        pk = self.without_rowid.get(table)
        if pk is None:
            return None
        lower = [c.lower() for c in pk]
        if [c.lower() for c in self.keys[table]] != lower:
            raise ValueError("%s: declared key %s is not the engine's key %s in its order" % (table, pk, self.keys[table]))
        cols = [c.lower() for c in self.columns[table]]
        if self.alias_of(table).lower() in cols:
            raise ValueError("%s: a WITHOUT ROWID table with the rowid alias column %s is not modelled" % (
                table, self.alias_of(table)))
        if cols[:len(pk)] != lower:
            raise ValueError("%s: primary key %s does not lead the columns %s: a reordered record is not modelled" % (
                table, pk, self.columns[table]))
        return list(range(len(pk)))

    def snap(self, con, table, where="1"):
        """The engine's rows of table as [(rowid, {column: value})] (rowid None for a WITHOUT ROWID table, in key
        order); also remembers the column order."""
        cols = columns(con, table)
        self.columns.setdefault(table, cols)
        if table in self.without_rowid:
            self.keys.setdefault(table, [c for c, _ in O.pk_key_columns(con, table)])
            return [(None, dict(zip(cols, r))) for r in con.execute("select * from %s where %s order by %s" % (
                table, where, ",".join(self.without_rowid[table])))]
        return [(r[0], dict(zip(cols, r[1:]))) for r in con.execute("select rowid, * from %s where %s order by rowid" % (table, where))]

    def write(self, table, rows):
        """rows: [(rowid, dict)]: versions the scenario stored (rowid None for a WITHOUT ROWID table)."""
        self.written += [(table, rowid, dict(d)) for rowid, d in rows]

    def want(self, table, rows, label=None):
        """rows should be found in the page images. label: they lie on freelist pages of a table the live schema
        may no longer own, so the oracle expects basis fit, attributed to label (the claimed table). A want of a
        WITHOUT ROWID table carries without_rowid and pk (the record indexes of its primary-key columns)."""
        pk = self.pk_of(table)
        for rowid, d in rows:
            w = dict(table=table, rowid=rowid, vals=self.vals(table, rowid, d))
            if pk is not None:
                if rowid is not None:
                    raise ValueError("%s: a WITHOUT ROWID row has no rowid, got %r" % (table, rowid))
                w.update(without_rowid=True, pk=pk)
            if label is not None:
                w.update(basis="fit", label=label)
            self.wants.append(w)

    def vals(self, table, rowid, d):
        return [None if c == self.alias_of(table) else d.get(c) for c in self.columns[table]]


def record_digest(rec):
    """SHA-256 (hex) of the canonical JSON of the typed fields of an expected record: type, time, time_end, times,
    body and payload (the summary is derived from them and is not always stated). The Go kit builds the same text
    from an emitted record: sorted keys, no spaces, no HTML escaping, UTC times in RFC 3339."""
    obj = {"type": rec["type"], "time": rec["time"], "time_end": rec["time_end"], "times": rec["times"] or {},
           "body": rec["body"] or "", "payload": rec["payload"]}
    text = json.dumps(obj, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def dec(e):
    """Inverse of sqlite_oracle.enc."""
    t = e["t"]
    if t == "null":
        return None
    if t == "int":
        return int(e["v"])
    if t == "text":
        return e["v"]
    if t == "float":
        return struct.unpack(">d", struct.pack(">Q", int(e["v"], 16)))[0]
    if t == "blob":
        return Blob(base64.b64decode(e["v"]))
    raise ValueError(t)


def jv(v):
    """A stored value as JSON: null, number, string, or {"blob_b64": ...}."""
    if isinstance(v, (bytes, bytearray)):
        return {"blob_b64": base64.b64encode(bytes(v)).decode()}
    return v


def engine_bytes(v):
    """A python-sqlite3 (text as str) value as engine_view returns it (text as bytes)."""
    return v.encode("utf-8") if isinstance(v, str) else v


class Unmapped:
    """What an expect_fn returns for a row the mapping must report unmapped with this reason (plan 4I6c Task 4)."""

    def __init__(self, reason):
        self.reason = reason


def _recovered(out, scen, h, rec):
    """Adds the expected record rec of the history row h to the recover oracle out."""
    table, cell = h["table"], h["cell"]
    out["digests"].append({"table": table, "rowid": h["rowid"], "file": cell["file"], "page": cell["page"],
                           "offset": cell["offset"], "length": cell["length"], "digest": record_digest(rec)})
    if scen.full is None or scen.full(table, h["rowid"]):
        out["records"].append({
            "table": table, "rowid": h["rowid"], "method": h["method"], "relation": h["relation"], "basis": h["basis"],
            "origin": h["origin"], "confidence": h["confidence"], "notes": h["notes"], "file": cell["file"],
            "page": cell["page"], "offset": cell["offset"], "length": cell["length"], "record": rec})


def recover_oracle(variant, files, scen, make_env, expect_fn, nobody="identifies nobody", with_relation=False):
    """The <variant>.recover.expect.json content. expect_fn(table, d, env, file) returns the expected record, a list of them, or None
    for a row the mapping cannot make a record of (it identifies nobody): the oracle then lists it under unmapped with
    the reason nobody (a string, or a dict {table: string} when the tables give different reasons), or Unmapped(reason)
    to list it with that reason. with_relation: expect_fn is called with the history row's relation as a fifth
    argument (absent-from-live, superseded-version, ...). An unmapped row with no rowid (a WITHOUT ROWID table) also
    names its cell (file, page, offset, length), which is how the kit tells it apart."""
    st = O.State(files["db"], files.get("wal"), files.get("journal"), True, True)
    roots = {s["name"].lower(): s["root"] for s in O.schema_rows(st) if s["type"] == "table" and s["root"] > 0}
    pks = {t: scen.pk_of(t) for t in scen.without_rowid}  # WITHOUT ROWID: rows keyed by their primary-key values
    pk_lower = {t.lower(): pk for t, pk in pks.items()}
    live_raw = {}
    for name, root in roots.items():
        raw = live_raw[name] = {}

        def visit(c, raw=raw, pk=pk_lower.get(name)):
            if c["has_rowid"]:
                raw[c["rowid"]] = c["vals"]
            elif pk is not None:
                raw[tuple(c["vals"][i] for i in pk)] = c["vals"]
        O.walk(st, root, visit)
    hist = O.build_history(variant, files, st, live_raw, scen.wants, 0)
    env = make_env(files)
    out = {"generator": {"tool": "tools/fixtures/telephony_gen.py --recover-oracle", "files": {}}, "variant": variant,
           "claimed": list(scen.claimed), "columns": scen.columns, "records": [], "digests": [], "unmapped": [], "written": []}
    for role, data in files.items():
        out["generator"]["files"][role] = hashlib.sha256(data).hexdigest()
    for h in hist:
        table = h["table"]
        if table.lower() not in [c.lower() for c in scen.claimed]:
            continue
        vals = [dec(v) for v in h["values"]]
        cols = scen.columns[table]
        d = {c: (h["rowid"] if c == scen.alias_of(table) else (vals[i] if i < len(vals) else None)) for i, c in enumerate(cols)}
        d = {k: engine_bytes(v) for k, v in d.items()}
        d["rowid"] = h["rowid"]
        cell = h["cell"]
        rec = expect_fn(table, d, env, cell["file"], h["relation"]) if with_relation else expect_fn(table, d, env, cell["file"])
        if rec is None or isinstance(rec, Unmapped):
            if rec is not None:
                why = rec.reason
            else:
                why = nobody.get(table, nobody.get("")) if isinstance(nobody, dict) else nobody
            u = {"table": table, "rowid": h["rowid"], "contains": why}
            if h["rowid"] is None:
                u.update((k, cell[k]) for k in ("file", "page", "offset", "length"))
            out["unmapped"].append(u)
            continue
        for one in rec if isinstance(rec, list) else [rec]:  # a row can give several records, in this order
            _recovered(out, scen, h, one)
    # Written: the versions the scenario stored (and the live ones at the end) that occur in some history page image.
    # A typed record may carry only such a version: anything else was invented or misread.
    # A history row of basis schema that equals a live row is dropped as a duplicate of live (relation absent from
    # the output), so live versions can only come back as records when the scenario has freelist rows, whose basis
    # is fit: a page freed by a rebalance holds a stale copy of a row that is still live.
    # A version is keyed by (table, rowid), or (table, primary-key values) for a WITHOUT ROWID table.
    versions = {}
    for table, rowid, d in scen.written:
        vals = scen.vals(table, rowid, d)
        versions.setdefault((table, rowid if table not in pks else tuple(vals[i] for i in pks[table])), []).append(vals)
    live = engine_view(files, list(scen.claimed))
    livevals = {}
    for table, rows in live.items():
        for r in rows:
            vals = [None if c == scen.alias_of(table) else (r[c].decode("utf-8") if type(r.get(c)) is bytes else r.get(c)) for c in scen.columns[table]]
            livevals[(table, r["rowid"] if table not in pks else tuple(vals[i] for i in pks[table]))] = vals
    if any(w.get("basis") == "fit" for w in scen.wants):
        for key, vals in livevals.items():
            versions.setdefault(key, []).append(vals)
    else:
        for key, vl in list(versions.items()):
            versions[key] = [v for v in vl if not O.same(v, livevals.get(key, [object()]))]
    imgs, _ = O.collect_images(files, st)
    seen = set()
    for im in imgs:
        b = O.hbase(im["pgno"])
        if len(im["data"]) <= b + 8:
            continue
        typ = im["data"][b]
        if typ != 0x0D and not (typ == 0x0A and pks):
            continue
        try:
            cells = O.leaf_cells(st, im["data"], im["pgno"], im["file"], im["off"])
        except ValueError:
            continue
        for c in cells:
            for (table, key), vl in versions.items():
                if (table in pks) != (typ == 0x0A):
                    continue  # a WITHOUT ROWID table's rows lie on index leaves (0x0A), a rowid table's on table leaves
                if table not in pks and key != c["rowid"]:
                    continue
                rowid = None if table in pks else key
                for vals in vl:
                    if O.same(c["vals"], vals) and (table, key, repr(vals)) not in seen:
                        seen.add((table, key, repr(vals)))
                        full = [rowid if col == scen.alias_of(table) else v for col, v in zip(scen.columns[table], vals)]
                        out["written"].append({"table": table, "rowid": rowid, "values": [jv(v) for v in full]})
    out["written"].sort(key=lambda w: (w["table"], w["rowid"], json.dumps(w["values"], sort_keys=True)))
    return out


def write_recover_expect(out_dir, variant, obj):
    return write_oracle(os.path.join(out_dir, variant + ".recover.expect.json"), obj)


def write_oracle(path, obj):
    """Writes an oracle file as canonical JSON: sorted keys, no spaces, UTF-8, one trailing newline."""
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        json.dump(obj, f, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
        f.write("\n")
    return path


# ---------------------------------------------------------------- residue oracle (plan 4I6d Task 7, ruling BC2)

# The base confidence of each residue method: the host runner's method table (resrun.BaseConfidence), restated.
RESIDUE_BASE = {"fts5-segment-residue": 50}


def live_cells(files, table):
    """The live cells of a rowid table through the independent page walker: {rowid: {"file", "page", "offset",
    "length", "frame"}}, the cell (header, local payload and overflow pointer) at its file offset in the file of the
    live view (db, wal or journal) that holds its page; frame is the 1-based WAL slot of that page, 0 outside the WAL.
    A table that is not in the live schema, or whose rows have no rowid, is refused (ValueError)."""
    st = O.State(files["db"], files.get("wal"), files.get("journal"), True, True)
    roots = [s["root"] for s in O.schema_rows(st)
             if s["type"] == "table" and s["name"].lower() == table.lower() and s["root"] > 0]
    if len(roots) != 1:
        raise ValueError("live_cells: table %r is not in the live schema" % table)
    out = {}

    def visit(c):
        if not c["has_rowid"]:
            raise ValueError("live_cells: table %r has rows without a rowid" % table)
        out[c["rowid"]] = {"file": c["file"], "page": c["page"], "offset": c["off"], "length": c["length"],
                           "frame": st.latest[c["page"]] if c["file"] == "wal" else 0}
    O.walk(st, roots[0], visit)
    return out


def residue_expect(variant, files, mappings, findings, notes, warnings):
    """The <variant>.residue.expect.json content. mappings: the residue mapping names in run order; findings: what the
    scenario oracle expects each residue version to become, a dict {"table", "rowid", "blob_offset", "relation",
    "method", "notes", "record"} whose record is the expected record or Unmapped(reason); notes: {key: value} the run
    must note; warnings: [{"locator", "contains"}] it must raise. A record entry gets the live cell of its row
    (live_cells), the method's base confidence (RESIDUE_BASE), origin live-structure, basis schema and the digest of
    its record; an unmapped entry gets the file and frame of that cell. Refused (ValueError): a finding whose row is not
    live, whose live cell lies in a hot journal (live-structure facts name a cell of the db file or the WAL only) or
    whose method is not in the table, which the host would skip, and two findings at one locator (table, rowid,
    blob_offset), which one emitted version would satisfy."""
    out = {"generator": {"tool": "tools/fixtures/telephony_gen.py --recover-oracle", "files": {}}, "variant": variant,
           "mappings": list(mappings), "records": [], "unmapped": [],
           "warnings": [{"locator": w["locator"], "contains": w["contains"]} for w in warnings], "notes": dict(notes)}
    for role, data in files.items():
        out["generator"]["files"][role] = hashlib.sha256(data).hexdigest()
    cells, seen = {}, set()
    for f in findings:
        at = (f["table"].lower(), f["rowid"], f["blob_offset"])
        if at in seen:
            raise ValueError("residue_expect: two findings at %s rowid %r blob_offset %r" % at)
        seen.add(at)
        if f["method"] not in RESIDUE_BASE:
            raise ValueError("residue_expect: method %r is not in RESIDUE_BASE" % f["method"])
        table = f["table"]
        if table.lower() not in cells:
            cells[table.lower()] = live_cells(files, table)
        cell = cells[table.lower()].get(f["rowid"])
        if cell is None:
            raise ValueError("residue_expect: %s has no live row of rowid %r" % (table, f["rowid"]))
        if cell["file"] not in ("db", "wal"):
            raise ValueError("residue_expect: the live cell of %s rowid %r lies in the %s" % (table, f["rowid"], cell["file"]))
        key = {"table": table, "rowid": f["rowid"], "blob_offset": f["blob_offset"]}
        rec = f["record"]
        if isinstance(rec, Unmapped):
            out["unmapped"].append(dict(key, file=cell["file"], frame=cell["frame"], contains=rec.reason))
            continue
        out["records"].append(dict(key, **cell, method=f["method"], relation=f["relation"], origin="live-structure",
                                   basis="schema", confidence=RESIDUE_BASE[f["method"]], notes=list(f["notes"]),
                                   digest=record_digest(rec), record=rec))
    order = lambda e: (e["table"], e["rowid"], e["blob_offset"])  # noqa: E731
    out["records"].sort(key=order)
    out["unmapped"].sort(key=lambda e: order(e) + (e["contains"],))
    return out


def write_residue_expect(out_dir, variant, obj):
    return write_oracle(os.path.join(out_dir, variant + ".residue.expect.json"), obj)


# ---------------------------------------------------------------- self-test (plan 4I6c Task 3, design 7.3)

def self_test():
    """The recover oracle over WITHOUT ROWID tables (plan 4I6c Task 3 and its fix round 1). A store built here on
    1024-byte pages holds a rowid table r and the WITHOUT ROWID tables w (key BLOB PRIMARY KEY, value BLOB; K4's value
    overflows the index leaf), w2 (a two-column key), wc (a NOCASE column that is not in the key) and n (a NOCASE key);
    a killed writer deletes and rewrites rows of each in a WAL. The history must hold every deleted row
    absent-from-live and every replaced value superseded-version, with no rowid; written holds exactly the old
    versions; r's history is stated literally; an unflagged want is never taken from an index leaf. Refused: a NOCASE
    key (the engine's collation), a declared key in another order than the engine's, an _id alias column and a key
    that does not lead the columns. Plan 4I6c Task 4: with_relation passes each history row's relation to expect_fn, and
    a row it answers Unmapped(reason) (or None) is listed unmapped, a rowless one with its cell. Returns the failed
    checks."""
    bad = []

    def need(ok, what):
        if not ok:
            bad.append(what)

    def refused(fn, what, exc=ValueError, word=""):
        try:
            fn()
        except exc as e:
            need(word in str(e), "%s raised %r" % (what, e))
            return
        need(False, "%s was not refused" % what)
    big = bytes(range(230))  # 230 B: the record overflows an index leaf of 1024-byte pages (local at most 231 B)
    work = tempfile.mkdtemp(prefix="telephony-selftest-")
    try:
        path = os.path.join(work, "s.db")
        con = connect(path, page_size=1024)
        con.execute("pragma journal_mode = wal")
        con.execute("create table r (_id INTEGER PRIMARY KEY, v TEXT)")
        con.execute("create table w (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID")
        con.execute("create table w2 (a TEXT, b INTEGER, value BLOB, PRIMARY KEY (a, b)) WITHOUT ROWID")
        con.execute("create table wc (key BLOB PRIMARY KEY, note TEXT COLLATE NOCASE) WITHOUT ROWID")
        con.execute("create table n (key TEXT PRIMARY KEY COLLATE NOCASE, value BLOB) WITHOUT ROWID")
        con.execute("create table w3 (a TEXT, b INTEGER, value BLOB, PRIMARY KEY (b, a)) WITHOUT ROWID")
        con.execute("create table wa (_id INTEGER, v BLOB, PRIMARY KEY (_id)) WITHOUT ROWID")
        con.execute("create table wl (value BLOB, key BLOB PRIMARY KEY) WITHOUT ROWID")
        con.execute("create table junk (x)")
        olds = {i: b"V%d-old" % i for i in (1, 2, 3)}
        olds[4] = big
        with batch(con):
            for i in (1, 2, 3, 4):
                insert(con, "w", {"key": b"K%d" % i, "value": olds[i]})
            for i in (1, 2, 3):
                insert(con, "r", {"_id": i, "v": "r-%d" % i})
                insert(con, "n", {"key": "n%d" % i, "value": b"N%d" % i})
            for a, b in (("x", 1), ("x", 2), ("y", 1)):
                insert(con, "w2", {"a": a, "b": b, "value": b"%s%d-old" % (a.encode(), b)})
            for i in (1, 2):
                insert(con, "wc", {"key": b"c%d" % i, "note": "note-%d" % i})
            for i in range(20):
                insert(con, "junk", {"x": i})
        con.execute("drop table junk")  # its page becomes the freelist trunk: a freed overflow page is then only listed
        claimed = ("r", "w", "w2", "wc")
        scen = Scenario(claimed, without_rowid={"w": ("key",), "w2": ("a", "b"), "wc": ("key",)})
        snaps = {t: scen.snap(con, t) for t in claimed}
        need(snaps["w"] == [(None, {"key": b"K%d" % i, "value": olds[i]}) for i in (1, 2, 3, 4)], "snap of w: %r" % (snaps["w"],))
        for t in claimed:
            scen.write(t, snaps[t])
        other = Scenario(("n",), without_rowid={"n": ("key",)})
        other.snap(con, "n")
        for t, pk, word in (("w3", ("a", "b"), "engine"), ("wa", ("_id",), "alias"), ("wl", ("key",), "lead")):
            s = Scenario((t,), without_rowid={t: pk})
            s.snap(con, t)
            refused(lambda s=s, t=t: s.want(t, []), "pk_of of %s %s" % (t, pk), word=word)
        con.close()  # the last close checkpoints: the database file holds every first version
        kill_child(path, ["pragma wal_autocheckpoint = 0", "pragma secure_delete = OFF", "begin",
                          "delete from r where _id = 2",
                          "delete from w where key in (x'%s', x'%s')" % (b"K2".hex(), b"K4".hex()),
                          "update w set value = x'%s' where key = x'%s'" % (b"V3-new".hex(), b"K3".hex()),
                          "update w2 set value = x'%s' where a = 'x' and b = 2" % b"x2-new".hex(),
                          "delete from wc where key = x'%s'" % b"c2".hex(),
                          "delete from n where key = 'n2'", "commit"])
        files = {"db": read(path), "wal": read(path + "-wal")}
        scen.want("r", [(2, {"_id": 2, "v": "r-2"})])
        for t in ("w", "w2", "wc"):  # every first version; the unchanged live ones have no history
            scen.want(t, snaps[t])
        need(all(w.get("without_rowid") and w["pk"] == ([0, 1] if w["table"] == "w2" else [0])
                 for w in scen.wants if w["table"] != "r"), "the WITHOUT ROWID wants are not stamped")

        def expect_fn(table, d, env, file):
            return {"type": "self-test", "time": None, "time_end": None, "times": None, "body": "",
                    "payload": {k: jv(v) for k, v in sorted(d.items())}}
        try:
            out = recover_oracle("self-test", files, scen, lambda f: None, expect_fn)
        except SystemExit as e:
            need(False, "the scenario was refused: %s" % e)
            return bad
        keep = ("table", "rowid", "method", "relation", "basis", "origin", "confidence", "notes", "file")
        got = sorted(json.dumps(({k: r[k] for k in keep}, r["record"]["payload"]), sort_keys=True) for r in out["records"])
        b64 = lambda b: {"blob_b64": base64.b64encode(b).decode()}  # noqa: E731
        common = {"method": "sqlite-wal-prior", "basis": "schema", "origin": "db-under-wal", "confidence": 75, "notes": [],
                  "file": "db"}
        gone, old = dict(common, relation="absent-from-live"), dict(common, relation="superseded-version")
        want = [
            (dict(gone, table="r", rowid=2), {"_id": 2, "rowid": 2, "v": b64(b"r-2")}),
            (dict(gone, table="w", rowid=None), {"key": b64(b"K2"), "rowid": None, "value": b64(b"V2-old")}),
            (dict(old, table="w", rowid=None), {"key": b64(b"K3"), "rowid": None, "value": b64(b"V3-old")}),
            (dict(gone, table="w", rowid=None), {"key": b64(b"K4"), "rowid": None, "value": b64(big)}),
            (dict(old, table="w2", rowid=None), {"a": b64(b"x"), "b": 2, "rowid": None, "value": b64(b"x2-old")}),
            (dict(gone, table="wc", rowid=None), {"key": b64(b"c2"), "note": b64(b"note-2"), "rowid": None}),
        ]
        need(got == sorted(json.dumps(x, sort_keys=True) for x in want), "history records: %s" % got)
        need([(d["table"], d["rowid"]) for d in out["digests"]] == [(r["table"], r["rowid"]) for r in out["records"]],
             "digests do not follow the records")
        written = [(x["table"], x["rowid"], x["values"]) for x in out["written"]]
        need(sorted(json.dumps(x, sort_keys=True) for x in written) == sorted(json.dumps(x, sort_keys=True) for x in [
            ("r", 2, [2, "r-2"]), ("w", None, [b64(b"K2"), b64(b"V2-old")]), ("w", None, [b64(b"K3"), b64(b"V3-old")]),
            ("w", None, [b64(b"K4"), b64(big)]), ("w2", None, ["x", 2, b64(b"x2-old")]), ("wc", None, [b64(b"c2"), "note-2"])]),
             "written: %s" % json.dumps(written, sort_keys=True))
        # plan 4I6c Task 4: with_relation passes each history row's relation; Unmapped(reason) lists the row unmapped,
        # a rowless one by its cell; None keeps the nobody path, which also names a rowless row's cell
        rels = []

        def expect_rel(table, d, env, file, relation):
            rels.append((table, d["rowid"], jv(d.get("key")), relation))
            if table == "w":
                return Unmapped("why")
            if table == "r":
                return Unmapped("why-r")
            return None if table == "w2" else expect_fn(table, d, env, file)
        try:
            rel = recover_oracle("self-test", files, scen, lambda f: None, expect_rel, with_relation=True)
        except Exception as e:  # noqa: BLE001 - a missing parameter is a failed check, not a traceback
            need(False, "recover_oracle(with_relation=True) raised %r" % e)
            rel = None
        if rel is not None:
            need(sorted(json.dumps(x, sort_keys=True) for x in rels) == sorted(json.dumps(x, sort_keys=True) for x in [
                ("r", 2, None, "absent-from-live"), ("w", None, b64(b"K2"), "absent-from-live"),
                ("w", None, b64(b"K3"), "superseded-version"), ("w", None, b64(b"K4"), "absent-from-live"),
                ("w2", None, None, "superseded-version"), ("wc", None, b64(b"c2"), "absent-from-live")]),
                 "relations passed: %s" % json.dumps(rels, sort_keys=True))
            cell = lambda r: {k: r[k] for k in ("file", "page", "offset", "length")}  # noqa: E731
            cells = {t: sorted(json.dumps(cell(r), sort_keys=True) for r in out["records"] if r["table"] == t) for t in ("w", "w2")}
            un = {t: sorted(json.dumps(u, sort_keys=True) for u in rel["unmapped"] if u["table"] == t) for t in ("r", "w", "w2")}
            need(un["w"] == sorted(json.dumps(dict(json.loads(c), table="w", rowid=None, contains="why"), sort_keys=True)
                                   for c in cells["w"]) and len(un["w"]) == 3, "Unmapped of rowless rows: %s" % un["w"])
            need(un["r"] == [json.dumps({"table": "r", "rowid": 2, "contains": "why-r"}, sort_keys=True)],
                 "Unmapped of a rowid row: %s" % un["r"])
            need(un["w2"] == sorted(json.dumps(dict(json.loads(c), table="w2", rowid=None, contains="identifies nobody"),
                                               sort_keys=True) for c in cells["w2"]) and len(un["w2"]) == 1,
                 "nobody of a rowless row: %s" % un["w2"])
            need([d["table"] for d in rel["digests"]] == ["wc"] and [r["table"] for r in rel["records"]] == ["wc"],
                 "an unmapped row has a digest or a record: %s" % [d["table"] for d in rel["digests"]])
        mutated = [b64(b"K3"), b64(b"V3-olc")]  # one byte off the old value
        need(all(x[2] != mutated for x in written), "a value one byte off matches a written entry")
        # an unflagged want of the same values is never taken from an index leaf (0x0A)
        st = O.State(files["db"], files["wal"], None, True, True)
        flagged = [w for w in scen.wants if w["table"] == "w" and w["vals"][0] == b"K2"]
        plain = [{k: v for k, v in w.items() if k not in ("without_rowid", "pk")} for w in flagged]
        hist = O.build_history("self-test-unflagged", files, st, {}, flagged + plain, 0)
        need(len(flagged) == 1 and len(hist) == 1, "an unflagged want was taken from an index leaf: %d entries" % len(hist))
        other.want("n", [(None, {"key": "n2", "value": b"N2"})])
        refused(lambda: recover_oracle("self-test-nocase", files, other, lambda f: None, expect_fn), "a NOCASE key",
                exc=SystemExit, word="NOCASE")
    finally:
        shutil.rmtree(work, ignore_errors=True)
    bad += residue_self_test()
    return bad


def residue_self_test():
    """The residue oracle writer (plan 4I6d Task 7, ruling BC2). A WAL-mode store built here on 1024-byte pages holds
    d(id INTEGER PRIMARY KEY, block BLOB): rows 1 to 12 checkpointed into the database file over several leaves, then
    row 13 appended by a killed writer, so it lies only in the WAL. live_cells must place row 1 in the database file
    (frame 0) and row 13 in the WAL frame that holds its page (frame >= 1, the cell inside that frame); a finding with a
    record becomes a record entry with that live cell, confidence RESIDUE_BASE, origin live-structure, basis schema
    and digest record_digest; an Unmapped finding an unmapped entry with its blob_offset. Refused: a rowid with no live
    row, a method outside RESIDUE_BASE. Returns the failed checks."""
    bad = []

    def need(ok, what):
        if not ok:
            bad.append("residue: " + what)
    work = tempfile.mkdtemp(prefix="telephony-residue-")
    try:
        path = os.path.join(work, "r.db")
        con = connect(path, page_size=1024)
        con.execute("pragma journal_mode = wal")
        con.execute("create table d (id INTEGER PRIMARY KEY, block BLOB)")
        with batch(con):
            for i in range(1, 13):
                insert(con, "d", {"id": i, "block": bytes([i]) * 400})
        con.close()  # the last close checkpoints: rows 1 to 12 lie in the database file
        kill_child(path, ["pragma wal_autocheckpoint = 0", "insert into d values (13, x'%s')" % (b"\x0d" * 40).hex()])
        files = {"db": read(path), "wal": read(path + "-wal")}
        try:
            cells = live_cells(files, "d")
        except Exception as e:  # noqa: BLE001 - a failure is a failed check, not a traceback
            need(False, "live_cells raised %r" % e)
            return bad
        need(sorted(cells) == list(range(1, 14)), "live rowids %s" % sorted(cells))
        one, last = cells.get(1, {}), cells.get(13, {})
        need(one.get("file") == "db" and one.get("frame") == 0 and one.get("page", 0) >= 2,
             "row 1 (checkpointed): %r" % one)
        need(last.get("file") == "wal" and last.get("frame", 0) >= 1, "row 13 (only in the WAL): %r" % last)
        if last.get("file") == "wal" and last.get("frame", 0) >= 1:
            slot = 24 + 1024
            start = 32 + (last["frame"] - 1) * slot + 24  # the page image of that frame
            need(start <= last["offset"] and last["offset"] + last["length"] <= start + 1024,
                 "row 13's cell %r is not inside WAL frame %d" % (last, last["frame"]))
            need(O.be32(files["wal"], start - 24) == last["page"], "WAL frame %d holds another page" % last["frame"])
        rec = {"type": "message", "time": None, "time_end": None, "times": None, "body": "residue words",
               "payload": {"raw": {"trace": "self-test"}}}
        findings = [
            {"table": "d", "rowid": 13, "blob_offset": 4, "relation": "absent-from-live",
             "method": "fts5-segment-residue", "notes": ["n1"], "record": rec},
            {"table": "d", "rowid": 1, "blob_offset": 7, "relation": "superseded-version",
             "method": "fts5-segment-residue", "notes": [], "record": Unmapped("why")},
        ]
        warnings = [{"locator": "sqlite:table=d", "contains": "differs"}]
        try:
            out = residue_expect("self-test", files, ["fake"], findings, {"residue_versions.fake": "2"}, warnings)
        except Exception as e:  # noqa: BLE001
            need(False, "residue_expect raised %r" % e)
            return bad
        cell = {k: last.get(k) for k in ("file", "page", "offset", "length", "frame")}
        need(out.get("records") == [dict(cell, table="d", rowid=13, blob_offset=4, method="fts5-segment-residue",
                                         relation="absent-from-live", origin="live-structure", basis="schema",
                                         confidence=50, notes=["n1"], digest=record_digest(rec), record=rec)],
             "records %s" % json.dumps(out.get("records"), sort_keys=True))
        need(out.get("unmapped") == [{"table": "d", "rowid": 1, "blob_offset": 7, "file": "db", "frame": 0, "contains": "why"}],
             "unmapped %s" % json.dumps(out.get("unmapped"), sort_keys=True))
        need(out.get("variant") == "self-test" and out.get("mappings") == ["fake"] and out.get("warnings") == warnings
             and out.get("notes") == {"residue_versions.fake": "2"}, "header %r" % {k: out.get(k) for k in
                                                                                   ("variant", "mappings", "warnings", "notes")})
        need(out.get("generator", {}).get("files") == {r: hashlib.sha256(b).hexdigest() for r, b in files.items()},
             "generator files %r" % out.get("generator"))
        refusals = [("a rowid with no live row", files, [dict(findings[0], rowid=99)]),
                    ("an unknown method", files, [dict(findings[0], method="made-up")]),
                    ("two findings at one locator", files, [findings[0], dict(findings[1], rowid=13, blob_offset=4)])]
        # a hot journal left by a killed writer: the live view reads the pages it rewrote from the journal, so a live
        # cell lies in it, where the host states no residue (live-structure facts are in the db file or the WAL)
        jpath = os.path.join(work, "j.db")
        con = connect(jpath, page_size=1024)
        con.execute("create table d (id INTEGER PRIMARY KEY, block BLOB)")
        with batch(con):
            for i in range(1, 41):
                insert(con, "d", {"id": i, "block": bytes([i]) * 400})
        con.close()
        kill_child(jpath, ["pragma cache_size = 2", "pragma cache_spill = 2", "BEGIN",
                           "update d set block = zeroblob(400) where id % 2 = 0"])
        jfiles = {"db": read(jpath), "journal": read(jpath + "-journal")}
        jcells = live_cells(jfiles, "d")
        in_journal = sorted(r for r, c in jcells.items() if c["file"] == "journal")
        need(in_journal != [], "no live cell of the hot-journal store lies in the journal: %r" % sorted(
            {c["file"] for c in jcells.values()}))
        if in_journal:
            refusals.append(("a live cell in a hot journal", jfiles, [dict(findings[0], rowid=in_journal[0])]))
        for what, fs, fds in refusals:
            try:
                residue_expect("self-test", fs, ["fake"], fds, {}, [])
            except ValueError:
                continue
            except Exception as e:  # noqa: BLE001
                need(False, "%s raised %r, want ValueError" % (what, e))
                continue
            need(False, "%s was not refused" % what)
        p = write_residue_expect(work, "self-test", out)
        try:
            with open(p, encoding="utf-8") as f:
                need(json.load(f) == out, "the written oracle does not read back equal")
        except (OSError, TypeError, ValueError) as e:
            need(False, "write_residue_expect: %r" % e)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    return bad


def location_item(kind, lat, lon, accuracy=None, name=None, address=None):
    """One entry of message.locations (plan 6E): both coordinates as stored, or neither and coordinate_state: missing
    (none read), invalid (a value that is no finite number within +-90 / +-180), partial (one of the two)."""
    def fine(v, lim):
        return isinstance(v, (int, float)) and not isinstance(v, bool) and -lim <= v <= lim
    item = {"kind": kind}
    if lat is None and lon is None:
        item["coordinate_state"] = "missing"
    elif (lat is not None and not fine(lat, 90)) or (lon is not None and not fine(lon, 180)):
        item["coordinate_state"] = "invalid"
    elif lat is None or lon is None:
        item["coordinate_state"] = "partial"
    else:
        item["latitude"], item["longitude"] = lat, lon
    if accuracy is not None and accuracy >= 0:
        item["accuracy_m"] = accuracy
    if name:
        item["name"] = name
    if address:
        item["address"] = address
    return item


if __name__ == "__main__":
    if sys.argv[1:] != ["--self-test"]:
        sys.stderr.write("usage: telephony_common.py --self-test\n")
        sys.exit(2)
    failed = self_test()
    for f in failed:
        sys.stderr.write("self-test: FAIL %s\n" % f)
    print("self-test: %s" % ("ok" if not failed else "%d checks failed" % len(failed)))
    sys.exit(1 if failed else 0)
