"""Independent Postbox oracle for the Telegram iOS fixtures of plan 4I6 (Task 5; design 4.4-4.7, 5, 10, 15).

Its self-test runs first in the generator's --self-test: run by itself under -I, this file does not find its sibling
fts5_oracle (plan 4I6d ruling T9f).

A second reader of the app's Postbox store, written from the design (4.4 keys and PeerId, 4.5 PostboxEncoder values,
4.6 type hashes, 4.7 the message entry, 5 the header gate) and the pinned rows of schemas/telegram-ios (typehashes.tsv,
facts.tsv), read here as data. It imports only standard modules and the independent segment oracle fts5_oracle (plan
4I6d), and nothing of the fixture encoder, the generator, the shared telephony helpers or the Go decoder
(TestPostboxOracleIsIndependent): the generator hands it the committed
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
  recovered(...)           the typed-pass record of one recovered t7 row (env None: no join; B5, P10), and under
                           index-traces the message-index trace of a recovered t4 row or the reason it maps nothing.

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

Plan 4I6b (Task 5; design 4.2-4.9, 6.3-6.8, 7.3; the plan's P2-P11 and state vocabularies) adds independent readers
of the t6 entry, the t14 read states, the app's typed lookup and the site-typed arrays, and the mappings they feed.
expect(db, wal, account, features) and recovered(..., features) apply a mapping only when its feature is named
(FEATURES: media-refs, site-elements, media-detail-1, media-detail-2, read-state; plan 4I6c adds embedding-packed;
the generator's STAGE_B and STAGE_C name the ones whose expectations are committed, P5). Stage B detail is flat scalar
keys on a raw list item and every list sits at the top of raw (P2: the payload depth bound); each function below
states its keys and states. The typed pass (env None) maps a recovered row's own bytes and states every join
not-joined-recovered (P7).

Plan 4I6c (Task 6; design 6.3-6.7, the plan's P4 and P6-P8) adds the features index-traces (an independent t4 key and
value reader; a recovered t4 row whose history relation is absent-from-live and whose t7 key is not live is a
message-index trace, any other row is unmapped with its reason, rulings C1, C2 and C6), field-sites (a field read at a
sites.tsv field row is read as its site's class), poll (the TelegramMediaPoll detail and raw.poll_options,
raw.poll_recent_voters; needs field-sites) and about (t18, the CachedUserData about of each canonical user contact).

Plan 4I6d (Task 9; design 6.4, 6.5, 7.4; the plan's P1, P6-P11 and P15, ruling T1a) adds the features fts-content
(recovered_content: why each recovered ft41_content row is unmapped; none is a record, because the typed pass cannot
decide its message's live state) and fts-residue (residue: the versions the live ft41 segments hold but no longer list as
current, read by the independent segment oracle fts5_oracle, each a record or unmapped with its reason, and the run's notes
and store-level warnings). The generator's STAGE_D names the ones whose expectations are committed.
"""
import argparse
import hashlib
import json
import math
import os
import sqlite3
import struct
import sys

import fts5_oracle as F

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


def _cell(v):
    return bytes(v) if isinstance(v, memoryview) else v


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
        # plan 4I6b: the t6 rows by key (a list: a damaged unique index could give two), the t14 rows by key
        out["t6"] = None
        if "t6" in tables:
            out["t6"] = {}
            for k, val in con.execute("select key, value from t6 order by rowid"):
                out["t6"].setdefault(bytes(k) if isinstance(k, (bytes, memoryview)) else k, []).append(_cell(val))
        out["t14"] = {r[0]: _cell(r[1]) for r in con.execute("select key, value from t14")} if "t14" in tables else None
        # plan 4I6c (design 6.7): t18 checked once against its pinned definition, then its rows by key (a list: the
        # mapping states a second row, never picks one); differs or unreadable -> t18_state undecided, no rows
        out["t18"], out["t18_state"] = None, None
        if "t18" in tables:
            verdict = table_check(con, "t18")
            if verdict is None:
                out["t18"] = {}
                for k, val in con.execute("select key, value from t18 order by rowid"):
                    out["t18"].setdefault(k, []).append(_cell(val))
                out["rows"]["t18"] = sum(len(x) for x in out["t18"].values())  # the note rows.t18 (about only)
            else:
                out["t18_state"] = "undecided"
                out["t18_reason"] = verdict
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
    """The live joins (P9): t2 by packed id, t16 keys, the account; None is the typed pass. Plan 4I6b adds the live
    t6 rows by key, the live t7 rows by key (a Reference's embedding message) and the t14 rows by packed peer."""

    def __init__(self, v, account):
        self.account = account
        self.peers = {k: Peer(val) for k, val in v["t2"]}
        self.contacts = v["t16"]
        self.contacts_state = None if v["t16"] is not None else "table-absent"
        self.t6 = v.get("t6")
        self.t7 = {bytes(k): _cell(val) for _, k, val in v["t7"]}
        self.t14 = v.get("t14")
        # plan 4I6c: the t18 rows by packed user id (None: no table), the state of a t18 that is not as pinned, and
        # whether a contact met it (the note about_lookup_undecided)
        self.t18, self.t18_state, self.t18_reason = v.get("t18"), v.get("t18_state"), v.get("t18_reason")
        self.t18_undecided = 0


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


def key_raw(raw, k):
    """The raw a message key (peer, namespace, timestamp, id) gives (design 10.2, 10.5): the key parts, namespace_label,
    time_basis, peer {namespace, id} or peer_state, peer_namespace_label, timestamp_status. A t7 key and a t4 trace's key
    with its index timestamp (plan 4I6c P4) give the same; a text-index itemId has no timestamp (ts None, plan 4I6d) and
    gives neither it nor what is said of it."""
    peer, ns, ts, mid = k
    raw["peer_packed"], raw["namespace"], raw["id"] = peer, ns, mid
    if ts is not None:
        raw["timestamp"] = ts
    label = FACTS.get("namespace.message.%d" % ns)
    if label:
        raw["namespace_label"] = label
    if ns in (3, 4) and ts is not None:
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
    st = time_status(ts) if ts is not None else None
    if st:
        raw["timestamp_status"] = st


def entry_raw(raw, env, key, value, item_states):
    """The key and entry fields of a t7 row into raw; returns (key tuple or None, Entry, attrs, media)."""
    if env is not None:
        raw["account"] = env.account
    k = message_key(key)
    if k is None:
        raw["key_state"] = "malformed"
    else:
        key_raw(raw, k)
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


def map_media(raw, media, env=None, features=()):
    """Attachments of the embedded TelegramMediaFile items, the media item extras, the action of a
    TelegramMediaAction; returns (every attachment, action Obj or None, action undecided). A media item's states are
    on its own entry (ruling T7d). Plan 4I6b: with media-detail-1 or media-detail-2 each decoded medium of a mapped
    class adds its flat detail to its entry (medium_detail)."""
    atts, action, undecided = [], None, False
    for cls, o, e, st in media:
        if st != "decoded":
            undecided = undecided or cls == "TelegramMediaAction"
            continue
        a, act = medium_item(cls, o, e, env, features)
        if a is not None:
            atts.append(a)
        if act is not None:
            if act == "undecided":
                undecided = True
            elif action is None:
                action = o
    if atts:  # the attachments are cut at 64, counted always and flagged when cut (every cap is counted)
        attachments_totals(raw, atts)
    return atts, action, undecided


def attachments_totals(raw, atts):
    raw["attachments_total"] = len(atts)
    if len(atts) > MAX_ITEMS:
        raw["attachments_truncated"] = True


def medium_item(cls, o, e, env, features):
    """The extras of one decoded medium on its entry e: a file's mime, size and name (and its attachment), an
    action's _rawValue, and the plan 4I6b detail of the features named. Returns (attachment or None, None | "ok" |
    "undecided" for an action)."""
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
        return (a or None), None
    if cls == "TelegramMediaAction":
        g = get(o, "_rawValue", T_I32)
        if g[0] == "ok":
            e["action"] = g[1]
            return None, "ok"
        if g[0] != "absent":
            e["action_state"] = FIND_STATE[g[0]]
            return None, "undecided"
        return None, None
    medium_detail(cls, o, e, env, features)
    return None, None


# ---------------------------------------------------------------- records (design 10)


def record(table, rowid, typ, time, time_end, times, body, summary, payload, file="any"):
    return {"table": table, "rowid": rowid, "file": file, "type": typ, "source_path": "", "time": time,
            "time_end": time_end, "times": times, "deleted": False, "summary": summary, "body": body, "payload": payload}


def map_location(e):
    """The entry of message.locations (plan 6E) of one map in raw: its coordinates, or why it has none."""
    whole = e.get("item_state", e.get("state")) == "decoded" and "live_period_state" not in e and "venue_state" not in e
    loc = {"kind": "live" if "live_period" in e else "unknown" if not whole else
           "venue" if e.get("venue_title") or e.get("venue_address") else "shared"}
    have = [k for k in ("latitude", "longitude") if k in e]
    if "coordinate_state" in e:
        loc["coordinate_state"] = "invalid"
    elif len(have) == 2:
        loc["latitude"], loc["longitude"] = e["latitude"], e["longitude"]
    else:
        loc["coordinate_state"] = "partial" if have else "missing"
    for key, src in (("accuracy_m", "accuracy_m"), ("name", "venue_title"), ("address", "venue_address")):
        if e.get(src) not in (None, ""):
            loc[key] = e[src]
    return loc


def map_t7(rowid, key, value, env, item_states, file="any", features=()):
    """The message or call record of one t7 row (design 10.1-10.3); features: the plan 4I6b mappings to apply (a
    subset of FEATURES; a call carries none of the message-level ones)."""
    raw = {}
    times = {}
    k, e, attrs, media = entry_raw(raw, env, key, value, item_states)
    f = e.f
    flags = f.get("flags")
    direction = "unknown" if flags is None else ("in" if flags & 4 else "out")
    map_attributes(raw, attrs, env, times)
    atts, action, action_undecided = map_media(raw, media, env, features)
    place_poll_rows(raw, "media")
    time = None
    if k is not None and not time_status(k[2]) and unit("key_timestamp") == "seconds":
        time = iso(k[2])
    if action is not None and val(action, "_rawValue", T_I32) == int(fact("action.raw.phone_call")):
        return map_call(rowid, k, raw, action, direction, time, file)
    # kind (design 10.1): needs the media and refs read whole
    if "media-refs" in features and f.get("media_refs"):
        ref_atts = resolve_refs(raw, k, f["media_refs"], env, features)
        place_poll_rows(raw, "media_refs")
        if ref_atts:  # a resolved file adds to attachments as an embedded one, after the embedded ones (design 6.4)
            atts = atts + ref_atts
            attachments_totals(raw, atts)
    if "site-elements" in features:
        entities_raw(raw, attrs, env)
        reactions_raw(raw, attrs, env)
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
        p["attachments"] = atts[:MAX_ITEMS]
    maps = [e for key in ("media", "media_refs") for e in raw.get(key, []) if e.get("class") == "TelegramMediaMap"]
    if maps:
        p["locations"] = [map_location(e) for e in maps]
    if "read-state" in features:
        read = read_raw(raw, k, direction, env)
        if read is not None:
            p["read"] = read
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


def map_t2(key, peer, env, file="any", features=()):
    """The contact record of a t2 row whose root class is TelegramUser (design 10.4), else None; and whether it is
    warned (no name, phone or username, none undecidable). Plan 4I6c: with about, a contact with a canonical user key
    takes its about text from t18 (about_raw)."""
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
    if "about" in features and env is not None and not key_state:
        about_raw(raw, key, env)
    p["raw"] = raw
    body = "\n".join(x for x in (display, phones[0] if phones else None, username) if x) or None
    warn = not (display or phones or username) and not stated
    if not (display or phones or ims):  # no identity and no name: the contact contract refuses it (a row warning)
        return None, "unmappable"
    return record("t2", key, "contact", None, None, {}, body, contact_summary(display, phones, ims), p, file), warn


# ---------------------------------------------------------------- plan 4I6b Stage B (design 4.2-4.9, 6.3-6.8; P2-P11)
# Written from the design, the plan's calls and vocabularies and the rows of facts.tsv, keys.tsv, sites.tsv and
# typehashes.tsv (plan 4I6b Task 5); no Go code was read. Each mapping applies only when its feature is named (P5).

FEATURES = ("media-refs", "site-elements", "media-detail-1", "media-detail-2", "read-state",
            "embedding-packed",  # plan 4I6c Task 2 (ruling Q13)
            "index-traces", "field-sites", "poll", "about",  # plan 4I6c Task 6 (design 7.4)
            "fts-content", "fts-residue")  # plan 4I6d Task 9 (design 7.4)
MAX_ENTITIES = 256
MAX_TEXT = 4 << 10  # descriptions, titles (C4)
T6_DIRECT, T6_REFERENCE = 0, 1  # facts.tsv layout.t6.direct type:int8=0, layout.t6.reference type:int8=1
T6_REFERENCE_LEN = 21
T14_KIND_LEN = {0: 25, 1: 53}  # facts.tsv layout.t14.entry.kind0 ;25, kind1 ;53 (ruling A5)
RESOLVED = ("resolved-direct", "resolved-embedded")
STAGE_B_FLAGS = ("trailing-bytes", "mixed-type-key", "nil-and-value", "duplicate-key")


