"""Independent Postbox oracle for the Telegram iOS fixtures of plan 4I6 (Task 5; design 4.4-4.7, 5, 10, 15).

    py -3 -I tools/fixtures/telegram_postbox_oracle.py --self-test      prints "ok"

A second reader of the app's Postbox store, written from the design (4.4 keys and PeerId, 4.5 PostboxEncoder values,
4.6 type hashes, 4.7 the message entry, 5 the header gate) and the pinned rows of schemas/telegram-ios (typehashes.tsv,
facts.tsv), read here as data. It imports only standard modules and nothing of the fixture encoder, the generator, the
shared telephony helpers or the Go decoder (TestPostboxOracleIsIndependent): the generator hands it the committed
bytes and it states what the parser must make of them. Its only shared input with the encoder is the facts.

What it computes:
  gate(image, size, hint)  the 5 verdict of a page-1 image: plaintext | encrypted | encrypted-hint | not-sqlite |
                           undecided, the failed rules (listed for undecided only) and byte 20 (only when the rules ran).
                           The entropy hint of not-sqlite is the caller's (ruling F13: sqlitefile.Sniff reads at most
                           4096 bytes and calls a file that is not SQLite and holds at least 512 of them encrypted-looking
                           at 7.2 bits per byte or more, without a known container magic); this module only checks the
                           hint against its own entropy estimate.
  live_image(db, wal)      the database the live view reads: the main file with the WAL's committed frames applied.
  expect(...)              the records, notes and warnings of a variant (the parsertest.Expect shape).
  recovered(...)           the typed-pass record of one recovered t7 row (env None: no join; B5, P10).

Reading rules (design 7 restated; the error kinds map to the item and entry states of the plan's vocabulary):
  truncated        fewer bytes than a value, a length, a count or a declared length needs (4I4 T7)
  malformed        a key length byte of 0x80 or more, a type byte above 13, a negative length or count, a root that is
                   not the field "_" of type Object
  cap              a count above 100,000 or whose elements at their minimum size cannot fit in what remains (checked
                   before the first element), an object nested deeper than 32 (the root object is depth 1), more than
                   4,096 fields in one object, more than 1,000,000 fields and elements in one value, a value over 16 MiB
  unknown-entry-type  a message entry whose type byte is not 0
A sealed class (status sealed in typehashes.tsv) is checked for its declared length only and never walked.

Raw shapes the oracle states (the contract Tasks 7-10 implement; the vocabularies are the plan's):
  message raw: account (live only); the key parts peer_packed, namespace, timestamp, id, namespace_label (facts
    namespace.message.<n>), time_basis "scheduled" (namespace 3-4), peer {namespace, id} (a canonical peer that is not
    .max) or peer_state (max | non-canonical); a canonical peer of a namespace above 3 has no address form (design
    10.2): peer_namespace_label from facts namespace.peer.<n> when facts name it (7: empty, with raw.peer kept), else
    peer_state unknown-namespace (4-6, ruling T5p); timestamp_status (sentinel 0/-1, invalid outside 1970-2100); key_state "malformed" instead of all of them for a
    key that is not 20 bytes; entry_len, entry_sha256, entry_state, and beside any state but decoded and partial
    entry_stop_field (the field that stopped the read) and entry_stop_offset (the offset where that field begins);
    every entry field read whole: stable_id, stable_version, data_flags, the data-flag fields present, flags and
    flag_labels (comma-joined, bit order), tags, forward {author, date, date_unit, source, source_message {peer,
    namespace, id}, author_signature, psa_type, flags} with peers as addresses, author (the packed id as stored);
    peer_class (user | group | channel | community | secret: the Postbox class of the dialog's peer, from its decoded
    t2 row's class only when it fits the namespace, never from the namespace; else peer_class_state no-peer-row |
    unknown-class | class-mismatch | undecided | not-joined-recovered, ruling T8d; distinct from the address class: a
    secret dialog's address is its counterparty user); a namespace-2 peer named by a forward, a reply or the author
    whose class the join cannot give states <p>_class_state beside its channel: address (T8b), and an author without an
    address author_peer_state or author_peer_namespace_label (T8e);
    attributes and media: top-level lists of {index, class (only when named), hash "0x%08x", state} (64 at most, with
    <list>_total always and <list>_truncated when cut), a media item adding mime, size, name of a file and action of a
    TelegramMediaAction; attachments_total (the attachments in all, whenever there is one) and attachments_truncated
    when more than 64 (the payload lists the first 64); reply_to {peer, namespace, id}; edit_date, edit_hidden;
    autoremove {timeout, timeout_unit, countdown, countdown_unit}; media_refs [{namespace, id}] with media_ref_state not-resolved; custom_tag_count; and the
    join states of the plan (thread_title_state, counterparty_state, peer_class_state, sender_state, sender_basis,
    author_conflict, secret_chat, file_name_state).
  call raw: the message raw without the participant and thread states, then call_id, reason, video, label_reason |
    reason_state, duration, duration_unit (only when unestablished), time_end_basis, address_state; a call key the view
    cannot give (i, dr, d, vc: conflict, type-mismatch, undecided) states call_id_state, reason_state, duration_state or
    video_state (kind unknown) and no value (ruling T9d); a negative duration states duration_state negative, a positive
    one without a start time duration_state no-start-time (the 4I4 states). A TelegramMediaAction item that is not
    decoded, or whose _rawValue the view cannot give, leaves the row's phone-call question undecided: when no decoded
    action answers it, the message's kind is unknown.
  contact raw: account (live only), contact_row | contact_row_state, display_name_source, flags and flag_labels
    (facts user.flag.<bit>), bot, access_hash_present (bi or ah of type Nil is not present and states nothing, ruling
    T9c), key_state (class-mismatch | non-canonical | max: the key is not a canonical key of the namespace facts name
    cloud-user, so the contact has no source_id and no user: im, ruling T9b; such a contact that names no one is no
    record, a row warning), value_flags (trailing-bytes on the root, and duplicate-key when a mapped key holds several
    copies: the keys the parser does not map are never looked at, ruling T9e), value_state when the root
    did not read whole, and <field>_state beside given_name, family_name, phone, username, flags, bot, access_hash:
    conflict (copies differ, in a root whose read stopped too when they are among the fields read whole, with
    duplicate-key, ruling T9g) | type-mismatch (present with another wire type) | undecided (the root's read stopped:
    every other key is undecided, ruling T2c1) | too-long (phone, username). A contact with any such state is never warned
    as having no name, phone or username.
  A raw time value that is not mapped into a record time states its unit (<key>_unit); a mapped one does not.
  t16 keys that are not 8-byte BLOBs name no peer and are counted in the last warning
    (telegram-ios-contact-key-malformed).
  Record order: the t7 records by rowid, then the t2 contacts by key (the mapping order of the parser). Warnings: the
  per-row t2 warnings in that order, then the reader's warning for each virtual table of the schema (its definition is
  not parsed: schema-sql-unparsed), then the summaries: the no-name users past the first 1,000, the entries, the
  objects, the peers and the malformed t16 keys.
"""
import argparse
import hashlib
import json
import math
import os
import sqlite3
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
SCHEMAS = os.path.join(HERE, "schemas", "telegram-ios")
PIN = "24638bc"

MAX_VALUE = 16 << 20
MAX_DEPTH = 32
MAX_ELEMENTS = 100000
MAX_FIELDS = 4096
MAX_STEPS = 1000000
MAX_ITEMS = 64  # raw.attributes and raw.media
MAX_BODY = 256 << 10
MAX_NAME = 1 << 10
MAX_ID = 1 << 10
MAX_USER_WARNINGS = 1000
MAX_NOTE = 512

TYPE_NAMES = ("int32", "int64", "bool", "double", "string", "object", "int32array", "int64array", "objectarray",
              "objectdict", "bytes", "nil", "stringarray", "bytesarray")
T_I32, T_I64, T_BOOL, T_DOUBLE, T_STR, T_OBJ, T_I32A, T_I64A, T_OBJS, T_OBJD, T_BYTES, T_NIL, T_STRA, T_BYTESA = range(14)
FIXED = {T_I32: 4, T_I64: 8, T_DOUBLE: 8, T_BOOL: 1, T_NIL: 0}
MIN_ELEMENT = {T_I32A: 4, T_I64A: 8, T_OBJS: 8, T_OBJD: 16, T_STRA: 4, T_BYTESA: 4}
KIND_STATE = {"truncated": "truncated", "bad-key-length": "malformed", "bad-type": "malformed",
              "negative-length": "malformed", "root": "malformed", "count": "cap", "depth": "cap", "steps": "cap",
              "too-large": "cap", "entry-type": "unknown-entry-type"}
# the last three state a t7 value cell that holds no BLOB (ruling T7a)
ENTRY_STATES = ("decoded", "partial", "truncated", "malformed", "unknown-entry-type", "cap", "budget", "null",
                "type-mismatch", "undecided")
ITEM_STATES = ("decoded", "unknown-class", "ambiguous", "sealed", "malformed", "truncated", "cap", "budget")
FLAG_NAMES = (("trailing-bytes", "trailing"), ("duplicate-key", "dup"), ("bool-nonbinary", "bool"), ("empty-key", "empty"))
ENTRY_FIELDS = ("type", "stable_id", "stable_version", "data_flags", "globally_unique_id", "global_tags", "grouping_key",
                "group_stable_id", "local_tags", "thread_id", "flags", "tags", "forward", "author", "text", "attributes",
                "media", "media_refs", "custom_tags")
