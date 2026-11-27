"""Generator of the Telegram iOS (Postbox) fixtures (plan 4I6, Task 4).

    py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --out internal/parsers/iostelegram/testdata
    py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --check
    py -3 -I tools/fixtures/telegram_ios.py --headers internal/parsers/iostelegram/testdata/headers
    py -3 -I tools/fixtures/telegram_ios.py --check     # every variant and header generated twice, byte-compared

Needs Python 3 with its bundled sqlite3 (FTS5) only. Every value is written by telegram_postbox_encode.py from the
pinned facts in schemas/telegram-ios; every random byte comes from random.Random(4006). A WAL written by the engine
holds salts drawn from its PRNG, so each WAL is rewritten here with fixed salts and recomputed checksums: the
generator is byte-reproducible on one SQLite version (a fixture is regenerated together with its pin). The family
module writes <variant>.expect.json stubs through telephony_gen; the oracle of plan 4I6 Task 5 replaces them, and they
are not committed before then.

All data is fictional. Key material of K1-K8 is patterns ("TGIOS-KEYMATERIAL-<n>") and 32-byte 0xA5 runs that the
tests search for in every output.
"""
import argparse
import gzip
import json
import os
import random
import shutil
import sqlite3
import struct
import subprocess
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import telegram_postbox_encode as E  # noqa: E402
import telephony_common as C  # noqa: E402

FAMILY = "telegram-ios"
CLAIMED = ("t7",)  # ruling B5: Stage A claims t7 only; a recovered t2 row stays a generic db_row (the t2 mapping is not total)
D = 1700000000
SEED = 4006
PAGE = 4096
SALT1, SALT2 = 0x4D494E55, 0x54494F53  # the fixed WAL salts

# ---------------------------------------------------------------- peers and small spec helpers

SELF = E.peer(0, 1000001)


def uid(n):
    return E.peer(0, n)


GROUP, CHANNEL, COMMUNITY, SECRET, NOPEER = E.peer(1, 2000001), E.peer(2, 3000001), E.peer(2, 3000002), E.peer(3, 4000001), E.peer(2, 3000099)

A5 = "a5" * 32  # a 32-byte key, hex


def pat(n):
    return b"TGIOS-KEYMATERIAL-%d" % n


def keybytes(n):
    """A key-material bytes value as hex: the pattern, then a 32-byte 0xA5 run."""
    return (pat(n) + b"\xa5" * 32).hex()


def O(cls, *fields, codable=False):
    return {"cls": cls, "f": [list(f) for f in fields], "codable": codable}


def user(i, fn=None, ln=None, un=None, p=None, fl=0, extra=()):
    f = [("i", "i64", uid(i))]
    for k, v in (("fn", fn), ("ln", ln), ("un", un), ("p", p)):
        if v is not None:
            f.append((k, "str", v))
    f += list(extra)
    f.append(("fl", "i32", fl))
    return O("TelegramUser", *f)


def file_obj(mt, size, names=(), size64=True, resource=None, extra=()):
    f = [("mt", "str", mt), ("s64" if size64 else "s", "i64" if size64 else "i32", size),
         ("at", "objs", [O("TelegramMediaFileAttribute", ("t", "i32", 0), ("fn", "str", n)) for n in names])]
    if resource is not None:
        f.append(("r", "obj", resource))
    return O("TelegramMediaFile", *f, *extra)


def call(i, reason=None, duration=None, video=False):
    f = [("_rawValue", "i32", 14), ("i", "i64", i)]
    if reason is not None:
        f.append(("dr", "i32", reason))
    if duration is not None:
        f.append(("d", "i32", duration))
    if video:
        f.append(("vc", "i32", 1))
    return O("TelegramMediaAction", *f)


# K3/K5/K6/K7 key material, in the forms Task 1 pins (facts.tsv sealed.*)
def secret_resource(n):
    key = O("SecretFileEncryptionKey", ("k", "bytes", keybytes(n)), ("i", "bytes", (pat(n) + b"-IV" + b"\xa5" * 16).hex()))
    return O("SecretFileMediaResource", ("d", "i32", 2), ("n", "i64", 2048), ("k", "obj", key))