def check_features(features):
    features = tuple(features)
    for f in features:
        if f not in FEATURES:
            raise SystemExit("unknown oracle feature %r (known: %s)" % (f, ",".join(FEATURES)))
    if "poll" in features and "field-sites" not in features:
        # the poll reads kn and rs at their field sites (design 6.5, 6.6): Task 9 switches field-sites on before Task 10
        raise SystemExit("the oracle feature poll needs field-sites")
    return features


def _load_class_rows():
    """class -> (hash, rendering, status) of every typehashes.tsv row."""
    _, rows = _tsv("typehashes.tsv")
    return {r[0]: (int(r[1], 16), r[2], r[3]) for r in rows}


def _load_sites():
    """(container, key) -> (element class, form) of the sites.tsv rows present at the pin (P3); the form (the last
    column, plan 4I6c) is array (a site array) or field (a field object decoded through a closure, design 6.5)."""
    head, rows = _tsv("sites.tsv")
    if head[-1] != "form":
        raise SystemExit("sites.tsv: the last column is %r, the oracle reads the form there" % head[-1])
    return {(r[0], r[1]): (r[2], r[-1]) for r in rows if r[3].endswith("@" + PIN)}


CLASS_ROWS = _load_class_rows()
SITES = _load_sites()


def element_state(container, key, stored, form="array"):
    """(element class, state) of one element of a site-typed array (design 6.3, Q4), or of a field object read at a
    field site (form field, plan 4I6c design 6.5): the site's class; its stored hash against the class's row: equal ->
    match; a nested-unverified rendering -> unverified-rendering whatever the stored hash (the rendering of a nested
    name is from memory, so the hash cannot be checked; the app ignores it, design 4.7); else element-hash-mismatch. A
    container without a pinned site row of that form -> no-site (never mapped)."""
    el, f = SITES.get((container, key), (None, None))
    if el is None or el not in CLASS_ROWS or f != form:
        return None, "no-site"
    h, rendering, _ = CLASS_ROWS[el]
    if rendering == "nested-unverified":
        return el, "unverified-rendering"
    return el, ("match" if stored == h else "element-hash-mismatch")


def find_typed(o, key, typ):
    """The app's typed lookup (design 4.6, facts.tsv lookup.typed, lookup.nil) over a whole object, never one copy
    picked: (kind, value, flags) with kind ok | absent | conflict | undecided. Copies of another non-Nil type are
    ignored (flag mixed-type-key); a Nil copy with no copy of typ is absent (NilFirst); a Nil copy and a copy of typ
    are conflict (flag nil-and-value); copies of typ that differ are conflict, agreeing ones ok (flag duplicate-key
    when more than one). A sealed object, or one whose read stopped, answers undecided unless its copies read whole
    already conflict."""
    flags = set()
    if o is None:
        return "absent", None, flags
    if o.sealed:
        return "undecided", None, flags
    kb = key.encode("utf-8")
    copies = [(t, v, enc) for k, t, v, enc in o.fields if k == kb]
    typed = [(v, enc) for t, v, enc in copies if t == typ]
    nils = [t for t, _, _ in copies if t == T_NIL]
    if any(t not in (typ, T_NIL) for t, _, _ in copies):
        flags.add("mixed-type-key")
    if len(typed) > 1:
        flags.add("duplicate-key")
    if typed and nils:
        flags.add("nil-and-value")
        return "conflict", None, flags
    if any(enc != typed[0][1] for _, enc in typed):
        return "conflict", None, flags
    if o.stopped:
        return "undecided", None, flags
    if not typed:
        return "absent", None, flags
    return "ok", typed[0][0], flags


class Keys:
    """Reads the keys of one object onto one flat output item: <out>_state for a key the view cannot give (conflict,
    undecided), and the flags gathered for value_flags (STAGE_B_FLAGS order) when done."""

    def __init__(self, item):
        self.item, self.flags = item, set()

    def get(self, o, key, typ, out):
        kind, v, fl = find_typed(o, key, typ)
        self.flags |= fl
        if kind == "ok":
            return v
        if kind in ("conflict", "undecided"):
            self.item[out + "_state"] = kind
        return None

    def want(self, o, key, typ, out):
        """get, and <out>_state absent for a key with no copy of typ (plan 4I6c: an absent key is stated, never an app
        default)."""
        kind, v, fl = find_typed(o, key, typ)
        self.flags |= fl
        if kind == "ok":
            return v
        self.item[out + "_state"] = kind
        return None

    def present(self, o, key, typ, out):
        """A presence key: True when a copy of typ is there, False when none is (NilFirst included)."""
        kind, _, fl = find_typed(o, key, typ)
        self.flags |= fl
        if kind in ("conflict", "undecided"):
            self.item[out + "_state"] = kind
            return None
        return kind == "ok"

    def done(self):
        add_flags(self.item, self.flags)


def add_flags(item, flags):
    have = set(item["value_flags"].split(",")) if item.get("value_flags") else set()
    have |= set(flags)
    if have:
        item["value_flags"] = ",".join(n for n in STAGE_B_FLAGS if n in have)


def gofloat(x):
    """A double as Go's encoding/json writes it: an integral value has no fraction (0, not 0.0)."""
    return int(x) if x.is_integer() and abs(x) < 1e21 else x


def double_hex(o, key):
    """The 8 stored bytes of a double key as one hex number (the IEEE bits, most significant first)."""
    for k, t, _, enc in o.fields:
        if k == key.encode("utf-8") and t == T_DOUBLE:
            return enc[::-1].hex()
    return None


def clean_cut(item, flag, b, limit):
    """CleanText at limit for the valid UTF-8 texts the fixtures hold: cut on a rune boundary past limit bytes, the
    cut text named flag in item.text_flags (comma-joined, sorted). Any other text is refused (never guessed)."""
    b = bytes(b)
    try:
        s = b.decode("utf-8")
    except UnicodeDecodeError:
        raise SystemExit("the oracle states only valid UTF-8 texts")
    if "\x00" in s:
        raise SystemExit("the oracle states no text with a NUL")
    if len(b) > limit:
        cut = limit
        while cut > 0 and (b[cut] & 0xC0) == 0x80:
            cut -= 1
        s = b[:cut].decode("utf-8")
        names = set(item["text_flags"].split(",")) if item.get("text_flags") else set()
        item["text_flags"] = ",".join(sorted(names | {flag}))
    return s


def text_key(item, keys, o, key, out, limit):
    v = keys.get(o, key, T_STR, out)
    if v is not None:
        t = clean_cut(item, out, v, limit)
        if t:
            item[out] = t


def ident_key(item, keys, o, key, out):
    v = keys.get(o, key, T_STR, out)
    if v is not None:
        t = ident(item, out, v)
        if t:
            item[out] = t


def media_id(b):
    """(namespace, id) of a 12-byte MediaId (facts.tsv layout.media_id: int32le, int64le), else None."""
    if b is None or len(b) != 12:
        return None
    return struct.unpack("<iq", bytes(b))


# ---------------------------------------------------------------- media detail (design 6.5, P2: flat keys)


def medium_detail(cls, o, item, env, features):
    """The flat detail of one decoded medium of a mapped class on its item (media-detail-1: image, map, contact, dice,
    story; media-detail-2: webpage; poll detail is 4I6c's, ruling T2a). Never asked for: a resource object (only
    resource_present), itd, th (ruling A3), rf, prf, em, ipd, ip, gos, goa, the map's adr and pnr (ruling T2d)."""
    keys = Keys(item)
    if "media-detail-1" in features:
        if cls == "TelegramMediaImage":
            image_detail(o, item, keys)
        elif cls == "TelegramMediaMap":
            map_detail(o, item, keys)
        elif cls == "TelegramMediaContact":
            text_key(item, keys, o, "n.f", "first_name", MAX_NAME)
            text_key(item, keys, o, "n.l", "last_name", MAX_NAME)
            ident_key(item, keys, o, "pn", "phone")
            p = keys.get(o, "p", T_I64, "peer")
            if p is not None:
                peer_into(item, "peer", p, env)
            vc = keys.get(o, "vc", T_STR, "vcard")
            if vc is not None:
                item["vcard_len"], item["vcard_sha256"] = len(vc), hashlib.sha256(vc).hexdigest()
        elif cls == "TelegramMediaDice":
            text_key(item, keys, o, "e", "emoji", MAX_NAME)
            v = keys.get(o, "v", T_I32, "value")
            if v is not None:
                item["value"] = v
        elif cls == "TelegramMediaStory":
            p = keys.get(o, "pid", T_I64, "peer")
            if p is not None:
                peer_into(item, "peer", p, env)
            sid = keys.get(o, "sid", T_I32, "story_id")
            if sid is not None:
                item["story_id"] = sid
            m = keys.get(o, "mns", T_BOOL, "is_mention")
            if m is not None:
                item["is_mention"] = m != 0
    if "media-detail-2" in features and cls == "TelegramMediaWebpage":
        webpage_detail(o, item, keys)
    if "poll" in features and cls == "TelegramMediaPoll":
        poll_detail(o, item, keys, env)
    keys.done()


def image_detail(o, item, keys):
    """image_id_namespace, image_id; representations_total; largest_width, largest_height (the representation of the
    largest dx*dy among the decoded TelegramMediaImageRepresentation elements with dx and dy; ties keep the first);
    has_video (vid present); flags and flag_labels (facts image.flag.<bit>); resource_present. Plan 4I6b Task 8 fix
    round 1 (rulings T8a, T8c): an element is undecidable when it is sealed or its class is not decided (it may be a
    representation), or when it is a representation whose dx, dy or r is conflict or undecided; an element of another
    decided class is no representation. largest_state undecided (no size) when any element is undecidable or there
    are elements and none gives a size; resource_present True once a representation holds an r object, else
    resource_present_state undecided when any element is undecidable, else False. The representation keys' flags
    join the image's value_flags. No attachment (Q9)."""
    mid = keys.get(o, "i", T_BYTES, "image_id")
    if mid is not None:
        m = media_id(mid)
        if m is None:
            item["image_id_state"] = "malformed"
        else:
            item["image_id_namespace"], item["image_id"] = m
    reps = keys.get(o, "r", T_OBJS, "representations")
    if reps is not None:
        item["representations_total"] = len(reps)
        best, res, undecidable = None, False, False
        for r in reps:
            cls, st = class_of(r.hash)
            if r.sealed or st != "decoded":
                undecidable = True
                continue
            if cls != "TelegramMediaImageRepresentation":
                continue
            rk, _, rfl = find_typed(r, "r", T_OBJ)
            dxk, dxv, xfl = find_typed(r, "dx", T_I32)
            dyk, dyv, yfl = find_typed(r, "dy", T_I32)
            keys.flags |= rfl | xfl | yfl
            res = res or rk == "ok"
            if any(k in ("conflict", "undecided") for k in (rk, dxk, dyk)):
                undecidable = True
            if dxk == "ok" and dyk == "ok" and (best is None or dxv * dyv > best[0] * best[1]):
                best = (dxv, dyv)
        if best is not None and not undecidable:
            item["largest_width"], item["largest_height"] = best
        elif reps:
            item["largest_state"] = "undecided"
        if res:
            item["resource_present"] = True
        elif undecidable:
            item["resource_present_state"] = "undecided"
        else:
            item["resource_present"] = False
    hv = keys.present(o, "vid", T_OBJ, "has_video")
    if hv is not None:
        item["has_video"] = hv
    fl = keys.get(o, "fl", T_I32, "flags")
    if fl is not None:
        item["flags"] = fl
        labels = [FACTS["image.flag.%d" % b] for b in range(32) if fl & (1 << b) and "image.flag.%d" % b in FACTS]
        if labels:
            item["flag_labels"] = ",".join(labels)


def map_detail(o, item, keys):
    """latitude, longitude as stored (never rounded); NaN, an infinity or a value outside +-90/+-180 -> coordinate_state
    invalid and latitude_hex/longitude_hex of the 8 stored bytes, no double; accuracy_m, heading, live_period with
    live_period_unit (facts unit.map_live_period); venue_title, venue_address, venue_provider, venue_id, venue_type from
    a decoded MapVenue (else venue_state: the class word when the class is not decided, sealed for a sealed object,
    class-mismatch for another decided class; plan 4I6b Task 8 fix round 1, M1). Q10: nothing leaves raw."""
    la = keys.get(o, "la", T_DOUBLE, "latitude")
    lo = keys.get(o, "lo", T_DOUBLE, "longitude")
    bad = any(v is not None and not math.isfinite(v) for v in (la, lo)) or (la is not None and abs(la) > 90) or (
        lo is not None and abs(lo) > 180)
    if bad:
        item["coordinate_state"] = "invalid"
        for v, key, out in ((la, "la", "latitude"), (lo, "lo", "longitude")):
            if v is not None:
                item[out + "_hex"] = double_hex(o, key)
    else:
        if la is not None:
            item["latitude"] = gofloat(la)
        if lo is not None:
            item["longitude"] = gofloat(lo)
    acc = keys.get(o, "acc", T_DOUBLE, "accuracy_m")
    if acc is not None:
        if math.isfinite(acc):
            item["accuracy_m"] = gofloat(acc)
        else:
            item["accuracy_m_state"], item["accuracy_m_hex"] = "invalid", double_hex(o, "acc")
    h = keys.get(o, "hdg", T_I32, "heading")
    if h is not None:
        item["heading"] = h
    bt = keys.get(o, "bt", T_I32, "live_period")
    if bt is not None:
        item["live_period"], item["live_period_unit"] = bt, unit("map_live_period")
    ve = keys.get(o, "ve", T_OBJ, "venue")
    if ve is not None:
        vcls, vst = class_of(ve.hash)
        if vst != "decoded":
            item["venue_state"] = vst
        elif ve.sealed:
            item["venue_state"] = "sealed"
        elif vcls != "MapVenue":
            item["venue_state"] = "class-mismatch"
        else:
            text_key(item, keys, ve, "ti", "venue_title", MAX_TEXT)
            text_key(item, keys, ve, "ad", "venue_address", MAX_TEXT)
            ident_key(item, keys, ve, "pr", "venue_provider")
            ident_key(item, keys, ve, "id", "venue_id")
            ident_key(item, keys, ve, "ty", "venue_type")