DATA_FLAG_FIELDS = (("globally_unique_id", "q"), ("global_tags", "I"), ("grouping_key", "q"), ("group_stable_id", "I"),
                    ("local_tags", "I"), ("thread_id", "q"))
# MessageFlags (design 4.7, PB/Message.swift:487-497): bit value -> label, in bit order
MESSAGE_FLAGS = ((1, "unsent"), (2, "failed"), (4, "incoming"), (16, "top_indexable"), (32, "sending"),
                 (64, "can_be_grouped_into_feed"), (128, "was_scheduled"), (256, "counted_as_incoming"),
                 (512, "copy_protected"), (1024, "is_forum_topic"), (2048, "reactions_are_possible"))
FWD_SOURCE_PEER, FWD_SOURCE_MESSAGE, FWD_SIGNATURE, FWD_PSA, FWD_FLAGS = 2, 4, 8, 16, 32
WAL_MAGIC = (0x377F0682, 0x377F0683)
DB_MAGIC = b"SQLite format 3\x00"
READ_TABLES = ("t0", "t2", "t7", "t16", "t4", "t6", "t14", "ft41")
COUNTED_TABLES = ("t2", "t7", "t16", "t6", "t4", "t14")
# a recovered row joins nothing (P10)
NOT_JOINED = "not-joined-recovered"


# ---------------------------------------------------------------- the facts


def _tsv(name):
    with open(os.path.join(SCHEMAS, name), encoding="utf-8") as f:
        rows = [line.rstrip("\n").split("\t") for line in f if line.strip()]
    return rows[0], rows[1:]


def _load_types():
    """hash -> (class, rendering, status); two classes of one hash are both ambiguous (design 8)."""
    _, rows = _tsv("typehashes.tsv")
    out = {}
    for r in rows:
        h = int(r[1], 16)
        if h in out:
            out[h] = (None, "top-level", "ambiguous")
        else:
            out[h] = (r[0], r[2], r[3])
    return out


def _load_facts():
    """key -> value of the facts.tsv rows at the pin."""
    _, rows = _tsv("facts.tsv")
    return {r[0]: r[1] for r in rows if r[2] == PIN}


TYPES = _load_types()
FACTS = _load_facts()
HASH_OF = {v[0]: h for h, v in TYPES.items() if v[0]}


def fact(key):
    if key not in FACTS:
        raise SystemExit("facts.tsv has no row %s at %s" % (key, PIN))
    return FACTS[key]


def sealed(h):
    return TYPES.get(h, (None, "", ""))[2] == "sealed"


def class_of(h):
    """(class or None, item state) of a root hash: named only by a declared or historical top-level row."""
    cls, rendering, status = TYPES.get(h, (None, "", "absent"))
    if status == "sealed":
        return None, "sealed"
    if status == "ambiguous":
        return None, "ambiguous"
    if status in ("declared", "historical") and rendering == "top-level":
        return cls, "decoded"
    return None, "unknown-class"


def unit(name):
    u = fact("unit." + name)
    if u not in ("seconds", "unestablished"):
        raise SystemExit("facts.tsv unit.%s is %r" % (name, u))
    return u


# ---------------------------------------------------------------- MurmurHash3 x86-32 (design 4.6), for the self-test


def type_hash(name):
    data, c1, c2, m = name.encode("utf-8"), 0xCC9E2D51, 0x1B873593, 0xFFFFFFFF
    h, n = 0xF7CA7FD2, len(data) // 4 * 4
    for i in range(0, n, 4):
        k = struct.unpack_from("<I", data, i)[0] * c1 & m
        k = ((k << 15) | (k >> 17)) & m
        h ^= k * c2 & m
        h = ((h << 13) | (h >> 19)) & m
        h = (h * 5 + 0xE6546B64) & m
    k = 0
    for j, c in enumerate(data[n:]):
        k |= c << (8 * j)
    if len(data) > n:
        k = k * c1 & m
        k = ((k << 15) | (k >> 17)) & m
        h ^= k * c2 & m
    h ^= len(data)
    for s, mul in ((16, 0x85EBCA6B), (13, 0xC2B2AE35)):
        h ^= h >> s
        h = h * mul & m
    return h ^ (h >> 16)


# ---------------------------------------------------------------- values (design 4.5)


class Stop(Exception):
    def __init__(self, kind, offset):
        super().__init__(kind)
        self.kind, self.offset = kind, offset


class Obj:
    """One object: its hash, declared length, fields [(key bytes, type, value, encoded bytes)] and flags."""

    def __init__(self, h, length):
        self.hash, self.len, self.sealed, self.fields, self.flags = h, length, False, [], set()
        self.stopped = False  # the read stopped inside this object: fields holds those read whole before the stop

    def find(self, key):
        """("absent",) | ("ok", type, value) | ("conflict",) | ("undecided",): duplicates count only when every copy is
        byte-equal. Two copies that differ are a conflict wherever they lie, so in a stopped object too, among the
        fields read whole before the stop (a copy past the stop cannot make them agree). Otherwise every key of a
        stopped object is undecided: one not among the fields read may lie past the stop, and one among them may have
        a differing copy past it (ledger ruling T2c1: uniqueness undecided, no value)."""
        if self.sealed:  # a sealed object is never walked: every key is undecided (plan P5)
            return ("undecided",)
        hits = [(t, v, enc) for k, t, v, enc in self.fields if k == key.encode("utf-8")]
        if any((t, enc) != (hits[0][0], hits[0][2]) for t, _, enc in hits):
            return ("conflict",)
        if self.stopped:
            return ("undecided",)
        if not hits:
            return ("absent",)
        return ("ok", hits[0][0], hits[0][1])


class Reader:
    def __init__(self, b):
        self.b, self.steps, self.root = b, 0, None

    def need(self, at, n, end):
        if at < 0 or at + n > end:
            raise Stop("truncated", at)

    def step(self, at):
        self.steps += 1
        if self.steps > MAX_STEPS:
            raise Stop("steps", at)

    def i32(self, at, end):
        self.need(at, 4, end)
        return struct.unpack_from("<i", self.b, at)[0]

    def obj(self, at, end, depth):
        """An object (hash, length, body) at at; returns (Obj, next offset)."""
        self.need(at, 8, end)
        h, ln = struct.unpack_from("<Ii", self.b, at)
        o = Obj(h, ln)
        if depth == 1:
            self.root = o
        if ln < 0:
            raise Stop("negative-length", at + 4)
        if at + 8 + ln > end:
            raise Stop("truncated", at + 4)
        if sealed(h):
            o.sealed = True
            return o, at + 8 + ln
        if depth > MAX_DEPTH:
            raise Stop("depth", at)
        self.body(o, at + 8, at + 8 + ln, depth)
        return o, at + 8 + ln

    def body(self, o, at, end, depth):
        n = 0
        while at < end:
            n += 1
            if n > MAX_FIELDS:
                raise Stop("count", at)
            self.step(at)
            kl = self.b[at]
            if kl >= 0x80:
                raise Stop("bad-key-length", at)
            self.need(at + 1, kl + 1, end)
            key = bytes(self.b[at + 1:at + 1 + kl])
            t = self.b[at + 1 + kl]
            if t > 13:
                raise Stop("bad-type", at + 1 + kl)
            if kl == 0:
                o.flags.add("empty-key")
            start = at + 2 + kl
            v, nxt = self.value(o, t, start, end, depth)
            if any(k == key for k, _, _, _ in o.fields):
                o.flags.add("duplicate-key")
            o.fields.append((key, t, v, bytes(self.b[start:nxt])))
            at = nxt

    def value(self, o, t, at, end, depth):
        b = self.b
        if t in FIXED:
            self.need(at, FIXED[t], end)
            if t == T_I32:
                return struct.unpack_from("<i", b, at)[0], at + 4
            if t == T_I64:
                return struct.unpack_from("<q", b, at)[0], at + 8
            if t == T_DOUBLE:
                return struct.unpack_from("<d", b, at)[0], at + 8
            if t == T_BOOL:
                if b[at] not in (0, 1):
                    o.flags.add("bool-nonbinary")
                return b[at], at + 1
            return None, at
        if t in (T_STR, T_BYTES):
            ln = self.i32(at, end)
            if ln < 0:
                raise Stop("negative-length", at)
            self.need(at + 4, ln, end)
            return bytes(b[at + 4:at + 4 + ln]), at + 4 + ln
        if t == T_OBJ:
            return self.obj(at, end, depth + 1)
        n = self.i32(at, end)
        if n < 0:
            raise Stop("negative-length", at)
        if n > MAX_ELEMENTS or n * MIN_ELEMENT[t] > end - at - 4:
            raise Stop("count", at)
        at += 4
        out = []
        for _ in range(n):
            self.step(at)
            if t in (T_I32A, T_I64A):
                w = 4 if t == T_I32A else 8
                self.need(at, w, end)
                out.append(struct.unpack_from("<i" if w == 4 else "<q", b, at)[0])
                at += w
            elif t == T_OBJS:
                e, at = self.obj(at, end, depth + 1)
                out.append(e)
            elif t == T_OBJD:
                k, at = self.obj(at, end, depth + 1)
                v, at = self.obj(at, end, depth + 1)
                out.append((k, v))
            else:
                ln = self.i32(at, end)
                if ln < 0:
                    raise Stop("negative-length", at)
                self.need(at + 4, ln, end)
                out.append(bytes(b[at + 4:at + 4 + ln]))
                at += 4 + ln
        return out, at