def cloud_resource():
    return O("CloudFileMediaResource", ("d", "i32", 2), ("a", "i64", struct.unpack("<q", b"TGIOS-K5")[0]),
             ("fr", "bytes", (pat(5) + b"\xa5" * 20).hex()))


SCENARIOS = {}
_counters = {}
_stable = [0]


def msg(name, peer, out=False, author=None, text="", ts=None, ns=0, flags=None, forward=None, attrs=(), media=(), refs=(),
        thread_id=None, custom_tags=None):
    """One t7 row, as a JSON-able literal. The id is per (peer, namespace) in definition order; the timestamp
    defaults to D + 100 + the row's ordinal."""
    _stable[0] += 1
    mid = _counters[(peer, ns)] = _counters.get((peer, ns), 0) + 1
    SCENARIOS[name] = {"table": "t7", "peer": peer, "ns": ns, "ts": D + 100 + _stable[0] if ts is None else ts, "id": mid,
                       "stable_id": _stable[0], "out": out, "flags": (0 if out else 4) if flags is None else flags,
                       "author": author, "text": text, "forward": forward, "attrs": list(attrs), "media": list(media),
                       "refs": [list(r) for r in refs], "thread_id": thread_id, "custom_tags": custom_tags}


def peer_row(name, table, key, spec):
    SCENARIOS[name] = {"table": table, "key": key, "value": {"root": spec}}


U2 = uid(2)
msg("M1", U2, out=True, text="Hello", ts=D + 1)
msg("M2", U2, author=U2, text="Hi back", ts=D + 2)
msg("M3", U2, text="Third message", ts=D + 3)
msg("M4", U2, author=uid(9), text="Fourth message", ts=D + 4)
msg("M5", GROUP, author=U2, text="Group message")
msg("M6", CHANNEL, author=CHANNEL, text="Channel post")
msg("M7", CHANNEL, text="Channel post without an author")
msg("M8", COMMUNITY, author=U2, text="Community message")
msg("M9", NOPEER, out=True, text="To a peer without a row")
msg("M10", SECRET, text="Secret message", media=[file_obj("application/octet-stream", 2048, resource=secret_resource(3), size64=False)])
msg("M11", U2, out=True, flags=2, text="Failed send")
msg("M12", U2, out=True, flags=33, text="Queued send")
msg("M13", U2, text="Forwarded", forward={"author": uid(4), "date": D - 100, "source_peer": CHANNEL,
                                           "source_message": [CHANNEL, 0, 77], "signature": "Editor", "psa": "fixture", "flags": 1})
msg("M14", U2, out=True, text="Reply, edited, autoremove", attrs=[
    O("ReplyMessageAttribute", ("p", "i64", U2), ("i", "i64", 0 | 1 << 32)),
    O("EditedMessageAttribute", ("d", "i32", D + 60), ("h", "i32", 0)),
    O("AutoremoveTimeoutMessageAttribute", ("t", "i32", 86400), ("c", "i32", D + 10))])
msg("M15", U2, text="Here is the file", media=[file_obj("application/pdf", 1048576, ["report.pdf"], resource=cloud_resource())])
msg("M16", U2, text="Two names", media=[file_obj("text/plain", 2048, ["a.txt", "b.txt"], size64=False)])
msg("M17", U2, text="Four attributes", attrs=[
    O(0x0badc0de, ("x", "i32", 1)), O("WasScheduledMessageAttribute"), O("TelegramMediaFile.VideoThumbnail", ("x", "i32", 2)),
    O("ViewCountMessageAttribute", ("c", "i32", 7), codable=True)])
msg("M18", GROUP, text="Service message", media=[O("TelegramMediaAction", ("_rawValue", "i32", 11))])
msg("M19", U2, text="Referenced media", refs=[(0, 555)])
msg("M20", U2, text="Old layout")
msg("M21", U2, text="Two custom tags", thread_id=7, custom_tags=[b"tag-one".hex(), b"tag-two".hex()])
msg("M22", U2, out=True, ns=3, text="Scheduled")
msg("M23", SELF, out=True, text="Note to self, out")
msg("M24", SELF, text="Note to self, in")
msg("C1", U2, media=[call(9001, reason=0)])
msg("C2", U2, media=[call(9002, reason=3)])
msg("C3", U2, out=True, media=[call(9003, reason=2, duration=65)])
msg("C4", U2, media=[call(9004)])
msg("C5", U2, out=True, media=[call(9005, reason=1, video=True)])
msg("C6", GROUP, media=[call(9006, reason=0)])