def webpage_detail(o, item, keys):
    """webpage_id_namespace, webpage_id; content_state (facts webpage.content.0 for ct 0, webpage.content.1 for any
    other; ct not readable -> content_state_state and nothing more); pending: pending_url, pending_date with
    pending_date_unit; loaded: url, display_url, type (identifiers, never cut), site_name, author (1 KiB), title,
    description (4 KiB, cut and named in the item's text_flags), duration with duration_unit, has_image, has_file,
    has_story (presence only: im, fi and stry are never walked)."""
    mid = keys.get(o, "i", T_BYTES, "webpage_id")
    if mid is not None:
        m = media_id(mid)
        if m is None:
            item["webpage_id_state"] = "malformed"
        else:
            item["webpage_id_namespace"], item["webpage_id"] = m
    ct = keys.get(o, "ct", T_I32, "content_state")
    if ct is None:
        item.setdefault("content_state_state", "undecided")
        return
    item["content_state"] = fact("webpage.content.0") if ct == 0 else fact("webpage.content.1")
    if ct == 0:
        ident_key(item, keys, o, "pendingUrl", "pending_url")
        d = keys.get(o, "pendingDate", T_I32, "pending_date")
        if d is not None:
            item["pending_date"], item["pending_date_unit"] = d, unit("webpage_pending_date")
        return
    ident_key(item, keys, o, "u", "url")
    ident_key(item, keys, o, "d", "display_url")
    ident_key(item, keys, o, "ty", "type")
    text_key(item, keys, o, "ws", "site_name", MAX_NAME)
    text_key(item, keys, o, "ti", "title", MAX_TEXT)
    text_key(item, keys, o, "tx", "description", MAX_TEXT)
    text_key(item, keys, o, "au", "author", MAX_NAME)
    du = keys.get(o, "du", T_I32, "duration")
    if du is not None:
        item["duration"], item["duration_unit"] = du, unit("webpage_duration")
    for key, out in (("im", "has_image"), ("fi", "has_file"), ("stry", "has_story")):
        v = keys.present(o, key, T_OBJ, out)
        if v is not None:
            item[out] = v


# ---------------------------------------------------------------- referenced media through t6 (design 6.4, P9-P11)


def media_key(ns, i):
    """The 12-byte t6 key (facts.tsv layout.t6.key: namespace int32be, id int64be)."""
    return struct.pack(">iq", ns, i)


def read_media_entry(v):
    """A t6 value (facts.tsv layout.t6.direct, layout.t6.reference): ("direct", object bytes, ref_count or None,
    trailing) | ("reference", (peer, namespace, id, timestamp), trailing) | ("stop", word) with the word
    truncated | malformed | unknown-kind (an entry type no pinned writer writes, ruling T3a). A Direct entry whose
    length and object read resolves without its count (P9)."""
    b = bytes(v)
    if not b:
        return ("stop", "truncated")
    if b[0] == T6_DIRECT:
        if len(b) < 5:
            return ("stop", "truncated")
        ln = struct.unpack_from("<i", b, 1)[0]
        if ln < 0:
            return ("stop", "malformed")
        if 5 + ln > len(b):
            return ("stop", "truncated")
        rest = b[5 + ln:]
        rc = struct.unpack_from("<i", rest, 0)[0] if len(rest) >= 4 else None
        return ("direct", b[5:5 + ln], rc, len(rest) > 4)
    if b[0] == T6_REFERENCE:
        if len(b) < T6_REFERENCE_LEN:
            return ("stop", "truncated")
        return ("reference", struct.unpack_from("<qiii", b, 1), len(b) > T6_REFERENCE_LEN)
    return ("stop", "unknown-kind")


def describe_medium(o, stop, entry):
    """class, hash and item_state of a resolved medium on its ref entry (the media item fields of entry_raw)."""
    if o is not None:
        cls, st = class_of(o.hash)
        entry["hash"] = "0x%08x" % o.hash
        if cls is not None:
            entry["class"] = cls
        if stop is not None:
            st = KIND_STATE[stop.kind]
    else:
        cls, st = None, KIND_STATE[stop.kind]
    entry["item_state"] = st
    return cls, st


def resolve_refs(raw, k, refs, env, features):
    """raw.media_refs with a state per ref (design 6.4 under P2 and the plan's vocabulary), raw.media_ref_state, and
    the attachments of the resolved files in ref order. Per ref, in order: a ref equal to an earlier one ->
    duplicate-ref (no lookup, nothing mapped); the typed pass -> not-joined-recovered; t6 absent ->
    media-table-absent; no row -> no-media-row; two rows -> ambiguous-row; a value that is no BLOB -> null |
    type-mismatch; an entry stop -> its word. A Direct entry -> resolved-direct, source t6, ref_count (or
    ref_count_state truncated), value_flags trailing-bytes for bytes past the count; its object is described (class,
    hash, item_state) and mapped as an embedded medium. A Reference -> the embedding_* keys of its index
    (embedding_peer an address, or the packed id with embedding_peer_state: as embedding_peer_packed under the feature
    embedding-packed, plan 4I6c), then: the message's own index -> self-reference (no lookup); its t7 row absent ->
    embedding-message-absent; present: the decoded medium whose i (12-byte MediaId) equals the ref ->
    resolved-embedded, source t6-embedded, mapped; none -> embedded-media-absent, or undecided when the embedding
    entry's media were not read whole, a medium was not read whole or its i is unreadable, or two media match. One
    hop: a Reference never leads to another t6 read. media_refs lists the first 64 refs (media_refs_total and
    media_refs_truncated when more); every ref is resolved and counted. media_ref_state: resolved (every ref that is
    not a duplicate), partial, none-resolved, or not-joined-recovered.
    raw.media_refs_lookup_state undecided only for a lookup that failed (never in a committed fixture: the oracle reads
    the store whole)."""
    entries, atts, seen = [], [], set()
    for ns, i in refs:
        e = {"namespace": ns, "id": i}
        entries.append(e)
        if (ns, i) in seen:
            e["state"] = "duplicate-ref"
            continue
        seen.add((ns, i))
        if env is None:
            e["state"] = NOT_JOINED
            continue
        a = resolve_ref(e, k, ns, i, env, features)
        if a is not None:
            atts.append(a)
    raw["media_refs"] = entries[:MAX_ITEMS]
    if len(entries) > MAX_ITEMS:
        raw["media_refs_total"], raw["media_refs_truncated"] = len(entries), True
    if env is None:
        raw["media_ref_state"] = NOT_JOINED
        return []
    counted = [e["state"] for e in entries if e["state"] != "duplicate-ref"]
    n = sum(1 for s in counted if s in RESOLVED)
    raw["media_ref_state"] = "resolved" if n == len(counted) else ("none-resolved" if n == 0 else "partial")
    return atts


def resolve_ref(e, k, ns, i, env, features):
    if env.t6 is None:
        e["state"] = "media-table-absent"
        return None
    rows = env.t6.get(media_key(ns, i), [])
    if not rows:
        e["state"] = "no-media-row"
        return None
    if len(rows) > 1:
        e["state"] = "ambiguous-row"
        return None
    v = rows[0]
    if v is None or isinstance(v, (str, int, float)):
        e["state"] = "null" if v is None else "type-mismatch"
        return None
    r = read_media_entry(v)
    if r[0] == "stop":
        e["state"] = r[1]
        return None
    if r[0] == "direct":
        _, obj, rc, trailing = r
        e["state"], e["source"] = "resolved-direct", "t6"
        if rc is None:
            e["ref_count_state"] = "truncated"
        else:
            e["ref_count"] = rc
        if trailing:
            add_flags(e, {"trailing-bytes"})
        o, stop, _ = read_root(obj)
        return map_resolved(o, stop, e, env, features)
    _, (peer, rns, rid, rts), trailing = r
    if trailing:
        add_flags(e, {"trailing-bytes"})
    a = peer_address(peer, env, e, "embedding_peer_class_state")
    if a:
        e["embedding_peer"] = a
    else:
        # plan 4I6c (ruling Q13): embedding_peer is an address only; a peer with none keeps its packed id beside it
        e["embedding_peer_packed" if "embedding-packed" in features else "embedding_peer"] = peer
        peer_state_into(e, "embedding_peer", peer)
    e["embedding_namespace"], e["embedding_id"], e["embedding_timestamp"] = rns, rid, rts
    if k is not None and (k[0], k[1], k[2], k[3]) == (peer, rns, rts, rid):
        e["state"] = "self-reference"  # the app returns .Embed there: a stored self-reference is not the pinned writer's
        return None
    ev = env.t7.get(struct.pack(">qiii", peer, rns, rts, rid))
    if ev is None:
        e["state"] = "embedding-message-absent"
        return None
    found, undecided = [], False
    if not isinstance(ev, bytes):
        undecided = True
    else:
        emb = read_entry(ev)
        if "media" not in emb.f:
            undecided = True
        else:
            for it in emb.f["media"]:
                o, stop, _ = read_root(it)
                if o is None or stop is not None or o.sealed:
                    undecided = True
                    continue
                kind, b, _ = find_typed(o, "i", T_BYTES)
                if kind == "absent":
                    continue
                m = media_id(b) if kind == "ok" else None
                if m is None:
                    undecided = True
                elif m == (ns, i):
                    found.append(o)
    if len(found) == 1 and not undecided:
        e["state"], e["source"] = "resolved-embedded", "t6-embedded"
        return map_resolved(found[0], None, e, env, features)
    e["state"] = "undecided" if (undecided or found) else "embedded-media-absent"
    return None


def map_resolved(o, stop, e, env, features):
    """A resolved medium on its ref entry, as an embedded medium: class, hash, item_state, then a decoded medium's
    extras (a file's mime, size, name and its attachment) and the detail of the features named."""
    cls, st = describe_medium(o, stop, e)
    if st != "decoded":
        return None
    a, _ = medium_item(cls, o, e, env, features)
    return a


def unreferenced_media(v, env):
    """The note t6_unreferenced (B2, Q8) and its certainty (plan 4I6b Task 6 fix round 1, ruling T6d): the live t6
    rows whose key no live t7 row names in its media_refs (a key that is not a 12-byte BLOB can never be named, so it
    counts; a phone call's refs name keys too), and whether that count is an upper bound: True when a live t7 value is
    not a BLOB or a live entry stopped before its media_refs (the keys such a message names are unknown). The oracle
    reads the store whole, so its count is never undecided."""
    named, upper = set(), False
    for _, _, val in v["t7"]:
        if not isinstance(val, (bytes, memoryview)):
            upper = True
            continue
        f = read_entry(bytes(val)).f
        if "media_refs" not in f:
            upper = True
        for ns, i in f.get("media_refs", []):
            named.add(media_key(ns, i))
    n = sum(len(vals) for key, vals in env.t6.items() if not (isinstance(key, bytes) and len(key) == 12 and key in named))
    return n, upper


# ---------------------------------------------------------------- entities and reactions (design 6.3, 6.6, 6.7)


def site_items(o, container, key, env, build, flags, name):
    """(entries, None) of the elements of a site-typed array, (None, state) when the array key cannot be read, (None,
    None) when it is absent. Each entry is {index, element_hash_state, ...build's keys}, or {index, state
    element-hash-mismatch | no-site, hash} with nothing of the element mapped. The flags of the array key's typed lookup
    join flags[name] (stated as raw.<name>_value_flags, Task 7 fix round 1)."""
    kind, elems, fl = find_typed(o, key, T_OBJS)
    flags.setdefault(name, set()).update(fl)
    if kind in ("conflict", "undecided"):
        return None, kind
    if kind == "absent":
        return None, None
    out = []
    for n, el in enumerate(elems):
        _, st = element_state(container, key, el.hash)
        if st in ("element-hash-mismatch", "no-site"):
            out.append({"index": n, "state": st, "hash": "0x%08x" % el.hash})
            continue
        item = {"index": n, "element_hash_state": st}
        keys = Keys(item)
        build(el, item, keys, env)
        keys.done()
        out.append(item)
    return out, None


def put_list_flags(raw, flags):
    """raw.<list>_value_flags of every list whose array key's copies were flagged, beside its list or its state."""
    for name, fl in flags.items():
        add_flags_to(raw, name + "_value_flags", fl)


def add_flags_to(raw, key, fl):
    if fl:
        raw[key] = ",".join(n for n in STAGE_B_FLAGS if n in fl)