def read_root(v):
    """A root value: the field "_" of type Object. Returns (Obj or None, stop or None, flags): the Obj keeps its hash
    whenever the hash was read; after a stop it is marked stopped and keeps the top-level fields read whole before the
    stop (every find on it is undecided)."""
    b = bytes(v)
    if len(b) > MAX_VALUE:
        return None, Stop("too-large", 0), set()
    r = Reader(b)
    if len(b) < 3:
        return None, Stop("truncated", len(b)), set()
    if b[0] != 1 or b[1:2] != b"_" or b[2] != T_OBJ:
        return None, Stop("root", 0), set()
    try:
        o, end = r.obj(3, len(b), 1)
    except Stop as s:
        o = r.root
        if o is None and len(b) >= 7:  # the hash was read, the length was not
            o = Obj(struct.unpack_from("<I", b, 3)[0], None)
        if o is not None:
            o.sealed, o.stopped = sealed(o.hash), True
        return o, s, set()
    flags = set()  # the object's own field flags are the mapping's to state, for the keys it maps (ruling T9e)
    if end != len(b):
        flags.add("trailing-bytes")
    return o, None, flags


def flag_list(flags):
    return ",".join(n for n, _ in FLAG_NAMES if n in flags)


# ---------------------------------------------------------------- keys and PeerIds (design 4.4)


def split_peer(n):
    """(namespace, id, max, canonical) of a packed PeerId."""
    u = n & 0xFFFFFFFFFFFFFFFF
    if u >> 32 == 0x7FFFFFFF and u & 0xFFFFFFFF == 0:
        return 7, 0, True, True
    ns, low, high = (u >> 32) & 7, u & 0xFFFFFFFF, u >> 35
    ident = high << 32 | low
    if ns == 3 and high == 0 and low >= 1 << 31:
        ident = low - (1 << 32)
    return ns, ident, False, pack_peer(ns, ident) == n


def pack_peer(ns, ident):
    if ns == 7 and ident == 0:
        return 0x7FFFFFFF << 32
    low, high = ident & 0xFFFFFFFF, (ident >> 32) & 0x1FFFFFFF
    if ns == 3 and -(1 << 31) <= ident < (1 << 31):
        high = 0
    v = (ns & 7) << 32 | low | high << 35
    return v - (1 << 64) if v >= 1 << 63 else v


def message_key(k):
    if len(k) != 20:
        return None
    return struct.unpack(">qiii", bytes(k))


# ---------------------------------------------------------------- the message entry (design 4.7)


class Entry:
    def __init__(self):
        self.f, self.stop, self.flags = {}, None, set()


def read_entry(v):
    """The fields read whole, in wire order, and the stop (field, offset where the field begins, kind)."""
    b, e = bytes(v), Entry()
    r = Reader(b)
    end = len(b)
    cur = ["type", 0]

    def at(name, pos):
        cur[0], cur[1] = name, pos

    try:
        if len(b) > MAX_VALUE:
            raise Stop("too-large", 0)
        at("type", 0)
        r.need(0, 1, end)
        if b[0] != 0:
            raise Stop("entry-type", 0)
        pos = 1
        for name, fmt in (("stable_id", "I"), ("stable_version", "I")):
            at(name, pos)
            r.need(pos, 4, end)
            e.f[name] = struct.unpack_from("<" + fmt, b, pos)[0]
            pos += 4
        at("data_flags", pos)
        r.need(pos, 1, end)
        df = e.f["data_flags"] = b[pos]
        pos += 1
        for bit, (name, fmt) in enumerate(DATA_FLAG_FIELDS):
            if df & (1 << bit):
                at(name, pos)
                w = struct.calcsize(fmt)
                r.need(pos, w, end)
                e.f[name] = struct.unpack_from("<" + fmt, b, pos)[0]
                pos += w
        for name in ("flags", "tags"):
            at(name, pos)
            r.need(pos, 4, end)
            e.f[name] = struct.unpack_from("<I", b, pos)[0]
            pos += 4
        at("forward", pos)
        r.need(pos, 1, end)
        ff = b[pos]
        p = pos + 1
        if ff:
            fw = {}
            r.need(p, 12, end)
            fw["author"], fw["date"] = struct.unpack_from("<qi", b, p)
            p += 12
            if ff & FWD_SOURCE_PEER:
                r.need(p, 8, end)
                fw["source"] = struct.unpack_from("<q", b, p)[0]
                p += 8
            if ff & FWD_SOURCE_MESSAGE:
                r.need(p, 16, end)
                fw["source_message"] = struct.unpack_from("<qii", b, p)
                p += 16
            for bit, key in ((FWD_SIGNATURE, "author_signature"), (FWD_PSA, "psa_type")):
                if ff & bit:
                    ln = r.i32(p, end)
                    if ln < 0:
                        raise Stop("negative-length", p)
                    r.need(p + 4, ln, end)
                    fw[key] = b[p + 4:p + 4 + ln]
                    p += 4 + ln
            if ff & FWD_FLAGS:
                fw["flags"] = r.i32(p, end)
                p += 4
            e.f["forward"] = fw
        else:
            e.f["forward"] = None
        pos = p
        at("author", pos)
        r.need(pos, 1, end)
        if b[pos] == 1:
            r.need(pos + 1, 8, end)
            e.f["author"] = struct.unpack_from("<q", b, pos + 1)[0]
            pos += 9
        else:
            e.f["author"] = None
            pos += 1
        at("text", pos)
        ln = r.i32(pos, end)
        if ln < 0:
            raise Stop("negative-length", pos)
        r.need(pos + 4, ln, end)
        e.f["text"] = b[pos + 4:pos + 4 + ln]
        pos += 4 + ln
        for name in ("attributes", "media"):
            at(name, pos)
            items, pos = _items(r, b, pos, end)
            e.f[name] = items
        at("media_refs", pos)
        n = r.i32(pos, end)
        if n < 0:
            raise Stop("negative-length", pos)
        if n > MAX_ELEMENTS or n * 12 > end - pos - 4:
            raise Stop("count", pos)
        refs, p = [], pos + 4
        for _ in range(n):
            refs.append(struct.unpack_from("<iq", b, p))
            p += 12
        e.f["media_refs"] = refs
        pos = p
        if pos < end:
            at("custom_tags", pos)
            n = r.i32(pos, end)
            if n < 0:
                raise Stop("negative-length", pos)
            if n > MAX_ELEMENTS or n * 4 > end - pos - 4:
                raise Stop("count", pos)
            p = pos + 4
            for _ in range(n):
                ln = r.i32(p, end)
                if ln < 0:
                    raise Stop("negative-length", p)
                r.need(p + 4, ln, end)
                p += 4 + ln
            e.f["custom_tags"] = n
            if p != end:
                e.flags.add("entry-tail-unknown")
    except Stop as s:
        e.stop = (cur[0], cur[1], s.kind)
    return e


def _items(r, b, pos, end):
    n = r.i32(pos, end)
    if n < 0:
        raise Stop("negative-length", pos)
    if n > MAX_ELEMENTS or n * 4 > end - pos - 4:
        raise Stop("count", pos)
    p, out = pos + 4, []
    for _ in range(n):
        ln = r.i32(p, end)
        if ln < 0:
            raise Stop("negative-length", p)
        r.need(p + 4, ln, end)
        out.append(b[p + 4:p + 4 + ln])
        p += 4 + ln
    return out, p


# ---------------------------------------------------------------- the header gate (design 5)


def _be(b, at, n):
    return int.from_bytes(b[at:at + n], "big")


def page_size_of(b):
    ps = _be(b, 16, 2)
    if ps == 1:
        return 65536
    return ps if 512 <= ps <= 32768 and ps & (ps - 1) == 0 else None


def rules(b, size):
    """The eleven rules of design 5 over the first 112 bytes of a page-1 image; size is the main file's (None: no
    main-file shape to judge, E3 fails)."""
    ps = page_size_of(b)
    p3 = not any(b[72:92])
    return {
        "H1": b[:16] == DB_MAGIC,
        "H2": ps is not None,
        "H3": (b[21], b[22], b[23]) == (64, 32, 32),
        "P1": 1 <= _be(b, 44, 4) <= 4,
        "P2": _be(b, 56, 4) in (1, 2, 3),
        "P3": p3,
        "P4": b[100] in (0x0D, 0x05),
        "P5": ps is not None and b[20] <= ps - 480,
        "E1": b[20] >= 16 and b[20] % 16 == 0,
        "E2": not p3 and b[100] not in (0x02, 0x05, 0x0A, 0x0D),
        "E3": ps is not None and size is not None and size % ps == 0,
    }


RULE_ORDER = ("H1", "H2", "H3", "P1", "P2", "P3", "P4", "P5", "E1", "E2", "E3")


def entropy(b):
    """Shannon bits per byte of b (the hint's own measure, used here only to check the caller's hint)."""
    if not b:
        return 0.0
    n = [0] * 256
    for c in b:
        n[c] += 1
    return -sum(c / len(b) * math.log2(c / len(b)) for c in n if c)