peer_row("U1", "t2", SELF, user(1000001, "Owner", p="15550000001", fl=0x155))
peer_row("U2", "t2", U2, user(1000002, "Alice", "Example", "alice_ex", "15550000002", fl=0x0AA, extra=[
    ("ah", "i64", struct.unpack("<q", b"TGIOS-AH")[0]),
    ("cd", "bytes", {"root": O("TelegramMediaFile", ("mt", "str", "image/png"), ("r", "obj", secret_resource(6)), codable=True)}),
    ("ci", "bytes", {"root": O("TelegramMediaImage", ("r", "obj", secret_resource(7)), codable=True)})]))
peer_row("U3", "t2", uid(3), user(1000003, "Bob"))
peer_row("U4", "t2", uid(4), user(1000004, "", "Solo"))
peer_row("U5", "t2", uid(5), user(1000005))
peer_row("U6", "t2", uid(6), user(1000006, "Botty", extra=[("bi", "obj", O("BotUserInfo", ("f", "i32", 0)))]))
peer_row("U9", "t2", uid(9), user(1000009, "Carol"))
peer_row("G1", "t2", GROUP, O("TelegramGroup", ("i", "i64", GROUP), ("t", "str", "Fixture group"), ("pc", "i32", 3), ("m", "i32", 0), ("d", "i32", D - 5000)))
peer_row("CH1", "t2", CHANNEL, O("TelegramChannel", ("i", "i64", CHANNEL), ("t", "str", "Fixture channel"), ("un", "str", "fixture_channel"),
                                  ("d", "i32", D - 4000), ("ps", "i32", 0), ("fl", "i32", 0)))
peer_row("CM1", "t2", COMMUNITY, O("TelegramCommunity", ("i", "i64", COMMUNITY), ("t", "str", "Fixture community"), ("d", "i32", D - 3000),
                                    ("ps", "i32", 0), ("fl", "i32", 0), ("cid", "bool", False)))
peer_row("S1", "t2", SECRET, O("TelegramSecretChat", ("i", "i64", SECRET), ("r", "i64", uid(3)),
                                ("h", "i64", struct.unpack("<q", b"TGIOS-K4")[0]), ("d", "i32", D - 2000), ("o", "i32", 0), ("s", "i32", 0), ("at", "i32", 0)))
SCENARIOS["T16"] = {"table": "t16", "peers": [uid(2), uid(4)]}
# key material outside t7 and t2 (design 12): K1 t1, K2 t13, K8 t0 key 2
SCENARIOS["K1"] = {"table": "t1", "rows": [[(b"TGIOS-KC-%d" % i).hex(), keybytes(1)] for i in (1, 2)]}
SCENARIOS["K2"] = {"table": "t13", "key": SECRET, "value": {"root": O("SecretChatState", ("rp", "i32", 1), ("k", "obj", O("SecretChatKeychain", (
    "ks", "objs", [O("SecretChatKey", ("k", "bytes", keybytes(2)), ("f", "i64", 1)), O("SecretChatKey", ("k", "bytes", keybytes(2)), ("f", "i64", 2))]))))}}
SCENARIOS["K8"] = {"table": "t0", "key": 2, "value": {"root": O("AuthorizedAccountState", ("a", "i64", 9876543210), ("k", "bytes", keybytes(8)))}}
SCENARIOS["K3"] = {"in": "M10", "form": "field-object SecretFileEncryptionKey"}
SCENARIOS["K4"] = {"in": "S1", "form": "TelegramSecretChat.h"}
SCENARIOS["K5"] = {"in": "M15", "form": "CloudFileMediaResource access hash a and file reference fr"}
SCENARIOS["K6"] = {"in": "U2", "form": "encode-codable Bytes cd: TelegramMediaFile roots a SecretFileEncryptionKey"}
SCENARIOS["K7"] = {"in": "U2", "form": "encode-codable Bytes ci: TelegramMediaImage roots a SecretFileEncryptionKey"}