def entity_item(el, item, keys, env):
    """One MessageTextEntity (design 4.8, 6.6): type (facts entity.type.<n>, else unknown:<n>; type_state when the
    view cannot give _rawValue, undecided when it is absent), start and end as stored (range_state invalid for a
    negative or reversed range), url (TextUrl, never cut), mention (TextMention: an address, else mention_packed with
    mention_peer_state), language (Pre), custom_emoji_id (CustomEmoji, decimal), date with date_unit (FormattedDate),
    collapsed (BlockQuote). No text is sliced by an entity."""
    t = keys.get(el, "_rawValue", T_I32, "type")
    if t is not None:
        item["type"] = FACTS.get("entity.type.%d" % t) or "unknown:%d" % t
    elif "type_state" not in item:
        item["type_state"] = "undecided"
    s = keys.get(el, "start", T_I32, "start")
    e = keys.get(el, "end", T_I32, "end")
    if s is not None:
        item["start"] = s
    if e is not None:
        item["end"] = e
    if (s is not None and s < 0) or (e is not None and e < 0) or (s is not None and e is not None and s > e):
        item["range_state"] = "invalid"
    if t == 9:
        text_key(item, keys, el, "language", "language", MAX_NAME)
    elif t == 10:
        ident_key(item, keys, el, "url", "url")
    elif t == 11:
        p = keys.get(el, "peerId", T_I64, "mention")
        if p is not None:
            peer_into(item, "mention", p, env)
    elif t == 14:
        c = keys.get(el, "cl", T_BOOL, "collapsed")
        if c is not None:
            item["collapsed"] = c != 0
    elif t == 18:
        f = keys.get(el, "f", T_I64, "custom_emoji_id")
        if f is not None:
            item["custom_emoji_id"] = str(f)
    elif t == 19:
        d = keys.get(el, "date", T_I32, "date")
        if d is not None:
            item["date"], item["date_unit"] = d, unit("entity_date")


def _attr_lists(attrs, cls_name, build):
    """The built values of the decoded attributes of one class, and the state that bars them: undecided (one not
    decoded, or its array unreadable) or conflict (two that differ, the 4I6 I4 rule)."""
    got, state = [], None
    for cls, o, _, st in attrs:
        if cls != cls_name:
            continue
        if st != "decoded":
            state = "undecided"
            continue
        v, bad = build(o)
        if bad:
            state = state or bad
            continue
        got.append(v)
    if state is None and any(x != got[0] for x in got):
        state = "conflict"
    return got, state


def _put_list(raw, key, items, cap=MAX_ITEMS):
    """A site list read whole: <key>_total (0 included), the first cap entries, <key>_truncated when cut."""
    if items is None:
        return
    raw[key + "_total"] = len(items)
    if items:
        raw[key] = items[:cap]
    if len(items) > cap:
        raw[key + "_truncated"] = True


def entities_raw(raw, attrs, env):
    """raw.entities from the TextEntitiesMessageAttribute items (design 6.6): at most 256, raw.entities_total,
    raw.entities_truncated when cut, raw.entities_offset_unit (facts entity.offset_unit) beside a non-empty list. An
    attribute not decoded or whose array the view cannot give -> raw.entities_state undecided; two whose lists differ
    -> conflict; then no list. The flags of the entities key's typed lookup, over every copy read, are
    raw.entities_value_flags (Task 7 fix round 1)."""

    flags = {}

    def build(o):
        items, bad = site_items(o, "TextEntitiesMessageAttribute", "entities", env, entity_item, flags, "entities")
        return items or [], bad

    got, state = _attr_lists(attrs, "TextEntitiesMessageAttribute", build)
    put_list_flags(raw, flags)
    if state is not None:
        raw["entities_state"] = state
    elif got:
        _put_list(raw, "entities", got[0], MAX_ENTITIES)
        if got[0]:
            raw["entities_offset_unit"] = fact("entity.offset_unit")


def reaction_value(el, item, keys):
    """value emoji:<cleaned v> | paid (star present) | custom:<cfid>, in that order (design 4.8); a key the view cannot
    give -> value_state conflict | undecided; none of them -> value_state undecided."""
    for key, typ in (("v", T_STR), ("star", T_I64), ("cfid", T_I64)):
        kind, v, fl = find_typed(el, key, typ)
        keys.flags |= fl
        if kind in ("conflict", "undecided"):
            item["value_state"] = kind
            return
        if kind == "ok":
            item["value"] = ("emoji:" + clean_cut(item, "value", v, MAX_NAME)) if key == "v" else (
                "paid" if key == "star" else "custom:%d" % v)
            return
    item["value_state"] = "undecided"


def result_item(el, item, keys, env):
    reaction_value(el, item, keys)
    c = keys.get(el, "c", T_I32, "count")
    if c is not None:
        item["count"] = c
    kind, v, fl = find_typed(el, "cord", T_I32)
    keys.flags |= fl
    if kind == "absent":
        kind, v, fl = find_typed(el, "s", T_I32)  # the legacy chosen order (design 4.8)
        keys.flags |= fl
    if kind == "ok":
        item["chosen_order"] = v
    elif kind != "absent":
        item["chosen_order_state"] = kind


def recent_item(el, item, keys, env):
    reaction_value(el, item, keys)
    p = keys.get(el, "p", T_I64, "peer")
    if p is not None:
        peer_into(item, "peer", p, env)
    for key, out in (("l", "large"), ("u", "unseen"), ("my", "mine")):
        v = keys.get(el, key, T_I32, out)
        if v is not None:
            item[out] = v != 0
    ts = keys.get(el, "ts", T_I32, "time")
    if ts is not None:
        item["time"], item["time_unit"] = ts, unit("reaction_time")


def top_item(el, item, keys, env):
    p = keys.get(el, "p", T_I64, "peer")
    if p is not None:
        peer_into(item, "peer", p, env)
    c = keys.get(el, "c", T_I32, "count")
    if c is not None:
        item["count"] = c
    for key, out in (("t", "top"), ("m", "mine"), ("anon", "anonymous")):
        v = keys.get(el, key, T_BOOL, out)
        if v is not None:
            item[out] = v != 0


def pending_item(el, item, keys, env):
    """A pending reaction is listed; its value is not mapped (ruling T2d: val is a field object decoded through a
    closure)."""


def reactions_raw(raw, attrs, env):
    """From a decoded ReactionsMessageAttribute (design 6.7 under P2): raw.reactions_results ({index,
    element_hash_state, value | value_state, count, chosen_order}), raw.reactions_recent ({index, element_hash_state,
    value, peer, large, unseen, mine, time, time_unit}), raw.reactions_top ({index, element_hash_state, peer, count,
    top, mine, anonymous}), each at most 64 with <list>_total and <list>_truncated, raw.reactions_can_view_list (vl),
    raw.reactions_is_tags (tg); two that differ -> raw.reactions_state conflict, one not decoded -> undecided. A
    PendingReactionsMessageAttribute gives raw.pending_reactions ({index, element_hash_state}, the value not mapped,
    ruling T2d) and raw.pending_state local-not-sent, never merged into the results. No peer becomes a participant.
    The flags of each array key's typed lookup, over every copy read, are raw.<list>_value_flags (Task 7 fix round 1)."""
    flags = {}

    def build(o):
        out = {}
        keys = Keys(out)
        for key in ("r", "rp", "tp"):
            items, bad = site_items(o, "ReactionsMessageAttribute", key, env,
                                    {"r": result_item, "rp": recent_item, "tp": top_item}[key], flags,
                                    {"r": "reactions_results", "rp": "reactions_recent", "tp": "reactions_top"}[key])
            if bad:
                return None, bad
            out[key] = items
        for key, name in (("vl", "reactions_can_view_list"), ("tg", "reactions_is_tags")):
            v = keys.get(o, key, T_BOOL, name)
            if v is not None:
                out[name] = v != 0
        return out, None

    got, state = _attr_lists(attrs, "ReactionsMessageAttribute", build)
    if state is not None:
        raw["reactions_state"] = state
    elif got:
        r = dict(got[0])
        for key, name in (("r", "reactions_results"), ("rp", "reactions_recent"), ("tp", "reactions_top")):
            _put_list(raw, name, r.pop(key))
        raw.update(r)

    def pending(o):
        items, bad = site_items(o, "PendingReactionsMessageAttribute", "reac", env, pending_item, flags, "pending_reactions")
        return items or [], bad

    got, state = _attr_lists(attrs, "PendingReactionsMessageAttribute", pending)
    if state is not None:
        raw["pending_reactions_state"] = state
    elif got:
        _put_list(raw, "pending_reactions", got[0])
        raw["pending_state"] = "local-not-sent"
    put_list_flags(raw, flags)


# ---------------------------------------------------------------- read state from t14 (design 4.3, 6.8; P10, F12)


def read_states(v):
    """The states of one t14 value (facts.tsv layout.t14.entry.kind0/kind1): ("ok", {namespace: state | "conflict"})
    or ("stop", word) with the word undecided (no BLOB, a short value, a count past the bytes at 25 bytes per entry, a
    cut entry) or unknown-kind (a kind no pinned writer writes, ruling T3a); any stop states every message of the peer
    (F12), whatever states were read before it. A namespace twice -> conflict for that namespace only. Bytes past the
    last entry are not stated."""
    if not isinstance(v, bytes) or len(v) < 4:
        return ("stop", "undecided")
    n = struct.unpack_from("<i", v, 0)[0]
    if n < 0 or n * T14_KIND_LEN[0] > len(v) - 4:
        return ("stop", "undecided")
    at, out = 4, {}
    for _ in range(n):
        if at + 5 > len(v):
            return ("stop", "undecided")
        ns, kind = struct.unpack_from("<ib", v, at)
        if kind not in T14_KIND_LEN:
            return ("stop", "unknown-kind")
        if at + T14_KIND_LEN[kind] > len(v):
            return ("stop", "undecided")
        if kind == 0:
            mi, mo, mk, cnt, fl = struct.unpack_from("<iiiii", v, at + 5)
            st = {"kind": "id", "max_incoming_id": mi, "max_outgoing_id": mo, "max_known_id": mk, "unread_count": cnt,
                  "marked_unread": fl & 1 != 0}
        else:
            its, ipeer, ins, iid, ots, opeer, ons, oid, cnt, fl = struct.unpack_from("<iqiiiqiiii", v, at + 5)
            st = {"kind": "index", "max_incoming": {"timestamp": its, "namespace": ins, "id": iid, "peer": ipeer},
                  "max_outgoing": {"timestamp": ots, "namespace": ons, "id": oid, "peer": opeer},
                  "unread_count": cnt, "marked_unread": fl & 1 != 0}
        out[ns] = "conflict" if ns in out else st
        at += T14_KIND_LEN[kind]
    return ("ok", out)


def is_read(st, k, outgoing):
    """The app's predicate (facts.tsv read.predicate.id, read.predicate.index; order.message_index): id-based mark >= id;
    index-based mark >= the message's index in (timestamp, namespace, id, packed peer) order."""
    if st["kind"] == "id":
        return st["max_outgoing_id" if outgoing else "max_incoming_id"] >= k[3]
    m = st["max_outgoing" if outgoing else "max_incoming"]
    return (m["timestamp"], m["namespace"], m["id"], m["peer"]) >= (k[2], k[1], k[3], k[0])


def read_raw(raw, k, direction, env):
    """Message.read and the read keys (design 6.8 under P2, Q5, Q6): the typed pass -> read_state
    not-joined-recovered; a key that is not 20 bytes or whose peer is not canonical (or .max) -> nothing (no peer to
    look up); no t14 table -> no-read-state-table; no row for the peer -> no-read-state-row; a value that stops ->
    its word; no state for the message's namespace -> no-namespace-state (the app reads it as unread: never asserted);
    a namespace twice -> conflict; a decided state with the direction not read -> undecided. Else read_basis
    peer-read-state and read_marks (an object at level 3; an index mark is {timestamp, namespace, id, peer} with the
    packed peer); incoming -> read (returned), outgoing -> raw.read_by_peer with no read. marked_unread never changes
    read."""
    if env is None:
        raw["read_state"] = NOT_JOINED
        return None
    if k is None:
        return None
    _, _, mx, canon = split_peer(k[0])
    if mx or not canon:
        return None
    if env.t14 is None:
        raw["read_state"] = "no-read-state-table"
        return None
    if k[0] not in env.t14:
        raw["read_state"] = "no-read-state-row"
        return None
    r = read_states(env.t14[k[0]])
    if r[0] == "stop":
        raw["read_state"] = r[1]
        return None
    st = r[1].get(k[1])
    if st is None:
        raw["read_state"] = "no-namespace-state"
        return None
    if st == "conflict":
        raw["read_state"] = "conflict"
        return None
    if direction not in ("in", "out"):
        raw["read_state"] = "undecided"
        return None
    raw["read_basis"], raw["read_marks"] = "peer-read-state", dict(st)
    if direction == "out":
        raw["read_by_peer"] = is_read(st, k, True)
        return None
    return is_read(st, k, False)


# ---------------------------------------------------------------- plan 4I6c Stage C (design 4.1-4.6, 6.3, 6.5-6.7)
# Written from the design, the plan's calls P4 and P6-P9, its state vocabularies and the rows of facts.tsv, keys.tsv,
# sites.tsv and typehashes.tsv (plan 4I6c Task 6); no Go code was read. Each mapping applies only when its feature is
# named (P5): index-traces (the typed pass over t4), field-sites (the closure rule, read by poll), poll, about.