def gate(image, size, hint=None):
    """{verdict, failed, reserved} of one page-1 image (None: no image). hint: the entropy hint of a file without the
    magic (True: sqlitefile.Sniff calls it encrypted-looking), checked against entropy() over its first 4096 bytes."""
    if image is None:
        return {"verdict": "undecided", "failed": [], "reserved": None}
    b = bytes(image[:112])
    if b[:16] != DB_MAGIC or len(b) < 112:
        if b[:16] != DB_MAGIC and hint is not None:
            looks = len(image) >= 512 and entropy(bytes(image[:4096])) >= 7.2
            if looks != hint:
                raise SystemExit("the entropy hint %r disagrees with the oracle's estimate" % hint)
        v = "encrypted-hint" if b[:16] != DB_MAGIC and hint else "not-sqlite"
        return {"verdict": v, "failed": [], "reserved": None}
    r = rules(b, size)
    if all(r[k] for k in ("H1", "H2", "H3", "P1", "P2", "P3", "P4", "P5")):
        v = "plaintext"
    elif all(r[k] for k in ("H1", "H2", "H3", "E1", "E2", "E3")):
        v = "encrypted"
    else:
        v = "undecided"
    return {"verdict": v, "failed": [k for k in RULE_ORDER if not r[k]] if v == "undecided" else [], "reserved": b[20]}


# ---------------------------------------------------------------- the WAL and the live image