MSG_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t7"]
PEER_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t2"]


def entry_of(r):
    return E.message_entry(
        r["stable_id"], flags=r["flags"], forward=_forward(r["forward"]), author=r["author"], text=r["text"],
        attributes=[E.root(a) for a in r["attrs"]], media=[E.root(m) for m in r["media"]], media_refs=[tuple(x) for x in r["refs"]],
        thread_id=r["thread_id"], custom_tags=None if r["custom_tags"] is None else [bytes.fromhex(t) for t in r["custom_tags"]])


def _forward(f):
    if f is None:
        return None
    g = dict(f)
    if "source_message" in g:
        g["source_message"] = tuple(g["source_message"])
    return g


def key_of(r):
    return E.message_key(r["peer"], r["ns"], r["ts"], r["id"])


def value_of(r):
    v = r["value"]
    return E.root(v["root"])


# ---------------------------------------------------------------- the store

def ddl_forms():
    with open(os.path.join(E.SCHEMAS, "facts.tsv"), encoding="utf-8") as f:
        rows = [line.rstrip("\n").split("\t") for line in f]
    return {r[0]: r[1] for r in rows[1:] if r[0].startswith("ddl.")}


DDL = ddl_forms()


def ddl(kind, tid):
    return DDL["ddl." + kind].replace("<id>", str(tid))