T4_KEY_LEN, T4_ENTRY_LEN = 16, 5  # facts.tsv layout.t4.key (8 + 4 + 4 bytes), layout.t4.value (flags, timestamp)
T4_TYPE_MASK, T4_INCOMING = 1, 2  # facts.tsv layout.t4.flags: bit 0 the entry type (0 a message), bit 1 incoming
MAX_POLL_ROWS = 64  # raw.poll_options and raw.poll_recent_voters, per poll
TRACE_REASONS = {
    "key": "message-index row: the key is not a 16-byte BLOB; it names no message",
    "value": "message-index row: the value is not a 5-byte index entry",
    "type": "message-index entry type %d is not a message entry of the pinned writer",
    "superseded": "message-index trace of a live message: its key is in the live t4 (an earlier version freed by a "
                  "timestamp update or a re-insert)",
    "undecided": "message-index row: live index state undecided",
    "t7-live": "message-index trace of a live message: its t7 key is live",
    "differs": "Postbox table t4 differs from the pinned definition",
    "unreadable": "Postbox table t4 could not be read",
}


def table_check(con, name):
    """shape_check of the Postbox table name against its facts.tsv ddl form, from table.keytype.<name> and
    table.compact.<name>."""
    compact = fact("table.compact." + name) == "without-rowid"
    return shape_check(con, name, fact("ddl.%s%s" % (fact("table.keytype." + name), ".compact" if compact else "")).replace(
        "<id>", name[1:]))


def shape_check(con, name, form):
    """None when the live table name has the columns, types and keys the statement form creates, and its rowid form, else
    "absent", ("differs", why) or ("unreadable", why) (a read of the schema, of its definition or of any row fails: a
    damaged page)."""
    try:
        if con.execute("select 1 from sqlite_master where type = 'table' and name = ? collate nocase", (name,)).fetchone() is None:
            return "absent"
    except sqlite3.DatabaseError as e:
        return ("unreadable", str(e))

    def has_rowid(c):
        try:
            c.execute("select rowid from %s limit 0" % name)
            return True
        except sqlite3.OperationalError:
            return False

    ref = sqlite3.connect(":memory:")
    try:
        ref.execute(form)
        want, want_rowid = list(ref.execute("pragma table_xinfo(%s)" % name)), has_rowid(ref)
    finally:
        ref.close()
    try:
        got = list(con.execute("pragma table_xinfo(%s)" % name))
        if got != want:
            return ("differs", "columns %s, pinned %s" % (got, want))
        rowid = has_rowid(con)
        if rowid != want_rowid:
            return ("differs", "a rowid table" if rowid else "a WITHOUT ROWID table")
        for _ in con.execute("select * from %s" % name):
            pass
    except sqlite3.DatabaseError as e:
        return ("unreadable", str(e))
    return None


def index_check(db, wal):
    """The store check of t4 on the live view (design 6.3.2): None (as pinned, or absent: the host then delivers no t4
    row, ruling C6) or the reason every recovered t4 row is unmapped with (differs | could not be read)."""
    con = open_image(live_image(db, wal))
    try:
        v = table_check(con, "t4")
    finally:
        con.close()
    if v is None or v == "absent":
        return None
    return TRACE_REASONS[v[0]]


def index_key(k):
    """(peer, namespace, id) of a t4 key (facts.tsv layout.t4.key: 16 bytes big-endian), else None (not a 16-byte
    BLOB)."""
    if not isinstance(k, bytes) or len(k) != T4_KEY_LEN:
        return None
    return struct.unpack(">qii", k)


def index_entry(v):
    """(flags 0-255, timestamp, tail length) of a t4 value (facts.tsv layout.t4.value: flags int8, timestamp int32le,
    then any tail a timestamp update keeps), else None (not a BLOB of at least 5 bytes). The tail is never read."""
    if not isinstance(v, bytes) or len(v) < T4_ENTRY_LEN:
        return None
    return v[0], struct.unpack_from("<i", v, 1)[0], len(v) - T4_ENTRY_LEN


def index_trace(key, value, relation, live_keys, index_reason, file):
    """The typed-pass record of one recovered t4 row (design 6.3.2 steps 1-6, 6.3.3; rulings C1, C2; P4), or the reason
    it is unmapped (a string). In order: the store check's reason; the key; the value; the entry type; the relation
    (superseded-version -> the superseded reason; anything but absent-from-live -> undecided, C2); the trace's own t7
    key against the live t7 keys (live -> unmapped; None, an undecided lookup -> live_message_state undecided). The
    record is a message of kind and status unknown with the key's raw, guid, thread and time exactly as a t7 key with
    the index timestamp gives them, direction from flags bit 1, the participants a key-only record has with no join
    (the dialog's address for a user dialog, from or to; every other sender unknown, its join states
    not-joined-recovered as the typed pass states them), and the trace labels; never a body, never deleted."""
    if index_reason:
        return index_reason
    k = index_key(key)
    if k is None:
        return TRACE_REASONS["key"]
    e = index_entry(value)
    if e is None:
        return TRACE_REASONS["value"]
    flags, ts, tail = e
    if flags & T4_TYPE_MASK:
        return TRACE_REASONS["type"] % (flags & T4_TYPE_MASK)
    if relation == "superseded-version":
        return TRACE_REASONS["superseded"]
    if relation != "absent-from-live":
        return TRACE_REASONS["undecided"]
    peer, ns, mid = k
    k7 = (peer, ns, ts, mid)
    if live_keys is None:
        live = "undecided"
    elif struct.pack(">qiii", *k7) in live_keys:
        return TRACE_REASONS["t7-live"]
    else:
        live = "absent"
    raw = {}
    key_raw(raw, k7)
    raw.update({"trace": "message-index", "content_state": "not-in-index", "live_index_state": "absent",
                "live_message_state": live, "supersession": "not-excluded",
                "supersession_basis": fact("t4.supersession"), "flags": flags})
    if tail:
        raw["tail_len"] = tail
    direction = "in" if flags & T4_INCOMING else "out"
    time = iso(ts) if not time_status(ts) and unit("key_timestamp") == "seconds" else None
    p = {"channel": "telegram", "direction": direction, "kind": "unknown", "status": "unknown"}
    # a user or secret dialog's counterparty is its peer (a t7 entry with no author); a group's sender is not indexed
    f = {"author": None} if split_peer(peer)[0] in (0, 3) else {}
    parts, unknown, thread, secret = participants(raw, k7, f, None, direction)
    p["participants"] = parts
    if unknown:
        p["participants_unknown"] = True
    if thread is not None:
        p["thread"] = thread
    p["guid"] = "%d:%d" % (ns, mid)
    p["raw"] = raw
    cp = parts[0]["address"] if parts else ""
    summary = message_summary("telegram secret" if secret else "telegram", direction, cp, "")
    return record("t4", None, "message", time, None, {}, None, summary, p, file)


def field_object(o, container, key, item, name, keys):
    """A field object read at a sites.tsv field site (design 6.5, facts.tsv lookup.closure: the app types it by its call
    site and never compares the hash): read as Object through the typed lookup (its flags join keys); absent, conflict
    or undecided -> <name>_state; its stored hash against the site class's row: match | unverified-rendering ->
    <name>_hash_state and the object; element-hash-mismatch | no-site -> <name>_state, nothing of it mapped."""
    kind, v, fl = find_typed(o, key, T_OBJ)
    keys.flags |= fl
    if kind != "ok":
        item[name + "_state"] = kind
        return None
    _, st = element_state(container, key, v.hash, form="field")
    if st in ("element-hash-mismatch", "no-site"):
        item[name + "_state"] = st
        return None
    item[name + "_hash_state"] = st
    return v


POLL_ROWS = "\x00poll_rows"  # a medium entry's poll rows until the message places them (P6)


def place_poll_rows(raw, name):
    """Moves the poll rows of each medium entry of raw.<name> (media | media_refs) to raw.poll_options and
    raw.poll_recent_voters, each row led by media_list (name) and media_index (the entry's index in its list)."""
    for i, e in enumerate(raw.get(name, [])):
        rows = e.pop(POLL_ROWS, None)
        if rows is None:
            continue
        for out, key in (("poll_options", "options"), ("poll_recent_voters", "voters")):
            for r in rows[key]:
                raw.setdefault(out, []).append(dict({"media_list": name, "media_index": e.get("index", i)}, **r))


def poll_detail(o, item, keys, env):
    """The detail of one decoded TelegramMediaPoll on its medium entry (design 6.6, P6-P8): flat item keys, and the rows
    of raw.poll_options and raw.poll_recent_voters (64 each per poll, every element read and counted) kept on the entry
    for place_poll_rows. Every key is read with the typed lookup; an absent key is <key>_state absent, never the app's
    default. kn and rs are field objects (field_object); when one is not read, kind_state or results_state covers every
    key built from it (P7). Never read: ca, ph, sub, cnt, rd, sa, hr, and the bodies of am, an option's md and solmd
    (presence only). An option's and a voter entry's opaque i are compared as bytes, never emitted."""
    rows = {"options": [], "voters": []}
    item[POLL_ROWS] = rows
    b = keys.want(o, "i", T_BYTES, "poll_id")
    if b is not None:
        m = media_id(b)
        if m is None:
            item["poll_id_state"] = "malformed"
        else:
            item["poll_id_namespace"], item["poll_id"] = m
    pb = keys.want(o, "pb", T_I32, "public")
    if pb is not None:
        # facts.tsv poll.public and poll.anonymous: the raw values of TelegramMediaPollPublicity's two cases (T6a)
        if pb == int(fact("poll.public")):
            item["public"] = True
        elif pb == int(fact("poll.anonymous")):
            item["public"] = False
        else:
            item["public_state"], item["public_value"] = "unknown-value", pb
    kn = field_object(o, "TelegramMediaPoll", "kn", item, "kind", keys)
    if kn is not None:
        v = keys.want(kn, "_v", T_I32, "kind")
        if v is not None:
            label = FACTS.get("poll.kind.%d" % v)
            if label:
                item["kind"] = label
            else:
                item["kind_state"], item["kind_value"] = "unknown-value", v
        m = keys.want(kn, "m", T_I32, "multiple_answers")
        if m is not None:
            item["multiple_answers"] = m != 0
    t = keys.want(o, "t", T_STR, "question")
    if t is not None:
        item["question"] = clean_cut(item, "question", t, MAX_TEXT)
    te = keys.want(o, "te", T_OBJS, "question_entities_total")
    if te is not None:
        item["question_entities_total"] = len(te)
    for key, out in (("ic", "closed"), ("cr", "is_creator"), ("oa", "open_answers")):
        v = keys.want(o, key, T_I32, out)
        if v is not None:
            item[out] = v != 0
    for key, out, u in (("dd", "deadline", "poll_deadline"), ("dt", "deadline_timeout", "poll_deadline_timeout")):
        v = keys.want(o, key, T_I32, out)
        if v is not None:  # never a record time: raw with its unit (P12)
            item[out], item[out + "_unit"] = v, unit(u)
    am = keys.present(o, "am", T_OBJ, "attached_media_present")
    if am is not None:
        item["attached_media_present"] = am
    opts = poll_options(o, item, keys, env, rows)
    rs = field_object(o, "TelegramMediaPoll", "rs", item, "results", keys)
    if rs is None:
        if item.get("results_state") == "absent":  # the app's "not loaded": stated on every option (P7)
            for r, oid in opts:
                if oid is not None:
                    r["voters_state"] = "results-absent"
        return
    v = keys.want(rs, "t", T_I32, "total_voters")
    if v is not None:
        item["total_voters"] = v
    rv = keys.want(rs, "rv", T_I64A, "recent_voters_total")
    if rv is not None:
        item["recent_voters_total"] = len(rv)
        if len(rv) > MAX_POLL_ROWS:
            item["recent_voters_truncated"] = True
        for n in rv[:MAX_POLL_ROWS]:
            r = {}
            peer_into(r, "peer", n, env)
            rows["voters"].append(r)
    sol = keys.want(rs, "sol", T_STR, "solution")
    if sol is not None:
        item["solution"] = clean_cut(item, "solution", sol, MAX_TEXT)
    se = keys.want(rs, "solent", T_OBJS, "solution_entities_total")
    if se is not None:
        item["solution_entities_total"] = len(se)
    sm = keys.present(rs, "solmd", T_OBJ, "solution_media_present")
    if sm is not None:
        item["solution_media_present"] = sm
    for key, out in (("uns", "has_unseen_votes"), ("cvs", "can_view_stats")):
        v = keys.want(rs, key, T_BOOL, out)
        if v is not None:
            item[out] = v != 0
    join_voters(rs, opts, keys)


def poll_options(o, item, keys, env, rows):
    """raw.poll_options of one poll (the first 64 rows; options_total, options_truncated): each element of the site
    array os typed by its site (element_hash_state, or a row {index, state, hash} with nothing mapped); per option:
    text (4 KiB, its text_flags), entities_total, media_present, added_by (an address, else added_by_packed with
    added_by_state), date with date_unit, value_flags. Returns every option as (row, its opaque i: bytes, False when
    it cannot be read, None for an element of another hash, of which nothing is mapped)."""
    els = keys.want(o, "os", T_OBJS, "options_total")
    if els is None:
        return []
    item["options_total"] = len(els)
    if len(els) > MAX_POLL_ROWS:
        item["options_truncated"] = True
    out = []
    for n, el in enumerate(els):
        _, st = element_state("TelegramMediaPoll", "os", el.hash)
        if st in ("element-hash-mismatch", "no-site"):
            out.append(({"index": n, "state": st, "hash": "0x%08x" % el.hash}, None))
            continue
        r = {"index": n, "element_hash_state": st}
        out.append((r, option_keys(el, r, env)))
    rows["options"].extend(r for r, _ in out[:MAX_POLL_ROWS])
    return out