def _wal_sum(data, s1, s2, big):
    words = struct.unpack((">" if big else "<") + "%dI" % (len(data) // 4), data)
    for i in range(0, len(words), 2):
        s1 = (s1 + words[i] + s2) & 0xFFFFFFFF
        s2 = (s2 + words[i + 1] + s1) & 0xFFFFFFFF
    return s1, s2


def wal_frames(wal):
    """The committed frames of a WAL [(page, bytes)] in log order, and the database size of the last commit (pages).
    A frame counts when its salts and running checksum hold and a commit frame follows it (the file format document)."""
    if not wal or len(wal) < 32:
        return [], 0
    magic, _, ps, _, salt1, salt2 = struct.unpack_from(">IIIIII", wal, 0)
    if magic not in WAL_MAGIC:
        return [], 0
    big = magic & 1
    s1, s2 = _wal_sum(wal[:24], 0, 0, big)
    if (s1, s2) != struct.unpack_from(">II", wal, 24):
        return [], 0
    frames, pending, size, off = [], [], 0, 32
    while off + 24 + ps <= len(wal):
        pg, commit, fs1, fs2 = struct.unpack_from(">IIII", wal, off)
        if (fs1, fs2) != (salt1, salt2):
            break
        t1, t2 = _wal_sum(wal[off:off + 8], s1, s2, big)
        t1, t2 = _wal_sum(wal[off + 24:off + 24 + ps], t1, t2, big)
        if (t1, t2) != struct.unpack_from(">II", wal, off + 16):
            break
        s1, s2 = t1, t2
        pending.append((pg, bytes(wal[off + 24:off + 24 + ps])))
        if commit:
            frames += pending
            pending, size = [], commit
        off += 24 + ps
    return frames, size


def page_one_images(db, wal):
    """(main page 1 or None, newest committed WAL page 1 or None)."""
    main = bytes(db[:112]) if db is not None and len(db) >= 112 else None
    frames, _ = wal_frames(wal)
    walp = None
    for pg, data in frames:
        if pg == 1:
            walp = data
    return main, walp


def live_gate(db, wal):
    """The verdict of the live view (P6): each image's, their common verdict when both exist and agree, else
    undecided with disagree set and no reserve (no one image's byte 20 speaks for a pair that disagrees: its
    header_verdict reads "undecided (main and wal disagree)" and it states no reserved_bytes); and the source note
    (main, wal, main+wal)."""
    main, walp = page_one_images(db, wal)
    size = len(db) if db is not None else 0
    gm = gate(main, size) if main is not None else None
    gw = gate(walp, size) if walp is not None else None
    if gm and gw:
        same = gm["verdict"] == gw["verdict"]
        return (gm if same else {"verdict": "undecided", "failed": [], "reserved": None, "disagree": True}), "main+wal"
    if gm:
        return gm, "main"
    if gw:
        return gw, "wal"
    return gate(None, size), ""


def live_image(db, wal):
    """The main file with the committed WAL frames applied, cut to the last commit's size."""
    frames, size = wal_frames(wal)
    if not frames:
        return bytes(db)
    ps = struct.unpack_from(">I", wal, 8)[0]
    img = bytearray(db)
    for pg, data in frames:
        need = pg * ps
        if len(img) < need:
            img += bytes(need - len(img))
        img[(pg - 1) * ps:pg * ps] = data
    return bytes(img[:size * ps])


def open_image(img):
    """An in-memory engine connection over a database image. Bytes 18-19 are set to the rollback form (1, 1) on this
    copy so the engine reads the image without looking for a WAL; the live view is already applied."""
    b = bytearray(img)
    b[18], b[19] = 1, 1
    con = sqlite3.connect(":memory:")
    con.deserialize(bytes(b))
    return con


def view(db, wal):
    """The live rows the parser reads, and the schema: {"t7": [(rowid, key, value)], "t2": [(key, value)],
    "t16": set(keys), "t0": {key: value}, "tables": [names in schema order], "rows": {table: n}}."""
    con = open_image(live_image(db, wal))
    try:
        master = list(con.execute("select name, sql from sqlite_master where type = 'table' order by rowid"))
        tables = [r[0] for r in master]
        # a virtual table's definition is not parsed by the reader, which warns once for each (schema-sql-unparsed)
        virtual = [n for n, sql in master if (sql or "").upper().startswith("CREATE VIRTUAL TABLE")]
        out = {"tables": tables, "virtual": virtual, "rows": {}}
        for t in COUNTED_TABLES:
            if t in tables:
                out["rows"][t] = con.execute("select count(*) from %s" % t).fetchone()[0]
        out["t7"] = list(con.execute("select rowid, key, value from t7 order by rowid")) if "t7" in tables else []
        out["t2"] = list(con.execute("select key, value from t2 order by key")) if "t2" in tables else []
        keys = [r[0] for r in con.execute("select key from t16")] if "t16" in tables else None
        out["t16"] = None if keys is None else {bytes(k) for k in keys if isinstance(k, bytes) and len(k) == 8}
        out["t16_malformed"] = 0 if keys is None else sum(1 for k in keys if not (isinstance(k, bytes) and len(k) == 8))
        out["t0"] = {r[0]: r[1] for r in con.execute("select key, value from t0 where key = 1")} if "t0" in tables else {}
    finally:
        con.close()
    return out


# ---------------------------------------------------------------- texts, times, summaries


def clean(b, limit):
    """The text as CleanText leaves it for the texts the fixtures hold: valid UTF-8, no control character other than
    tab and newline, within the limit. Any other text is refused: the oracle never guesses a cleaning."""
    try:
        s = bytes(b).decode("utf-8")
    except UnicodeDecodeError:
        raise SystemExit("the oracle states only valid UTF-8 texts")
    if any((ord(c) < 32 and c not in "\t\n") or 0x7F <= ord(c) < 0xA0 for c in s) or len(s.encode("utf-8")) > limit:
        raise SystemExit("the oracle states only clean texts within their limit: %r" % s[:40])
    return s


def ident(raw, key, b):
    """An identifier as stored, never cut: over 1 KiB absent with <key>_state too-long, <key>_len, <key>_sha256."""
    if len(b) > MAX_ID:
        raw[key + "_state"], raw[key + "_len"], raw[key + "_sha256"] = "too-long", len(b), hashlib.sha256(b).hexdigest()
        return None
    return clean(b, MAX_ID) or None


def iso(ts):
    """Unix seconds as RFC 3339 UTC (civil-from-days, no time module)."""
    days, rem = divmod(ts, 86400)
    z = days + 719468
    era = z // 146097
    doe = z - era * 146097
    yoe = (doe - doe // 1460 + doe // 36524 - doe // 146096) // 365
    doy = doe - (365 * yoe + yoe // 4 - yoe // 100)
    mp = (5 * doy + 2) // 153
    d = doy - (153 * mp + 2) // 5 + 1
    m = mp + 3 if mp < 10 else mp - 9
    y = yoe + era * 400 + (1 if m <= 2 else 0)
    return "%04d-%02d-%02dT%02d:%02d:%02dZ" % (y, m, d, rem // 3600, rem % 3600 // 60, rem % 60)


def time_status(ts):
    """None when ts is a usable instant, else sentinel (0, -1) or invalid (outside 1970-2100) (design 10.5)."""
    if ts in (0, -1):
        return "sentinel"
    if ts < 0 or ts >= 4133980800:
        return "invalid"
    return None


def summarize(s, limit):
    """common.Summarize for the ASCII texts of the fixtures: whitespace runs become one space, cut with "..."."""
    if any(ord(c) > 126 for c in s):
        raise SystemExit("the oracle summarizes ASCII texts only")
    t = " ".join(s.split())
    return t if len(t) <= limit else t[:limit - 3].rstrip(" ") + "..."


def message_summary(channel, direction, cp, text):
    head = " ".join([summarize(channel, 32), summarize(direction, 16), summarize(cp, 64)])
    return (head + ": " + summarize(text, 80)).rstrip(" ")


def call_summary(direction, outcome, address):
    return " ".join(["call"] + [p for p in (summarize(direction, 16), summarize(outcome, 16), summarize(address, 64)) if p])


def contact_summary(display, phones, ims):
    name = summarize(display or "", 80)
    phone = summarize(phones[0], 32) if phones else ""
    if name or phone:
        return " ".join(x for x in (name, phone) if x)
    return summarize(ims[0]["value"], 80) if ims else ""


def note_list(names, limit=MAX_NOTE):
    out = ""
    for n in names:
        if len(out) + len(n) + (1 if out else 0) > limit - len(",…".encode("utf-8")):
            return out + ",…"
        out += ("," if out else "") + n
    return out


def counts_text(counts, order):
    return ",".join("%s:%d" % (s, counts[s]) for s in order if counts.get(s))


# ---------------------------------------------------------------- peers and the env


class Peer:
    """One t2 row: its root's class name (or None), the Obj when read whole, the state of the read."""

    def __init__(self, value):
        o, stop, flags = read_root(value)
        self.obj, self.flags = o, flags  # a stopped Obj answers every key undecided
        self.state = "decoded" if stop is None else KIND_STATE[stop.kind]
        self.hash = o.hash if o is not None else None
        self.cls = class_of(o.hash)[0] if o is not None and not o.sealed else None


class Env:
    """The live joins (P9): t2 by packed id, t16 keys, the account; None is the typed pass."""

    def __init__(self, v, account):
        self.account = account
        self.peers = {k: Peer(val) for k, val in v["t2"]}
        self.contacts = v["t16"]
        self.contacts_state = None if v["t16"] is not None else "table-absent"


def get(o, key, typ):
    """A mapped key of a decoded object: ("ok", value) | ("absent",) | ("conflict",) | ("type",)."""
    if o is None:
        return ("absent",)
    f = o.find(key)
    if f[0] != "ok":
        return f
    if f[1] != typ:
        return ("type",)
    return ("ok", f[2])


def val(o, key, typ):
    g = get(o, key, typ)
    return g[1] if g[0] == "ok" else None


PEER_CLASSES = {"TelegramUser": ("user", 0), "TelegramGroup": ("group", 1), "TelegramChannel": ("channel", 2),
                "TelegramCommunity": ("community", 2), "TelegramSecretChat": ("secret", 3)}


def peer_class(n, env):
    """(class, None) | (None, class state) of the peer packed as n, from its t2 row's structure only (ruling T8d): the
    row's class when it is one of the five peer classes and fits the namespace; else not-joined-recovered (the typed
    pass), no-peer-row, undecided (a row not read whole), unknown-class (a hash the table does not name) or
    class-mismatch (another named class, a sealed one, or a peer class of another namespace)."""
    ns = split_peer(n)[0]
    if env is None:
        return None, NOT_JOINED
    p = env.peers.get(n)
    if p is None:
        return None, "no-peer-row"
    if p.state != "decoded":
        return None, "undecided"
    cls, st = class_of(p.hash)
    if st == "sealed":
        return None, "class-mismatch"
    if cls is None:
        return None, "unknown-class"
    if cls not in PEER_CLASSES or PEER_CLASSES[cls][1] != ns:
        return None, "class-mismatch"
    return PEER_CLASSES[cls][0], None


def peer_address(n, env, raw=None, state_key=None):
    """The address of a packed peer (design 10.2), or None; a namespace-2 peer is community: only when its decoded row
    is a TelegramCommunity, else channel: with its class state at raw[state_key] when the row gives no class (rulings
    Q7, T8b, T8d)."""
    ns, ident_, mx, canon = split_peer(n)
    if mx or not canon:
        return None
    if ns == 0:
        return "user:%d" % ident_
    if ns == 1:
        return "chat:%d" % ident_
    if ns == 2:
        cls, st = peer_class(n, env)
        if st is not None and raw is not None:
            raw[state_key] = st
        return ("community:%d" if cls == "community" else "channel:%d") % ident_
    return None


def peer_state_into(m, p, n):
    """Why the peer packed as n has no address, under the prefix p (rulings T7d, T8e): <p>_state max | non-canonical;
    a canonical peer without an address form: <p>_namespace_label from facts, else <p>_state unknown-namespace."""
    ns, _, mx, canon = split_peer(n)
    if mx:
        m[p + "_state"] = "max"
    elif not canon:
        m[p + "_state"] = "non-canonical"
    elif FACTS.get("namespace.peer.%d" % ns):
        m[p + "_namespace_label"] = FACTS["namespace.peer.%d" % ns]
    else:
        m[p + "_state"] = "unknown-namespace"


def peer_into(m, role, n, env):
    """The peer packed as n under role in m (ruling T7d): its address, with <p>_class_state beside a namespace-2
    address whose class the t2 join cannot give (T8b), or its packed id at <role>_packed with peer_state_into; <p> is
    <role>_peer, or peer for the role peer."""
    p = "peer" if role == "peer" else role + "_peer"
    a = peer_address(n, env, m, p + "_class_state")
    if a:
        m[role] = a
        return
    m[role + "_packed"] = n
    peer_state_into(m, p, n)


# ---------------------------------------------------------------- the entry raw


def item_state(it):
    o, stop, _ = read_root(it)
    if stop is not None:
        return KIND_STATE[stop.kind]
    return class_of(o.hash)[1]


def item_list(raw, key, items, out_states):
    """raw.<key> [{index, class, hash, state, ...}] (64 at most), <key>_total; returns every item as
    (class or None, Obj, entry, state)."""
    entries, decoded = [], []
    for i, it in enumerate(items):
        o, stop, _ = read_root(it)
        e = {"index": i}
        if o is not None:
            cls, st = class_of(o.hash)
            e["hash"] = "0x%08x" % o.hash
            if cls is not None:
                e["class"] = cls
            if stop is not None:
                st = KIND_STATE[stop.kind]
        else:
            cls, st = None, KIND_STATE[stop.kind]
        e["state"] = st
        out_states[st] = out_states.get(st, 0) + 1
        decoded.append((cls, o, e, st))
        entries.append(e)
    if items:
        raw[key] = entries[:MAX_ITEMS]
        raw[key + "_total"] = len(items)
        if len(items) > MAX_ITEMS:
            raw[key + "_truncated"] = True
    return decoded


def entry_raw(raw, env, key, value, item_states):
    """The key and entry fields of a t7 row into raw; returns (key tuple or None, Entry, attrs, media)."""
    if env is not None:
        raw["account"] = env.account
    k = message_key(key)
    if k is None:
        raw["key_state"] = "malformed"
    else:
        peer, ns, ts, mid = k
        raw["peer_packed"], raw["namespace"], raw["timestamp"], raw["id"] = peer, ns, ts, mid
        label = FACTS.get("namespace.message.%d" % ns)
        if label:
            raw["namespace_label"] = label
        if ns in (3, 4):
            raw["time_basis"] = "scheduled"
        pns, pid, mx, canon = split_peer(peer)
        if mx:
            raw["peer_state"] = "max"
        elif not canon:
            raw["peer_state"] = "non-canonical"
        else:
            raw["peer"] = {"namespace": pns, "id": pid}
            if pns > 3:  # no address form (design 10.2): a namespace facts.tsv names is labelled, another is unknown
                plabel = FACTS.get("namespace.peer.%d" % pns)
                if plabel:
                    raw["peer_namespace_label"] = plabel
                else:
                    raw["peer_state"] = "unknown-namespace"
        st = time_status(ts)
        if st:
            raw["timestamp_status"] = st
    if value is None or isinstance(value, (str, int, float)):
        # a value cell that holds no BLOB (ruling T7a): its state is the entry's, with the length and digest of a text
        raw["entry_state"] = "null" if value is None else "type-mismatch"
        if isinstance(value, str):
            tb = value.encode("utf-8")
            raw["entry_len"], raw["entry_sha256"] = len(tb), hashlib.sha256(tb).hexdigest()
        return k, Entry(), [], []
    b = bytes(value)
    raw["entry_len"], raw["entry_sha256"] = len(b), hashlib.sha256(b).hexdigest()
    e = read_entry(b)
    f = e.f
    for name in ("stable_id", "stable_version", "data_flags") + tuple(n for n, _ in DATA_FLAG_FIELDS):
        if name in f:
            raw[name] = f[name]
    if "flags" in f:
        raw["flags"] = f["flags"]
        labels = [n for bit, n in MESSAGE_FLAGS if f["flags"] & bit]
        if labels:
            raw["flag_labels"] = ",".join(labels)
    if "tags" in f:
        raw["tags"] = f["tags"]
    if f.get("forward"):
        fw, out = f["forward"], {}
        if fw["author"]:
            peer_into(out, "author", fw["author"], env)
        out["date"] = fw["date"]
        out["date_unit"] = unit("forward_date")
        if "source" in fw:
            peer_into(out, "source", fw["source"], env)
        if "source_message" in fw:
            p, ns, mid = fw["source_message"]
            sm = {"namespace": ns, "id": mid}
            peer_into(sm, "peer", p, env)
            out["source_message"] = sm
        if "author_signature" in fw:
            out["author_signature"] = clean(fw["author_signature"], MAX_NAME)
        if "psa_type" in fw:
            psa = ident(raw, "forward_psa_type", fw["psa_type"])
            if psa:
                out["psa_type"] = psa
        if "flags" in fw:
            out["flags"] = fw["flags"]
        raw["forward"] = out
    if f.get("author") is not None:
        raw["author"] = f["author"]
    attrs = item_list(raw, "attributes", f.get("attributes", []), item_states)
    media = item_list(raw, "media", f.get("media", []), item_states)
    if f.get("media_refs"):
        raw["media_refs"] = [{"namespace": ns, "id": i} for ns, i in f["media_refs"][:MAX_ITEMS]]
        raw["media_ref_state"] = "not-resolved"
    if "custom_tags" in f:
        raw["custom_tag_count"] = f["custom_tags"]
    if "entry-tail-unknown" in e.flags:
        raw["entry_tail_state"] = "undecided"  # bytes after the custom tags (ruling T7c)
    if e.stop is not None:
        raw["entry_state"] = KIND_STATE[e.stop[2]]
        raw["entry_stop_field"], raw["entry_stop_offset"] = e.stop[0], e.stop[1]
    elif any(item_state(it) not in ("decoded", "sealed") for it in f["attributes"] + f["media"]):
        raw["entry_state"] = "partial"  # read whole, an item not decoded (every item counts, also past the list cap)
    else:
        raw["entry_state"] = "decoded"
    return k, e, attrs, media


ATTR_KEYS = {"ReplyMessageAttribute": "reply_to", "EditedMessageAttribute": "edit_date",
             "AutoremoveTimeoutMessageAttribute": "autoremove"}


def attr_out(cls, o, env):
    """(raw values, times) one decoded attribute of a mapped class gives."""
    out, times = {}, {}
    if cls == "ReplyMessageAttribute":
        i, p = val(o, "i", T_I64), val(o, "p", T_I64)
        if i is not None:
            ns = struct.unpack("<i", struct.pack("<I", i & 0xFFFFFFFF))[0]
            rt = {"namespace": ns, "id": i >> 32}
            if p is not None:
                peer_into(rt, "peer", p, env)
            out["reply_to"] = rt
    elif cls == "EditedMessageAttribute":
        d, h = val(o, "d", T_I32), val(o, "h", T_I32)
        if d is not None:
            out["edit_date"] = d
            st = time_status(d)
            if st:
                out["edit_date_status"] = st
            elif unit("edit_date") == "seconds":
                times["edited"] = iso(d)
            else:
                out["edit_date_unit"] = "unestablished"
        if h is not None:
            out["edit_hidden"] = h != 0
    else:
        t, c = val(o, "t", T_I32), val(o, "c", T_I32)
        ar = {}
        if t is not None:
            ar["timeout"], ar["timeout_unit"] = t, unit("autoremove_timeout")
        if c is not None:
            ar["countdown"], ar["countdown_unit"] = c, unit("autoremove_countdown")
        if ar:
            out["autoremove"] = ar
    return out, times


def map_attributes(raw, attrs, env, times):
    """The mapped attribute keys (design 4.8): reply_to, edit_date/edit_hidden (Times.edited while the unit is
    seconds), autoremove. No copy is picked (Q13, T2c1, fix round 1 I4): an attribute of a mapped class that is not
    decoded makes its key <key>_state undecided with no value; two decoded ones that differ make it conflict."""
    got, state = {}, {}
    for cls, o, _, st in attrs:
        key = ATTR_KEYS.get(cls)
        if key is None:
            continue
        if st != "decoded":
            state[key] = "undecided"
            continue
        out = attr_out(cls, o, env)
        if key in got and got[key] != out and key not in state:
            state[key] = "conflict"
        got[key] = out
    for key, st in state.items():
        raw[key + "_state"] = st
    for key, (out, t) in got.items():
        if key not in state:
            raw.update(out)
            times.update(t)


def file_names(o):
    """(distinct FileName names in order, state): the state of the at key; undecided for a sealed element (never
    walked); for a FileName attribute, type-mismatch for t or fn of another wire type, undecided for t undecidable or
    in conflict, fn's own state otherwise (fix round 1 I3). The first such element decides."""
    g = get(o, "at", T_OBJS)
    if g[0] == "absent":
        return [], None
    if g[0] != "ok":
        return [], FIND_STATE[g[0]]
    names = []
    for at in g[1]:
        if at.sealed:
            return [], "undecided"
        if class_of(at.hash)[0] != "TelegramMediaFileAttribute":
            continue
        t = get(at, "t", T_I32)
        if t[0] == "type":
            return [], "type-mismatch"
        if t[0] in ("conflict", "undecided"):
            return [], "undecided"
        if t[0] != "ok" or t[1] != int(fact("fileattr.kind.filename")):
            continue
        fn = get(at, "fn", T_STR)
        if fn[0] not in ("ok", "absent"):
            return [], FIND_STATE[fn[0]]
        if fn[0] == "ok" and fn[1] not in names:
            names.append(fn[1])
    return names, None


def map_media(raw, media):
    """Attachments of the embedded TelegramMediaFile items, the media item extras, the action of a
    TelegramMediaAction; returns (attachments, action Obj or None). A media item's states are on its own entry
    (ruling T7d)."""
    atts, action, undecided = [], None, False
    for cls, o, e, st in media:
        if st != "decoded":
            undecided = undecided or cls == "TelegramMediaAction"
            continue
        if cls == "TelegramMediaFile":
            a = {}
            mt = get(o, "mt", T_STR)
            if mt[0] == "ok":
                m = ident(e, "mime", mt[1])
                if m:
                    a["mime"] = e["mime"] = m
            elif mt[0] != "absent":
                e["mime_state"] = FIND_STATE[mt[0]]
            s64, s = get(o, "s64", T_I64), get(o, "s", T_I32)
            if s64[0] == "ok":
                e["size"] = s64[1]
            elif s64[0] != "absent":
                e["size_state"] = FIND_STATE[s64[0]]
            elif s[0] == "ok":
                e["size"] = s[1]
            elif s[0] != "absent":
                e["size_state"] = FIND_STATE[s[0]]
            if "size" in e and e["size"] >= 0:
                a["size"] = e["size"]
            names, nst = file_names(o)
            if nst:
                e["file_name_state"] = nst
            elif len(names) == 1:
                a["name"] = e["name"] = clean(names[0], MAX_NAME)
            elif len(names) > 1:
                e["file_name_state"] = "conflict"
            if a:
                atts.append(a)
        elif cls == "TelegramMediaAction":
            g = get(o, "_rawValue", T_I32)
            if g[0] == "ok":
                e["action"] = g[1]
                if action is None:
                    action = o
            elif g[0] != "absent":
                e["action_state"] = FIND_STATE[g[0]]
                undecided = True
    if atts:  # the attachments are cut at 64, counted always and flagged when cut (every cap is counted)
        raw["attachments_total"] = len(atts)
        if len(atts) > MAX_ITEMS:
            raw["attachments_truncated"] = True
    return atts[:MAX_ITEMS], action, undecided


# ---------------------------------------------------------------- records (design 10)


def record(table, rowid, typ, time, time_end, times, body, summary, payload, file="any"):
    return {"table": table, "rowid": rowid, "file": file, "type": typ, "source_path": "", "time": time,
            "time_end": time_end, "times": times, "deleted": False, "summary": summary, "body": body, "payload": payload}


def map_t7(rowid, key, value, env, item_states, file="any"):
    """The message or call record of one t7 row (design 10.1-10.3)."""
    raw = {}
    times = {}
    k, e, attrs, media = entry_raw(raw, env, key, value, item_states)
    f = e.f
    flags = f.get("flags")
    direction = "unknown" if flags is None else ("in" if flags & 4 else "out")
    map_attributes(raw, attrs, env, times)
    atts, action, action_undecided = map_media(raw, media)
    time = None
    if k is not None and not time_status(k[2]) and unit("key_timestamp") == "seconds":
        time = iso(k[2])
    if action is not None and val(action, "_rawValue", T_I32) == int(fact("action.raw.phone_call")):
        return map_call(rowid, k, raw, action, direction, time, file)
    # kind (design 10.1): needs the media and refs read whole
    if "media_refs" not in f:
        kind = "unknown"
    elif action is not None:
        kind = "system"
    elif action_undecided:  # an action that may be a phone call: the row's kind is not known
        kind = "unknown"
    elif f["media"] or f["media_refs"]:
        kind = "media"
    else:
        kind = "text"
    if direction == "out":
        # a scheduled or quick-reply message (namespace 3-6) waits to be sent (Review Focus 5): queued, never sent
        status = "failed" if flags & 2 else ("queued" if flags & (1 | 32) or (k and 3 <= k[1] <= 6) else "sent")
    elif direction == "in":
        status = "received"
    else:
        status = "unknown"
    p = {"channel": "telegram", "direction": direction, "kind": kind, "status": status}
    parts, unknown, thread, secret = participants(raw, k, f, env, direction)
    p["participants"] = parts
    if unknown:
        p["participants_unknown"] = True
    if thread is not None:
        p["thread"] = thread
    if k is not None:
        p["guid"] = "%d:%d" % (k[1], k[3])
    body = None
    if "text" in f:
        body = clean(f["text"], MAX_BODY) or None
        if body:
            p["text_source"] = "text"
    if atts:
        p["attachments"] = atts
    p["raw"] = raw
    cp = parts[0]["address"] if parts else ""
    summary = message_summary("telegram secret" if secret else "telegram", direction, cp, body or "")
    return record("t7", rowid, "message", time, None, times, body, summary, p, file)


def participants(raw, k, f, env, direction):
    """(participants, participants_unknown, thread, secret) of design 10.2."""
    if k is None:
        return [], True, None, False
    peer = k[0]
    ns, pid, mx, canon = split_peer(peer)
    thread = {"id": str(peer)}
    if mx or not canon or ns > 3:
        return [], True, thread, False
    secret = ns == 3
    thread["group"] = ns in (1, 2)
    # the dialog address
    if ns == 3:
        raw["secret_chat"] = True
        dialog = None
        if env is None:
            raw["counterparty_state"] = NOT_JOINED
        else:
            row = env.peers.get(peer)
            if row is None:
                raw["counterparty_state"] = "no-peer-row"
            elif row.state != "decoded" or row.cls != "TelegramSecretChat":
                raw["counterparty_state"] = "blob-undecided"
            else:
                r = val(row.obj, "r", T_I64)
                dialog = peer_address(r, env) if r is not None else None
                if dialog is None:
                    raw["counterparty_state"] = "undecided"
    else:
        dialog = peer_address(peer, env)
    # raw.peer_class: the dialog's class from its row's structure only, else raw.peer_class_state (ruling T8d)
    cls, st = peer_class(peer, env)
    if cls is not None:
        raw["peer_class"] = cls
    else:
        raw["peer_class_state"] = st
    if ns in (1, 2):
        if env is None:
            raw["thread_title_state"] = NOT_JOINED
        else:
            row = env.peers.get(peer)
            if row is None:
                raw["thread_title_state"] = "no-peer-row"
            elif row.state != "decoded":
                raw["thread_title_state"] = "blob-undecided"
            else:
                t = get(row.obj, "t", T_STR)
                if t[0] == "ok" and clean(t[1], MAX_NAME):
                    thread["title"] = clean(t[1], MAX_NAME)
                elif t[0] != "absent":
                    raw["thread_title_state"] = "undecided"
    if direction == "unknown":
        return [], True, thread, secret
    if direction == "out":
        return ([{"role": "to", "address": dialog}], False, thread, secret) if dialog else ([], True, thread, secret)
    if "author" not in f:  # the author field was not reached: the sender is undecidable
        return [], True, thread, secret
    author = f["author"]
    if ns in (0, 3):
        if author is not None:
            if author != peer and ns == 0:
                raw["author_conflict"] = True
            return from_author(raw, author, env, thread, secret)
        return ([{"role": "from", "address": dialog}], False, thread, secret) if dialog else ([], True, thread, secret)
    if author is None:
        raw["sender_state"] = "absent"
        return [], True, thread, secret
    if author == peer:
        raw["sender_basis"] = "author-is-chat"
    return from_author(raw, author, env, thread, secret)


def from_author(raw, author, env, thread, secret):
    """The participant of a stored author (rulings T8b, T8e): its address, with raw.author_peer_class_state beside a
    namespace-2 address whose class the join cannot give; an author without an address states why
    (raw.author_peer_state or raw.author_peer_namespace_label) beside participants_unknown."""
    a = peer_address(author, env, raw, "author_peer_class_state")
    if not a:
        peer_state_into(raw, "author_peer", author)
        return [], True, thread, secret
    return [{"role": "from", "address": a}], False, thread, secret


def map_call(rowid, k, raw, action, direction, time, file):
    """The call record of a phone-call action (design 10.3, 4I4 Q6)."""
    for key in ("thread_title_state", "counterparty_state", "peer_class_state", "sender_state", "sender_basis",
                "author_conflict", "author_peer_class_state", "author_peer_state", "author_peer_namespace_label"):
        raw.pop(key, None)
    g = get(action, "i", T_I64)
    if g[0] == "ok":
        raw["call_id"] = g[1]
    elif g[0] != "absent":
        raw["call_id_state"] = FIND_STATE[g[0]]
    g = get(action, "vc", T_I32)
    video = g[0] == "ok" and g[1] != 0
    kind = "video" if video else "voice"
    if video:
        raw["video"] = True
    elif g[0] not in ("ok", "absent"):
        raw["video_state"], kind = FIND_STATE[g[0]], "unknown"
    g = get(action, "dr", T_I32)
    reason = g[1] if g[0] == "ok" else None
    label = FACTS.get("call.reason.%d" % reason) if reason is not None else None
    if reason is not None:
        raw["reason"] = reason
    if reason is None:
        outcome = "unknown"
        raw["reason_state"] = "not-recorded" if g[0] == "absent" else FIND_STATE[g[0]]
    elif label == "missed" and direction == "in":
        outcome = "missed"
    elif label == "busy" and direction == "in":
        outcome = "rejected"
    else:
        outcome = "unknown"
        if label:
            raw["label_reason"] = label
    p = {"direction": direction, "outcome": outcome, "kind": kind, "service": "telegram"}
    g = get(action, "d", T_I32)
    d = g[1] if g[0] == "ok" else None
    time_end = None
    if g[0] not in ("ok", "absent"):
        raw["duration_state"] = FIND_STATE[g[0]]
    if d is not None:
        raw["duration"] = d
        if unit("call_duration") != "seconds":
            raw["duration_unit"] = "unestablished"
        elif d < 0:
            raw["duration_state"] = "negative"
        elif d > 0 and time is None:
            raw["duration_state"] = "no-start-time"
        elif d > 0:
            p["duration_s"] = d
            time_end = iso(k[2] + d)
            raw["time_end_basis"] = "start+duration"
    if k is not None and split_peer(k[0])[0] == 0 and split_peer(k[0])[3] and not split_peer(k[0])[2]:
        p["address"] = "user:%d" % split_peer(k[0])[1]
    else:
        raw["address_state"] = "not-user-dialog"
    p["raw"] = raw
    return record("t7", rowid, "call", time, time_end, {}, None, call_summary(direction, outcome, p.get("address", "")), p, file)


FIND_STATE = {"conflict": "conflict", "type": "type-mismatch", "undecided": "undecided"}


def map_t2(key, peer, env, file="any"):
    """The contact record of a t2 row whose root class is TelegramUser (design 10.4), else None; and whether it is
    warned (no name, phone or username, none undecidable)."""
    if peer.cls != "TelegramUser":
        return None, False
    raw = {}
    if env is not None:
        raw["account"] = env.account
    o = peer.obj
    if peer.state != "decoded":
        raw["value_state"] = peer.state
    flags = set(peer.flags)
    if o is not None and not o.sealed:  # copies of the keys the mapping reads (ruling T9e)
        for k in ("fn", "ln", "p", "un", "fl", "bi", "ah"):
            if o.stopped:
                # a stopped object shows several copies only as a conflict among the fields read whole (T9g); copies
                # that agree there may still meet a differing one past the stop, so their count is not decided
                if o.find(k) == ("conflict",):
                    flags.add("duplicate-key")
            elif sum(1 for fk, _, _, _ in o.fields if fk == k.encode("utf-8")) > 1:
                flags.add("duplicate-key")
    if flags:
        raw["value_flags"] = flag_list(flags)
    names, phones = {}, []
    ns, pid, mx, canon = split_peer(key)
    # identity only from a canonical key of the namespace facts name cloud-user (ruling T9b)
    if mx:
        key_state = "max"
    elif not canon:
        key_state = "non-canonical"
    elif FACTS.get("namespace.peer.%d" % ns) != "cloud-user":
        key_state = "class-mismatch"
    else:
        key_state = None
    ims = [] if key_state else [{"value": "user:%d" % pid, "kind": "telegram"}]
    if key_state:
        raw["key_state"] = key_state
    username, stated = None, False
    for k, field in (("fn", "given"), ("ln", "family")):
        g = get(o, k, T_STR)
        if g[0] == "ok":
            t = clean(g[1], MAX_NAME)
            if t:
                names[field] = t
        elif g[0] != "absent":
            raw[field + "_name_state"], stated = FIND_STATE[g[0]], True
    g = get(o, "p", T_STR)
    if g[0] == "ok":
        ph = ident(raw, "phone", g[1])
        if ph:
            phones.append(ph)
    elif g[0] != "absent":
        raw["phone_state"], stated = FIND_STATE[g[0]], True
    g = get(o, "un", T_STR)
    if g[0] == "ok":
        username = ident(raw, "username", g[1])
        if username:
            ims.append({"value": username, "kind": "telegram_username"})
    elif g[0] != "absent":
        raw["username_state"], stated = FIND_STATE[g[0]], True
    stated = stated or any(raw.get(x + "_state") == "too-long" for x in ("phone", "username"))
    p = {}
    display = " ".join(x for x in (names.get("given"), names.get("family")) if x) or None
    if display:
        p["display_name"] = display
        raw["display_name_source"] = "composed"
    if names:
        p["names"] = names
    if phones:
        p["phones"] = [{"value": v} for v in phones]
    if ims:
        p["ims"] = ims
    if not key_state:
        p["source_id"] = str(pid)
    if env is None:
        raw["contact_row_state"] = NOT_JOINED
    elif env.contacts is None:
        raw["contact_row_state"] = env.contacts_state
    else:
        raw["contact_row"] = struct.pack(">q", key) in env.contacts
    g = get(o, "fl", T_I32)
    if g[0] == "ok":
        fl = raw["flags"] = g[1]
        labels = [FACTS["user.flag.%d" % b] for b in range(32) if fl & (1 << b) and "user.flag.%d" % b in FACTS]
        if labels:
            raw["flag_labels"] = ",".join(labels)
    elif g[0] != "absent":
        raw["flags_state"] = FIND_STATE[g[0]]
    for k, typ, key_ in (("bi", T_OBJ, "bot"), ("ah", T_I64, "access_hash_present")):
        g = get(o, k, typ)
        f = o.find(k) if o is not None else ("absent",)
        if g[0] == "ok":
            raw[key_] = True
        elif f[0] == "ok" and f[1] == T_NIL:  # Nil: decided as not present (design 10.4, ruling T9c)
            pass
        elif g[0] != "absent":  # presence undecidable: never stated as absent
            raw[("bot" if k == "bi" else "access_hash") + "_state"] = FIND_STATE[g[0]]
    p["raw"] = raw
    body = "\n".join(x for x in (display, phones[0] if phones else None, username) if x) or None
    warn = not (display or phones or username) and not stated
    if not (display or phones or ims):  # no identity and no name: the contact contract refuses it (a row warning)
        return None, "unmappable"
    return record("t2", key, "contact", None, None, {}, body, contact_summary(display, phones, ims), p, file), warn


# ---------------------------------------------------------------- the expect.json of a variant


def expect(db, wal, account):
    """{notes, records, warnings} of a variant the parser reads (gate plaintext, version 25)."""
    if db is not None and len(db) == 0:
        # ruling T6w: a zero-byte main file with a WAL is gated but not parsed (the reader refuses to open an empty
        # main file, and the parser propagates that error): no record, no warning, no note is expected
        return {"notes": {}, "records": [], "warnings": []}
    g, source = live_gate(db, wal)
    if g["verdict"] != "plaintext":
        raise SystemExit("the live view is %s: no records" % g["verdict"])
    v = view(db, wal)
    ver = v["t0"].get(1)
    if not isinstance(ver, bytes) or len(ver) != 4 or struct.unpack("<i", ver)[0] != 25:
        raise SystemExit("the store's Postbox version is not 25: no records")
    env = Env(v, account)
    recs, warnings, entry_states, item_states, user_warned = [], [], {}, {}, 0
    for rowid, key, value in v["t7"]:
        rec = map_t7(rowid, bytes(key), value if not isinstance(value, (bytes, memoryview)) else bytes(value), env, item_states)
        st = rec["payload"]["raw"]["entry_state"]
        entry_states[st] = entry_states.get(st, 0) + 1
        recs.append(rec)
    peer_states = {}
    for key, value in v["t2"]:
        peer = env.peers[key]
        peer_states[peer.state] = peer_states.get(peer.state, 0) + 1
        rec, warn = map_t2(key, peer, env)
        if warn == "unmappable":
            warnings.append({"table": "t2", "rowid": key, "contains": "names no one"})
            continue
        if rec is None:
            continue
        recs.append(rec)
        if warn:
            user_warned += 1
            if user_warned <= MAX_USER_WARNINGS:
                warnings.append({"table": "t2", "rowid": key, "contains": "t2 user row has no name, phone or username"})
    for name in v["virtual"]:  # the reader's warnings, handed on when the mapping run ends (before the summaries)
        warnings.append({"table": "", "rowid": 0, "contains": 'schema-sql-unparsed: the definition of "%s" is not parsed (virtual)' % name})
    if user_warned > MAX_USER_WARNINGS:  # a summary: its count is known only once every row is mapped
        warnings.append({"table": "", "rowid": 0, "locator": "sqlite:table=t2", "contains": "t2 user row has no name, phone or username: %d records, %d not warned one by one" % (
            user_warned, user_warned - MAX_USER_WARNINGS)})
    bad = {s: n for s, n in entry_states.items() if s != "decoded"}
    if bad:
        warnings.append({"table": "", "rowid": 0, "locator": "sqlite:table=t7", "contains": "telegram-ios-entry-undecoded: t7: %d records (%s)" % (
            sum(bad.values()), counts_text(bad, ENTRY_STATES))})
    bad = {s: n for s, n in item_states.items() if s not in ("decoded", "sealed")}
    if bad:
        warnings.append({"table": "", "rowid": 0, "locator": "sqlite:table=t7", "contains": "telegram-ios-object-undecoded: %d items (%s)" % (
            sum(bad.values()), counts_text(bad, ITEM_STATES))})
    bad = {s: n for s, n in peer_states.items() if s != "decoded"}
    if bad:
        warnings.append({"table": "", "rowid": 0, "locator": "sqlite:table=t2", "contains": "telegram-ios-peer-undecoded: t2: %d rows (%s)" % (
            sum(bad.values()), counts_text(bad, ENTRY_STATES))})
    if v["t16_malformed"]:
        warnings.append({"table": "", "rowid": 0, "locator": "sqlite:table=t16",
                         "contains": "telegram-ios-contact-key-malformed: t16: %d keys" % v["t16_malformed"]})
    notes = {"header_verdict": g["verdict"], "header_source": source, "reserved_bytes": str(g["reserved"]),
             "postbox_version": "25", "account": account, "entry_states": counts_text(entry_states, ENTRY_STATES),
             "ft41_present": "true" if "ft41" in v["tables"] else "false"}
    if item_states:
        notes["object_states"] = counts_text(item_states, ITEM_STATES)
    for t, n in v["rows"].items():
        notes["rows." + t] = str(n)
    unmapped = [t for t in v["tables"] if t not in READ_TABLES and not t.startswith("ft41_")]
    if unmapped:
        notes["unmapped_tables"] = note_list(unmapped)
    if env.contacts_state:
        notes["contacts"] = env.contacts_state
    return {"notes": notes, "records": recs, "warnings": warnings}


def recovered(rowid, key, value, live_keys, file):
    """The typed-pass record of a recovered t7 row (P10, B5): env None, no join, raw.live_key_state by its own key
    against the live t7 keys (live_keys: a set of bytes, or None when undecidable)."""
    rec = map_t7(rowid, bytes(key), value if not isinstance(value, (bytes, memoryview)) else bytes(value), None, {}, file)
    raw = rec["payload"]["raw"]
    if live_keys is None:
        raw["live_key_state"] = "undecided"
    else:
        raw["live_key_state"] = "present" if bytes(key) in live_keys else "absent"
    return rec


def live_t7_keys(db, wal):
    return {bytes(k) for _, k, _ in view(db, wal)["t7"]}


# ---------------------------------------------------------------- the self-test


def self_test():
    for name, h in (("TelegramUser", 0x9E68A52B), ("TelegramGroup", 0x66A17D51), ("TelegramChannel", 0x636B11DA),
                    ("TelegramSecretChat", 0x21C96E5A), ("TelegramMediaAction", 0xBC780781), ("TelegramMediaFile", 0x27AE4838)):
        if type_hash(name) != h or HASH_OF.get(name) != h:
            raise SystemExit("type hash of %s" % name)
    for h, (cls, rendering, _) in TYPES.items():
        if cls and rendering == "top-level" and type_hash(cls) != h:
            raise SystemExit("typehashes.tsv: %s is %#x, the algorithm gives %#x" % (cls, h, type_hash(cls)))
    layout = fact("entry.layout").split(",")
    if tuple(layout) != ENTRY_FIELDS:
        raise SystemExit("facts.tsv entry.layout at the pin is %s, the oracle reads %s" % (layout, ENTRY_FIELDS))
    if int(fact("postbox.version")) != 25:
        raise SystemExit("facts.tsv postbox.version")
    assert split_peer(1000002) == (0, 1000002, False, True)
    assert split_peer(0x7FFFFFFF << 32) == (7, 0, True, True)
    assert split_peer(7 << 32) == (7, 0, False, False)
    assert split_peer((0x7FFFFFFF << 32) | 9) == (7, 0x0FFFFFFF00000009, False, True)
    assert split_peer(3 << 32 | 0xFFFFFFFF) == (3, -1, False, True)
    assert iso(1700000000) == "2023-11-14T22:13:20Z" and iso(0) == "1970-01-01T00:00:00Z"
    # a root with one int32 field, then the same with a type byte 0xFF and a key length 0x80
    body = bytes([1]) + b"x" + bytes([T_I32]) + struct.pack("<i", 7)
    root = b"\x01_\x05" + struct.pack("<Ii", 0x1C7DC1FD, len(body)) + body
    o, stop, _ = read_root(root)
    assert stop is None and o.find("x") == ("ok", T_I32, 7)
    o, stop, _ = read_root(root[:-1])
    assert stop.kind == "truncated" and o.hash == 0x1C7DC1FD
    bad = bytes([1]) + b"x" + bytes([0xFF]) + struct.pack("<i", 7)
    assert read_root(b"\x01_\x05" + struct.pack("<Ii", 1, len(bad)) + bad)[1].kind == "bad-type"
    # ruling T5p: a canonical namespace-7 peer is labelled from facts, never unknown; 4-6 have no facts row
    raw = {}
    entry_raw(raw, None, struct.pack(">qiii", (0x7FFFFFFF << 32) | 9, 0, 1700000000, 1), bytes(1), {})
    assert raw.get("peer_namespace_label") == "empty" and "peer_state" not in raw and raw["peer"]["namespace"] == 7
    raw = {}
    entry_raw(raw, None, struct.pack(">qiii", 4 << 32 | 5, 0, 1700000000, 1), bytes(1), {})
    assert raw.get("peer_state") == "unknown-namespace" and "peer_namespace_label" not in raw
    # a TelegramUser root whose read stops inside fn: every mapped key undecided, never absent, never warned
    body = bytes([1]) + b"i" + bytes([T_I64]) + struct.pack("<q", 1000017) + bytes([2]) + b"fn" + bytes([T_STR]) + struct.pack("<i", 100) + b"Tr"
    cut = b"\x01_\x05" + struct.pack("<Ii", HASH_OF["TelegramUser"], len(body)) + body
    peer = Peer(cut)
    assert peer.state == "truncated" and peer.cls == "TelegramUser"
    rec, warn = map_t2(1000017, peer, None)
    assert not warn and rec["payload"]["raw"]["given_name_state"] == "undecided" and "names" not in rec["payload"]
    print("ok")


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("--self-test", action="store_true")
    ap.add_argument("--gate", help="the verdict of one header image file (raw bytes) as JSON")
    a = ap.parse_args(argv)
    if a.self_test:
        self_test()
    elif a.gate:
        with open(a.gate, "rb") as f:
            data = f.read()
        print(json.dumps(gate(data, len(data))))
    else:
        ap.error("--self-test or --gate <file>")


if __name__ == "__main__":
    main(sys.argv[1:])