def base_store(rows=None, peers=None, version=25, t7="rowid"):
    """The rows every table holds. t7 is "rowid" (the pin), "compact" (WITHOUT ROWID) or None (no t7)."""
    rows = MSG_ROWS if rows is None else rows
    peers = PEER_ROWS if peers is None else peers
    return {
        "version": version, "t7": t7,
        "t0": [(2, value_of(SCENARIOS["K8"]))],
        "t1": [(bytes.fromhex(k), bytes.fromhex(v)) for k, v in SCENARIOS["K1"]["rows"]],
        "t2": [(SCENARIOS[n]["key"], value_of(SCENARIOS[n])) for n in peers],
        "t6": [(b"\x00\x00\x00%c" % i, b"TGIOS-FILLER-t6-%d" % i) for i in (1, 2, 3)],
        "t7r": [(key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in rows],
        "t13": [(SCENARIOS["K2"]["key"], value_of(SCENARIOS["K2"]))],
        "t14": [(b"\x00\x00\x00%c" % i, b"TGIOS-FILLER-t14-%d" % i) for i in (1, 2)],
        "t16": [(E.peer_key8(p), b"") for p in SCENARIOS["T16"]["peers"]],
        "ft41": [("c1", "i1", "fixture search text", "tag")],
    }


def hexlit(b):
    return "x'%s'" % b.hex()


def create_db(path, st):
    con = sqlite3.connect(path, isolation_level=None)
    con.execute("pragma page_size = 4096")
    con.execute("pragma journal_mode = wal")
    con.execute("pragma synchronous = normal")
    con.execute("pragma temp_store = memory")
    con.execute("begin")
    con.execute(ddl("int64", 0))
    con.execute(ddl("binary", 1))
    con.execute(ddl("int64", 2))
    con.execute(ddl("binary", 6))
    if st["t7"] == "rowid":
        con.execute(ddl("binary", 7))
    elif st["t7"] == "compact":
        con.execute(ddl("binary.compact", 7))
    con.execute(ddl("int64", 13))
    con.execute(ddl("binary", 14))
    con.execute(ddl("binary.compact", 16))
    con.execute(ddl("fts", 41))
    if st["version"] is not None:
        con.execute("insert into t0(key, value) values (1, ?)", (struct.pack("<i", st["version"]),))
    for tab, key in (("t0", "t0"), ("t1", "t1"), ("t2", "t2"), ("t6", "t6"), ("t13", "t13"), ("t14", "t14"), ("t16", "t16")):
        for k, v in st[key]:
            con.execute("insert into %s(key, value) values (?, ?)" % tab, (k, v))
    if st["t7"]:
        for k, v in st["t7r"]:
            con.execute("insert into t7(key, value) values (?, ?)", (k, v))
    for row in st["ft41"]:
        con.execute("insert into ft41(collectionId, itemId, contents, tags) values (?, ?, ?, ?)", row)
    con.execute("commit")
    con.execute("pragma wal_checkpoint(truncate)")
    con.close()


# ---------------------------------------------------------------- WALs

CHILD = r'''
import json, os, sqlite3, sys
con = sqlite3.connect(sys.argv[1], isolation_level=None)
for q in json.load(open(sys.argv[2], encoding="utf-8")):
    con.execute(q)
os._exit(0)
'''


def wal_child(path, work, statements):
    """Runs the statements in a child that dies with os._exit (no close, no checkpoint): its WAL is what a killed
    writer leaves. Each statement outside BEGIN..COMMIT is one committed frame set."""
    sfile = os.path.join(work, "stmts.json")
    with open(sfile, "w", encoding="utf-8") as f:
        json.dump(["pragma wal_autocheckpoint = 0", "pragma secure_delete = off"] + statements, f)
    subprocess.run([sys.executable, "-c", CHILD, path, sfile], check=True)


def wal_sum(data, s1, s2, big):
    words = struct.unpack((">" if big else "<") + "%dI" % (len(data) // 4), data)
    for i in range(0, len(words), 2):
        s1 = (s1 + words[i] + s2) & 0xFFFFFFFF
        s2 = (s2 + words[i + 1] + s1) & 0xFFFFFFFF
    return s1, s2


def wal_write(page_size, frames, magic=0x377F0682):
    """A WAL from frames [(page number, page bytes, db size after commit or 0)] with the fixed salts."""
    big = bool(magic & 1)
    head = struct.pack(">IIIIII", magic, 3007000, page_size, 0, SALT1, SALT2)
    s1, s2 = wal_sum(head, 0, 0, big)
    out = bytearray(head + struct.pack(">II", s1, s2))
    for pgno, page, size in frames:
        fh = struct.pack(">IIII", pgno, size, SALT1, SALT2)
        s1, s2 = wal_sum(fh[:8], s1, s2, big)
        s1, s2 = wal_sum(page, s1, s2, big)
        out += fh + struct.pack(">II", s1, s2) + page
    return bytes(out)


def wal_normalize(wal):
    """The engine's WAL with its salts replaced by the fixed ones and every checksum recomputed. The checksum
    routine is verified first against the engine's own values on the file it wrote."""
    magic, _, page_size = struct.unpack_from(">III", wal, 0)
    big = bool(magic & 1)
    s1, s2 = wal_sum(wal[:24], 0, 0, big)
    if (s1, s2) != struct.unpack_from(">II", wal, 24):
        raise SystemExit("the WAL header checksum is not the one the engine wrote")
    frames, off, slot = [], 32, 24 + page_size
    while off + slot <= len(wal):
        fh = wal[off:off + 24]
        pgno, size = struct.unpack_from(">II", fh, 0)
        page = wal[off + 24:off + slot]
        t1, t2 = wal_sum(fh[:8], s1, s2, big)
        t1, t2 = wal_sum(page, t1, t2, big)
        if (t1, t2) != struct.unpack_from(">II", fh, 16):
            raise SystemExit("a WAL frame checksum is not the one the engine wrote")
        s1, s2 = t1, t2
        frames.append((pgno, page, size))
        off += slot
    if off != len(wal):
        raise SystemExit("the WAL has a torn tail")
    return wal_write(page_size, frames, magic)


def read(path):
    with open(path, "rb") as f:
        return f.read()


def with_wal(work, st, statements, name="store.db"):
    path = os.path.join(work, name)
    create_db(path, st)
    wal_child(path, work, statements)
    files = {"db": read(path), "wal": wal_normalize(read(path + "-wal"))}
    return files


def ins(table, k, v):
    return "insert into %s(key, value) values (%s, %s)" % (table, hexlit(k), hexlit(v))


def exp_of(name):
    return C.expect_header(FAMILY, name, "facts.tsv ddl.*")


# ---------------------------------------------------------------- variants

def variant_main(work):
    """Every row of the scenario; the last four t7 rows (M22-M24 and C6) are in the WAL, so the store is main + -wal."""
    late = ["M22", "M23", "M24", "C6"]
    st = base_store([n for n in MSG_ROWS if n not in late])
    stmts = [ins("t7", key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in late]
    return with_wal(work, st, stmts), exp_of("tgios-main")


def variant_deleted(work):
    """The main rows, with M1 and U9 added/removed through committed WAL frame sets: M1's older image in the first
    frame set and its edit in the second; M2 and M5 deleted in the third, M3 in a later fourth; U9 deleted from t2."""
    st = base_store([n for n in MSG_ROWS if n != "M1"])
    m1 = SCENARIOS["M1"]
    older = entry_of(m1)[0]
    edited = entry_of(dict(m1, text="Hello (edited)", stable_id=m1["stable_id"]))[0]
    k1 = key_of(m1)
    stmts = [ins("t7", k1, older),
             "update t7 set value = %s where key = %s" % (hexlit(edited), hexlit(k1)),
             "delete from t7 where key in (%s, %s)" % (hexlit(key_of(SCENARIOS["M2"])), hexlit(key_of(SCENARIOS["M5"]))),
             "delete from t7 where key = %s" % hexlit(key_of(SCENARIOS["M3"])),
             "delete from t2 where key = %d" % SCENARIOS["U9"]["key"]]
    return with_wal(work, st, stmts), exp_of("tgios-deleted")


def _deleted_in_wal(work, version, name):
    st = base_store([], [n for n in PEER_ROWS], version=version)
    rows = ["M1", "M2", "M3"]
    stmts = ["begin"] + [ins("t7", key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in rows] + ["commit"]
    stmts += ["delete from t7 where key = %s" % hexlit(key_of(SCENARIOS[n])) for n in rows]
    return with_wal(work, st, stmts), exp_of(name)


def variant_v24(work):
    return _deleted_in_wal(work, 24, "tgios-v24")


def variant_noversion(work):
    return _deleted_in_wal(work, None, "tgios-noversion")


def single(work, st, name):
    path = os.path.join(work, "store.db")
    create_db(path, st)
    return {"db": read(path)}, exp_of(name)


def variant_nosig(work):
    return single(work, base_store(t7=None), "tgios-nosig")


def variant_sigmismatch(work):
    return single(work, base_store(t7="compact"), "tgios-sigmismatch")


def variant_walonly(work):
    path = os.path.join(work, "store.db")
    create_db(path, base_store())
    db = read(path)
    pages = [db[i:i + PAGE] for i in range(0, len(db), PAGE)]
    frames = [(n + 1, p, len(pages) if n == len(pages) - 1 else 0) for n, p in enumerate(pages)]
    return {"db": b"", "wal": wal_write(PAGE, frames)}, exp_of("tgios-walonly")


# the hostile rows (X1-X15, X100 and its cuts X101...); each is a row of SCENARIOS with its key and value literally

def _simple(**kw):
    return E.message_entry(1, text="x", **kw)


def _attr_raw(body, cls="ReplyMessageAttribute"):
    return E.field_head("_", E.T_OBJ) + E.u32(E.class_hash(cls)) + E.i32(len(body)) + body


def _nest(depth):
    if depth == 1:
        return O("ReplyMessageAttribute", ("x", "i32", 1))
    return O("ReplyMessageAttribute", ("n", "obj", _nest(depth - 1)))


def hostile_rows():
    """[(name, table, key, value)] in definition order."""
    rows, n = [], [0]

    def t7(name, value, ts=None, key=None):
        n[0] += 1
        rows.append((name, "t7", key if key is not None else E.message_key(U2, 0, D + n[0] if ts is None else ts, n[0]), value))

    t7("X1", E.message_entry(1, text="x", etype=1)[0])
    t7("X2", _simple(attributes=[_attr_raw(bytes([1]) + b"x" + bytes([0xFF]) + b"\0\0\0\0")])[0])
    t7("X3", _simple(attributes=[_attr_raw(b"\x80" + b"k" * 128 + b"\x00" + E.i32(7))])[0])
    t7("X4", _simple(attributes=[_attr_raw(E.field_head("s", E.T_STR) + E.i32(-1))])[0])
    full, offs = _simple(attributes=[E.root(O("ReplyMessageAttribute", ("x", "i32", 1)))])
    start = [s for nm, s, _ in offs if nm == "attributes"][0]
    t7("X5", full[:start] + E.i32(0x7FFFFFFF) + full[start + 4:])
    t7("X6", _simple(attributes=[E.root(O("ReplyMessageAttribute", ("x", "i32", i))) for i in range(65)])[0])
    t7("X7", _simple(attributes=[E.root(_nest(33))])[0])
    t7("X8", _simple()[0], key=E.message_key(U2, 0, D + 8, 8)[:19])
    t7("X9", _simple()[0], key=struct.pack(">qiii", 7 << 32, 0, D + 9, 9))  # non-canonical: splits to ns 7 id 0, packs as .max
    t7("X10", _simple()[0], key=E.message_key(E.peer(7, 0), 0, D + 10, 10))
    for name, fns in (("X11", ["Dup", "Dup"]), ("X12", ["Dup", "Other"])):
        i = 1000000 + int(name[1:])
        spec = O("TelegramUser", ("i", "i64", uid(i)), *[("fn", "str", v) for v in fns])
        rows.append((name, "t2", uid(i), E.root(spec)))
    rows.append(("X13", "t2", uid(1000013), E.root(O("TelegramUser", ("i", "i64", uid(1000013)), ("fn", "str", "Trail"))) + b"\x00trail"))
    t7("X14", _simple()[0], key=E.message_key(U2, 0, 0, 14))
    t7("X15", _simple()[0], key=E.message_key(U2, 0, -1, 15))
    t7("X16", _simple()[0], key=struct.pack(">qiii", (0x7FFFFFFF << 32) | 9, 0, D + 16, 16))  # canonical ns 7, id 0x0fffffff00000009
    full, offs = entry_of(SCENARIOS["M13"])
    t7("X100", full, ts=D + 100, key=E.message_key(U2, 0, D + 100, 100))
    cuts = E.truncation_points(offs)
    for i, c in enumerate(cuts):
        rows.append(("X%d" % (101 + i), "t7", E.message_key(U2, 0, D + 101 + i, 101 + i), full[:c]))
    if len(cuts) != len(offs) + sum(1 for _, s, e in offs if e - s >= 2):
        raise SystemExit("the X101... cuts do not match the entry's field boundaries")
    return rows


HOSTILE_CUTS = len(E.truncation_points(entry_of(SCENARIOS["M13"])[1]))


def variant_hostile(work):
    rows = hostile_rows()
    st = base_store([], [])
    st["t7r"] = [(k, v) for _, t, k, v in rows if t == "t7"]
    st["t2"] = [(k, v) for _, t, k, v in rows if t == "t2"]
    return single(work, st, "tgios-hostile")


for _name, _t, _k, _v in hostile_rows():  # the hostile rows as literals (their bytes, hex)
    SCENARIOS[_name] = {"table": _t, "key": _k.hex() if _t == "t7" else _k, "value_hex": _v.hex()}


VARIANTS = {"tgios-main": variant_main, "tgios-deleted": variant_deleted, "tgios-v24": variant_v24,
            "tgios-noversion": variant_noversion, "tgios-nosig": variant_nosig, "tgios-sigmismatch": variant_sigmismatch,
            "tgios-walonly": variant_walonly, "tgios-hostile": variant_hostile}

# ---------------------------------------------------------------- header fixtures (design 5; synthetic only)

MAGIC = b"SQLite format 3\x00"


def small_db(work):
    path = os.path.join(work, "header.db")
    for suffix in ("", "-wal", "-shm"):
        if os.path.exists(path + suffix):
            os.remove(path + suffix)
    st = base_store([], [n for n in PEER_ROWS if n in ("U1", "U2", "G1")])
    create_db(path, st)
    data = read(path)
    if len(data) % PAGE or len(data) < 2 * PAGE:
        raise SystemExit("the header source is not whole pages")
    return data


def cipher_like(plain, rng, pages=5, reserve=80, byte100=None):
    """Bytes 0-31 of a plaintext store, byte 20 = reserve, the rest random, pages * 4096 bytes long."""
    while True:
        b = bytearray(rng.randbytes(pages * PAGE))
        b[:32] = plain[:32]
        b[20] = reserve
        if byte100 is not None:
            b[100] = byte100
        if b[100] not in (0x02, 0x05, 0x0A, 0x0D) or byte100 is not None:
            if any(b[72:92]):
                return bytes(b)


def headers(work):
    rng = random.Random(SEED)
    plain = small_db(work)
    out = {"plaintext": plain, "cipher": cipher_like(plain, rng)}
    out["cipher-pagetype"] = cipher_like(plain, rng, byte100=0x0D)
    out["cipher-odd-size"] = cipher_like(plain, rng)[:-77]
    out["cipher-reserve-12"] = cipher_like(plain, rng, reserve=12)
    b = bytearray(plain)
    b[16:18] = struct.pack(">H", 3000)  # not a power of two (H2)
    out["bad-pagesize"] = bytes(b)
    b = bytearray(plain)
    b[21] = 63  # (H3)
    out["bad-fractions"] = bytes(b)
    b = bytearray(rng.randbytes(4 * PAGE))
    b[:32] = plain[:32]
    b[16:18] = struct.pack(">H", 512)
    b[20] = 64  # a reserve past page size - 480 = 32 (P5 fails)
    b[44:48] = struct.pack(">I", 4)
    b[56:60] = struct.pack(">I", 1)
    b[72:92] = bytes(20)
    b[100] = 0x0D
    out["mixed-high-entropy"] = bytes(b)
    while True:
        r = rng.randbytes(4 * PAGE)
        if r[:16] != MAGIC:
            break
    out["random"] = r
    text = b"Telegram Postbox fixture text, not a database. " * 200
    out["text"] = text[:6000]
    out["short"] = plain[:100]
    return out


def write_gz(path, data):
    with open(path, "wb") as raw:
        with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0, compresslevel=9) as z:
            z.write(data)


def write_headers(out):
    os.makedirs(out, exist_ok=True)
    work = tempfile.mkdtemp(prefix="telegram-ios-hdr-")
    try:
        files = headers(work)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    for name, data in files.items():
        write_gz(os.path.join(out, name + ".bin.gz"), data)
        print("wrote", name, len(data), "bytes")
    return files


HEADERS = ("plaintext", "cipher", "cipher-pagetype", "cipher-odd-size", "cipher-reserve-12", "bad-pagesize", "bad-fractions",
           "mixed-high-entropy", "random", "text", "short")


def check():
    """Generates every variant and header twice and compares the bytes; also the type-hash self-check."""
    E.check_table_hashes()
    for name, fn in VARIANTS.items():
        runs = []
        for _ in range(2):
            work = tempfile.mkdtemp(prefix="telegram-ios-check-")
            try:
                files, _ = fn(work)
            finally:
                shutil.rmtree(work, ignore_errors=True)
            runs.append(files)
        if runs[0] != runs[1]:
            raise SystemExit("%s is not deterministic" % name)
        print("deterministic", name, {k: len(v) for k, v in runs[0].items()})
    work = tempfile.mkdtemp(prefix="telegram-ios-check-")
    try:
        h1 = headers(work)
        h2 = headers(work)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    if h1 != h2 or tuple(h1) != HEADERS:
        raise SystemExit("the header fixtures are not deterministic")
    print("deterministic headers", sorted(h1))


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("--headers", help="write testdata/headers/<name>.bin.gz into this directory")
    ap.add_argument("--check", action="store_true")
    a = ap.parse_args(argv)
    if a.headers:
        write_headers(a.headers)
    if a.check:
        check()
    if not (a.headers or a.check):
        ap.error("--headers <dir> or --check")


if __name__ == "__main__":
    main(sys.argv[1:])