def option_keys(el, r, env):
    """The keys of one option element on its row; returns its opaque i (bytes) or False when it cannot be read."""
    rk = Keys(r)
    t = rk.want(el, "t", T_STR, "text")
    if t is not None:
        r["text"] = clean_cut(r, "text", t, MAX_TEXT)
    et = rk.want(el, "et", T_OBJS, "entities_total")
    if et is not None:
        r["entities_total"] = len(et)
    md = rk.present(el, "md", T_OBJ, "media_present")
    if md is not None:
        r["media_present"] = md
    ab = rk.want(el, "ab", T_I64, "added_by")
    if ab is not None:
        a = peer_address(ab, env, r, "added_by_class_state")
        if a:
            r["added_by"] = a
        else:
            r["added_by_packed"] = ab
            peer_state_into(r, "added_by", ab)
    d = rk.want(el, "d", T_I32, "date")
    if d is not None:
        r["date"], r["date_unit"] = d, unit("poll_option_date")
    kind, oid, fl = find_typed(el, "i", T_BYTES)
    rk.flags |= fl
    rk.done()
    return oid if kind == "ok" else False


def join_voters(rs, opts, keys):
    """voters_state and the voter keys of each option (design 6.6, P7, P8): the results entry of an option is the one
    element of rs.v whose opaque i equals the option's byte for byte. rs.v absent -> results-absent; its key conflict or
    undecided -> undecided; else per option: its i not readable -> undecided; another option with the same i, or two
    entries with it -> ambiguous; an entry undecidable (not of the site's class, or its i not readable) or another
    option's i unknown (not readable, or its element of another class: it may carry the same i; ruling T6c) ->
    undecided; one entry -> voters (c; voters_count_state when c is not read), selected (s), correct (cr), recent_voters_total (orv
    count); none -> no-results-entry."""
    kind, vs, fl = find_typed(rs, "v", T_OBJS)
    keys.flags |= fl
    if kind != "ok":
        for r, oid in opts:
            if oid is not None:
                r["voters_state"] = "results-absent" if kind == "absent" else "undecided"
        return
    entries, undecidable = [], False
    for el in vs:
        _, st = element_state("TelegramMediaPollResults", "v", el.hash)
        if st in ("element-hash-mismatch", "no-site"):
            undecidable = True
            continue
        k, eid, efl = find_typed(el, "i", T_BYTES)
        keys.flags |= efl
        if k != "ok":
            undecidable = True
            continue
        entries.append((eid, el))
    ids = [oid for _, oid in opts if isinstance(oid, bytes)]  # an empty id is an id too: compared as bytes
    unknown_id = any(not isinstance(oid, bytes) for _, oid in opts)  # ruling T6c: P8 cannot be decided for any option
    for r, oid in opts:
        if oid is None:
            continue  # an element of another hash: nothing of it is mapped
        if oid is False:
            r["voters_state"] = "undecided"
            continue
        match = [el for eid, el in entries if eid == oid]
        if ids.count(oid) > 1 or len(match) > 1:
            r["voters_state"] = "ambiguous"
        elif undecidable or unknown_id:
            r["voters_state"] = "undecided"
        elif not match:
            r["voters_state"] = "no-results-entry"
        else:
            voter_keys(r, match[0])


def voter_keys(r, el):
    """The keys of an option's one results entry on its row: voters (c, else voters_count_state), selected (s),
    correct (cr), recent_voters_total (the orv count); the entry's flags join the row's value_flags."""
    rk = Keys(r)
    kind, c, fl = find_typed(el, "c", T_I32)
    rk.flags |= fl
    if kind == "ok":
        r["voters"] = c
    else:
        r["voters_count_state"] = kind
    for key, out in (("s", "selected"), ("cr", "correct")):
        v = rk.want(el, key, T_I32, out)
        if v is not None:
            r[out] = v != 0
    orv = rk.want(el, "orv", T_I64A, "recent_voters_total")
    if orv is not None:
        r["recent_voters_total"] = len(orv)
    rk.done()


def about_raw(raw, key, env):
    """The about text of the contact of user key (design 6.7): from the t18 row at its packed id, a CachedUserData
    root's a. no-cached-data-table (no t18), undecided (t18 not as pinned: once noted about_lookup_undecided),
    no-cached-data-row, null | type-mismatch (a value cell that holds no BLOB), undecided (the root does not read
    whole), sealed (+ about_hash), unknown-class (+ about_hash), class-mismatch (+ about_class); then a by the typed
    lookup: about (4 KiB, raw.text_flags about when cut; an empty text kept as stored), absent (no copy, or Nil), conflict
    or undecided, with about_value_flags for the lookup's flags. Two rows at one key -> undecided (never one picked)."""
    if env.t18_state:
        raw["about_state"] = env.t18_state
        env.t18_undecided += 1
        return
    if env.t18 is None:
        raw["about_state"] = "no-cached-data-table"
        return
    vals = env.t18.get(key, [])
    if not vals:
        raw["about_state"] = "no-cached-data-row"
        return
    if len(vals) > 1:
        raw["about_state"] = "undecided"
        return
    v = vals[0]
    if v is None or isinstance(v, (str, int, float)):
        raw["about_state"] = "null" if v is None else "type-mismatch"
        return
    o, stop, _ = read_root(v)
    if o is None or stop is not None:
        raw["about_state"] = "undecided"
        return
    cls, st = class_of(o.hash)
    if st == "sealed":
        raw["about_state"], raw["about_hash"] = "sealed", "0x%08x" % o.hash
        return
    if cls is None:
        raw["about_state"], raw["about_hash"] = "unknown-class", "0x%08x" % o.hash
        return
    if cls != "CachedUserData":
        raw["about_state"], raw["about_class"] = "class-mismatch", cls
        return
    kind, a, fl = find_typed(o, "a", T_STR)
    add_flags_to(raw, "about_value_flags", fl)
    if kind == "ok":
        raw["about"] = clean_cut(raw, "about", a, MAX_TEXT)
    else:
        raw["about_state"] = kind


def stage_c_self_test():
    """The plan 4I6c readers against the facts they restate and on hand-made values."""
    if (fact("layout.t4.key"), fact("layout.t4.value"), fact("layout.t4.flags")) != (
            "peer:int64be,namespace:int32be,id:int32be", "flags:int8,timestamp:int32le,tail:bytes",
            "bit0:entry-type(0=message),bit1:incoming"):
        raise SystemExit("facts.tsv: the t4 layout is not the one the oracle reads")
    if (fact("table.compact.t4"), fact("table.keytype.t4"), fact("table.compact.t18"), fact("table.keytype.t18")) != (
            "without-rowid", "binary", "rowid", "int64"):
        raise SystemExit("facts.tsv: the t4 or t18 definition is not the one the oracle checks")
    if fact("lookup.closure") != "site-typed" or fact("t4.supersession") != "id-change-unjoinable":
        raise SystemExit("facts.tsv: lookup.closure or t4.supersession is not the rule the oracle applies")
    for c, k, el in (("TelegramMediaPoll", "kn", "TelegramMediaPollKind"), ("TelegramMediaPoll", "rs", "TelegramMediaPollResults")):
        if SITES.get((c, k)) != (el, "field") or CLASS_ROWS[el][0] != type_hash(el):
            raise SystemExit("sites.tsv: %s.%s is not a field site of %s" % (c, k, el))
    # the t4 readers and the step order
    key = struct.pack(">qii", 1000007, 0, 9)
    assert index_key(key) == (1000007, 0, 9) and index_key(key[:15]) is None and index_key(key.decode("latin-1")) is None
    assert index_entry(b"\x02" + struct.pack("<i", 1700000000)) == (2, 1700000000, 0)
    assert index_entry(b"\xfe" + struct.pack("<i", 5) + b"abc") == (254, 5, 3) and index_entry(b"\x02abc") is None
    val = b"\x02" + struct.pack("<i", 1700000000)
    live = {struct.pack(">qiii", 1000007, 0, 1700000000, 9)}
    assert index_trace(key, val, "absent-from-live", live, None, "db") == TRACE_REASONS["t7-live"]
    assert index_trace(key, val, "unknown", set(), None, "db") == TRACE_REASONS["undecided"]
    assert index_trace(key, val, "superseded-version", set(), None, "db") == TRACE_REASONS["superseded"]
    assert index_trace(key, b"\x01" + val[1:], "superseded-version", set(), None, "db") == TRACE_REASONS["type"] % 1
    assert index_trace(key, val, "absent-from-live", set(), TRACE_REASONS["unreadable"], "db") == TRACE_REASONS["unreadable"]
    rec = index_trace(key, val, "absent-from-live", None, None, "wal")
    raw = rec["payload"]["raw"]
    assert raw["live_message_state"] == "undecided" and "tail_len" not in raw and rec["payload"]["direction"] == "in"
    assert rec["payload"]["participants"] == [{"role": "from", "address": "user:1000007"}] and rec["body"] is None
    # the store check: as pinned; a rowid t4 differs; a t4 whose root page is damaged could not be read
    con = sqlite3.connect(":memory:")
    con.execute(fact("ddl.binary.compact").replace("<id>", "4"))
    con.executemany("insert into t4 values (?, ?)", [(struct.pack(">qii", 1, 0, i), val) for i in range(400)])
    assert table_check(con, "t4") is None and table_check(con, "t18") == "absent"
    img = bytearray(con.serialize())
    con.close()
    con = sqlite3.connect(":memory:")
    con.execute(fact("ddl.binary").replace("<id>", "4"))
    assert table_check(con, "t4")[0] == "differs"
    con.close()
    probe = open_image(bytes(img))
    root = probe.execute("select rootpage from sqlite_master where name = 't4'").fetchone()[0]
    probe.close()
    ps = struct.unpack_from(">H", img, 16)[0]
    img[(root - 1) * ps:(root - 1) * ps + 8] = b"\xff" * 8  # the root page's header is no b-tree page
    assert index_check(bytes(img), None) == TRACE_REASONS["unreadable"]
    img[100:108] = b"\xff" * 8  # page 1's b-tree header too: the schema itself cannot be read
    assert index_check(bytes(img), None) == TRACE_REASONS["unreadable"]
    # the voter join (ruling T6c): an option whose i is unknown leaves every other option undecided, unless ambiguous
    vt = Obj(HASH_OF["TelegramMediaPollOptionVoters"], 0)
    vt.fields = [(b"i", T_BYTES, b"A", b"A"), (b"c", T_I32, 3, struct.pack("<i", 3))]
    rs_o = Obj(HASH_OF["TelegramMediaPollResults"], 0)
    rs_o.fields = [(b"v", T_OBJS, [vt], b"")]
    for other, want in ((b"B", ["voters", "no-results-entry"]), (False, ["undecided", "undecided"]),
                        (None, ["undecided", None]), (b"A", ["ambiguous", "ambiguous"])):
        opts = [({}, b"A"), ({}, other)]
        join_voters(rs_o, opts, Keys({}))
        got = ["voters" if "voters" in r else r.get("voters_state") for r, _ in opts]
        assert got == want, (other, got)
    # a field object: match; another class's hash; an Int32 at the key (absent, mixed-type-key)
    item, keys = {}, Keys({})
    kn = Obj(HASH_OF["TelegramMediaPollKind"], 0)
    poll_o = Obj(HASH_OF["TelegramMediaPoll"], 0)
    poll_o.fields = [(b"kn", T_OBJ, kn, b"")]
    assert field_object(poll_o, "TelegramMediaPoll", "kn", item, "kind", keys) is kn and item == {"kind_hash_state": "match"}
    kn.hash, item = type_hash("NotAPollKind"), {}
    assert field_object(poll_o, "TelegramMediaPoll", "kn", item, "kind", keys) is None and item == {"kind_state": "element-hash-mismatch"}
    poll_o.fields, item = [(b"kn", T_I32, 0, b"\x00\x00\x00\x00")], {}
    assert field_object(poll_o, "TelegramMediaPoll", "kn", item, "kind", keys) is None and item == {"kind_state": "absent"}
    assert keys.flags == {"mixed-type-key"}
    item = {}
    assert field_object(poll_o, "TelegramMediaPoll", "os", item, "kind", keys) is None and item == {"kind_state": "absent"}
    poll_o.fields = [(b"os", T_OBJ, kn, b"")]
    assert field_object(poll_o, "TelegramMediaPoll", "os", item, "kind", keys) is None and item == {"kind_state": "no-site"}


# ---------------------------------------------------------------- plan 4I6d Stage D (design 6.4, 6.5, 7.4)
# Written from the design, the plan's calls P1, P6-P11 and P15, ruling T1a (preflight F1) and the rows of facts.tsv (plan
# 4I6d Task 9); no Go code was read. Each mapping applies only when its feature is named (P5): fts-content (the recovered
# ft41_content rows), fts-residue (the superseded versions the live ft41 segments still hold, read by fts5_oracle).

ID_COLUMN, TEXT_COLUMN, TAG_COLUMN = 1, 2, 3  # facts.tsv ddl.fts: collectionId, itemId, contents, tags
MAX_CONFIG_ROWS = 64
RESIDUE_METHOD = "fts5-segment-residue"
DIFFERS, UNREADABLE = "text index differs from the pinned definition", "text index could not be read"
CONTENT_REASONS = {
    "not-text": "text-index content row: the item identifier is not text",
    "form": "text-index content row: the item identifier is not the pinned form",
    "equal": "text-index content equal to the live item's (a tag change)",
    "relation": "text-index content row: relation undecided",
    "live": "text-index content row: live-undecided (t4.key)",
    "differs": DIFFERS, "unreadable": UNREADABLE,
}
RESIDUE_REASONS = {
    "none": "text-index residue: no item identifier in column 1",
    "unique": "text-index residue: the item identifier in column 1 is not unique",
    "form": "text-index residue: the item identifier in column 1 is not the pinned form",
    "equal": "text-index residue equal to the live item's indexed text (a tag or re-index change)",
}
SQL_FOLD = dict([(ord(c), " ") for c in "\t\n\r\f\v"] + [(c, c + 32) for c in range(ord("A"), ord("Z") + 1)])


def normalize_fts_sql(s):
    """P15: every run of ASCII whitespace one space, none next to ( ) or a comma, ASCII lower case, no IF NOT EXISTS."""
    out = " ".join(w for w in s.translate(SQL_FOLD).split(" ") if w)
    for p in "(),":
        out = out.replace(" " + p, p).replace(p + " ", p)
    head, optional = "create virtual table ", "if not exists "
    return head + out[len(head + optional):] if out.startswith(head + optional) else out


def text_sql_state(con):
    """None when the live ft41 is defined as pinned (facts.tsv ddl.fts.stored, under P15), else "absent" | "differs" |
    "unreadable"."""
    try:
        row = con.execute("select sql from sqlite_master where type <> 'trigger' and name = 'ft41' collate nocase").fetchone()
    except sqlite3.DatabaseError:
        return "unreadable"
    if row is None:
        return "absent"
    if not row[0]:
        return "unreadable"
    same = isinstance(row[0], str) and normalize_fts_sql(row[0]) == normalize_fts_sql(fact("ddl.fts.stored").replace("<id>", "41"))
    return None if same else "differs"


def shadow_state(con, post):
    """None when the shadow table ft41_<post> is as facts.tsv ddl.fts5.<post> creates it, else as text_sql_state."""
    v = shape_check(con, "ft41_" + post, fact("ddl.fts5." + post).replace("<id>", "41"))
    return v[0] if isinstance(v, tuple) else v


def unsigned(s, bits):
    """The number of a canonical unsigned decimal (ASCII digits, no leading zero but 0 itself) below 2^bits, else
    None."""
    if not s or any(c not in "0123456789" for c in s) or (s[0] == "0" and s != "0") or len(s) > 20:
        return None
    n = int(s)
    return n if n < 1 << bits else None


def signed(n, bits):
    return n - (1 << bits) if n >> (bits - 1) else n


def item_key(s):
    """(peer, namespace, id) of a canonical itemId (facts.tsv fts.itemid; P10): each number's bits as the signed integer
    of the t4 key. Else None."""
    if s[:1] != "p" or s.count("a") != 1 or s.count("b") != 1 or s.index("b") < s.index("a"):
        return None
    peer, rest = s[1:].split("a")
    ns, mid = rest.split("b")
    n = [unsigned(peer, 64), unsigned(ns, 32), unsigned(mid, 32)]
    return None if None in n else (signed(n[0], 64), signed(n[1], 32), signed(n[2], 32))


def supersession(item, message):
    """(relation, supersession, basis) of a text-index version (P7): whether its itemId is in the live index, and whether
    its message is in the live t4 (present | absent | undecided)."""
    if item == "present":
        return "superseded-version", "earlier-version", "item-live-in-index"
    if message == "present":
        return "absent-from-live", "undecided", "live-message-unindexed"
    return "unknown" if message == "undecided" else "absent-from-live", "not-excluded", "id-change-unjoinable"


def content_check(db, wal):
    """The store check of ft41_content on the live view (design 6.5, P15): None (as pinned; or absent, when no row of it is
    delivered) or the reason every recovered content row is unmapped with. The table is checked first, then the ft41
    definition that names its columns: an ft41 gone from the schema beside its content table differs (ruling T9g)."""
    con = open_image(live_image(db, wal))
    try:
        return content_reason(con)
    finally:
        con.close()


def content_reason(con):
    v = shadow_state(con, "content")
    if v == "absent":
        return None
    v = v or text_sql_state(con)
    return None if v is None else CONTENT_REASONS["differs" if v == "absent" else v]


def live_content(db, wal):
    """{itemId: [contents]} of the live ft41_content rows; a store without the table has none."""
    con = open_image(live_image(db, wal))
    out = {}
    try:
        if con.execute("select 1 from sqlite_master where name = 'ft41_content'").fetchone():
            for c1, c2 in con.execute("select c1, c2 from ft41_content order by id"):
                out.setdefault(c1, []).append(c2)
    finally:
        con.close()
    return out


def recovered_content(cells, relation, live, reason, features):
    """Why a recovered ft41_content row (its cells c0-c3, a TEXT as str) is unmapped (design 6.5, P11, ruling T1a). No
    content row is a record: its message's live state needs t4, whose key the typed pass cannot look up (P1), so a row no
    earlier reason names is live-undecided and its text stays in its db_row. In order: the store check's reason, the
    itemId, the contents of a live row of the same itemId, the relation, the live state."""
    if "fts-content" not in features:
        raise SystemExit("the oracle maps no recovered ft41_content row without the feature fts-content")
    if reason:
        return reason
    _, c1, c2, _ = cells
    if not isinstance(c1, str):
        return CONTENT_REASONS["not-text"]
    if item_key(c1) is None:
        return CONTENT_REASONS["form"]
    if any(type(v) is type(c2) and v == c2 for v in live.get(c1, [])):
        return CONTENT_REASONS["equal"]
    return CONTENT_REASONS["live" if relation in ("absent-from-live", "superseded-version") else "relation"]


def columns_of(entries):
    """{column: [(offset, word)] in position order} of a version's entries; a word is the term without its index prefix."""
    out = {}
    for term, _, _, pos, _, _ in entries:
        for col, off in pos:
            out.setdefault(col, []).append((off, term[1:].decode("utf-8")))
    return {c: sorted(ws) for c, ws in out.items()}


def version_item(words):
    """(itemId, None) of a version's column 1, or (None, reason key): the column must be one canonical itemId at position
    0 (ruling Q3); two of them, or one twice, are not unique, anything else is not the pinned form."""
    if not words:
        return None, "none"
    if sum(item_key(w) is not None for _, w in words) > 1:
        return None, "unique"
    if len(words) != 1 or words[0][0] != 0 or item_key(words[0][1]) is None:
        return None, "form"
    return words[0][1], None


def token_text(words):
    """(the words joined by single spaces with one "\u2026" for each run of missing positions, the number of runs)."""
    out, at, gaps = [], 0, 0
    for off, w in words:
        if off > at:
            out.append("\u2026")
            gaps += 1
        out.append(w)
        at = off + 1
    return " ".join(out), gaps


def residue_record(v, cols, key, item_rowids, message, secure):
    """The record of one superseded version (design 6.4.3, P8, P9): a message with no time, direction, status or
    participant, its thread and peer keys as a t7 key of that peer gives them with no join, its Body the words of the
    contents column."""
    relation, sup, basis = supersession("present" if item_rowids else "absent", message)
    peer, ns, mid = key
    raw = {}
    key_raw(raw, (peer, ns, None, mid))
    _, _, thread, secret = participants(raw, (peer, ns, None, mid), {}, None, "unknown")
    words = cols.get(TEXT_COLUMN, [])
    text, gaps = token_text(words)
    raw.update({"trace": "text-index", "body_form": "fts5-index-tokens", "content_tokens_total": len(words),
                "token_coverage": "gaps" if gaps else "no-gap-seen", "time_state": "not-in-index",
                "counterparty_state": NOT_JOINED, "live_item_state": "present" if item_rowids else "absent",
                "live_message_state": message, "supersession": sup, "supersession_basis": basis, "fts_rowid": v["rowid"],
                "segment": v["segment"], "level": v["level"], "segment_age_rank": v["age_rank"]})
    if gaps:
        raw["content_gaps"] = gaps
    if item_rowids:
        raw["live_item_rowids_total"] = len(item_rowids)
    if secure:
        raw["index_secure_delete"] = secure
    chat = cols.get(0, [])
    raw["collection_state"] = "absent" if not chat else (
        "match" if chat == [(0, "p%d" % (peer & 0xFFFFFFFFFFFFFFFF))] else "mismatch")
    tags = [unsigned(w[1:], 32) if w[:1] == "t" else None for _, w in cols.get(TAG_COLUMN, [])]
    raw["tags"] = [t for t in tags if t is not None]
    if None in tags:
        raw["tags_state"], raw["tags_unexpected_total"] = "unexpected-term", tags.count(None)
    if FACTS.get("namespace.peer.%d" % split_peer(peer)[0]) != fact("fts.namespaces"):
        raw["peer_namespace_state"] = "not-in-pinned-seed"
    body = clean(text.encode("utf-8"), MAX_BODY) or None
    p = {"channel": "telegram", "direction": "unknown", "kind": "unknown", "status": "unknown", "participants": [],
         "participants_unknown": True, "thread": thread, "guid": "%d:%d" % (ns, mid), "raw": raw}
    summary = message_summary("telegram secret" if secret else "telegram", "unknown", "", body or "")
    return relation, record("ft41_data", v["entries"][0][4], "message", None, None, {}, body, summary, p)


def residue(db, wal, features):
    """(findings, notes, warnings) of the residue run over a store the parser reads (design 6.4). A finding is {"table",
    "rowid", "blob_offset", "relation", "method", "notes", "record"}: its place is the version's first entry in term order
    (the leaf row and the entry's offset in it), its record the expected record or the reason it is unmapped (a string). A
    warning is a store-level failure: the run then finds nothing and notes ft41_residue_state undecided. This oracle has
    no step or entry limit, so it never states limit-reached: that state is the parser's alone (design 6.7)."""
    if "fts-residue" not in check_features(features):
        raise SystemExit("the oracle reads no text-index residue without the feature fts-residue")
    con = open_image(live_image(db, wal))
    try:
        return text_residue(con)
    finally:
        con.close()


def text_residue(con):
    def undecided(table, why, rowid=None):
        at = "sqlite:table=%s" % table + ("" if rowid is None else ";rowid=%d" % rowid)
        return [], {"ft41_residue_state": "undecided"}, [{"locator": at, "contains": why}]

    v = text_sql_state(con)
    if v == "absent":
        return [], {"ft41_residue_state": "no-text-index"}, []
    if v is not None:
        return undecided("ft41", DIFFERS if v == "differs" else UNREADABLE)
    for post in ("config", "content", "data"):
        v = shadow_state(con, post)
        if v is not None:
            return undecided("ft41_" + post, DIFFERS if v == "differs" else UNREADABLE)
    config = list(con.execute("select k, v from ft41_config order by k"))
    if len(config) > MAX_CONFIG_ROWS or any(not isinstance(k, str) for k, _ in config):
        return undecided("ft41_config", UNREADABLE)
    options = dict(config)
    version = options.pop("version", None)
    if version not in (int(fact("fts5.version")), int(fact("fts5.version.securedelete"))):
        return undecided("ft41_config", "text index format version is absent" if version is None
                         else "text index format version %d is not 4 or 5" % version if isinstance(version, int)
                         else "text index format version is not an integer")
    data = dict(con.execute("select id, block from ft41_data"))
    try:
        if F.STRUCTURE_ROWID not in data:
            raise ValueError("no structure record")
        st = F.parse_structure(data[F.STRUCTURE_ROWID])
    except ValueError:
        return undecided("ft41_data", "text index structure: ", F.STRUCTURE_ROWID)
    try:
        res = F.resolve(data, st)
    except ValueError as e:  # "leaf rowid <n>[:] ..."
        return undecided("ft41_data", "text index segments could not be resolved: ", int(str(e).split()[2].rstrip(":")))
    segments = [s for lv in st["levels"] for s in lv["segments"]]
    # a listed segment's rows: its leaves first..last (none when both are 0) and its doclist-index rows (bit 36)
    listed = {F.leaf_rowid(seg, pgno) for seg, first, last in segments if first for pgno in range(first, last + 1)}
    dlidx = [r for r in data if r >> 36 & 1 and r >> 37 in {s[0] for s in segments}]
    notes = {"ft41_residue_state": "read", "ft41_segments": str(len(segments)), "ft41_levels": str(len(st["levels"])),
             "ft41_marker_only_versions": str(res["marker_only"]), "ft41_dlidx_rows": str(len(dlidx)),
             "ft41_data_rows_unreferenced": str(len(set(data) - listed - set(dlidx) - {F.STRUCTURE_ROWID, F.AVERAGES_ROWID}))}
    if options:
        notes["ft41_config_options"] = ",".join("%s=%s" % kv for kv in options.items())
    secure = "used" if version == int(fact("fts5.version.securedelete")) else "set" if "secure-delete" in options else None
    live, items = {}, {}  # rowid -> its current (term, column, offset); itemId -> the live rowids it is column 1 of
    for term, rowid, col, off in res["current"]:
        live.setdefault(rowid, set()).add((term, col, off))
        if col == ID_COLUMN:
            items.setdefault(term[1:].decode("utf-8"), set()).add(rowid)
    t4 = table_check(con, "t4")
    messages = {bytes(k) for k, in con.execute("select key from t4")} if t4 is None else None
    findings = []
    for v in res["residue"]:
        cols = columns_of(v["entries"])
        item, why = version_item(cols.get(ID_COLUMN, []))
        relation = "unknown"
        if why is None:
            rowids = items.get(item, ())
            words = {(e[0], col, off) for e in v["entries"] for col, off in e[3] if col != TAG_COLUMN}
            if any(words == {w for w in live[r] if w[1] != TAG_COLUMN} for r in rowids):
                why, relation = "equal", "superseded-version"
        if why is None:
            key = item_key(item)
            message = "undecided" if messages is None else "present" if struct.pack(">qii", *key) in messages else "absent"
            relation, rec = residue_record(v, cols, key, rowids, message, secure)
            if message == "undecided":
                notes["live_key_undecided.residue.t4.key"] = "Postbox table t4 %s" % (t4 if isinstance(t4, str) else t4[0])
        first = v["entries"][0]
        findings.append({"table": "ft41_data", "rowid": first[4], "blob_offset": first[5], "relation": relation,
                         "method": RESIDUE_METHOD, "notes": [], "record": rec if why is None else RESIDUE_REASONS[why]})
    return findings, notes, []


def stage_d_self_test():
    """The plan 4I6d readers against the facts they restate and on hand-made values."""
    if (fact("fts.itemid"), fact("fts.collectionid"), fact("fts.tags"), fact("fts.namespaces"), fact("table.id.ft41")) != (
            "p<peer:uint64>a<namespace:uint32>b<id:uint32>", "p<peer:uint64>", "t<tag>,space-joined", "secret-chat", "41"):
        raise SystemExit("facts.tsv: the text index cells are not the ones the oracle reads")
    if (fact("fts5.version"), fact("fts5.version.securedelete"), fact("fts5.term.prefix")) != ("4", "5", "0"):
        raise SystemExit("facts.tsv: the FTS5 versions or the term prefix are not the ones the oracle reads")
    stored = fact("ddl.fts.stored").replace("<id>", "41")
    for s in (stored, fact("ddl.fts").replace("<id>", "41"), stored.upper(), stored.replace(" ", "\n  ").replace(",", " ,")):
        assert normalize_fts_sql(s) == normalize_fts_sql(stored), s
    for s in (stored.replace("tags)", "tags, tokenize='porter')"), stored.replace("ft41", '"ft41"'),
              stored.replace("itemId, contents", "contents, itemId")):
        assert normalize_fts_sql(s) != normalize_fts_sql(stored), s
    assert item_key("p12888901890a0b7") == (12888901890, 0, 7) and item_key("p0a0b0") == (0, 0, 0)
    assert item_key("p18446744073709551615a4294967295b4294967295") == (-1, -1, -1)
    for s in ("", "p1", "p1a0", "p01a0b1", "p1a00b1", "p1a0b01", "p+1a0b1", "p-1a0b1", "p1a0b", "pa0b1", "p1b0a1", "x1a0b1", "P1a0b1",
              "p1a0b1 ", "p1a0b1b2", "p18446744073709551616a0b1", "p1a4294967296b1", "p1a0b4294967296", "p\u0661a0b1"):
        assert item_key(s) is None, s
    assert [supersession(i, m) for i, m in (("present", "absent"), ("present", "undecided"), ("absent", "absent"),
                                            ("absent", "present"), ("absent", "undecided"))] == [
        ("superseded-version", "earlier-version", "item-live-in-index")] * 2 + [
        ("absent-from-live", "not-excluded", "id-change-unjoinable"), ("absent-from-live", "undecided", "live-message-unindexed"),
        ("unknown", "not-excluded", "id-change-unjoinable")]
    # the store checks on small schemas (P15, rulings T9g, T9h)
    content = fact("ddl.fts5.content").replace("<id>", "41")

    def schema(*stmts):
        con = sqlite3.connect(":memory:")
        for s in stmts:
            con.execute(s)
        return con

    trigger = ("create table x(a)", "create trigger ft41 after insert on x begin select 1; end")
    for stmts, want in (((), None), ((stored,), None), ((stored.replace("ft41", "FT41"),), None), (trigger + (stored,), None),
                        (trigger + (content,), "differs"), ((stored.replace("tags)", "tags, tokenize='porter')"),), "differs"),
                        ((content,), "differs"), ((content.replace("c2", "c2 TEXT"),), "differs")):
        con = schema(*stmts)
        assert content_reason(con) == (CONTENT_REASONS[want] if want else None), stmts
        con.close()
    for change, want in (("delete from ft41_config where k = 'version'", "is absent"),
                         ("update ft41_config set v = '4' where k = 'version'", "is not an integer"),
                         ("update ft41_config set v = 6 where k = 'version'", "6 is not 4 or 5")):
        con = schema(stored, change)
        assert text_residue(con) == ([], {"ft41_residue_state": "undecided"}, [
            {"locator": "sqlite:table=ft41_config", "contains": "text index format version " + want}]), change
        con.close()
    one, two = "p5a0b1", "p5a0b2"
    for words, want in (([], (None, "none")), ([(0, one)], (one, None)), ([(1, one)], (None, "form")), ([(0, "x"), (1, one)], (None, "form")),
                        ([(0, one), (1, "x")], (None, "form")), ([(0, one), (1, two)], (None, "unique")), ([(0, one), (1, one)], (None, "unique")),
                        ([(0, "p01a0b1")], (None, "form"))):
        assert version_item(words) == want, words
    assert token_text([(0, "a"), (1, "b")]) == ("a b", 0) and token_text([]) == ("", 0)
    assert token_text([(2, "a"), (3, "b"), (7, "c")]) == ("\u2026 a b \u2026 c", 2)
    R, on = CONTENT_REASONS, ("fts-content",)
    live = {one: ["text", None]}
    for cells, rel, reason, want in (
            (("p5", one, "old", "t1"), "absent-from-live", "stated", "stated"), (("p5", b"p5a0b1", "old", "t1"), "absent-from-live", None, R["not-text"]),
            (("p5", None, "old", ""), "absent-from-live", None, R["not-text"]), (("p5", "x", "old", ""), "absent-from-live", None, R["form"]),
            (("p5", one, "text", "t2"), "superseded-version", None, R["equal"]), (("p5", one, None, "t2"), "absent-from-live", None, R["equal"]),
            (("p5", one, b"text", ""), "absent-from-live", None, R["live"]), (("p5", two, "text", ""), "superseded-version", None, R["live"]),
            (("p5", two, "text", ""), "uncommitted", None, R["relation"]), (("p5", two, "text", ""), "unknown", None, R["relation"])):
        assert recovered_content(cells, rel, live, reason, on) == want, (cells, rel)


# ---------------------------------------------------------------- the expect.json of a variant


def expect(db, wal, account, features=()):
    """{notes, records, warnings} of a variant the parser reads (gate plaintext, version 25); features: the plan 4I6b
    mappings to apply, each only when named (P5)."""
    features = check_features(features)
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
        rec = map_t7(rowid, bytes(key), value if not isinstance(value, (bytes, memoryview)) else bytes(value), env, item_states,
                     features=features)
        st = rec["payload"]["raw"]["entry_state"]
        entry_states[st] = entry_states.get(st, 0) + 1
        recs.append(rec)
    peer_states = {}
    for key, value in v["t2"]:
        peer = env.peers[key]
        peer_states[peer.state] = peer_states.get(peer.state, 0) + 1
        rec, warn = map_t2(key, peer, env, features=features)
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
    read = READ_TABLES + (("t18",) if "about" in features else ())  # plan 4I6c: about reads t18 (P5)
    for t, n in v["rows"].items():
        if t in read:
            notes["rows." + t] = str(n)
    unmapped = [t for t in v["tables"] if t not in read and not t.startswith("ft41_")]
    if unmapped:
        notes["unmapped_tables"] = note_list(unmapped)
    if env.contacts_state:
        notes["contacts"] = env.contacts_state
    if env.t18_undecided:  # plan 4I6c (design 6.7): one note for a t18 that is not as pinned
        notes["about_lookup_undecided"] = "Postbox table t18 %s" % (
            "could not be read" if env.t18_reason[0] == "unreadable" else "differs from the pinned definition")
    if "media-refs" in features and env.t6 is not None:
        n, upper = unreferenced_media(v, env)
        notes["t6_unreferenced"] = str(n)
        if upper:  # the companion note of a count that may be too high (ruling T6d)
            notes["t6_unreferenced_bound"] = "upper"
    return {"notes": notes, "records": recs, "warnings": warnings}


def recovered(rowid, key, value, live_keys, file, features=(), table="t7", relation=None, index_reason=None):
    """The typed-pass record of a recovered t7 row (P10, B5): env None, no join, raw.live_key_state by its own key
    against the live t7 keys (live_keys: a set of bytes, or None when undecidable). Plan 4I6b P7: the row's own bytes
    are mapped as live (media detail, entities, reactions) and every join is stated not-joined-recovered. The record
    states recovered provenance and the live-key state, never a deletion (ruling A4: a row recovered from the main file
    may be an earlier version of a live message). Plan 4I6c, table t4 under index-traces: index_trace of the row's cells
    (a BLOB as bytes, a TEXT as str), its relation and the t4 store check's reason (index_check): a record, or the
    reason it is unmapped (a string)."""
    features = check_features(features)
    if table == "t4":
        if "index-traces" not in features:
            raise SystemExit("the oracle maps no recovered t4 row without the feature index-traces")
        return index_trace(key, value, relation, live_keys, index_reason, file)
    if table != "t7":
        raise SystemExit("the oracle maps no recovered %s row" % table)
    rec = map_t7(rowid, bytes(key), value if not isinstance(value, (bytes, memoryview)) else bytes(value), None, {}, file,
                 features=features)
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
    stage_b_self_test()
    stage_c_self_test()
    stage_d_self_test()
    print("ok")


def stage_b_self_test():
    """The plan 4I6b readers against the facts they restate and on hand-made values."""
    for key, prefix in (("layout.t6.direct", "type:int8=%d," % T6_DIRECT), ("layout.t6.reference", "type:int8=%d," % T6_REFERENCE)):
        if not fact(key).startswith(prefix):
            raise SystemExit("facts.tsv %s is %s, the oracle reads %s" % (key, fact(key), prefix))
    if not fact("layout.t6.reference").endswith(";%d" % T6_REFERENCE_LEN):
        raise SystemExit("facts.tsv layout.t6.reference: not %d bytes" % T6_REFERENCE_LEN)
    for kind, n in T14_KIND_LEN.items():
        if not fact("layout.t14.entry.kind%d" % kind).endswith(";%d" % n):
            raise SystemExit("facts.tsv layout.t14.entry.kind%d: not %d bytes" % (kind, n))
    if fact("layout.t6.key") != "namespace:int32be,id:int64be;12" or fact("layout.media_id") != "namespace:int32le,id:int64le":
        raise SystemExit("facts.tsv layout.t6.key or layout.media_id is not the layout the oracle reads")
    if (fact("order.message_index"), fact("read.predicate.id"), fact("read.predicate.index"), fact("read.no_state")) != (
            "timestamp,namespace,id,peer", "max_read_id>=id", "max_read_index>=index", "unread"):
        raise SystemExit("facts.tsv: the read predicate is not the one the oracle applies")
    if (fact("lookup.typed"), fact("lookup.nil")) != ("key-and-type", "absent"):
        raise SystemExit("facts.tsv: the typed lookup is not the one the oracle applies")
    # the typed lookup: a Nil copy alone is absent, a Nil and a value conflict, another type is skipped
    o = Obj(0, 0)
    o.fields = [(b"a", T_NIL, None, b""), (b"b", T_NIL, None, b""), (b"b", T_STR, b"x", b"\x01\x00\x00\x00x"),
                (b"c", T_I32, 5, b"\x05\x00\x00\x00"), (b"c", T_STR, b"5", b"\x01\x00\x00\x005")]
    assert find_typed(o, "a", T_STR)[0] == "absent"
    assert find_typed(o, "b", T_STR)[:1] == ("conflict",) and "nil-and-value" in find_typed(o, "b", T_STR)[2]
    assert find_typed(o, "c", T_I32)[:2] == ("ok", 5) and find_typed(o, "c", T_I32)[2] == {"mixed-type-key"}
    # t6 entries: a Direct without its count still resolves (P9); a kind no writer writes is unknown-kind
    obj = b"\x01_\x05" + struct.pack("<Ii", 1, 0)
    assert read_media_entry(b"\x00" + struct.pack("<i", len(obj)) + obj) == ("direct", obj, None, False)
    assert read_media_entry(b"\x02" + bytes(20)) == ("stop", "unknown-kind")
    assert read_media_entry(b"\x01" + bytes(19)) == ("stop", "truncated")
    # t14: a count past the bytes is undecided; a namespace twice is conflict
    st0 = struct.pack("<ib", 0, 0) + struct.pack("<iiiii", 3, 1, 4, 1, 1)
    assert read_states(struct.pack("<i", 2) + st0) == ("stop", "undecided")
    assert read_states(struct.pack("<i", 2) + st0 + st0)[1] == {0: "conflict"}
    ok = read_states(struct.pack("<i", 1) + st0)[1][0]
    assert ok["marked_unread"] is True and is_read(ok, (0, 0, 0, 3), False) and not is_read(ok, (0, 0, 0, 4), False)
    st1 = struct.pack("<ib", 0, 1) + struct.pack("<iqii", 100, 9, 0, 5) * 2 + struct.pack("<ii", 0, 0)
    idx = read_states(struct.pack("<i", 1) + st1)[1][0]
    assert is_read(idx, (9, 0, 100, 5), False) and not is_read(idx, (9, 0, 100, 6), False)  # the tie on the timestamp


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
