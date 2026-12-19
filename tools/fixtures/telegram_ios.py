"""Generator of the Telegram iOS (Postbox) fixtures (plan 4I6, Task 4).

    py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --out internal/parsers/iostelegram/testdata
    py -3 -I tools/fixtures/telephony_gen.py --family telegram-ios --check
    py -3 -I tools/fixtures/telegram_ios.py --headers internal/parsers/iostelegram/testdata/headers
    py -3 -I tools/fixtures/telegram_ios.py --check     # every variant and header generated twice, byte-compared
    py -3 -I tools/fixtures/telegram_ios.py --self-test # the oracle's self-test, then the guards (secure_flags,
                                                        # fts_guard); prints ok, then self-test ok
    py -3 -I tools/fixtures/telegram_ios.py \
        --features media-refs,site-elements,media-detail-1,media-detail-2,read-state \
        --out <scratch>                                # oracle self-test over the committed fixtures (plan 4I6b P5;
                                                        # plan 4I6c adds embedding-packed, index-traces, field-sites,
                                                        # poll, about)

Needs Python 3 with its bundled sqlite3 (FTS5) only. Every value is written by telegram_postbox_encode.py from the
pinned facts in schemas/telegram-ios; every random byte comes from random.Random(4006). A WAL written by the engine
holds salts drawn from its PRNG, so each WAL is rewritten here with fixed salts and recomputed checksums: the
generator is byte-reproducible on one SQLite version (a fixture is regenerated together with its pin).

The expectations (plan 4I6 Task 5) are written through the independent oracle telegram_postbox_oracle.py, which reads
the finished bytes (the main file, the -wal) and imports nothing of this module or the encoder: <variant>.expect.json
(the four variants the parser refuses keep an empty record list, ruling F8; their errors are asserted by the Go tests),
tgios-deleted.recover.expect.json (typed recovery of t7, ruling B5; RECOVER_SCENARIOS is its registry because SCENARIOS
is keyed by row) and testdata/headers/headers.expect.json (the gate verdict of each header shape; the entropy hint of
the two shapes without the magic is stated here, ENTROPY_HINT, ruling F13). Every row of the plan's scenario table is
also checked against the oracle's records (check_scenario), so the oracle and the scenario agree.

All data is fictional. Key material of K1-K8 (and K9-K14 of plan 4I6b) is patterns ("TGIOS-KEYMATERIAL-<n>") and
32-byte 0xA5 runs that the tests search for in every output.

Plan 4I6b Task 4 adds the plan's "Fixture scenario additions" (M30-M37, M40-M57, MR1-MR8 in t6, RS1-RS5 in t14,
X40-X51) and the app-faithful variant tgios-securedelete, whose deletes set secure_delete as the app does
(SecureDelete, facts.tsv secure.*); tgios-deleted stays a non-app-faithful stress variant (secure_delete off for every
delete).

Plan 4I6c Task 5 adds the plan's Stage C rows: the polls M48 and M49 with every key the pin reads, M60-M62 and M64
(its ref names MR9, a t6 Direct poll), the t18 rows CU1-CU6 (in tgios-main, -deleted, -v24, -noversion, -nosig,
-sigmismatch and -walonly; tgios-hostile's t18 holds X120-X124 only, and tgios-securedelete, tgios-indextrace and the
header source have no t18), the hostile rows X89 and X110-X124, and the app-faithful variant tgios-indextrace
(IT1-IT16, the t4 message-index rows whose traces Stage C maps). K15 and K16 are fixture key bytes like K1-K14.

Plan 4I6c Task 6: the oracle's Stage C features (index-traces, field-sites, poll, about) are checked by --features
against the Stage C rows (check_stage_c, check_hostile) and, for the variants of RECOVER_SCENARIOS, against the
recover rows (check_recover); recover_expect hands each t4 row's cells and history relation to the oracle. --check
also requires the committed header shapes to be the generated ones (ruling T5d).

Plan 4I6d Task 8 adds five text-index variants (rows F1-F10, S1, U1, W1-W6, H1-H12): tgios-fts, tgios-fts-sd,
tgios-fts-undecided, tgios-fts-wal and tgios-fts-hostile. TextStore writes their rows with the app's statements, one
transaction per change; check_text compares each row with the independent fts5_oracle.py and logs it. FTS5 bytes are
reproducible from one FTS5 source check-in only, so create_db, which writes every ft41, refuses another (fts_guard,
ruling Q8). The Stage D oracle features are named in STAGE_D as the parser maps them.
"""
import argparse
import gzip
import hashlib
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

import fts5_oracle as F  # noqa: E402
import telegram_postbox_encode as E  # noqa: E402
import telegram_postbox_oracle as P  # noqa: E402
import telephony_common as C  # noqa: E402

FAMILY = "telegram-ios"
# ruling B5: Stage A claims t7 only; a recovered t2 row stays a generic db_row (the t2 mapping is not total)
CLAIMED = ("t7",)
D = 1700000000
SEED = 4006
PAGE = 4096
SALT1, SALT2 = 0x4D494E55, 0x54494F53  # the fixed WAL salts
ACCOUNT = "9876543210"  # the scenario's account directory account-9876543210 (the Go tests bundle the store under it)
REFUSED = ("tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch")  # no record (ruling F8)
RECOVER_SCENARIOS = {}  # variant -> C.Scenario, the typed recovery registry (SCENARIOS is keyed by row)

# ---------------------------------------------------------------- peers and small spec helpers

SELF = E.peer(0, 1000001)


def uid(n):
    return E.peer(0, n)


GROUP, CHANNEL, COMMUNITY, SECRET, NOPEER = (
    E.peer(1, 2000001), E.peer(2, 3000001), E.peer(2, 3000002), E.peer(3, 4000001), E.peer(2, 3000099))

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


U2 = uid(1000002)
msg("M1", U2, out=True, text="Hello", ts=D + 1)
msg("M2", U2, author=U2, text="Hi back", ts=D + 2)
msg("M3", U2, text="Third message", ts=D + 3)
msg("M4", U2, author=uid(1000009), text="Fourth message", ts=D + 4)
msg("M5", GROUP, author=U2, text="Group message")
msg("M6", CHANNEL, author=CHANNEL, text="Channel post")
msg("M7", CHANNEL, text="Channel post without an author")
msg("M8", COMMUNITY, author=U2, text="Community message")
msg("M9", NOPEER, out=True, text="To a peer without a row")
msg("M10", SECRET, text="Secret message", media=[file_obj("application/octet-stream", 2048, resource=secret_resource(3), size64=False)])
msg("M11", U2, out=True, flags=2, text="Failed send")
msg("M12", U2, out=True, flags=33, text="Queued send")
msg("M13", U2, text="Forwarded", forward={"author": uid(1000004), "date": D - 100, "source_peer": CHANNEL,
                                           "source_message": [CHANNEL, 0, 77], "signature": "Editor", "psa": "fixture", "flags": 1})
msg("M14", U2, out=True, text="Reply, edited, autoremove", attrs=[
    O("ReplyMessageAttribute", ("p", "i64", U2), ("i", "i64", 0 | 1 << 32)),
    O("EditedMessageAttribute", ("d", "i32", D + 60), ("h", "i32", 0)),
    O("AutoremoveTimeoutMessageAttribute", ("t", "i32", 86400), ("c", "i32", D + 10))])
msg("M15", U2, text="Here is the file", media=[file_obj("application/pdf", 1048576, ["report.pdf"], resource=cloud_resource())])
msg("M16", U2, text="Two names", media=[file_obj("text/plain", 2048, ["a.txt", "b.txt"], size64=False)])
# M17's fourth attribute stands for the Codable adapter's form: the adapter writes the same keyed wire form as the
# plain encoder (design 4.5, AdaptedPostboxEncoder), so its bytes are those of a plain declared attribute; no fact
# says which attribute class goes through the adapter, so it is not labelled codable. The encode-codable form (a root
# in a Bytes value, facts sealed.SecretFileEncryptionKey.2 and .3) is U2's cd and ci.
msg("M17", U2, text="Four attributes", attrs=[
    O(0x0badc0de, ("x", "i32", 1)), O("WasScheduledMessageAttribute"), O("TelegramMediaFile.VideoThumbnail", ("x", "i32", 2)),
    O("ViewCountMessageAttribute", ("c", "i32", 7))])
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

# ---------------------------------------------------------------- plan 4I6b "Fixture scenario additions" (Task 4)
# Referenced media (M30-M37 beside M19's ref), media detail (M40-M49), entities and reactions (M50-M55), read state
# (M56, M57). Their t6 rows are MR1-MR8 and their t14 rows RS1-RS5 (below the peers); K9-K14 are key-material patterns
# in keys never read.


def mid(ns, i):
    """A MediaId value (facts.tsv layout.media_id) as hex."""
    return E.media_id(ns, i).hex()


def cloud_res(n):
    """A cloud resource whose file reference is key material n (K9, K11, K14): never read, only resource_present."""
    return O("CloudFileMediaResource", ("d", "i32", 2), ("fr", "bytes", keybytes(n)))


def rep(w, h, n, extra=()):
    return O("TelegramMediaImageRepresentation", ("dx", "i32", w), ("dy", "i32", h), ("hv", "bool", False), ("ip", "bool", False),
             ("r", "obj", cloud_res(n)), *extra)


def fname(n):
    return O("TelegramMediaFileAttribute", ("t", "i32", 0), ("fn", "str", n))


def media_file(ns, i, mt, size, name=None):
    """A TelegramMediaFile with its MediaId i (the key a Reference's embedded medium is matched by)."""
    return O("TelegramMediaFile", ("i", "bytes", mid(ns, i)), ("mt", "str", mt), ("s64", "i64", size),
             ("at", "objs", [fname(name)] if name else []))


def ent(start, end, kind, *extra):
    return O("MessageTextEntity", ("start", "i32", start), ("end", "i32", end), ("_rawValue", "i32", kind), *extra)


def entities_attr(ents):
    return O("TextEntitiesMessageAttribute", ("entities", "objs", ents))


def reaction(*value, c=1, cord=None):
    f = list(value) + [("c", "i32", c)]
    if cord is not None:
        f.append(("cord", "i32", cord))
    return O("MessageReaction", *f)


def text_of(n, words):
    """n bytes of ASCII text: words repeated and cut."""
    out = (words * (n // len(words) + 1))[:n]
    if len(out.encode("utf-8")) != n:
        raise SystemExit("text_of: not %d bytes" % n)
    return out


# the type-specific keys of a MessageTextEntity (design 4.8): Pre, TextUrl, TextMention, BlockQuote, CustomEmoji,
# FormattedDate, Custom
ENTITY_EXTRA = {9: [("language", "str", "go")], 10: [("url", "str", "fixture.invalid/link")], 11: [("peerId", "i64", uid(1000002))],
                14: [("cl", "bool", True)], 18: [("f", "i64", 5000000002)], 19: [("format", "i32", 1), ("date", "i32", D + 7)],
                0x7FFFFFFF: [("type", "i32", 3)]}
ENTITY_TYPES = list(range(1, 21)) + [0x7FFFFFFF, 99]
DICE, THUMBS, FIRE, HEART = "\U0001f3b2", "\U0001f44d", "\U0001f525", "❤"

msg("M30", U2, text="Referenced media, embedded elsewhere", refs=[(0, 556)])
msg("M31", U2, text="Embeds the notes", media=[media_file(0, 556, "text/plain", 512, "notes.txt")])
msg("M32", U2, text="Ref with no media row", refs=[(0, 557)])
msg("M33", U2, text="Ref to an absent message", refs=[(0, 558)])
msg("M34", U2, text="Ref to a message without that medium", refs=[(0, 559)])
msg("M35", U2, text="Ref to itself", refs=[(0, 560)])
msg("M36", U2, text="Three refs", refs=[(0, 561), (0, 561), (0, 555)])
msg("M37", U2, text="Referenced image", refs=[(0, 563)])
msg("M40", U2, text="Image", media=[O("TelegramMediaImage", ("i", "bytes", mid(0, 700)), ("r", "objs", [
    rep(90, 90, 9), rep(320, 320, 9),
    # the th double key (facts.tsv dupkey.TelegramMediaImageRepresentation.th): Bytes, then the Int32 type hint
    rep(1280, 960, 9, extra=[("th", "bytes", keybytes(9)), ("th", "i32", 1), ("prf", "bytes", keybytes(9))])]),
    ("itd", "bytes", keybytes(10)), ("fl", "i32", 3), ("rf", "bytes", keybytes(9)), ("em", "bytes", keybytes(9)),
    ("vid", "obj", O("TelegramMediaImage.VideoRepresentation", ("dx", "i32", 640), ("dy", "i32", 640), ("r", "obj", cloud_res(9)))))])
msg("M41", U2, text="Map", media=[O("TelegramMediaMap", ("la", "double", 37.7749), ("lo", "double", -122.4194), ("hdg", "i32", 90),
                                      ("acc", "double", 15.5), ("bt", "i32", 900),
                                      ("ve", "obj", O("MapVenue", ("ti", "str", "Fixture Cafe"), ("ad", "str", "1 Example St"),
                                                      ("pr", "str", "fixture-provider"), ("id", "str", "v-1"), ("ty", "str", "cafe"))),
                                      # ruling T2d: adr is decoded through a closure and not mapped in 4I6b
                                      ("adr", "obj", O("MapGeoAddress", ("gp_co", "str", "US"), ("gp_sta", "str", "CA"),
                                                       ("gp_ci", "str", "Example City"), ("gp_str", "str", "Example Street"))))])
msg("M42", U2, text="Map at zero", media=[O("TelegramMediaMap", ("la", "double", 0.0), ("lo", "double", 0.0))])
VCARD = text_of(300, "BEGIN:VCARD VERSION:3.0 FN:Dana Example TEL:+1 555 000 0007 END:VCARD ")
msg("M43", U2, text="Contact", media=[O("TelegramMediaContact", ("n.f", "str", "Dana"), ("n.l", "str", "Example"),
                                          ("pn", "str", "+1 555 000 0007"), ("p", "i64", uid(1000007)), ("vc", "str", VCARD))])
msg("M44", U2, text="Dice", media=[O("TelegramMediaDice", ("e", "str", DICE), ("v", "i32", 4), ("gos", "bytes", keybytes(13)),
                                       ("goa", "bytes", keybytes(13)))])
msg("M45", U2, text="Story", media=[O("TelegramMediaStory", ("pid", "i64", uid(1000002)), ("sid", "i32", 42), ("mns", "bool", True))])
msg("M46", U2, text="Pending webpage", media=[O("TelegramMediaWebpage", ("i", "bytes", mid(0, 800)), ("ct", "i32", 0),
                                                  ("pendingDate", "i32", D + 5), ("pendingUrl", "str", "fixture.invalid/a"))])
msg("M47", U2, text="Loaded webpage", media=[O("TelegramMediaWebpage", ("i", "bytes", mid(0, 801)), ("ct", "i32", 1),
                                                 ("u", "str", "fixture.invalid/article"), ("d", "str", "fixture.invalid"), ("ty", "str", "article"),
                                                 ("ws", "str", "Fixture Site"), ("ti", "str", "Fixture title"),
                                                 ("tx", "str", text_of(5000, "Fixture description text for the loaded webpage. ")),
                                                 ("au", "str", "Fixture Author"), ("du", "i32", 30),
                                                 ("im", "obj", O("TelegramMediaImage", ("i", "bytes", mid(0, 802)), ("r", "objs", [rep(800, 600, 11)]))),
                                                 ("ipd", "bytes", keybytes(11)), ("ip", "bytes", keybytes(11)))])


# ---------------------------------------------------------------- polls (plan 4I6c Task 5, design 4.4, 7.2)
# Every key the reader reads at the pin (SyncCore_TelegramMediaPoll.swift, keys.tsv; facts.tsv poll.*), each class in
# its read order. The opaque option and voter ids carry key material K12 (the pattern, then a distinguishing byte;
# compared as bytes, never emitted), and so do the quiz's ca and the poll's ph (an int64: the last 8 bytes of the K12
# pattern); K15 is the key material of the images under am, an option's md and the quiz's solmd (a cloud resource's
# file reference). The keys the parser never reads (ca, ph, sub, cnt, rd, sa, hr, solmd, option md) are written with
# values of the types design 4.4 gives them; rd, sa and hr, whose types it does not give, as Int32.


def k12(n):
    """An opaque poll option id: the K12 pattern, then the byte n."""
    return (pat(12) + bytes([n])).hex()


PH_K12 = struct.unpack("<q", pat(12)[-8:])[0]  # the poll's ph, an int64 holding K12's last 8 bytes


def k15_image(i):
    """A TelegramMediaImage whose one representation's resource holds K15."""
    return O("TelegramMediaImage", ("i", "bytes", mid(0, i)), ("r", "objs", [rep(320, 240, 15)]))


def poll_kind(v, m, hash=None):
    o = O("TelegramMediaPollKind", ("_v", "i32", v), ("m", "i32", m))
    return o if hash is None else dict(o, hash=hash)


def option(text, oid, *extra):
    return O("TelegramMediaPollOption", ("t", "str", text), ("i", "bytes", oid), *extra)


def voters(oid, c=None, *extra):
    return O("TelegramMediaPollOptionVoters", ("i", "bytes", oid), *([("c", "i32", c)] if c is not None else []), *extra)


def results(v=None, *extra):
    return O("TelegramMediaPollResults", *([("v", "objs", v)] if v is not None else []), *extra)


def poll(pid, *fields):
    """A TelegramMediaPoll whose i is the MediaId (0, pid) and whose other fields are given in read order."""
    return O("TelegramMediaPoll", ("i", "bytes", mid(0, pid)), *fields)


def poll_full(pid, kind, extra_results=(), ca=None):
    """M48's shape (M49 with kind 1, a quiz: ca, a solution and cr on Yes): every key the pin reads, in its order."""
    quiz = kind == 1
    yes = voters(k12(1), 3, ("s", "i32", 1), ("cr", "i32", 1 if quiz else 0), ("orv", "i64a", [U2]))
    return poll(pid, ("pb", "i32", 1), ("kn", "obj", poll_kind(kind, 0 if quiz else 1)), ("t", "str", "Fixture question?"),
                ("te", "objs", [ent(0, 7, 6)]),
                ("os", "objs", [option("Yes", k12(1), ("et", "objs", [ent(0, 3, 7)]), ("md", "obj", k15_image(910 + kind)),
                                       ("d", "i32", D + 10), ("ab", "i64", uid(1000003))),
                                option("No", k12(2))]),
                *([("ca", "bytesa", [ca])] if ca is not None else []),
                ("rs", "obj", results([yes, voters(k12(2), 1)], ("t", "i32", 4), ("rv", "i64a", [U2, uid(1000003)]),
                                      *extra_results, ("uns", "bool", True), ("cvs", "bool", True))),
                ("ic", "i32", 0), ("dt", "i32", 3600), ("dd", "i32", D + 86400), ("ph", "i64", PH_K12), ("oa", "i32", 0),
                ("rd", "i32", 0), ("sa", "i32", 0), ("hr", "i32", 0), ("cr", "i32", 1), ("am", "obj", k15_image(920 + kind)),
                ("sub", "stra", ["fixture-subject"]), ("cnt", "stra", ["ZZ"]))


msg("M48", U2, text="Poll", media=[poll_full(900, 0)])
msg("M49", U2, text="Quiz", media=[poll_full(901, 1, ca=keybytes(12), extra_results=[
    ("sol", "str", "Fixture solution"), ("solent", "objs", [ent(0, 7, 6)]), ("solmd", "obj", k15_image(930))])])
msg("M50", U2, text=text_of(70, "Every entity type in one text. "),
    attrs=[entities_attr([ent(i * 3, i * 3 + 2, k, *ENTITY_EXTRA.get(k, ())) for i, k in enumerate(ENTITY_TYPES)])])
msg("M51", U2, text="Two entity lists", attrs=[entities_attr([ent(0, 3, 6)]), entities_attr([ent(0, 3, 7)])])
_wrong = dict(ent(0, 3, 6), hash=E.murmur3_32(b"NotAnEntity"))  # the element's stored hash is another class's (design 6.3)
msg("M52", U2, text="Wrong element hash", attrs=[entities_attr([ent(4, 8, 7), _wrong])])
msg("M53", U2, text="Reactions", attrs=[
    O("ReactionsMessageAttribute", ("vl", "bool", True), ("tg", "bool", False),
      ("r", "objs", [reaction(("v", "str", THUMBS), c=3, cord=0), reaction(("cfid", "i64", 5000000001), c=1),
                     reaction(("star", "i64", 0), c=2)]),
      ("rp", "objs", [O("ReactionsMessageAttribute.RecentPeer", ("v", "str", THUMBS), ("l", "i32", 0), ("u", "i32", 0), ("my", "i32", 0),
                        ("p", "i64", uid(1000002)), ("ts", "i32", D + 50)),
                      O("ReactionsMessageAttribute.RecentPeer", ("cfid", "i64", 5000000001), ("l", "i32", 1), ("u", "i32", 1), ("my", "i32", 1),
                        ("p", "i64", SELF), ("ts", "i32", D + 51))]),
      ("tp", "objs", [O("ReactionsMessageAttribute.TopPeer", ("p", "i64", uid(1000003)), ("c", "i32", 2), ("t", "bool", True),
                        ("m", "bool", False), ("anon", "bool", False))])),
    # ruling T2d: the pending reaction's val is a field object decoded through a closure, not mapped in 4I6b
    O("PendingReactionsMessageAttribute", ("reac", "objs", [
        O("PendingReactionsMessageAttribute.PendingReaction", ("val", "obj", O("MessageReaction.Reaction", ("v", "str", HEART))),
          ("sa", "i64", 0))]))])
msg("M54", U2, text="A reaction with no value", attrs=[O("ReactionsMessageAttribute", ("vl", "bool", False), ("tg", "bool", False),
                                                          ("r", "objs", [reaction(c=1)]))])
msg("M55", U2, text="Mixed-type and nil copies", attrs=[O("ReactionsMessageAttribute", ("vl", "bool", False), ("tg", "bool", False), ("r", "objs", [
    O("MessageReaction", ("v", "nil", None), ("v", "str", FIRE), ("c", "i32", 5), ("c", "str", "5", "unchecked"))]))])
# M56 (Review Focus 3): M5's timestamp and a larger id in the same dialog and namespace, so its index is above RS2's
# marks by the id alone. The plan's "id one above M5's" would give M18's MessageId (0:2) a second message; the id the
# generator assigns (4) keeps the tie broken by the id.
msg("M56", GROUP, author=U2, text="After the group read mark", ts=SCENARIOS["M5"]["ts"])
msg("M57", U2, ns=1, text="Local namespace message")  # ruling F7: incoming, in a namespace RS1 has no state for
# plan 4I6c Task 5: an older-shape poll (no pb, kn, te, dd, rs), voters matched by opaque id (one option with no entry,
# its i empty), two entries for one option's id, and a message whose ref (0, 564) names MR9, a t6 Direct poll
msg("M60", U2, text="Older poll", media=[poll(902, ("t", "str", "Older question?"),
                                              ("os", "objs", [option("A", k12(5)), option("B", k12(6))]), ("ic", "i32", 0))])
msg("M61", U2, text="Poll with an empty option id", media=[poll(
    903, ("pb", "i32", 1), ("kn", "obj", poll_kind(0, 0)), ("t", "str", "Empty id?"),
    ("os", "objs", [option("A", k12(0x11)), option("B", "")]), ("rs", "obj", results([voters(k12(0x11), 2)], ("t", "i32", 2))))])
msg("M62", U2, text="Poll with two entries for one option", media=[poll(
    904, ("pb", "i32", 1), ("kn", "obj", poll_kind(0, 0)), ("t", "str", "Twice?"),
    ("os", "objs", [option("A", k12(0x21)), option("B", k12(0x22))]),
    ("rs", "obj", results([voters(k12(0x21), 1), voters(k12(0x21), 2)], ("t", "i32", 3))))])
msg("M64", U2, text="Referenced poll", refs=[(0, 564)])

peer_row("U1", "t2", SELF, user(1000001, "Owner", p="15550000001", fl=0x155))
peer_row("U2", "t2", U2, user(1000002, "Alice", "Example", "alice_ex", "15550000002", fl=0x0AA, extra=[
    ("ah", "i64", struct.unpack("<q", b"TGIOS-AH")[0]),
    ("cd", "bytes", {"root": O("TelegramMediaFile", ("mt", "str", "image/png"), ("r", "obj", secret_resource(6)), codable=True)}),
    # K7 (ruling T2b): TelegramMediaImage.r is an object array of representations (keys.tsv); the key sits in a
    # representation's resource
    ("ci", "bytes", {"root": O("TelegramMediaImage", ("r", "objs", [O("TelegramMediaImageRepresentation", ("dx", "i32", 90), ("dy", "i32", 90),
                                                                        ("r", "obj", secret_resource(7)))]), codable=True)})]))
# U3 and U9 (fix round 1 of Task 9, ruling T9c): a Nil bi and a Nil ah are decided as not present
peer_row("U3", "t2", uid(1000003), user(1000003, "Bob", extra=[("bi", "nil", None)]))
peer_row("U4", "t2", uid(1000004), user(1000004, "", "Solo"))
peer_row("U5", "t2", uid(1000005), user(1000005))
peer_row("U6", "t2", uid(1000006), user(1000006, "Botty", extra=[("bi", "obj", O("BotUserInfo", ("f", "i32", 0)))]))
peer_row("U9", "t2", uid(1000009), user(1000009, "Carol", extra=[("ah", "nil", None)]))
peer_row("G1", "t2", GROUP, O("TelegramGroup", ("i", "i64", GROUP), ("t", "str", "Fixture group"), ("pc", "i32", 3), ("m", "i32", 0), ("d", "i32", D - 5000)))
peer_row("CH1", "t2", CHANNEL, O("TelegramChannel", ("i", "i64", CHANNEL), ("t", "str", "Fixture channel"), ("un", "str", "fixture_channel"),
                                  ("d", "i32", D - 4000), ("ps", "i32", 0), ("fl", "i32", 0)))
peer_row("CM1", "t2", COMMUNITY, O("TelegramCommunity", ("i", "i64", COMMUNITY), ("t", "str", "Fixture community"), ("d", "i32", D - 3000),
                                    ("ps", "i32", 0), ("fl", "i32", 0), ("cid", "bool", False)))
peer_row("S1", "t2", SECRET, O("TelegramSecretChat", ("i", "i64", SECRET), ("r", "i64", uid(1000003)),
                                ("h", "i64", struct.unpack("<q", b"TGIOS-K4")[0]), ("d", "i32", D - 2000), ("o", "i32", 0), ("s", "i32", 0), ("at", "i32", 0)))
SCENARIOS["T16"] = {"table": "t16", "peers": [uid(1000002), uid(1000004)]}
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



def index_of(name):
    """(timestamp, peer, namespace, id) of a scenario message: its MessageIndex."""
    r = SCENARIOS[name]
    return (r["ts"], r["peer"], r["ns"], r["id"])


def media_row(name, ns, i, value):
    SCENARIOS[name] = {"table": "t6", "key": E.media_key(ns, i).hex(), "value": value.hex()}


def ref_to(name):
    ts, p, ns, i = index_of(name)
    return E.t6_reference(p, ns, i, ts)


media_row("MR1", 0, 555, E.t6_direct(media_file(0, 555, "application/zip", 4096, "archive.zip"), 2))
media_row("MR2", 0, 556, ref_to("M31"))
media_row("MR3", 0, 558, E.t6_reference(U2, 0, 999, D + 999))  # no t7 row has this index
media_row("MR4", 0, 559, ref_to("M31"))
media_row("MR5", 0, 560, ref_to("M35"))
media_row("MR6", 0, 561, E.t6_direct(media_file(0, 561, "audio/ogg", 1000), 1))
media_row("MR7", 0, 562, E.t6_direct(media_file(0, 562, "image/gif", 2000, "unreferenced.gif"), 1))
media_row("MR8", 0, 563, E.t6_direct(O("TelegramMediaImage", ("i", "bytes", mid(0, 563)), ("r", "objs", [rep(640, 480, 14)]), ("fl", "i32", 0)), 1))
media_row("MR9", 0, 564, E.t6_direct(poll(564, ("pb", "i32", 0), ("kn", "obj", poll_kind(0, 0)), ("t", "str", "Referenced question?"),
                                          ("os", "objs", [option("Up", k12(0x31)), option("Down", k12(0x32))]),
                                          ("rs", "obj", results([voters(k12(0x31), 1)], ("t", "i32", 1)))), 1))  # plan 4I6c: M64 names it


def read_row(name, key, value):
    SCENARIOS[name] = {"table": "t14", "key": key, "value": value.hex()}


_id = {n: SCENARIOS[n]["id"] for n in ("M1", "M3", "M4", "M23", "M24")}
read_row("RS1", U2, E.read_states([E.read_state_id(0, _id["M3"], _id["M1"], _id["M4"], 1)]))
read_row("RS2", GROUP, E.read_states([E.read_state_index(0, index_of("M5"), index_of("M5"), 0, flags=1)]))
read_row("RS3", SECRET, E.read_states([struct.pack("<ib", 0, 2) + bytes(20)]))  # kind 2: no pinned writer writes it
read_row("RS4", COMMUNITY, E.read_states([E.read_state_id(0, 3, 2, 4, 1), E.read_state_id(0, 5, 2, 6, 0)]))
read_row("RS5", SELF, E.read_states([E.read_state_id(0, _id["M24"], _id["M23"], _id["M24"], 0)]))
SCENARIOS["K9"] = {"in": "M40", "form": "representation and video resources, th Bytes, prf, rf and em"}
SCENARIOS["K10"] = {"in": "M40", "form": "TelegramMediaImage.itd"}
SCENARIOS["K11"] = {"in": "M47", "form": "the webpage image's resource, ipd and ip"}
SCENARIOS["K12"] = {"in": "M48, M49, M60-M62, MR9", "form": "option and voter i, quiz ca, poll ph (its last 8 bytes, an int64)"}
SCENARIOS["K13"] = {"in": "M44", "form": "dice gos and goa"}
SCENARIOS["K14"] = {"in": "MR8", "form": "the t6 Direct image's representation resource"}
SCENARIOS["K15"] = {"in": "M48, M49, CU1", "form": "the image resources under am, option md, solmd and CachedUserData phv"}


def pin_fact(key):
    """The value facts.tsv gives key at the pin."""
    with open(os.path.join(E.SCHEMAS, "facts.tsv"), encoding="utf-8") as f:
        for line in f:
            r = line.rstrip("\n").split("\t")
            if r[0] == key and len(r) > 2 and r[2] == "24638bc":
                return r[1]
    raise SystemExit("facts.tsv: no %s at the pin" % key)


# t18, the cached peer data (plan 4I6c Task 5, design 4.6, 6.7): CU1-CU6 keyed by the packed user id, each one root;
# the account's own user (1000001) has no row. CU1 also holds the photo key facts.tsv cached_user.photo_key names, a
# field object whose image resource holds K15 (never read: the parser reads only a).
def cached_row(name, n, spec):
    SCENARIOS[name] = {"table": "t18", "key": uid(n), "value": {"root": spec}}


cached_row("CU1", 1000002, O("CachedUserData", ("a", "str", "Fixture about text"),
                             (pin_fact("cached_user.photo_key"), "obj", O("CachedPeerProfilePhoto", ("i", "obj", k15_image(940))))))
cached_row("CU2", 1000003, O("CachedUserData"))
cached_row("CU3", 1000004, O("CachedUserData", ("a", "nil", None)))
cached_row("CU4", 1000005, O("CachedUserData", ("a", "nil", None), ("a", "str", "Second about text")))
cached_row("CU5", 1000006, O("CachedGroupData", ("a", "str", "Group about text")))
cached_row("CU6", 1000009, O("NotACachedClass", ("a", "str", "Unknown class about text")))

MSG_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t7"]
PEER_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t2"]
MEDIA_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t6"]
READ_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t14"]
CACHED_ROWS = [n for n in SCENARIOS if SCENARIOS[n].get("table") == "t18"]
# The plan 4I6b oracle features whose expectations are written (P5): telegram_postbox_oracle.FEATURES names them
# (media-refs, site-elements, media-detail-1, media-detail-2, read-state). A feature task's only oracle change is one
# name added here, then the expectations are regenerated; check_scenario's checks follow the features named.
STAGE_B = ("media-refs", "site-elements", "media-detail-1", "media-detail-2", "read-state")
# The plan 4I6c oracle features whose expectations are written (P5), passed beside STAGE_B; Tasks 8-11 each add theirs.
STAGE_C = ("embedding-packed", "index-traces", "field-sites", "poll", "about")
# The plan 4I6d oracle features whose expectations are written (P5); Tasks 10 and 11 each add theirs.
STAGE_D = ("fts-content", "fts-residue")
COMMITTED = STAGE_B + STAGE_C + STAGE_D  # the features of every committed expectation


def claimed_of(features):
    """The tables the typed recovery registry claims under the oracle features: t7 (ruling B5), t4 once index-traces
    maps its rows (plan 4I6c, design 6.3) and ft41_content once fts-content does (plan 4I6d, preflight F21)."""
    return (CLAIMED + (("t4",) if "index-traces" in features else ())
            + (("ft41_content",) if "fts-content" in features else ()))


def claim_text(scen):
    """scen with the columns of ft41_content when it claims that table: a base store holds one live row of it."""
    if "ft41_content" in scen.claimed:
        scen.alias = {"ft41_content": "id"}
        scen.columns["ft41_content"] = ["id", "c0", "c1", "c2", "c3"]
    return scen


def entry_of(r):
    return E.message_entry(
        r["stable_id"], flags=r["flags"], tags=r.get("tags", 0), forward=_forward(r["forward"]), author=r["author"],
        text=r["text"],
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
    """The rows every table holds. t7 is "rowid" (the pin), "compact" (WITHOUT ROWID) or None (no t7). t18 holds
    CU1-CU6 (plan 4I6c Task 5); tgios-hostile replaces them with X120-X124, tgios-securedelete and the header source
    drop it."""
    rows = MSG_ROWS if rows is None else rows
    peers = PEER_ROWS if peers is None else peers
    return {
        "version": version, "t7": t7,
        "t0": [(2, value_of(SCENARIOS["K8"]))],
        "t1": [(bytes.fromhex(k), bytes.fromhex(v)) for k, v in SCENARIOS["K1"]["rows"]],
        "t2": [(SCENARIOS[n]["key"], value_of(SCENARIOS[n])) for n in peers],
        "t6": [(bytes.fromhex(SCENARIOS[n]["key"]), bytes.fromhex(SCENARIOS[n]["value"])) for n in MEDIA_ROWS],
        "t7r": [(key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in rows],
        "t13": [(SCENARIOS["K2"]["key"], value_of(SCENARIOS["K2"]))],
        "t14": [(SCENARIOS[n]["key"], bytes.fromhex(SCENARIOS[n]["value"])) for n in READ_ROWS],
        "t16": [(E.peer_key8(p), b"") for p in SCENARIOS["T16"]["peers"]],
        "ft41": [("c1", "i1", "fixture search text", "tag")],
        "t18": [(SCENARIOS[n]["key"], value_of(SCENARIOS[n])) for n in CACHED_ROWS],
    }


def hexlit(b):
    return "x'%s'" % b.hex()


def sqllit(v):
    """A BLOB (bytes) or TEXT (str) value as an SQL literal."""
    return hexlit(v) if isinstance(v, bytes) else "'%s'" % v.replace("'", "''")


def fts_guard(path=os.path.join(E.SCHEMAS, "facts.tsv")):
    """Stops the generator unless this sqlite3's FTS5 is the pin's source check-in (facts.tsv fts5.source_id; ruling Q8):
    another FTS5 may write other bytes into an ft41."""
    with open(path, encoding="utf-8") as f:
        rows = [line.rstrip("\n").split("\t") for line in f]
    pins = [r[1] for r in rows if r[0] == "fts5.source_id" and r[2] == "24638bc"]
    if len(pins) != 1:
        raise SystemExit("facts.tsv: %d fts5.source_id rows at the pin, want 1" % len(pins))
    con = sqlite3.connect(":memory:")
    try:
        got = con.execute("select fts5_source_id()").fetchone()[0]
    except sqlite3.OperationalError as e:
        raise SystemExit("this Python's sqlite3 has no FTS5 (%s)" % e)
    finally:
        con.close()
    if got != pins[0]:
        raise SystemExit("this Python's FTS5 is %r; the fixtures are written by %r" % (got, pins[0]))


def create_db(path, st):
    fts_guard()
    con = sqlite3.connect(path, isolation_level=None)
    con.execute("pragma page_size = %d" % st.get("page_size", PAGE))
    con.execute("pragma journal_mode = wal")
    con.execute("pragma synchronous = normal")
    con.execute("pragma temp_store = memory")
    con.execute("begin")
    con.execute(ddl("int64", 0))
    con.execute(ddl("binary", 1))
    con.execute(ddl("int64", 2))
    if "t4" in st:  # tgios-securedelete and the text-index variants
        con.execute(ddl("binary.compact", 4))
    con.execute(ddl("binary", 6))
    if st["t7"] == "rowid":
        con.execute(ddl("binary", 7))
    elif st["t7"] == "compact":
        con.execute(ddl("binary.compact", 7))
    con.execute(ddl("int64", 13))
    if "t14" in st:  # every variant but tgios-securedelete (plan 4I6b Task 10: no read state was stored there)
        con.execute(ddl("int64", 14))  # facts.tsv table.keytype.t14 int64: the packed peer (ruling PF-F8')
    con.execute(ddl("binary.compact", 16))
    con.execute(ddl("fts", 41))
    if "t18" in st:  # plan 4I6c Task 5: not in tgios-securedelete or the header source (facts.tsv table.*.t18)
        con.execute(ddl("int64", 18))
    if st["version"] is not None:
        con.execute("insert into t0(key, value) values (1, ?)", (struct.pack("<i", st["version"]),))
    for tab in ("t0", "t1", "t2", "t4", "t6", "t13", "t14", "t16"):
        for k, v in st.get(tab, ()):
            con.execute("insert into %s(key, value) values (?, ?)" % tab, (k, v))
    if st["t7"]:
        for k, v in st["t7r"]:
            con.execute("insert into t7(key, value) values (?, ?)", (k, v))
    for row in st["ft41"]:
        con.execute("insert into ft41(collectionId, itemId, contents, tags) values (?, ?, ?, ?)", row)
    for k, v in st.get("t18", ()):
        con.execute("insert into t18(key, value) values (?, ?)", (k, v))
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
    writer leaves. Each statement outside BEGIN..COMMIT is one committed frame set. The connection opens with
    secure_delete off; a statement list built by SecureDelete sets it per delete as the app does (design 4.4), while
    the other variants leave it off for every delete (tgios-deleted: a non-app-faithful stress variant)."""
    sfile = os.path.join(work, "stmts.json")
    with open(sfile, "w", encoding="utf-8") as f:
        json.dump(["pragma wal_autocheckpoint = 0", "pragma secure_delete = off"] + statements, f)
    subprocess.run([sys.executable, "-c", CHILD, path, sfile], check=True)


# ---------------------------------------------------------------- the app's secure_delete (design 4.4, ruling A4)

def secure_flags(path=os.path.join(E.SCHEMAS, "facts.tsv")):
    """table -> the secure flag every remove site of that table passes at the pin (facts.tsv secure.t4.*, secure.t6.*,
    secure.t7.*, secure.t14.*, secure.ft41.*): t4, t6 and t14 false, t7 and ft41 true. Sites of one table that disagree
    stop the generator, and so does a secure.pragma other than set-when-differs."""
    with open(path, encoding="utf-8") as f:
        rows = [line.rstrip("\n").split("\t") for line in f][1:]
    out, pragma = {}, None
    for r in rows:
        if not r[0].startswith("secure.") or r[2] != "24638bc":
            continue
        if r[0] == "secure.pragma":
            pragma = r[1]
            continue
        if r[0] == "secure.fts.remove":
            continue  # not a remove site's row (plan 4I6c): the value box's text-index delete, its flag the argument's
        parts = r[0].split(".")
        if len(parts) != 3 or not parts[2].isdigit():
            raise SystemExit("facts.tsv: %s is not secure.<table>.<n>" % r[0])
        tab, on = parts[1], {"true": True, "false": False}[r[1]]
        if out.setdefault(tab, on) != on:
            raise SystemExit("facts.tsv: the remove sites of %s disagree on secure" % tab)
    if pragma != "set-when-differs" or set(out) != {"t4", "t6", "t7", "t14", "ft41"}:
        raise SystemExit("facts.tsv: the secure_delete model is not pinned (%s, %s)" % (pragma, sorted(out)))
    return out


SECURE = secure_flags()


class SecureDelete:
    """The connection's secure_delete cache (facts.tsv secure.pragma: SqliteValueBox.remove runs PRAGMA
    secure_delete=<secure> only when secure differs from its last setting, false at open; fullTextRemove likewise). A
    set (an insert, or an upsert of an existing key) calls no remove and leaves the pragma as it is, so an in-place t7
    rewrite after a t4 or t6 delete frees the old cell with the pragma off."""

    def __init__(self):
        self.on = False  # the cache at open

    def delete(self, table, key):
        out = []
        if SECURE[table] != self.on:
            self.on = SECURE[table]
            out.append("pragma secure_delete = %d" % self.on)
        return out + ["delete from %s where %s = %s" % (table, "itemId" if table == "ft41" else "key", sqllit(key))]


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
    return "insert into %s(key, value) values (%s, %s)" % (table, sqllit(k), sqllit(v))


def exp_of(name, files):
    """The <variant>.expect.json through the oracle (empty records for a refused variant, F8). Every variant's live
    page-1 images are plaintext (design 5 applied by the oracle); a refused one is refused by its schema or version."""
    exp = C.expect_header(FAMILY, name, "facts.tsv ddl.*")
    verdict, _ = P.live_gate(files["db"], files.get("wal"))
    if verdict["verdict"] != "plaintext":
        raise SystemExit("%s: the oracle's gate gives %s" % (name, verdict))
    if name not in REFUSED:
        exp.update(P.expect(files["db"], files.get("wal"), ACCOUNT, COMMITTED))
        if name == "tgios-main":
            check_scenario(exp, COMMITTED)
    return exp


# ---------------------------------------------------------------- variants

def variant_main(work):
    """Every row of the scenario; the last four t7 rows of plan 4I6 (M22-M24 and C6) are in the WAL, so the store is
    main + -wal. Plan 4I6b's message rows follow them in one WAL frame set, so the rowids of the plan 4I6 rows stay as
    they were (t7 rowids follow the insert order); their t6 and t14 rows are in the main file."""
    late = ["M22", "M23", "M24", "C6"]
    stage_a = MSG_ROWS[:MSG_ROWS.index("C6") + 1]
    st = base_store([n for n in stage_a if n not in late])
    stmts = [ins("t7", key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in late]
    stmts += ["begin"] + [ins("t7", key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in MSG_ROWS if n not in stage_a] + ["commit"]
    files = with_wal(work, st, stmts)
    return files, exp_of("tgios-main", files)


def variant_deleted(work, features=COMMITTED):
    """The main rows, with M1 and U9 added/removed through committed WAL frame sets: M1's older image in the first
    frame set and its edit in the second; M2 and M5 deleted in the third, M3 in a later fourth; U9 deleted from t2."""
    base = [n for n in MSG_ROWS if n != "M1"]
    st = base_store(base)
    m1 = SCENARIOS["M1"]
    older = entry_of(m1)[0]
    edited = entry_of(dict(m1, text="Hello (edited)", stable_id=m1["stable_id"]))[0]
    k1 = key_of(m1)
    stmts = [ins("t7", k1, older),
             "update t7 set value = %s where key = %s" % (hexlit(edited), hexlit(k1)),
             "delete from t7 where key in (%s, %s)" % (hexlit(key_of(SCENARIOS["M2"])), hexlit(key_of(SCENARIOS["M5"]))),
             "delete from t7 where key = %s" % hexlit(key_of(SCENARIOS["M3"])),
             "delete from t2 where key = %d" % SCENARIOS["U9"]["key"]]
    files = with_wal(work, st, stmts)
    # the typed recovery registry: t7 rowids follow the insert order of a fresh rowid table, M1 comes after the base
    rowid = {n: i + 1 for i, n in enumerate(base)}
    rowid["M1"] = len(base) + 1
    live = {bytes(k): r for r, k, _ in P.view(files["db"], files["wal"])["t7"]}
    if any(live.get(key_of(SCENARIOS[n])) not in (None, rowid[n]) for n in rowid) or live.get(k1) != rowid["M1"]:
        raise SystemExit("tgios-deleted: the live t7 rowids are not the insert order")
    scen = RECOVER_SCENARIOS["tgios-deleted"] = claim_text(C.Scenario(claimed_of(features)))  # no t4 table: t4 claims no row
    scen.columns["t7"] = ["key", "value"]
    scen.write("t7", [(rowid[n], {"key": key_of(SCENARIOS[n]), "value": entry_of(SCENARIOS[n])[0]}) for n in base])
    scen.write("t7", [(rowid["M1"], {"key": k1, "value": older}), (rowid["M1"], {"key": k1, "value": edited})])
    scen.want("t7", [(rowid[n], {"key": key_of(SCENARIOS[n]), "value": entry_of(SCENARIOS[n])[0]}) for n in ("M2", "M5", "M3")])
    scen.want("t7", [(rowid["M1"], {"key": k1, "value": older})])
    return files, exp_of("tgios-deleted", files)


def _deleted_in_wal(work, version, name):
    st = base_store([], [n for n in PEER_ROWS], version=version)
    rows = ["M1", "M2", "M3"]
    stmts = ["begin"] + [ins("t7", key_of(SCENARIOS[n]), entry_of(SCENARIOS[n])[0]) for n in rows] + ["commit"]
    stmts += ["delete from t7 where key = %s" % hexlit(key_of(SCENARIOS[n])) for n in rows]
    files = with_wal(work, st, stmts)
    return files, exp_of(name, files)


def variant_v24(work):
    return _deleted_in_wal(work, 24, "tgios-v24")


def variant_noversion(work):
    return _deleted_in_wal(work, None, "tgios-noversion")


def single(work, st, name):
    path = os.path.join(work, "store.db")
    create_db(path, st)
    files = {"db": read(path)}
    return files, exp_of(name, files)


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
    files = {"db": b"", "wal": wal_write(PAGE, frames)}
    return files, exp_of("tgios-walonly", files)


# tgios-securedelete (plan 4I6b Task 4, design 7.2, rulings A4, F9, F25): user 1000005's SD1-SD6, text TGIOS-SD-<n>,
# each with its t4 row; SD3 refers to its own t6 Direct row (0, 600), SD5's earlier entry to (0, 601). Defined after
# MSG_ROWS, so tgios-main holds none of them.
SD_PEER = uid(1000005)
for _n in range(1, 7):
    msg("SD%d" % _n, SD_PEER, text="TGIOS-SD-%d" % _n, refs=[(0, 600)] if _n == 3 else [(0, 601)] if _n == 5 else [])
SD5_MEDIUM = media_file(0, 602, "text/plain", 64, "sd5-rewritten-" + "x" * 300 + ".txt")  # larger than SD1, SD2 and SD5 together


def sd_index(r):
    return E.index_key(r["peer"], r["ns"], r["id"]), E.index_value(not r["out"], r["ts"])


def variant_securedelete(work, features=COMMITTED):
    """Deletes as the app makes them (SecureDelete: facts.tsv secure.pragma; secure.t4.1-2, secure.t6.1-4 false;
    secure.t7.1-2 true), t4 before t7 (removeMessages). Checkpointed: SD1 and SD2 deleted together (their t4 rows
    with the pragma off, so their freed t4 keys stay in the main file; their t7 rows with it on, so the main file keeps
    none of their text). In the WAL only, on a new connection whose cache starts false: SD5's medium changes (its t6
    row (0, 601) deleted with the pragma off, as the cache already holds) and its t7 entry is rewritten in place by an
    upsert, which calls no remove; then SD3 (with its own t6 row) and SD4 are inserted after the checkpoint (F9) and
    each deleted. SD6 stays live. So the main file's t7 page still holds SD5's earlier entry as a live cell under the
    WAL's newer frame of that page: typed recovery gives it back from the main file (origin db-under-wal) as an earlier
    version of a live message (ruling A4), the mechanism tgios-deleted uses for M1. A version freed and checkpointed is
    not given back (a freed cell is reached through no cell pointer, and the head of a coalesced freeblock loses its
    cell header): docs/limitations/parsers.md states it. No read state was ever stored, so t14 is not created (the
    oracle-compared row of read_state no-read-state-table, plan 4I6b Task 10). Plan 4I6c: once index-traces claims t4,
    every t4 version stored is written and the deleted ones are wanted (SD1 and SD2's cells, freed with the pragma off
    and checkpointed, lie in a live page's free space, which no reader recovers; SD3 and SD4's lie in earlier WAL
    frames)."""
    sd = {n: SCENARIOS["SD%d" % n] for n in range(1, 7)}
    early5 = entry_of(sd[5])[0]
    late5 = entry_of(dict(sd[5], refs=[], media=[SD5_MEDIUM]))[0]
    st = base_store([], ["U1", "U5"])
    order = (1, 2, 5, 6)
    st["t7r"] = [(key_of(sd[n]), entry_of(sd[n])[0]) for n in order]
    st["t4"] = [sd_index(sd[n]) for n in order]
    st["t6"] = [(E.media_key(0, 601), E.t6_direct(media_file(0, 601, "text/plain", 32, "sd5.txt"), 1))]
    del st["t14"]
    del st["t18"]  # plan 4I6c Task 5: no cached peer data was stored (about_state no-cached-data-table)
    path = os.path.join(work, "store.db")
    create_db(path, st)
    claimed = claimed_of(features)
    scen = claim_text(C.Scenario(claimed, without_rowid={"t4": ("key",)} if "t4" in claimed else None))
    if "t4" in claimed:
        con = sqlite3.connect(path)
        scen.snap(con, "t4")
        con.close()
    app = SecureDelete()
    stmts = ["begin"]
    stmts += app.delete("t4", sd_index(sd[1])[0]) + app.delete("t4", sd_index(sd[2])[0])
    stmts += app.delete("t7", key_of(sd[1])) + app.delete("t7", key_of(sd[2])) + ["commit"]
    con = sqlite3.connect(path, isolation_level=None)
    con.execute("pragma secure_delete = off")  # the state the app's cache holds at open
    for q in stmts:
        con.execute(q)
    con.execute("pragma wal_checkpoint(truncate)")
    con.close()
    app = SecureDelete()  # a new connection: the cache is false again
    stmts = ["begin"] + app.delete("t6", E.media_key(0, 601))
    stmts += ["update t7 set value = %s where key = %s" % (hexlit(late5), hexlit(key_of(sd[5]))), "commit"]
    stmts += ["begin", ins("t7", key_of(sd[3]), entry_of(sd[3])[0]), ins("t4", *sd_index(sd[3])),
              ins("t6", E.media_key(0, 600), E.t6_direct(media_file(0, 600, "application/pdf", 128, "sd3.pdf"), 1)),
              ins("t7", key_of(sd[4]), entry_of(sd[4])[0]), ins("t4", *sd_index(sd[4])), "commit"]
    stmts += ["begin"] + app.delete("t4", sd_index(sd[3])[0]) + app.delete("t6", E.media_key(0, 600)) + app.delete("t7", key_of(sd[3])) + ["commit"]
    stmts += ["begin"] + app.delete("t4", sd_index(sd[4])[0]) + app.delete("t7", key_of(sd[4])) + ["commit"]
    wal_child(path, work, stmts)
    files = {"db": read(path), "wal": wal_normalize(read(path + "-wal"))}
    # the main file alone (no WAL applied) still holds SD5's earlier entry as a live t7 cell
    main_t7 = {bytes(k): bytes(v) for _, k, v in P.view(files["db"], None)["t7"]}
    if main_t7.get(key_of(sd[5])) != early5:
        raise SystemExit("tgios-securedelete: no live main-file t7 cell holds SD5's earlier entry")
    # the typed recovery registry (plan 4I6b Task 5, ruling A4): t7 rowids follow the insert order SD1, SD2, SD5, SD6
    # (1-4), then SD3 and SD4 after the largest rowid (5, 6); SD5's in-place rewrite keeps rowid 3. Every version
    # stored is written; the deleted ones and SD5's earlier entry are wanted (SD1 and SD2 were secure-deleted and
    # checkpointed, so the main file gives neither back).
    rowid = {1: 1, 2: 2, 5: 3, 6: 4, 3: 5, 4: 6}
    live = {bytes(k): r for r, k, _ in P.view(files["db"], files["wal"])["t7"]}
    if live != {key_of(sd[5]): 3, key_of(sd[6]): 4}:
        raise SystemExit("tgios-securedelete: the live t7 rowids are not SD5 3 and SD6 4")
    RECOVER_SCENARIOS["tgios-securedelete"] = scen
    scen.columns["t7"] = ["key", "value"]
    if "t4" in claimed:
        scen.write("t4", [(None, dict(zip(("key", "value"), sd_index(sd[n])))) for n in (1, 2, 5, 6, 3, 4)])
        scen.want("t4", [(None, dict(zip(("key", "value"), sd_index(sd[n])))) for n in (1, 2, 3, 4)])
    scen.write("t7", [(rowid[n], {"key": key_of(sd[n]), "value": entry_of(sd[n])[0]}) for n in (1, 2, 5, 6, 3, 4)])
    scen.write("t7", [(rowid[5], {"key": key_of(sd[5]), "value": late5})])
    scen.want("t7", [(rowid[n], {"key": key_of(sd[n]), "value": entry_of(sd[n])[0]}) for n in (1, 2, 3, 4)])
    scen.want("t7", [(rowid[5], {"key": key_of(sd[5]), "value": early5})])
    scen.wants[-1]["required"] = True  # SD5's earlier entry: a live main-file cell under the WAL's newer frame
    return files, exp_of("tgios-securedelete", files)


# ---------------------------------------------------------------- tgios-indextrace (plan 4I6c Task 5, design 4.1-4.3, 7.2)
# Self 1000001, user 1000007 and the secret chat 4000002; the tables t0, t2, t4, t6 (empty), t7 and t14 (empty), in WAL
# mode. Deletes as the app makes them (SecureDelete: secure_delete off before each t4 remove, on before each t7
# remove; t4 removes first). The message rows IT<n> have id n (IT4 namespace 1, re-keyed to namespace 0 id 5001; IT17
# in the group 2000017) and the text TGIOS-IT-<n>; IT6, IT10-IT13 and IT16 are t4 rows only. K16 is IT9's three tail
# bytes. Defined after MSG_ROWS, so tgios-main holds none of them.
IT_PEER, IT_SECRET, IT_GROUP = uid(1000007), E.peer(3, 4000002), E.peer(1, 2000017)
K16 = bytes([0xA5, 0x16, 0xA5])
IT = {}  # name -> the scenario row of a message IT row


def it_msg(name, n, peer=IT_PEER, ns=0, out=False, ts=None):
    msg(name, peer, out=out, ns=ns, ts=ts, text="TGIOS-IT-%d" % n)
    SCENARIOS[name]["id"] = n
    IT[name] = SCENARIOS[name]


it_msg("IT1", 1, out=True)
for _n in (2, 3, 5, 7, 8, 9):
    it_msg("IT%d" % _n, _n)
it_msg("IT4", 4, ns=1)
it_msg("IT14", 14, peer=IT_SECRET)
it_msg("IT15", 15, ts=0)
it_msg("IT17", 17, peer=IT_GROUP)  # ruling T6d: an incoming group message, deleted as IT8 (no t2 row: no join is made)
peer_row("IU7", "t2", IT_PEER, user(1000007, "Gina", "Example"))
peer_row("IS2", "t2", IT_SECRET, O("TelegramSecretChat", ("i", "i64", IT_SECRET), ("r", "i64", IT_PEER), ("d", "i32", D - 1000),
                                   ("o", "i32", 0), ("s", "i32", 0), ("at", "i32", 0)))


def it_index(r, flags=None, ts=None, tail=b""):
    """The t4 row of a message row: its 16-byte key, and the flags (bit 1: incoming), the timestamp and a tail."""
    f = (0 if r["out"] else 2) if flags is None else flags
    return E.index_key(r["peer"], r["ns"], r["id"]), bytes([f]) + E.i32(r["ts"] if ts is None else ts) + tail


def it_key7(r, ts=None):
    return E.message_key(r["peer"], r["ns"], r["ts"] if ts is None else ts, r["id"])


IT_T4 = {  # the t4-only rows (IT6 is inserted after the last commit; the others are deleted)
    "IT6": (E.index_key(IT_PEER, 0, 6), E.index_value(True, D + 606)),
    "IT10": (E.index_key(IT_PEER, 0, 10), bytes([1]) + E.i32(D + 610)),  # entry type 1: no message entry
    "IT11": (E.index_key(IT_PEER, 0, 11)[:15], E.index_value(True, D + 611)),
    "IT12": (E.index_key(IT_PEER, 0, 12), E.index_value(True, D + 612)[:4]),
    "IT13": (E.index_key(IT_PEER, 0, 13), "TGIOS-IT13-value"),
    "IT16": ("TGIOS-IT16-KEY16", E.index_value(True, D + 616)),
}
for _name, (_k, _v) in IT_T4.items():
    SCENARIOS[_name] = {"table": "t4", "key": _k.hex() if isinstance(_k, bytes) else {"text": _k},
                        "value": _v.hex() if isinstance(_v, bytes) else {"text": _v}}
SCENARIOS["K16"] = {"in": "IT9", "form": "the t4 value's three tail bytes"}


def create_indextrace_db(path, t2, t4, t7):
    """tgios-indextrace's store: t0 (the version), t2, t4, t6, t7 and t14 from the facts' ddl forms, nothing else."""
    con = sqlite3.connect(path, isolation_level=None)
    for q in ("pragma page_size = 4096", "pragma journal_mode = wal", "pragma synchronous = normal", "pragma temp_store = memory"):
        con.execute(q)
    con.execute("begin")
    for kind, tid in (("int64", 0), ("int64", 2), ("binary.compact", 4), ("binary", 6), ("binary", 7), ("int64", 14)):
        con.execute(ddl(kind, tid))
    con.execute("insert into t0(key, value) values (1, ?)", (struct.pack("<i", 25),))
    for tab, rows in (("t2", t2), ("t4", t4), ("t7", t7)):
        for k, v in rows:
            con.execute("insert into %s(key, value) values (?, ?)" % tab, (k, v))
    con.execute("commit")
    con.execute("pragma wal_checkpoint(truncate)")
    con.close()


def wal_frames_of(wal):
    """[(page number, page bytes, commit size)] of a WAL in log order."""
    out, off = [], 32
    while off + 24 + PAGE <= len(wal):
        pgno, size = struct.unpack_from(">II", wal, off)
        out.append((pgno, wal[off + 24:off + 24 + PAGE], size))
        off += 24 + PAGE
    return out


def spilled(statements):
    """A transaction that spills to the WAL (a cache of one page, a 64 KiB t6 value) and never commits."""
    return ["pragma cache_size = 1", "pragma cache_spill = 1", "begin"] + statements + [
        "insert into t6(key, value) values (%s, zeroblob(65536))" % hexlit(E.media_key(0, 9906))]


def warn_uncommitted(exp, frames):
    """Adds the reader's warning about the frames after the last commit, which the oracle never applies (it reads
    committed frames only): handed on with the reader's warnings, after the per-row t2 warnings (the calendar families'
    precedent states it the same way). Returns the index of the last committed frame."""
    last = max(i for i, (_, _, size) in enumerate(frames) if size)
    at = sum(1 for w in exp["warnings"] if w["table"] == "t2" and "locator" not in w)
    exp["warnings"].insert(at, {"table": "", "rowid": 0, "contains": (
        "wal-frames-not-applied: frames the engine does not apply: broken 0, detached 0, stale 0, uncommitted %d "
        "(first slot %d)" % (len(frames) - last - 1, last + 2))})
    return last


def variant_indextrace(work, features=COMMITTED):
    """The plan's IT1-IT17. In the main file, checkpointed: IT2-IT5, IT7-IT9, IT14, IT15 and IT17 with their t4 rows, and the
    t4 rows IT10-IT13 and IT16; IT7 is then deleted and checkpointed (its t4 cell, freed with the pragma off, stays in
    the live t4 page's free space; its t7 cell, freed with it on, is zeroed). Then in the WAL, one connection (cache
    false at open): IT1 inserted (commit A); IT2's timestamp update, its t4 key removed and set again and its t7 row
    re-keyed (commit B, so IT1's cells lie in a second committed frame of each page); IT3 removed (C) and re-inserted
    with another timestamp under the same t4 key (D); IT4's id change, both rows removed and added under namespace 0 id
    5001 (E); IT5's t4 row removed, its t7 row left live (F); IT1, IT8, IT9, IT14, IT15, IT17 and the t4-only rows deleted, t4
    first (G); and IT6's t4 row inserted in a transaction that spills to the WAL and never commits (H)."""
    r = IT
    early = ["IT2", "IT3", "IT4", "IT5", "IT7", "IT8", "IT9", "IT14", "IT15", "IT17"]
    t4main = [it_index(r[n], flags=0xFE, tail=K16) if n == "IT9" else it_index(r[n]) for n in early]
    t4main += [IT_T4[n] for n in ("IT10", "IT11", "IT12", "IT13", "IT16")]
    t7main = [(it_key7(r[n]), entry_of(r[n])[0]) for n in early]
    t2 = [(SCENARIOS[n]["key"], value_of(SCENARIOS[n])) for n in ("U1", "IU7", "IS2")]
    path = os.path.join(work, "store.db")
    create_indextrace_db(path, t2, t4main, t7main)
    scen = RECOVER_SCENARIOS["tgios-indextrace"] = claim_text(C.Scenario(claimed_of(features), without_rowid={"t4": ("key",)}))
    con = sqlite3.connect(path, isolation_level=None)
    rowid = {bytes(d["key"]): rid for rid, d in scen.snap(con, "t7")}
    scen.snap(con, "t4")
    con.execute("pragma secure_delete = off")  # the state the app's cache holds at open
    app = SecureDelete()
    for q in ["begin"] + app.delete("t4", it_index(r["IT7"])[0]) + app.delete("t7", it_key7(r["IT7"])) + ["commit"]:
        con.execute(q)
    con.execute("pragma wal_checkpoint(truncate)")
    con.close()
    it7 = it_index(r["IT7"])
    if it7[0] + it7[1] not in read(path) or entry_of(r["IT7"])[0] in read(path):
        raise SystemExit("tgios-indextrace: the main file does not hold IT7's freed t4 cell, or still holds its entry")
    ts2, ts3 = r["IT2"]["ts"] + 1000, r["IT3"]["ts"] + 2000
    it4 = dict(r["IT4"], ns=0, id=5001)
    gone = ["IT1", "IT8", "IT9", "IT14", "IT15", "IT17"]
    app = SecureDelete()  # the WAL's connection: the cache is false again
    v7 = {n: entry_of(r[n])[0] for n in r}
    stmts = ["begin", ins("t7", it_key7(r["IT1"]), v7["IT1"]), ins("t4", *it_index(r["IT1"])), "commit"]
    stmts += (["begin"] + app.delete("t4", it_index(r["IT2"])[0]) + [ins("t4", *it_index(r["IT2"], ts=ts2))]
              + app.delete("t7", it_key7(r["IT2"])) + [ins("t7", it_key7(r["IT2"], ts2), v7["IT2"]), "commit"])
    stmts += ["begin"] + app.delete("t4", it_index(r["IT3"])[0]) + app.delete("t7", it_key7(r["IT3"])) + ["commit"]
    stmts += ["begin", ins("t4", *it_index(r["IT3"], ts=ts3)), ins("t7", it_key7(r["IT3"], ts3), v7["IT3"]), "commit"]
    stmts += (["begin"] + app.delete("t4", it_index(r["IT4"])[0]) + [ins("t4", *it_index(it4))]
              + app.delete("t7", it_key7(r["IT4"])) + [ins("t7", it_key7(it4), v7["IT4"]), "commit"])
    stmts += ["begin"] + app.delete("t4", it_index(r["IT5"])[0]) + ["commit"]
    stmts += ["begin"]
    for n in gone:
        stmts += app.delete("t4", it_index(r[n])[0])
    for n in ("IT10", "IT11", "IT12", "IT13", "IT16"):
        stmts += app.delete("t4", IT_T4[n][0])
    for n in gone:
        stmts += app.delete("t7", it_key7(r[n]))
    stmts += ["commit"]
    stmts += spilled([ins("t4", *IT_T4["IT6"])])  # H
    wal_child(path, work, stmts)
    files = {"db": read(path), "wal": wal_normalize(read(path + "-wal"))}
    frames = wal_frames_of(files["wal"])
    last = max(i for i, (_, _, size) in enumerate(frames) if size)
    cell1 = b"".join(it_index(r["IT1"]))
    if sum(cell1 in page for _, page, _ in frames[:last + 1]) < 2:
        raise SystemExit("tgios-indextrace: IT1's t4 cell is not in two committed WAL frames")
    if not any(b"".join(IT_T4["IT6"]) in page for _, page, _ in frames[last + 1:]):
        raise SystemExit("tgios-indextrace: IT6's t4 cell is in no frame after the last commit (no spill)")
    # t7 rowids: the main rows 1-10 in insert order (IT7, rowid 5, deleted); the WAL inserts IT1, IT2', IT3', IT4' get
    # 11-14 (the largest rowid plus one)
    for i, k in enumerate([it_key7(r["IT1"]), it_key7(r["IT2"], ts2), it_key7(r["IT3"], ts3), it_key7(it4)]):
        rowid[k] = 11 + i
    live = {bytes(k): rid for rid, k, _ in P.view(files["db"], files["wal"])["t7"]}
    want_live = {k: rowid[k] for k in (it_key7(r["IT2"], ts2), it_key7(r["IT3"], ts3), it_key7(it4), it_key7(r["IT5"]))}
    if live != want_live:
        raise SystemExit("tgios-indextrace: the live t7 rowids are not the insert order")
    # the typed recovery registry: every t7 and t4 version stored is written; every version not live and not
    # secure-deleted and checkpointed (IT7) is wanted, each required in some page image
    t7v = [(n, it_key7(r[n])) for n in early + ["IT1"]]
    t7v += [("IT2", it_key7(r["IT2"], ts2)), ("IT3", it_key7(r["IT3"], ts3)), ("IT4", it_key7(it4))]
    scen.write("t7", [(rowid[k], {"key": k, "value": v7[n]}) for n, k in t7v])
    t4v = t4main + [it_index(r["IT1"]), it_index(r["IT2"], ts=ts2), it_index(r["IT3"], ts=ts3), it_index(it4), IT_T4["IT6"]]
    scen.write("t4", [(None, {"key": k, "value": v}) for k, v in t4v])
    scen.want("t7", [(rowid[it_key7(r[n])], {"key": it_key7(r[n]), "value": v7[n]}) for n in ["IT1", "IT2", "IT3", "IT4"] + gone[1:]])
    t4gone = [it_index(r[n], flags=0xFE, tail=K16) if n == "IT9" else it_index(r[n]) for n in ["IT1", "IT2", "IT3", "IT4", "IT5"] + gone[1:]]
    t4gone += [IT_T4[n] for n in ("IT6", "IT10", "IT11", "IT12", "IT13", "IT16")]
    scen.want("t4", [(None, {"key": k, "value": v}) for k, v in t4gone])
    for w in scen.wants:
        w["required"] = True
    if "t4" in scen.claimed:
        # plan 4I6c Task 8: t7's automatic index (sqlite_autoindex_t7_1, from key BLOB PRIMARY KEY) is stored with NULL
        # sql, so its columns are unknown to the reader and the images of its leaf page are labelled by fit alone;
        # here t4 is the only WITHOUT ROWID table, and an index entry (a 20-byte t7 key, the t7 rowid) fits it
        # strictly, so the reader hands those entries to the t4 mapping with basis fit (relation unknown). Each is
        # wanted under the label t4 wherever a page image holds it (not required: IT7's was zeroed); the mapping
        # reports it unmapped with the key reason. A store with a second table of t4's shape (t16) names no table.
        scen.want("t4", [(None, {"key": k, "value": rowid[k]}) for _n, k in t7v], label="t4")
    exp = exp_of("tgios-indextrace", files)
    warn_uncommitted(exp, frames)  # H's frames
    return files, exp


# ---------------------------------------------------------------- the text-index variants (plan 4I6d Task 8, design 7.2)
# Self 1000001, user 1000007 and the secret chat 4000002 (the pin indexes secret chats only, facts.tsv fts.namespaces).
# The rows of the plan's "Fixture scenario additions". Every word a check looks for starts with a letter no other word of
# its variant starts with: FTS5 stores a term without the prefix it shares with the term before it, so a raw search for
# any other word could miss one that is there. Defined after MSG_ROWS, so tgios-main holds none of them.

def collection_id(peer):
    """facts.tsv fts.collectionid: the packed peer id as the unsigned decimal of its bits."""
    return "p%d" % (peer & 0xFFFFFFFFFFFFFFFF)


def item_id(peer, ns, i):
    """facts.tsv fts.itemid."""
    return "%sa%db%d" % (collection_id(peer), ns & 0xFFFFFFFF, i & 0xFFFFFFFF)


def text_msg(i, text, peer=IT_SECRET, ns=0, tags=1):
    """One indexed message, in the form of a SCENARIOS t7 row; its time and stable id follow its id."""
    return {"stable_id": 5000 + i, "peer": peer, "ns": ns, "id": i, "ts": D + 10000 + i, "out": False, "flags": 4,
            "author": None, "text": text, "forward": None, "attrs": [], "media": [], "refs": [], "thread_id": None,
            "custom_tags": None, "tags": tags}


def text_row(m):
    """The four ft41 cells of a message (facts.tsv fts.collectionid, fts.itemid, fts.tags: t<the tag's raw value>)."""
    words = " ".join("t%d" % (1 << n) for n in range(32) if m["tags"] >> n & 1)
    return collection_id(m["peer"]), item_id(m["peer"], m["ns"], m["id"]), m["text"], words


class TextStore:
    """Writes messages as the app does: one transaction per change; a remove takes the t4 row, then the ft41 row, then the
    t7 row, each under its pinned secure_delete flag (SecureDelete), and an edit removes the ft41 row and adds it again
    (facts.tsv fts.remove.paths) while its t7 entry is set in place. An id change (F4) is written as a remove and an add,
    so its ft41 row goes before its t7 row; the app's update path removes the t7 row first (secure.t7.2), under the same
    flag. The statements go to the connection of the first
    phase (the main file, checkpointed) or, after reopen, to a list for wal_child. It keeps every version of every row
    under the rowid the engine gives it (the largest plus one, so the largest removed rowid is used again), for the
    recover scenario."""
    TABLES = ("t7", "t4", "ft41_content")
    ALIAS, KEYS = {"ft41_content": "id"}, {"t4": ("key",)}

    def __init__(self, work, st):
        st = dict(st, t4=[], t6=[], t7r=[], ft41=[])
        del st["t18"]  # no cached peer data
        self.work, self.path = work, os.path.join(work, "store.db")
        create_db(self.path, st)
        self.secure, self.later = SecureDelete(), None
        self.live = {t: {} for t in self.TABLES}  # table -> {the row's key: (rowid or None, {column: value})}
        self.versions, self.gone = [], []  # [(table, rowid, {column: value})] in write order
        self.con = sqlite3.connect(self.path, isolation_level=None)
        self.con.execute("pragma wal_autocheckpoint = 0")
        self.con.execute("pragma secure_delete = off")  # the state the app's cache holds at open

    def tx(self, *changes):
        self.run(["begin"] + [q for c in changes for q in c] + ["commit"])

    def run(self, statements):
        if self.later is not None:
            self.later += statements
            return
        for q in statements:
            self.con.execute(q)

    def reopen(self):
        """Checkpoints and closes the first phase; what follows is written to the WAL by a new connection."""
        self.run(["pragma wal_checkpoint(truncate)"])
        self.con.close()
        self.secure, self.later = SecureDelete(), []

    def finish(self, name):
        """{role: bytes} of the finished store, its live rows compared with the ones this class followed."""
        if self.later is None:
            self.reopen()
            files = {"db": read(self.path)}
        else:
            wal_child(self.path, self.work, self.later)
            files = {"db": read(self.path), "wal": wal_normalize(read(self.path + "-wal"))}
        con = sqlite3.connect(write_copy(self.work, "view.db", files))
        try:
            for table in self.TABLES:
                live = C.Scenario((table,), alias=self.ALIAS, without_rowid=self.KEYS).snap(con, table)
                want = [(rid, dict(d, id=rid) if table == "ft41_content" else d) for rid, d in self.live[table].values()]
                if sorted(live, key=lambda r: sorted(r[1].items(), key=repr).__repr__()) != sorted(
                        want, key=lambda r: sorted(r[1].items(), key=repr).__repr__()):
                    raise SystemExit("%s: the live %s rows are not the ones written" % (name, table))
        finally:
            con.close()
        return files

    def keep(self, table, key, row):
        """Records a version; an in-place change (the key is live) keeps its rowid."""
        old = self.live[table].get(key)
        rowid = None
        if table != "t4":
            rowid = old[0] if old else 1 + max([r for r, _ in self.live[table].values()], default=0)
        if old:
            self.gone.append((table,) + old)
        self.live[table][key] = (rowid, row)
        self.versions.append((table, rowid, row))

    def drop(self, table, key):
        self.gone.append((table,) + self.live[table].pop(key))

    def add_text(self, row):
        self.keep("ft41_content", row[1], dict(zip(("c0", "c1", "c2", "c3"), row)))
        return ["insert into ft41 (collectionId, itemId, contents, tags) values(%s)" % ", ".join(map(sqllit, row))]

    def remove_text(self, item):
        self.drop("ft41_content", item)
        return self.secure.delete("ft41", item)

    def add(self, m):
        k7, v7, (k4, v4) = key_of(m), entry_of(m)[0], sd_index(m)
        self.keep("t7", k7, {"key": k7, "value": v7})
        self.keep("t4", k4, {"key": k4, "value": v4})
        return [ins("t7", k7, v7), ins("t4", k4, v4)] + self.add_text(text_row(m))

    def remove(self, m):
        k4, k7 = sd_index(m)[0], key_of(m)
        self.drop("t4", k4)
        self.drop("t7", k7)
        return self.secure.delete("t4", k4) + self.remove_text(text_row(m)[1]) + self.secure.delete("t7", k7)

    def edit(self, old, new):
        """The same message id with another text or other tags."""
        k7, v7 = key_of(new), entry_of(new)[0]
        out = self.remove_text(text_row(old)[1]) + self.add_text(text_row(new))
        self.keep("t7", k7, {"key": k7, "value": v7})
        return out + ["update t7 set value = %s where key = %s" % (hexlit(v7), hexlit(k7))]

    def scenario(self, name, files, features):
        """Registers the variant's recover scenario: every version stored is written, and every one not live is wanted
        wherever a page image holds it (a removal checkpointed into the main file leaves none that a reader reaches)."""
        claimed = claimed_of(features)
        scen = RECOVER_SCENARIOS[name] = C.Scenario(claimed, alias=self.ALIAS,
                                                    without_rowid=self.KEYS if "t4" in claimed else None)
        con = sqlite3.connect(write_copy(self.work, "view.db", files))
        try:
            for table in claimed:
                scen.snap(con, table)
        finally:
            con.close()
        for table in claimed:
            scen.write(table, [(rid, d) for t, rid, d in self.versions if t == table])
            scen.want(table, [(rid, d) for t, rid, d in self.gone if t == table])


def write_copy(work, name, files):
    """The finished store's files written as work/name, for an engine to open; the path."""
    path = os.path.join(work, name)
    for role, suffix in (("db", ""), ("wal", "-wal")):
        if role in files:
            with open(path + suffix, "wb") as f:
                f.write(files[role])
    return path


def engine_instances(path):
    """The current postings as the engine states them (fts5vocab, one row per position), in fts5_oracle's form."""
    cols = {"collectionId": 0, "itemId": 1, "contents": 2, "tags": 3}
    con = sqlite3.connect(path)
    try:
        con.execute("create virtual table temp.v using fts5vocab(main, ft41, instance)")
        return sorted((F.MAIN_PREFIX + t.encode("utf-8"), doc, cols[col], off)
                      for t, doc, col, off in con.execute("select term, doc, col, offset from temp.v"))
    finally:
        con.close()


def check_text(work, name, files, rows, version=4):
    """Compares the finished store with its scenario rows through the independent segment oracle, and logs each row.
    rows: [(row, ft41 cells, residue versions of those cells, whether they are live)]; every residue version must be
    named by a row. The oracle's current postings must be the engine's (a config version the engine refuses to read is
    first set back to 4 on the copy). Returns (the ft41_data rows, the structure, the resolution)."""
    path = write_copy(work, "text.db", files)
    con = sqlite3.connect(path, isolation_level=None)
    data = dict(con.execute("select id, block from ft41_data"))
    content = [tuple(r) for r in con.execute("select c0, c1, c2, c3 from ft41_content")]
    got = con.execute("select v from ft41_config where k = 'version'").fetchone()[0]
    if got not in (4, 5):
        con.execute("update ft41_config set v = 4 where k = 'version'")
    con.close()
    if got != version:
        raise SystemExit("%s: ft41_config version %r, want %d" % (name, got, version))
    st = F.parse_structure(data[F.STRUCTURE_ROWID])
    res = F.resolve(data, st)
    if res["current"] != engine_instances(path):
        raise SystemExit("%s: the oracle's current postings are not the engine's" % name)
    found = []  # each residue version as its four cells' words in position order
    for v in res["residue"]:
        cells = [{}, {}, {}, {}]
        for e in v["entries"]:
            for col, off in e[3]:
                cells[col][off] = e[0][1:].decode("utf-8")
        found.append(tuple(" ".join(c[k] for k in sorted(c)) for c in cells))
    bad, named = [], 0
    for row, cells, want, live in rows:
        n = found.count(cells)  # the rows' words are lower-case ASCII, so a cell is its own words
        named += n
        if n != want or (cells in content) != live:
            bad.append("%s %s: %d residue versions, live %s; want %d, %s" % (name, row, n, cells in content, want, live))
        print("text", name, row, cells[1] or "(no item id)", "residue", n, "live" if live else "not live")
    if named != len(found):
        bad.append("%s: %d residue versions, %d of them named by a row" % (name, len(found), named))
    if bad:
        raise SystemExit("\n".join(bad))
    return data, st, res


def all_terms(data, st):
    """Every term of every segment, without the index prefix."""
    return {e[0][1:] for lv in st["levels"] for seg in lv["segments"] for e in F.postings(data, seg)}


def runs_over_leaf(data, entry):
    """Whether the poslist of one oracle entry runs past the content of the leaf it starts in."""
    leaf, at = entry[4], entry[5]
    b = data[leaf]
    _, end, _ = F.page_layout(b, leaf)
    _, at = F.varint(b, at, end)  # the rowid, or its delta
    size, at = F.varint(b, at, end)  # twice the poslist's bytes, plus the delete flag
    return at + (size >> 1) > end


def need_text(name, conditions):
    bad = [what for what, ok in conditions.items() if not ok]
    if bad:
        raise SystemExit("%s: not so: %s" % (name, "; ".join(bad)))


def text_base(**more):
    return dict(base_store([], ["U1", "IU7", "IS2"]), **more)


LONG_TEXT = " ".join("wave" if k % 2 else "w%d" % k for k in range(3000))  # 3,000 words; 1,500 positions of one term


def variant_fts(work, features=COMMITTED):
    """F1-F10, checkpointed into the main file. The engine merges a level when it holds 16 segments, and each transaction
    writes one, so the order decides what is left. The first 16 transactions (F6 added and removed, then 14 long messages)
    become the only segment of the oldest level: that merge drops delete markers, so nothing of F6 is left, and the word
    the 14 share has a doclist index (F8). The next 16 end with F7 added and removed; their output joins the first one on
    level 1, so this merge keeps F7's markers while its positions are gone. F7R then takes F7's rowid, and its newer
    entries for the terms they share supersede those markers: a marker-only version (ruling T4a). The rest stay in
    level 0."""
    app = TextStore(work, text_base())
    m = {"F%d" % n: text_msg(n, t) for n, t in {
        1: "harbor lantern out", 2: "meet at noon", 3: "pier seven", 4: "before", 5: "amber cup", 6: "quenched fire",
        7: "yonder hill", 9: LONG_TEXT, 10: "first draft"}.items()}
    m["F4"] = dict(m["F4"], ns=1)
    app.tx(app.add(m["F6"]))
    app.tx(app.remove(m["F6"]))
    for k in range(14):
        app.tx(app.add(text_msg(100 + k, " ".join(["so"] * 1500 + ["big%d" % k]))))
    for n in (1, 2, 3, 4, 9, 10):
        app.tx(app.add(m["F%d" % n]))
    for k in range(8):
        app.tx(app.add(text_msg(200 + k, "small%d talk" % k)))
    app.tx(app.add(m["F7"]))
    app.tx(app.remove(m["F7"]))
    app.tx(app.add(text_msg(71, "next silver")))  # F7R
    app.tx(app.remove(m["F1"]))
    f2 = dict(m["F2"], text="meet at one")
    app.tx(app.edit(m["F2"], f2))
    f3 = dict(m["F3"], tags=3)
    app.tx(app.edit(m["F3"], f3))
    f4 = dict(m["F4"], ns=0, id=5001)
    app.tx(app.remove(m["F4"]), app.add(f4))
    app.tx(app.add(m["F5"]))
    app.tx(app.remove(m["F5"]))
    app.tx(app.add(text_msg(51, "next jade")))  # F5R, under F5's rowid
    app.tx(app.remove(m["F9"]))
    f10b, f10c = dict(m["F10"], text="second draft"), dict(m["F10"], text="third draft")
    app.tx(app.edit(m["F10"], f10b))
    app.tx(app.edit(f10b, f10c))
    files = app.finish("tgios-fts")
    data, st, res = check_text(work, "tgios-fts", files, [
        ("F1", text_row(m["F1"]), 1, False), ("F2", text_row(m["F2"]), 1, False), ("F2 edited", text_row(f2), 0, True),
        ("F3", text_row(m["F3"]), 1, False), ("F3 tagged", text_row(f3), 0, True), ("F4", text_row(m["F4"]), 1, False),
        ("F4 new id", text_row(f4), 0, True), ("F5", text_row(m["F5"]), 1, False), ("F6", text_row(m["F6"]), 0, False),
        ("F7", text_row(m["F7"]), 0, False), ("F9", text_row(m["F9"]), 1, False), ("F10", text_row(m["F10"]), 1, False),
        ("F10 edited", text_row(f10b), 1, False), ("F10 edited twice", text_row(f10c), 0, True)])
    terms = all_terms(data, st)
    f9 = [e for v in res["residue"] for e in v["entries"] if e[0] == b"0wave"]  # no other message holds this word
    need_text("tgios-fts", {
        "F6's word is in no posting and no page": b"quenched" not in terms and b"quenched" not in files["db"],
        "F7's markers are kept": b"yonder" in terms,
        "F7's and F5's markers are superseded by the rows under their rowids": res["marker_only"] == 2,
        "F8 has a doclist index": any(r >> 37 and r >> 36 & 1 for r in data),
        "F9's positions run over a leaf's end": len(f9) == 1 and runs_over_leaf(data, f9[0]),
        "every leaf fits its page": max(len(b) for r, b in data.items() if r >> 37) <= PAGE - 35})
    app.scenario("tgios-fts", files, features)
    return files, exp_of("tgios-fts", files)


def variant_fts_sd(work):
    """S1: 16 messages merged into one segment, S1A removed, the index's secure-delete option set (the pin never sets it,
    facts.tsv fts.config_commands), S1B removed: the engine rewrites the leaves that hold S1B in place and sets the config
    version to 5. The pages are 2048 bytes, not the 4096 of the other variants, so a full leaf overflows its page (rulings
    T1a and T4a). S1B leaves no index entry, but the file still holds its words: the engine does not zero the bytes of a
    cell it moves when it balances a page, so a copy stays in the free space of a page, which no index entry names."""
    app = TextStore(work, text_base(page_size=2048))
    a, b, long = text_msg(1, "umbrella first"), text_msg(2, "zephyr second wave"), text_msg(3, LONG_TEXT)
    for m in [a, b, long] + [text_msg(10 + k, "shared%d wave" % k) for k in range(13)]:
        app.tx(app.add(m))
    app.tx(app.remove(a))
    leaves = "select id, block from ft41_data where id >= (1 << 37)"
    before = dict(app.con.execute(leaves))
    app.run(["insert into ft41(ft41, rank) values ('secure-delete', 1)"])
    app.tx(app.remove(b))
    after = dict(app.con.execute(leaves))
    files = app.finish("tgios-fts-sd")
    data, st, _ = check_text(work, "tgios-fts-sd", files, [
        ("S1A", text_row(a), 1, False), ("S1B", text_row(b), 0, False), ("long", text_row(long), 0, True)], version=5)
    need_text("tgios-fts-sd", {
        "S1B's word is in no posting and no ft41_data blob":
            b"zephyr" not in all_terms(data, st) and not any(b"zephyr" in v for v in data.values()),
        "a leaf is rewritten in place": any(before.get(r, v) != v for r, v in after.items()),
        "a leaf overflows its page": max(map(len, after.values())) > 2048})
    return files, exp_of("tgios-fts-sd", files)


def variant_fts_undecided(work):
    """U1: a removal, then a config version the engine does not know (written by hand: the engine writes 4 or 5)."""
    app = TextStore(work, text_base())
    gone, kept = text_msg(1, "gone words"), text_msg(2, "kept words")
    for m in (gone, kept):
        app.tx(app.add(m))
    app.tx(app.remove(gone))
    app.run(["update ft41_config set v = 6 where k = 'version'"])
    files = app.finish("tgios-fts-undecided")
    check_text(work, "tgios-fts-undecided", files,
               [("U1", text_row(gone), 1, False), ("U1 kept", text_row(kept), 0, True)], version=6)
    return files, exp_of("tgios-fts-undecided", files)


def variant_fts_wal(work, features=COMMITTED):
    """W1-W6. The main file holds two other live messages, W2, W3 and W4. In the WAL: W4 (the largest rowid) removed and
    W4R added under its rowid; W2 edited; W3's tags changed; W1 and W6 added, then a live message (so neither holds the
    largest rowid), then both removed; and W5's index row in a transaction that spills and never commits. Fewer than 16
    segments are written, so nothing merges."""
    app = TextStore(work, text_base())
    w = {n: text_msg(n, t) for n, t in {1: "vanished note", 2: "early plan", 3: "green door", 4: "last in main",
                                        5: "never committed", 6: "kestrel nest"}.items()}
    for m in (text_msg(11, "stays one"), text_msg(12, "stays two"), w[2], w[3], w[4]):
        app.tx(app.add(m))
    app.reopen()
    app.tx(app.remove(w[4]))
    app.tx(app.add(text_msg(41, "takes over")))  # W4R
    w2, w3 = dict(w[2], text="later plan"), dict(w[3], tags=3)
    app.tx(app.edit(w[2], w2))
    app.tx(app.edit(w[3], w3))
    for m in (w[1], w[6], text_msg(13, "stays three")):
        app.tx(app.add(m))
    app.tx(app.remove(w[1]))
    app.tx(app.remove(w[6]))
    w5 = text_row(w[5])
    app.run(spilled(app.add_text(w5)))
    app.drop("ft41_content", w5[1])  # stored in a frame, never live
    files = app.finish("tgios-fts-wal")
    _, _, res = check_text(work, "tgios-fts-wal", files, [
        ("W1", text_row(w[1]), 1, False), ("W2", text_row(w[2]), 1, False), ("W2 edited", text_row(w2), 0, True),
        ("W3", text_row(w[3]), 1, False), ("W3 tagged", text_row(w3), 0, True), ("W4", text_row(w[4]), 1, False),
        ("W5", w5, 0, False), ("W6", text_row(w[6]), 1, False)])
    frames = wal_frames_of(files["wal"])
    exp = exp_of("tgios-fts-wal", files)
    last = warn_uncommitted(exp, frames)
    w6 = [e[4] for v in res["residue"] for e in v["entries"] if e[0] == b"0kestrel"]  # its leaf
    cells = C.live_cells(files, "ft41_data")
    need_text("tgios-fts-wal", {
        "W5's content row is only in a frame after the last commit":
            [b"never committed" in p for _, p, _ in frames].index(True) > last,
        "the old content rows of W1, W2, W3, W4 and W6 are in the main file or the WAL":  # a row's TEXT cells adjoin
            all(any("".join(text_row(w[n])).encode() in d for d in files.values()) for n in (1, 2, 3, 4, 6)),
        "W6's superseded leaf is live in a WAL frame": len(w6) == 1 and cells[w6[0]]["file"] == "wal"})
    app.scenario("tgios-fts-wal", files, features)
    return files, exp


def variant_fts_hostile(work):
    """H1-H12, not app-faithful: H1-H10 are written as ft41 rows only, with cells the app never writes (H8 an item of a
    user, whom the pin does not index), then removed. H11 sets automerge, a config command. H12 is a message whose ft41 row
    is removed while its t7 and t4 rows stay. Five live messages beside them make the first 16 transactions merge into one
    segment, and the 11 removals stay in level 0."""
    app = TextStore(work, text_base())
    own = collection_id(IT_SECRET)

    def item(i):
        return item_id(IT_SECRET, 0, i)

    h = {"H1": (own, "p01a0b1", "leading zero", "t1"), "H2": (own, "p18446744073709551616a0b1", "too large", "t1"),
         "H3": (own, "p4000002a0b7 p4000002a0b8", "two items", "t1"), "H4": (own, "x p4000002a0b9", "second word", "t1"),
         "H5": (own, "", "no item", "t1"), "H6": (own, item(6), "see p4000002a0b10 there", "t1"),
         "H7": (own, item(7), "odd tags", "t1 x"), "H8": (collection_id(U2), item_id(U2, 0, 8), "plain chat", "t1"),
         "H9": ("p999", item(9), "other chat", "t1"), "H10": ("", item(10), "no chat", "t1")}
    h12 = text_msg(12, "orphan words")
    for k in range(5):
        app.tx(app.add(text_msg(21 + k, "stays%d here" % k)))
    for cells in h.values():
        app.tx(app.add_text(cells))
    app.tx(app.add(h12))
    app.run(["insert into ft41(ft41, rank) values ('automerge', 8)"])  # H11
    for cells in list(h.values()) + [text_row(h12)]:
        app.tx(app.remove_text(cells[1]))
    files = app.finish("tgios-fts-hostile")
    check_text(work, "tgios-fts-hostile", files, [(n, cells, 1, False) for n, cells in h.items()]
               + [("H12", text_row(h12), 1, False)])
    exp = exp_of("tgios-fts-hostile", files)
    need_text("tgios-fts-hostile", {
        "H12's message is live": any(r["body"] == h12["text"] for r in exp["records"]),
        "H12's t4 key is live (finish compared the t4 rows)": sd_index(h12)[0] in app.live["t4"]})
    return files, exp


FTS_VARIANTS = {"tgios-fts": variant_fts, "tgios-fts-sd": variant_fts_sd, "tgios-fts-undecided": variant_fts_undecided,
                "tgios-fts-wal": variant_fts_wal, "tgios-fts-hostile": variant_fts_hostile}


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
    # X17 (fix round 1 of Task 5): a TelegramUser whose read stops inside its body: i reads whole, fn declares 100
    # bytes and holds 2, inside a correct object length; every mapped key is undecided, never absent, never warned
    body = E.field_head("i", E.T_I64) + E.i64(uid(1000017)) + E.field_head("fn", E.T_STR) + E.i32(100) + b"Tr"
    rows.append(("X17", "t2", uid(1000017), E.field_head("_", E.T_OBJ) + E.u32(E.class_hash("TelegramUser")) + E.i32(len(body)) + body))
    full, offs = entry_of(SCENARIOS["M13"])
    t7("X100", full, ts=D + 100, key=E.message_key(U2, 0, D + 100, 100))
    cuts = E.truncation_points(offs)
    for i, c in enumerate(cuts):
        rows.append(("X%d" % (101 + i), "t7", E.message_key(U2, 0, D + 101 + i, 101 + i), full[:c]))
    if len(cuts) != len(offs) + sum(1 for _, s, e in offs if e - s >= 2):
        raise SystemExit("the X101... cuts do not match the entry's field boundaries")
    # fix round 1 of Task 9 (rulings T9b, T9d, T9e; 4I4 duration states): a TelegramUser root at a key that is not a
    # canonical user-namespace key (X18 group namespace, X19 non-canonical, X20 .max), one with a duplicated unmapped
    # key (X21); phone calls with differing dr copies (X22), a vc of another wire type (X23), an action whose read stops
    # (X24), a negative duration (X25) and a duration with a sentinel key timestamp (X26)
    for name, key, fn in (("X18", E.peer(1, 1000018), "Grp"), ("X19", 7 << 32, "NonCanon"), ("X20", 0x7FFFFFFF << 32, "Max")):
        rows.append((name, "t2", key, E.root(O("TelegramUser", ("i", "i64", key), ("fn", "str", fn)))))
    rows.append(("X21", "t2", uid(1000021), E.root(O("TelegramUser", ("i", "i64", uid(1000021)), ("fn", "str", "Twin"),
                                                     ("zz", "i32", 1), ("zz", "i32", 2)))))
    # X27 (final review F3, ledger T9g): a TelegramUser whose read stops after two differing fn copies: the copies read
    # whole before the stop already differ, so the given name is conflict; every other mapped key is undecided
    body = (E.field_head("i", E.T_I64) + E.i64(uid(1000027)) + E.field_head("fn", E.T_STR) + E.lenbytes(b"Ann")
            + E.field_head("fn", E.T_STR) + E.lenbytes(b"Bea") + E.field_head("ln", E.T_STR) + E.i32(100) + b"Tr")
    rows.append(("X27", "t2", uid(1000027), E.field_head("_", E.T_OBJ) + E.u32(E.class_hash("TelegramUser")) + E.i32(len(body)) + body))

    def act(*fields, tail=b""):
        # tail: raw field bytes the encoder's key-type check would refuse (X23: vc of another wire type)
        body = E.obj_body(O("TelegramMediaAction", ("_rawValue", "i32", 14), ("i", "i64", 9100), *fields)) + tail
        return E.field_head("_", E.T_OBJ) + E.u32(E.class_hash("TelegramMediaAction")) + E.i32(len(body)) + body

    stopped = act(("dr", "i32", 0))
    for name, mid, media, ts in (("X22", 22, act(("dr", "i32", 0), ("dr", "i32", 3)), D + 22),
                                 ("X23", 23, act(("dr", "i32", 0), tail=E.field_head("vc", E.T_STR) + E.lenbytes(b"yes")), D + 23),
                                 ("X24", 24, stopped[:-2], D + 24),
                                 ("X25", 25, act(("dr", "i32", 2), ("d", "i32", -5)), D + 25),
                                 ("X26", 26, act(("dr", "i32", 2), ("d", "i32", 30)), 0)):
        rows.append((name, "t7", E.message_key(U2, 0, ts, mid), E.message_entry(200 + mid, flags=4, text="", media=[media])[0]))
    rows += stage_b_hostile_rows()
    rows += stage_c_hostile_rows()
    return rows


def stage_b_hostile_rows():
    """Plan 4I6b's hostile rows: X40-X45, X58, X65, X66, X70-X72, X79-X81 and X83-X88 are this variant's only t6 rows (ruling
    F23; X58 onwards: the final review, ruling FR1), X46 a t14 row beside RS1-RS5, X76-X78 t2 rows, X47-X57, X59-X64,
    X67-X69, X73, X74 and X82 t7 rows (X52-X54: plan 4I6b Task 9; X55-X57: ruling T8d). Each t6 row but X45 is named by
    one message (X40m-X44m, ids 40-44; X58m, X65m, X66m, X70m, X71m (X71, X72), X79m (X79-X81), X83m, X84m (X84-X87) and X88m, and X82 names X58);
    X46m (id 46) is a message of X46's peer. Message ids stay below 100 (X100 and its cuts own 100 and above)."""
    rows = []
    small = media_file(0, 9000, "text/plain", 1, "x.txt")

    def t6(name, i, value, key=None):
        rows.append((name, "t6", key if key is not None else E.media_key(0, i), value))

    def t7(name, mid, peer=U2, **kw):
        rows.append((name, "t7", E.message_key(peer, 0, D + mid, mid), E.message_entry(300 + mid, flags=4, text="x", **kw)[0]))

    obj = E.root(small)
    t6("X40", 9040, bytes([2]) + bytes(20))  # entry type 2
    t6("X41", 9041, bytes([0]) + E.i32(len(obj) + 100) + obj + E.i32(1))  # the Direct length runs past the end
    t6("X42", 9042, bytes([0]) + E.i32(len(obj)) + obj)  # no reference count
    t6("X43", 9043, E.t6_direct(small, 1) + bytes([0]) + b"trail")  # trailing bytes
    t6("X44", 9044, "TGIOS-X44-not-a-blob")  # a TEXT value
    t6("X45", None, E.t6_direct(small, 1), key=bytes([0, 0, 0, 45]))  # a 4-byte key, named by no message
    for k in range(40, 45):
        t7("X%dm" % k, k, media_refs=[(0, 9000 + k)])
    x46 = uid(1000046)
    rows.append(("X46", "t14", x46, E.read_states([E.read_state_id(0, 1, 1, 1, 0)], count=3)))  # a count past the bytes
    t7("X46m", 46, peer=x46)
    t7("X47", 47, media=[E.root(O("TelegramMediaMap", ("la", "double", float("nan")), ("lo", "double", float("inf"))))])
    t7("X48", 48, attributes=[E.root(entities_attr([ent(0, 1, 6) for _ in range(257)]))])
    t7("X49", 49, attributes=[E.root(O("ReactionsMessageAttribute", ("vl", "bool", False), ("tg", "bool", False),
                                       ("r", "objs", [reaction(("cfid", "i64", 6000000000 + i)) for i in range(65)])))])
    t7("X50", 50, media=[E.root(O("TelegramMediaPoll", ("pb", "i32", 0), ("kn", "obj", O("TelegramMediaPollKind", ("_v", "i32", 0), ("m", "i32", 0))),
                                  ("t", "str", "Many options?"),
                                  ("os", "objs", [O("TelegramMediaPollOption", ("t", "str", "o%d" % i), ("i", "bytes", "%02x" % i)) for i in range(65)])))])
    t7("X51", 51, attributes=[E.root(entities_attr([ent(-1, 2, 6), ent(5, 3, 7)]))])
    # plan 4I6b Task 9: a webpage whose MediaId is 4 bytes and whose ct is absent (webpage_id_state malformed,
    # content_state_state undecided), and a loaded one (ct 2: any ct other than 0) with two differing im copies
    # (has_image_state conflict), a string du (mixed-type-key, no duration) and an fi present
    t7("X52", 52, media=[E.root(O("TelegramMediaWebpage", ("i", "bytes", "00010203")))])
    t7("X53", 53, media=[E.root(O("TelegramMediaWebpage", ("i", "bytes", mid(0, 853)), ("ct", "i32", 2), ("u", "str", "fixture.invalid/x53"),
                                  ("du", "str", "30", "unchecked"), ("im", "obj", O("TelegramMediaImage", ("i", "bytes", mid(0, 854)))),
                                  ("im", "obj", O("TelegramMediaImage", ("i", "bytes", mid(0, 855)))),
                                  ("fi", "obj", O("TelegramMediaFile", ("i", "bytes", mid(0, 856))))))])
    # Task 9 fix round 1: ct written twice (0 and 1) is content_state_state conflict, and neither form's keys are read
    t7("X54", 54, media=[E.root(O("TelegramMediaWebpage", ("i", "bytes", mid(0, 854)), ("ct", "i32", 0), ("ct", "i32", 1),
                                  ("pendingUrl", "str", "fixture.invalid/x54-pending"), ("u", "str", "fixture.invalid/x54")))])
    # plan 4I6b ruling T8d: an image whose r holds a sized representation without r beside a sealed element (largest_state
    # and resource_present_state undecided), an image whose one representation writes r twice with two values (an r
    # conflict: both undecided), and a map whose venue is a sealed object (venue_state sealed). A sealed object is
    # written with no body: it is never walked, and it holds no key material.
    sealed_el = O("SecretFileEncryptionKey")
    t7("X55", 55, media=[E.root(O("TelegramMediaImage", ("i", "bytes", mid(0, 955)), ("r", "objs", [
        O("TelegramMediaImageRepresentation", ("dx", "i32", 20), ("dy", "i32", 20)), sealed_el])))])
    t7("X56", 56, media=[E.root(O("TelegramMediaImage", ("i", "bytes", mid(0, 956)), ("r", "objs", [
        O("TelegramMediaImageRepresentation", ("dx", "i32", 30), ("dy", "i32", 30), ("r", "obj", O("CloudFileMediaResource", ("d", "i32", 2))),
          ("r", "obj", O("CloudFileMediaResource", ("d", "i32", 3))))])))])
    t7("X57", 57, media=[E.root(O("TelegramMediaMap", ("la", "double", 1.5), ("lo", "double", 2.5), ("ve", "obj", sealed_el)))])
    # plan 4I6b final review (ruling FR1): X58m names X58 (a Direct row) and a key with no row (media_ref_state partial);
    # X59 an image whose MediaId is 11 bytes; X60 a map whose acc is NaN; X61 a map whose venue is of another decided
    # class; X62 and X63 two differing ReactionsMessageAttribute and PendingReactionsMessageAttribute copies; X64 a
    # reaction writing cord twice with two values; X65 and X66 References (named by X65m and X66m) whose index peer is
    # non-canonical and a namespace-2 peer with no t2 row. Their embedding messages do not exist.
    t6("X58", 9058, E.t6_direct(media_file(0, 9058, "text/plain", 58, "x58.txt"), 1))
    t7("X58m", 58, media_refs=[(0, 9058), (0, 9059)])
    t7("X59", 59, media=[E.root(O("TelegramMediaImage", ("i", "bytes", mid(0, 959)[:22])))])
    t7("X60", 60, media=[E.root(O("TelegramMediaMap", ("la", "double", 1.5), ("lo", "double", 2.5), ("acc", "double", float("nan"))))])
    t7("X61", 61, media=[E.root(O("TelegramMediaMap", ("la", "double", 1.5), ("lo", "double", 2.5),
                                  ("ve", "obj", O("TelegramMediaFile", ("i", "bytes", mid(0, 961))))))])

    def reactions(c):
        return E.root(O("ReactionsMessageAttribute", ("vl", "bool", False), ("tg", "bool", False),
                        ("r", "objs", [reaction(("cfid", "i64", 6000000062), c=c)])))

    def pending(n):
        return E.root(O("PendingReactionsMessageAttribute", ("reac", "objs", [
            O("PendingReactionsMessageAttribute.PendingReaction", ("val", "obj", O("MessageReaction.Reaction", ("v", "str", "+"))),
              ("sa", "i64", 0)) for _ in range(n)])))
    t7("X62", 62, attributes=[reactions(1), reactions(2)])
    t7("X63", 63, attributes=[pending(1), pending(2)])
    t7("X64", 64, attributes=[E.root(O("ReactionsMessageAttribute", ("vl", "bool", False), ("tg", "bool", False), ("r", "objs", [
        O("MessageReaction", ("cfid", "i64", 6000000064), ("c", "i32", 1), ("cord", "i32", 0), ("cord", "i32", 1))])))])
    t6("X65", 9065, E.t6_reference(7 << 32, 0, 65, D + 65))  # 7 << 32: namespace 7, id 0 is not the canonical .max
    t7("X65m", 65, media_refs=[(0, 9065)])
    t6("X66", 9066, E.t6_reference(E.peer(2, 3000066), 0, 66, D + 66))
    t7("X66m", 66, media_refs=[(0, 9066)])
    # the rest of the Stage B states a SQLite row can reach (ruling FR1): X67 entities with no _rawValue (type_state
    # undecided) and two TextMentions, one of a non-canonical peer and one of a namespace-2 peer with no t2 row; X68 an
    # entities key beside a copy of another type (entities_value_flags); X69 a venue of a class the table does not name;
    # X70 a t6 Direct medium of such a class (item_state unknown-class); X71 and X72 References whose index peer is .max
    # and of a namespace facts.tsv does not name (both named by X71m); X73 a ReactionsMessageAttribute, a
    # PendingReactionsMessageAttribute and a TextEntitiesMessageAttribute none of which reads (each list's state
    # undecided); X74 an image with two differing i copies and a map with two differing acc and ve copies (conflict);
    # X67 also names .max, unnamed-namespace and X76-X78's peers in TextMentions; X76-X78 t2 rows at namespace-2 keys (a TelegramUser, a class the table does not name, a TelegramChannel whose read
    # stops) and the References X79-X81 to them (named by X79m: embedding_peer_class_state class-mismatch, unknown-class,
    # undecided); X82 a phone call naming X58 (media_ref_state not-resolved: a call resolves nothing); X83 a NULL t6 value;
    # X84-X87 t6 Direct media that do not read; X88 a Direct entry of negative length.
    t7("X67", 67, attributes=[E.root(entities_attr([O("MessageTextEntity", ("start", "i32", 0), ("end", "i32", 1)),
                                                     ent(0, 1, 11, ("peerId", "i64", 7 << 32)),
                                                     ent(0, 1, 11, ("peerId", "i64", E.peer(2, 3000067))),
                                                     ent(0, 1, 11, ("peerId", "i64", 0x7FFFFFFF << 32)),
                                                     ent(0, 1, 11, ("peerId", "i64", E.peer(5, 67)))] +
                                                    [ent(0, 1, 11, ("peerId", "i64", E.peer(2, n))) for n in (3000076, 3000077, 3000078)]))])
    t7("X68", 68, attributes=[E.root(O("TextEntitiesMessageAttribute", ("entities", "objs", [ent(0, 1, 6)]),
                                       ("entities", "str", "x", "unchecked")))])
    t7("X69", 69, media=[E.root(O("TelegramMediaMap", ("la", "double", 1.5), ("lo", "double", 2.5), ("ve", "obj", O("FixtureUnnamedVenue"))))])
    t6("X70", 9070, E.t6_direct(O("FixtureUnnamedMedium"), 1))
    t7("X70m", 70, media_refs=[(0, 9070)])
    t6("X71", 9071, E.t6_reference(0x7FFFFFFF << 32, 0, 71, D + 71))
    t6("X72", 9072, E.t6_reference(E.peer(5, 72), 0, 72, D + 72))
    t7("X71m", 71, media_refs=[(0, 9071), (0, 9072)])
    bad = bytes([1]) + b"x" + bytes([0xFF]) + b"\0\0\0\0"  # a key of wire type 0xFF: the object does not read (X2's body)
    t7("X73", 73, attributes=[_attr_raw(bad, cls) for cls in
                              ("ReactionsMessageAttribute", "PendingReactionsMessageAttribute", "TextEntitiesMessageAttribute")])
    t7("X74", 74, media=[E.root(O("TelegramMediaImage", ("i", "bytes", mid(0, 974)), ("i", "bytes", mid(0, 975)))),
                         E.root(O("TelegramMediaMap", ("la", "double", 1.5), ("lo", "double", 2.5), ("acc", "double", 1.0),
                                  ("acc", "double", 2.0), ("ve", "obj", O("MapVenue", ("ti", "str", "A"))),
                                  ("ve", "obj", O("MapVenue", ("ti", "str", "B")))))])
    for name, n, spec in (("X76", 3000076, O("TelegramUser", ("i", "i64", E.peer(2, 3000076)), ("fn", "str", "Chan"))),
                          ("X77", 3000077, O("FixtureUnnamedPeer"))):
        rows.append((name, "t2", E.peer(2, n), E.root(spec)))
    body = E.field_head("i", E.T_I64) + E.i64(E.peer(2, 3000078)) + E.field_head("t", E.T_STR) + E.i32(100) + b"Tr"
    rows.append(("X78", "t2", E.peer(2, 3000078), E.field_head("_", E.T_OBJ) + E.u32(E.class_hash("TelegramChannel")) + E.i32(len(body)) + body))
    for name, n in (("X79", 76), ("X80", 77), ("X81", 78)):
        t6(name, 9000 + int(name[1:]), E.t6_reference(E.peer(2, 3000000 + n), 0, n, D + n))
    t7("X79m", 79, media_refs=[(0, 9079), (0, 9080), (0, 9081)])
    call = E.root(O("TelegramMediaAction", ("_rawValue", "i32", 14), ("i", "i64", 9182), ("dr", "i32", 2), ("d", "i32", 5)))
    rows.append(("X82", "t7", E.message_key(U2, 0, D + 82, 82), E.message_entry(382, flags=4, text="", media=[call], media_refs=[(0, 9058)])[0]))
    t6("X83", 9083, None)  # a NULL value (the ref's state null)
    t7("X83m", 83, media_refs=[(0, 9083)])
    # X84-X87: t6 Direct media that do not read (item_state sealed, malformed, cap, truncated), named by X84m
    cut = E.field_head("mt", E.T_STR) + E.i32(100) + b"Tr"
    for name, obj in (("X84", E.root(sealed_el)), ("X85", _attr_raw(bad, "TelegramMediaFile")), ("X86", E.root(_nest(33))),
                      ("X87", E.field_head("_", E.T_OBJ) + E.u32(E.class_hash("TelegramMediaFile")) + E.i32(len(cut)) + cut)):
        t6(name, 9000 + int(name[1:]), bytes([0]) + E.i32(len(obj)) + obj + E.i32(1))
    t7("X84m", 84, media_refs=[(0, 9084), (0, 9085), (0, 9086), (0, 9087)])
    t6("X88", 9088, bytes([0]) + E.i32(-1) + bytes(8))  # a Direct entry of negative length (the ref's state malformed)
    t7("X88m", 88, media_refs=[(0, 9088)])
    return rows


def stage_c_hostile_rows():
    """Plan 4I6c's hostile rows. X89 (ruling T2a): a t6 Reference whose index peer is a canonical secret chat, a
    namespace with no address form (embedding_peer_packed with embedding_peer_namespace_label), named by X89m. X110-X119
    (message ids 90-99; X50 is the 65-option poll): a poll whose kn is stored with another class's hash, kn's _v 7, 65
    recent voters, two options with one opaque id and one results entry, kn an Int32, pb 5, rs stored with another
    class's hash, an rs.v entry whose i is an Int32, a 4-byte i, kn written twice and differing; X125 (message id 86,
    ruling T6c): option A's i readable and the one rs.v entry's, option B's i an Int32. X120-X124: t18 rows of
    users 1000010-1000014 (X120p and X124p are the t2 rows of the two users no earlier hostile row has; X11-X13 are the
    other three): a TEXT value, a root cut inside a, a sealed class's root (written with no body), an empty a and a
    5,000-byte a."""
    rows = []

    def t7(name, mid, media):
        rows.append((name, "t7", E.message_key(U2, 0, D + mid, mid), E.message_entry(300 + mid, flags=4, text="x", media=[media])[0]))

    rows.append(("X89", "t6", E.media_key(0, 9089), E.t6_reference(E.peer(3, 4000089), 0, 89, D + 89)))
    rows.append(("X89m", "t7", E.message_key(U2, 0, D + 89, 89), E.message_entry(389, flags=4, text="x", media_refs=[(0, 9089)])[0]))
    kn = ("kn", "obj", poll_kind(0, 0))
    opts = ("os", "objs", [option("A", k12(0x41)), option("B", k12(0x42))])
    rs = results([voters(k12(0x41), 1)], ("t", "i32", 1))

    def p(n, *fields):
        """Poll X<n>: its i (0, 9000 + n), then the fields."""
        return E.root(poll(9000 + n, *fields))

    # X117's rs: the poll and rs whole, one rs.v entry's i an Int32 (design 6.6: an entry whose i cannot be read)
    rs_bad_i = results([voters(k12(0x41), 1), O("TelegramMediaPollOptionVoters", ("i", "i32", 0x42, "unchecked"), ("c", "i32", 1))],
                       ("t", "i32", 2))
    for name, mid, media in (
            ("X110", 90, p(110, ("pb", "i32", 1), ("kn", "obj", poll_kind(0, 0, hash=E.murmur3_32(b"NotAPollKind"))),
                           ("t", "str", "X110?"), opts, ("rs", "obj", rs))),
            ("X111", 91, p(111, ("pb", "i32", 1), ("kn", "obj", poll_kind(7, 0)), ("t", "str", "X111?"), opts, ("rs", "obj", rs))),
            ("X112", 92, p(112, ("pb", "i32", 1), kn, ("t", "str", "X112?"), opts,
                           ("rs", "obj", results([voters(k12(0x41), 1)], ("t", "i32", 65),
                                                 ("rv", "i64a", [uid(5000000 + i) for i in range(65)]))))),
            ("X113", 93, p(113, ("pb", "i32", 1), kn, ("t", "str", "X113?"),
                           ("os", "objs", [option("A", k12(0x41)), option("B", k12(0x41))]), ("rs", "obj", rs))),
            ("X114", 94, p(114, ("pb", "i32", 1), ("kn", "i32", 0, "unchecked"), ("t", "str", "X114?"), opts, ("rs", "obj", rs))),
            ("X115", 95, p(115, ("pb", "i32", 5), kn, ("t", "str", "X115?"), opts, ("rs", "obj", rs))),
            ("X116", 96, p(116, ("pb", "i32", 1), kn, ("t", "str", "X116?"), opts,
                           ("rs", "obj", dict(rs, hash=E.murmur3_32(b"NotAPollResults"))))),
            ("X117", 97, p(117, ("pb", "i32", 1), kn, ("t", "str", "X117?"), opts, ("rs", "obj", rs_bad_i))),
            ("X118", 98, E.root(O("TelegramMediaPoll", ("i", "bytes", "00010203"), ("pb", "i32", 1), kn, ("t", "str", "X118?"), opts,
                                  ("rs", "obj", rs)))),
            ("X119", 99, p(119, ("pb", "i32", 1), kn, ("kn", "obj", poll_kind(1, 0)), ("t", "str", "X119?"), opts, ("rs", "obj", rs))),
            ("X125", 86, p(125, ("pb", "i32", 1), kn, ("t", "str", "X125?"),
                            ("os", "objs", [option("A", k12(0x41)),
                                            O("TelegramMediaPollOption", ("t", "str", "B"), ("i", "i32", 0x41, "unchecked"))]),
                            ("rs", "obj", rs)))):
        t7(name, mid, media)
    for name, n in (("X120p", 1000010), ("X124p", 1000014)):
        rows.append((name, "t2", uid(n), E.root(O("TelegramUser", ("i", "i64", uid(n)), ("fn", "str", "About%d" % n)))))
    cut = E.root(O("CachedUserData", ("a", "str", "Cut about text")))
    for name, n, value in (("X120", 1000010, "TGIOS-X120-text"),
                           ("X121", 1000011, cut[:-4]),
                           ("X122", 1000012, E.root(O("SecretChatState"))),
                           ("X123", 1000013, E.root(O("CachedUserData", ("a", "str", "")))),
                           ("X124", 1000014, E.root(O("CachedUserData", ("a", "str", text_of(5000, "Fixture about text, long. ")))))):
        rows.append((name, "t18", uid(n), value))
    return rows


HOSTILE_CUTS = len(E.truncation_points(entry_of(SCENARIOS["M13"])[1]))


def variant_hostile(work):
    rows = hostile_rows()
    st = base_store([], [])
    st["t7r"] = [(k, v) for _, t, k, v in rows if t == "t7"]
    st["t2"] = [(k, v) for _, t, k, v in rows if t == "t2"]
    st["t6"] = [(k, v) for _, t, k, v in rows if t == "t6"]  # the hostile t6 rows only (rulings F23, FR1)
    st["t14"] = st["t14"] + [(k, v) for _, t, k, v in rows if t == "t14"]  # RS1-RS5 and X46
    st["t16"] = st["t16"] + [(b"", b"")]  # M2 of Task 9's fix round: a key that is not 8 bytes names no peer
    st["t18"] = [(k, v) for _, t, k, v in rows if t == "t18"]  # X120-X124 only (plan 4I6c Task 5)
    return single(work, st, "tgios-hostile")


for _name, _t, _k, _v in hostile_rows():  # the hostile rows as literals (their bytes, hex)
    SCENARIOS[_name] = dict({"table": _t, "key": _k.hex() if isinstance(_k, bytes) else _k},
                            **({"value_null": True} if _v is None else {"value_text": _v} if isinstance(_v, str) else {"value_hex": _v.hex()}))


def recover_expect(variant, files, features=COMMITTED, log=None):
    """The <variant>.recover.expect.json: every recovered row of a claimed table through the oracle with env None. A t7
    row (B5) states raw.live_key_state by its own key against the live t7 keys (P10). A t4 row (claimed under the
    feature index-traces, plan 4I6c design 6.3) is a message-index trace or a row unmapped with the oracle's reason,
    from its cells (a TEXT cell handed on as text), the history row's relation (plan 4I6c Task 4) and the store check
    of the live t4. An ft41_content row (claimed under fts-content, plan 4I6d design 6.5) is unmapped with the oracle's
    reason, from its cells, its relation, the live rows and the store check of the text index. log, a list: each mapped t4
    or ft41_content row as (table, key, value, relation, the record or the reason), an ft41_content row by its itemId and
    contents."""
    live = P.live_t7_keys(files["db"], files.get("wal"))
    reason = P.index_check(files["db"], files.get("wal")) if "index-traces" in features else None
    content = "ft41_content" in claimed_of(features) and "ft41_content" in RECOVER_SCENARIOS[variant].claimed
    if content:
        text_reason = P.content_check(files["db"], files.get("wal"))
        items = {} if text_reason else P.live_content(files["db"], files.get("wal"))

    def cell(v):  # recover_oracle hands a TEXT cell on as bytes and a BLOB as C.Blob
        return bytes(v) if isinstance(v, C.Blob) else v.decode("utf-8", errors="surrogateescape") if isinstance(v, bytes) else v

    def expect_fn(table, d, env, file, relation):
        if table == "t4":
            key, value = cell(d["key"]), cell(d["value"])
            got = P.recovered(None, key, value, live, file, features, table="t4", relation=relation, index_reason=reason)
            if log is not None:
                log.append((table, key, value, relation, got))
            return C.Unmapped(got) if isinstance(got, str) else got
        if table == "ft41_content":
            cells = [cell(d[c]) for c in ("c0", "c1", "c2", "c3")]
            got = P.recovered_content(cells, relation, items, text_reason, features)
            if log is not None:
                log.append((table, cells[1], cells[2], relation, got))
            return C.Unmapped(got)
        if table != "t7":
            raise SystemExit("%s: the oracle maps no recovered %s row" % (variant, table))
        return P.recovered(d["rowid"], d["key"], d["value"], live, file, features)

    return C.recover_oracle(variant, files, RECOVER_SCENARIOS[variant], lambda f: None, expect_fn, with_relation=True)


def residue_variants(features=COMMITTED):
    """The variants that get a <variant>.residue.expect.json: none until the features name fts-residue."""
    return RESIDUE_VARIANTS if "fts-residue" in features else ()


def residue_expect(variant, files, features=COMMITTED):
    """The <variant>.residue.expect.json of the one residue mapping, ft41 (plan 4I6d design 6.4): the oracle's findings, each
    placed in its live ft41_data cell by the independent page walker."""
    found, notes, warnings = P.residue(files["db"], files.get("wal"), features)
    findings = [dict(f, record=C.Unmapped(f["record"])) if isinstance(f["record"], str) else f for f in found]
    return C.residue_expect(variant, files, ("ft41",), findings, notes, warnings)


def check_scenario(exp, features=()):
    """The plan's scenario table, row by row, against the oracle's records of tgios-main: the oracle states what the
    scenario says (and nothing of the key material). The checks follow the plan 4I6b features named (F18): a row a
    feature maps is checked in its Stage A form while the feature is off and in its Stage B form once it is on."""
    by = {}
    for n in MSG_ROWS:
        r = SCENARIOS[n]
        by[(r["peer"], r["ns"], r["id"])] = n
    for n in PEER_ROWS:
        by[("t2", SCENARIOS[n]["key"])] = n
    rec = {}
    for x in exp["records"]:
        raw = x["payload"]["raw"]
        name = by[(raw["peer_packed"], raw["namespace"], raw["id"])] if x["table"] == "t7" else by[("t2", x["rowid"])]
        rec[name] = x
    bad = []

    def need(name, cond, what):
        if not cond:
            bad.append("%s: %s (%s)" % (name, what, json.dumps(rec.get(name), sort_keys=True)[:400]))

    def pl(name):
        return rec[name]["payload"]

    def parts(name):
        return [(p["role"], p["address"]) for p in pl(name)["participants"]]

    types = [x["type"] for x in exp["records"]]
    need("all", (types.count("message"), types.count("call"), types.count("contact")) == (54, 6, 7), "54 messages, 6 calls, 7 contacts")
    u2 = [("to", "user:1000002")]
    need("M1", parts("M1") == u2 and pl("M1")["status"] == "sent" and pl("M1")["guid"] == "0:1" and rec["M1"]["time"] == P.iso(D + 1), "out, sent, guid 0:1, D+1")
    need("M2", parts("M2") == [("from", "user:1000002")] and pl("M2")["status"] == "received" and pl("M2")["thread"]["group"] is False, "from the dialog, received, not a group")
    need("M3", parts("M3") == [("from", "user:1000002")], "no author: from the dialog")
    need("M4", parts("M4") == [("from", "user:1000009")] and pl("M4")["raw"].get("author_conflict") is True, "author conflict")
    th = pl("M5")["thread"]
    need("M5", th == {"id": str(GROUP), "title": "Fixture group", "group": True} and parts("M5") == [("from", "user:1000002")], "group thread")
    need("M6", parts("M6") == [("from", "channel:3000001")] and pl("M6")["raw"].get("sender_basis") == "author-is-chat", "author is the chat")
    need("M7", parts("M7") == [] and pl("M7").get("participants_unknown") is True and pl("M7")["raw"].get("sender_state") == "absent", "no author")
    need("M8", pl("M8")["thread"].get("title") == "Fixture community" and pl("M8")["raw"]["peer"]["namespace"] == 2 and pl("M8")["raw"].get("peer_class") == "community", "community")
    need("M9", parts("M9") == [("to", "channel:3000099")] and pl("M9")["raw"].get("peer_class_state") == "no-peer-row" and pl("M9")["raw"].get("thread_title_state") == "no-peer-row", "no peer row")
    need("M10", parts("M10") == [("from", "user:1000003")] and pl("M10")["raw"].get("secret_chat") is True and "title" not in pl("M10")["thread"] and rec["M10"]["summary"].startswith("telegram secret "), "secret chat")
    need("M11", pl("M11")["status"] == "failed", "failed")
    need("M12", pl("M12")["status"] == "queued", "queued")
    need("M13", set(pl("M13")["raw"].get("forward", {})) == {"author", "date", "date_unit", "source", "source_message", "author_signature", "psa_type", "flags"}
         and pl("M13")["raw"]["forward"]["source"] == "channel:3000001", "forward, every key")
    r14 = pl("M14")["raw"]
    need("M14", r14.get("reply_to") == {"peer": "user:1000002", "namespace": 0, "id": 1} and rec["M14"]["times"] == {"edited": P.iso(D + 60)}
         and r14.get("autoremove", {}).get("timeout") == 86400, "reply, edit, autoremove")
    need("M15", pl("M15").get("attachments") == [{"mime": "application/pdf", "size": 1048576, "name": "report.pdf"}] and pl("M15")["kind"] == "media", "file")
    need("M16", pl("M16").get("attachments") == [{"mime": "text/plain", "size": 2048}] and pl("M16")["raw"]["media"][0].get("file_name_state") == "conflict", "two names")
    need("M17", [(a["state"], a.get("class")) for a in pl("M17")["raw"]["attributes"]] == [
        ("unknown-class", None), ("decoded", "WasScheduledMessageAttribute"), ("unknown-class", None), ("decoded", "ViewCountMessageAttribute")], "attribute states")
    need("M18", pl("M18")["kind"] == "system" and rec["M18"]["type"] == "message", "service message")
    if "media-refs" not in features:
        need("M19", pl("M19")["kind"] == "media" and pl("M19")["raw"].get("media_refs") == [{"namespace": 0, "id": 555}]
             and pl("M19")["raw"].get("media_ref_state") == "not-resolved", "referenced media")
    need("M20", pl("M20")["raw"]["entry_state"] == "decoded" and "thread_id" not in pl("M20")["raw"], "old layout")
    need("M21", pl("M21")["raw"].get("custom_tag_count") == 2, "two custom tags")
    need("M22", pl("M22")["raw"].get("namespace_label") == "scheduled-cloud" and pl("M22")["raw"].get("time_basis") == "scheduled" and pl("M22")["status"] == "queued", "scheduled")
    need("M23", parts("M23") == [("to", "user:1000001")], "saved messages, out")
    need("M24", parts("M24") == [("from", "user:1000001")] and "author_conflict" not in pl("M24")["raw"] and pl("M24")["thread"]["group"] is False, "saved messages, in")
    want_calls = {"C1": ("missed", None), "C2": ("rejected", None), "C3": ("unknown", "hangup"), "C4": ("unknown", None),
                  "C5": ("unknown", "disconnect"), "C6": ("missed", None)}
    for n, (outcome, label) in want_calls.items():
        need(n, rec[n]["type"] == "call" and pl(n)["outcome"] == outcome and pl(n)["raw"].get("label_reason") == label, "call outcome")
    need("C3", pl("C3").get("duration_s") == 65 and rec["C3"]["time_end"] == P.iso(SCENARIOS["C3"]["ts"] + 65), "duration and end")
    need("C4", pl("C4")["raw"].get("reason_state") == "not-recorded", "no reason")
    need("C5", pl("C5")["kind"] == "video", "video")
    need("C6", pl("C6")["raw"].get("address_state") == "not-user-dialog" and "address" not in pl("C6"), "group call")
    need("U2", pl("U2")["raw"].get("contact_row") is True and pl("U2")["raw"].get("access_hash_present") is True, "contact row, access hash")
    need("U3", pl("U3")["raw"].get("contact_row") is False, "not a contact row")
    need("U4", pl("U4").get("names") == {"family": "Solo"} and pl("U4").get("display_name") == "Solo", "empty given name")
    need("U5", {"table": "t2", "rowid": SCENARIOS["U5"]["key"], "contains": "t2 user row has no name, phone or username"} in exp["warnings"], "warned")
    need("U6", pl("U6")["raw"].get("bot") is True, "bot")
    check_stage_b(exp, features, need, pl, rec)
    check_stage_c(exp, features, need, pl, rec)
    text = json.dumps(exp, sort_keys=True)
    for pattern in ("TGIOS-K", "a5a5a5a5", "pa" + "Wl" * 4, "TGIOS-AH"):
        need("K", pattern not in text, "no key material: " + pattern)
    if bad:
        raise SystemExit("the oracle disagrees with the scenario:\n" + "\n".join(bad))


def check_stage_b(exp, features, need, pl, rec):
    """The plan 4I6b scenario rows (M19, M30-M57) for each feature named (P5); a feature not named leaves its keys
    out. The literals the parser must take from facts.tsv (entity labels, units, image flags, webpage content forms)
    are read from it here too."""
    raw = {n: pl(n)["raw"] for n in rec}
    off_keys = {"media-refs": ("media_refs_lookup_state",),
                "site-elements": ("entities", "entities_state", "reactions_results", "reactions_state", "pending_reactions"),
                "read-state": ("read_state", "read_basis", "read_marks", "read_by_peer")}
    for f, keys in off_keys.items():
        if f not in features:
            need("off:" + f, not any(k in r for r in raw.values() for k in keys), "no key of the feature")
    if "media-refs" not in features:
        need("off:media-refs", not any("state" in e for r in raw.values() for e in r.get("media_refs", [])), "no ref state")
    if "read-state" not in features:
        need("off:read-state", not any("read" in pl(n) for n in rec), "no read")
    if "media-detail-1" not in features:
        need("off:media-detail-1", "image_id" not in raw["M40"]["media"][0] and "latitude" not in raw["M41"]["media"][0], "no detail")
    if "media-detail-2" not in features:
        need("off:media-detail-2", "content_state" not in raw["M46"]["media"][0], "no webpage detail")

    def refs(n):
        return raw[n].get("media_refs", [])

    def states(n):
        return [e.get("state") for e in refs(n)]

    if "media-refs" in features:
        r19 = refs("M19")
        need("M19", states("M19") == ["resolved-direct"] and r19[0].get("source") == "t6" and r19[0].get("ref_count") == 2
             and r19[0].get("class") == "TelegramMediaFile" and raw["M19"].get("media_ref_state") == "resolved"
             and pl("M19").get("attachments") == [{"mime": "application/zip", "size": 4096, "name": "archive.zip"}], "MR1 resolved-direct")
        m31 = SCENARIOS["M31"]
        r30 = refs("M30")
        need("M30", states("M30") == ["resolved-embedded"] and r30[0].get("source") == "t6-embedded"
             and (r30[0].get("embedding_peer"), r30[0].get("embedding_namespace"), r30[0].get("embedding_id"), r30[0].get("embedding_timestamp"))
             == ("user:1000002", 0, m31["id"], m31["ts"])
             and pl("M30").get("attachments") == [{"mime": "text/plain", "size": 512, "name": "notes.txt"}], "resolved through M31")
        need("M31", pl("M31").get("attachments") == [{"mime": "text/plain", "size": 512, "name": "notes.txt"}], "its own attachment")
        need("M32", states("M32") == ["no-media-row"] and raw["M32"].get("media_ref_state") == "none-resolved", "no media row")
        need("M33", states("M33") == ["embedding-message-absent"], "embedding message absent")
        need("M34", states("M34") == ["embedded-media-absent"], "no medium 559 in M31")
        need("M35", states("M35") == ["self-reference"] and "attachments" not in pl("M35"), "self-reference")
        need("M36", states("M36") == ["resolved-direct", "duplicate-ref", "resolved-direct"] and raw["M36"].get("media_ref_state") == "resolved"
             and pl("M36").get("attachments") == [{"mime": "audio/ogg", "size": 1000}, {"mime": "application/zip", "size": 4096, "name": "archive.zip"}],
             "duplicate ref stated once")
        need("M37", states("M37") == ["resolved-direct"] and refs("M37")[0].get("class") == "TelegramMediaImage" and "attachments" not in pl("M37"),
             "a referenced image is no attachment")
        need("M64", states("M64") == ["resolved-direct"] and refs("M64")[0].get("class") == "TelegramMediaPoll", "MR9, a Direct poll (plan 4I6c)")
        need("notes", exp["notes"].get("t6_unreferenced") == "1" and "t6_unreferenced_bound" not in exp["notes"], "MR7 unreferenced, an exact count")
    if "site-elements" in features:
        ents = raw["M50"].get("entities", [])
        labels = [P.FACTS.get("entity.type.%d" % k, "unknown:%d" % k) for k in ENTITY_TYPES]
        by = {e.get("type"): e for e in ents}
        need("M50", [e.get("type") for e in ents] == labels and labels[-1] == "unknown:99"
             and all(e.get("element_hash_state") == "match" for e in ents)
             and raw["M50"].get("entities_total") == 22 and raw["M50"].get("entities_offset_unit") == P.fact("entity.offset_unit")
             and by.get("text-url", {}).get("url") == "fixture.invalid/link" and by.get("text-mention", {}).get("mention") == "user:1000002"
             and by.get("pre", {}).get("language") == "go" and by.get("custom-emoji", {}).get("custom_emoji_id") == "5000000002"
             and (by.get("formatted-date", {}).get("date"), by.get("formatted-date", {}).get("date_unit")) == (D + 7, P.unit("entity_date"))
             and by.get("block-quote", {}).get("collapsed") is True, "every entity type labelled from facts.tsv")
        need("M51", raw["M51"].get("entities_state") == "conflict" and "entities" not in raw["M51"], "two differing entity lists")
        e52 = raw["M52"].get("entities", [])
        need("M52", len(e52) == 2 and e52[1].get("state") == "element-hash-mismatch" and "type" not in e52[1]
             and e52[0].get("element_hash_state") == "match", "an element of another hash maps nothing")
        r53 = raw["M53"]
        res53, rec53, top53 = r53.get("reactions_results", []), r53.get("reactions_recent", []), r53.get("reactions_top", [])
        need("M53", [(x.get("value"), x.get("count")) for x in res53] == [("emoji:" + THUMBS, 3), ("custom:5000000001", 1), ("paid", 2)]
             and res53[0].get("chosen_order") == 0 and r53.get("reactions_recent_total") == 2
             and [x.get("peer") for x in rec53] == ["user:1000002", "user:1000001"]
             and [x.get("time_unit") for x in rec53] == [P.unit("reaction_time")] * 2
             and all(x.get("element_hash_state") == "unverified-rendering" for x in rec53 + top53)
             and r53.get("reactions_top_total") == 1 and top53[0].get("peer") == "user:1000003"
             and r53.get("reactions_can_view_list") is True and r53.get("reactions_is_tags") is False
             and r53.get("pending_reactions_total") == 1 and r53.get("pending_state") == "local-not-sent", "reactions")
        need("M54", [x.get("value_state") for x in raw["M54"].get("reactions_results", [])] == ["undecided"], "no reaction value")
        x55 = (raw["M55"].get("reactions_results") or [{}])[0]
        need("M55", x55.get("value_state") == "conflict" and x55.get("count") == 5 and x55.get("value_flags") == "mixed-type-key,nil-and-value",
             "mixed-type and nil copies")
    if "media-detail-1" in features:
        m40 = raw["M40"]["media"][0]
        need("M40", (m40.get("image_id_namespace"), m40.get("image_id"), m40.get("representations_total"), m40.get("largest_width"),
                     m40.get("largest_height")) == (0, 700, 3, 1280, 960)
             and m40.get("has_video") is True and m40.get("flags") == 3
             and m40.get("flag_labels") == ",".join(P.fact("image.flag.%d" % b) for b in (0, 1)) and m40.get("resource_present") is True
             and "attachments" not in pl("M40"), "image detail")
        m41 = raw["M41"]["media"][0]
        need("M41", (m41.get("latitude"), m41.get("longitude"), m41.get("heading"), m41.get("accuracy_m"), m41.get("live_period"),
                     m41.get("live_period_unit")) == (37.7749, -122.4194, 90, 15.5, 900, P.unit("map_live_period"))
             and (m41.get("venue_title"), m41.get("venue_address"), m41.get("venue_provider"), m41.get("venue_id"), m41.get("venue_type"))
             == ("Fixture Cafe", "1 Example St", "fixture-provider", "v-1", "cafe") and not any(k.startswith("geo_") for k in m41),
             "map detail (no geo address, ruling T2d)")
        m42 = raw["M42"]["media"][0]
        need("M42", m42.get("latitude") == 0 and m42.get("longitude") == 0 and "coordinate_state" not in m42, "0,0 is a place")
        m43 = raw["M43"]["media"][0]
        need("M43", (m43.get("first_name"), m43.get("last_name"), m43.get("phone"), m43.get("peer"), m43.get("vcard_len"))
             == ("Dana", "Example", "+1 555 000 0007", "user:1000007", 300)
             and m43.get("vcard_sha256") == hashlib.sha256(VCARD.encode()).hexdigest(), "contact detail")
        m44 = raw["M44"]["media"][0]
        need("M44", (m44.get("emoji"), m44.get("value")) == (DICE, 4), "dice detail")
        m45 = raw["M45"]["media"][0]
        need("M45", (m45.get("peer"), m45.get("story_id"), m45.get("is_mention")) == ("user:1000002", 42, True), "story detail")
        if "media-refs" in features:
            r37 = refs("M37")[0]
            need("M37", (r37.get("image_id"), r37.get("largest_width"), r37.get("largest_height"), r37.get("resource_present"))
                 == (563, 640, 480, True), "the referenced image's detail on its ref")
    if "media-detail-2" in features:
        m46 = raw["M46"]["media"][0]
        need("M46", (m46.get("webpage_id"), m46.get("content_state"), m46.get("pending_url"), m46.get("pending_date"), m46.get("pending_date_unit"))
             == (800, P.fact("webpage.content.0"), "fixture.invalid/a", D + 5, P.unit("webpage_pending_date")), "pending webpage")
        m47 = raw["M47"]["media"][0]
        need("M47", m47.get("content_state") == P.fact("webpage.content.1") and len(m47.get("description", "").encode()) == 4096
             and m47.get("text_flags") == "description" and (m47.get("has_image"), m47.get("has_file"), m47.get("has_story")) == (True, False, False)
             and (m47.get("url"), m47.get("display_url"), m47.get("site_name"), m47.get("duration_unit"))
             == ("fixture.invalid/article", "fixture.invalid", "Fixture Site", P.unit("webpage_duration")), "loaded webpage")
        if "poll" not in features:
            need("M48", not any(k in raw["M48"]["media"][0] for k in ("kind", "question", "options")), "poll detail is 4I6c's (ruling T2a)")
    if "read-state" in features:
        def rd(n):
            return pl(n).get("read")

        need("M2", rd("M2") is True and raw["M2"].get("read_basis") == "peer-read-state" and raw["M2"].get("read_marks", {}).get("kind") == "id",
             "RS1 read")
        need("M3", rd("M3") is True, "RS1 read")
        need("M4", rd("M4") is False, "RS1 unread")
        need("M1", rd("M1") is None and raw["M1"].get("read_by_peer") is True, "outgoing, read by the peer")
        need("M11", rd("M11") is None and raw["M11"].get("read_by_peer") is False, "outgoing, not read by the peer")
        need("M5", rd("M5") is True and raw["M5"].get("read_marks", {}).get("marked_unread") is True, "RS2 index-based, marked unread")
        need("M18", rd("M18") is False, "after RS2's mark")
        need("M56", rd("M56") is False, "the index tie broken by the id (Review Focus 3)")
        need("M24", rd("M24") is True, "RS5")
        for n in ("M22", "M57"):
            need(n, rd(n) is None and raw[n].get("read_state") == "no-namespace-state", "no state for the namespace (Review Focus 2)")
        for n in ("M6", "M7"):
            need(n, rd(n) is None and raw[n].get("read_state") == "no-read-state-row", "no t14 row")
        need("M10", raw["M10"].get("read_state") == "unknown-kind", "RS3 kind 2")
        need("M8", raw["M8"].get("read_state") == "conflict", "RS4 namespace twice")
        need("C", not any(k.startswith("read") for n in ("C1", "C2", "C3", "C4", "C5", "C6") for k in list(pl(n)) + list(raw[n])),
             "calls take no read state")


POLL_KEYS = ("kind", "kind_state", "question", "options_total", "public", "public_state", "results_state", "poll_id")
ABOUT_KEYS = ("about", "about_state", "about_class", "about_hash", "about_value_flags")


def poll_item(raw, ref=False):
    """The TelegramMediaPoll item of a record's raw: its embedded medium, or with ref its first media_refs entry."""
    items = raw.get("media_refs" if ref else "media", [])
    return next((m for m in items if m.get("class") == "TelegramMediaPoll"), {})


def contacts_of(exp):
    """{packed user id: the contact record's payload, raw merged in} of every contact record."""
    return {x["rowid"]: dict(x["payload"], **x["payload"].get("raw", {})) for x in exp["records"] if x["type"] == "contact"}


def check_stage_c(exp, features, need, pl, rec):
    """The plan 4I6c scenario rows of tgios-main for each feature named: polls M48, M49, M60-M62 and M64 (poll, design
    6.6), and the t18 about of every contact (CU1-CU6 and the self row; about, design 6.7). A feature not named leaves
    its keys out; the literals the parser takes from facts.tsv are read from it here too."""
    raw = {n: pl(n)["raw"] for n in rec}
    if "poll" not in features:
        need("off:poll", not any(k in poll_item(raw[n]) for n in ("M48", "M49", "M60", "M61", "M62") for k in POLL_KEYS)
             and not any("poll_options" in r or "poll_recent_voters" in r for r in raw.values()), "no poll detail")
    else:
        for n, kind, multiple in (("M48", "poll", True), ("M49", "quiz", False)):
            m = poll_item(raw[n])
            yes, no = (raw[n].get("poll_options", []) + [{}, {}])[:2]
            need(n, (m.get("poll_id_namespace"), m.get("poll_id"), m.get("kind"), m.get("multiple_answers"), m.get("public"))
                 == (0, 900 if n == "M48" else 901, kind, multiple, True) and kind == P.fact("poll.kind.%d" % (n == "M49"))
                 and (m.get("options_total"), m.get("total_voters"), m.get("recent_voters_total"), m.get("attached_media_present"))
                 == (2, 4, 2, True) and m.get("deadline") == D + 86400 and m.get("deadline_unit") == P.unit("poll_deadline")
                 and m.get("question") == "Fixture question?" and m.get("question_entities_total") == 1
                 and (yes.get("text"), yes.get("voters"), yes.get("selected"), yes.get("correct"), yes.get("added_by"), yes.get("media_present"))
                 == ("Yes", 3, True, n == "M49", "user:1000003", True)
                 and (no.get("text"), no.get("voters"), no.get("added_by_state")) == ("No", 1, "absent")
                 and [r.get("peer") for r in raw[n].get("poll_recent_voters", [])] == ["user:1000002", "user:1000003"]
                 and all((r.get("media_list"), r.get("media_index")) == ("media", 0) for r in raw[n]["poll_options"] + raw[n]["poll_recent_voters"]),
                 "every read key of the pin")
        m49 = poll_item(raw["M49"])
        need("M49", (m49.get("solution"), m49.get("solution_entities_total"), m49.get("solution_media_present")) == ("Fixture solution", 1, True)
             and not any(k.startswith("correct_answer") for k in m49), "quiz solution; ca never read")
        m60 = poll_item(raw["M60"])
        need("M60", all(m60.get(k + "_state") == "absent" for k in ("public", "kind", "question_entities_total", "deadline", "results"))
             and "kind" not in m60 and [o.get("voters_state") for o in raw["M60"].get("poll_options", [])] == ["results-absent"] * 2,
             "an older shape states every absent key")
        o61 = raw["M61"].get("poll_options", [])
        need("M61", [(o.get("text"), o.get("voters"), o.get("voters_state")) for o in o61] == [("A", 2, None), ("B", None, "no-results-entry")],
             "voters matched by the opaque id")
        need("M62", [o.get("voters_state") for o in raw["M62"].get("poll_options", [])] == ["ambiguous", "no-results-entry"],
             "two entries for one option")
        if "media-refs" in features:
            m64 = poll_item(raw["M64"], ref=True)
            need("M64", (m64.get("poll_id"), m64.get("kind"), m64.get("question"), m64.get("options_total")) == (564, "poll", "Referenced question?", 2)
                 and [(o.get("media_list"), o.get("text"), o.get("voters")) for o in raw["M64"].get("poll_options", [])]
                 == [("media_refs", "Up", 1), ("media_refs", "Down", None)], "the poll detail on the ref")
    cs = contacts_of(exp)
    unmapped = exp["notes"].get("unmapped_tables", "").split(",")
    if "about" not in features:
        need("off:about", not any(k in c for c in cs.values() for k in ABOUT_KEYS) and "t18" in unmapped, "no about; t18 unmapped")
        return
    want = {1000001: {"about_state": "no-cached-data-row"}, 1000002: {"about": "Fixture about text"},
            1000003: {"about_state": "absent"}, 1000004: {"about_state": "absent"},
            1000005: {"about_state": "conflict", "about_value_flags": "nil-and-value"},
            1000006: {"about_state": "class-mismatch", "about_class": "CachedGroupData"},
            1000009: {"about_state": "unknown-class", "about_hash": "0x%08x" % P.type_hash("NotACachedClass")}}
    for n, w in want.items():
        got = {k: cs.get(uid(n), {}).get(k) for k in ABOUT_KEYS if k in cs.get(uid(n), {})}
        need("about:%d" % n, got == w, "about %s" % w)
    need("notes", exp["notes"].get("rows.t18") == "6" and "t18" not in unmapped, "t18 read, six rows")


def check_hostile(exp, features):
    """The plan 4I6c rows of tgios-hostile (X50, X110-X124) for each feature named."""
    bad = []

    def need(name, cond, what):
        if not cond:
            bad.append("%s: %s" % (name, what))

    polls = {}
    for x in exp["records"]:
        r = x["payload"].get("raw", {})
        if x["table"] == "t7" and r.get("peer_packed") == U2 and r.get("namespace") == 0 and poll_item(r):
            polls[r["id"]] = r
    if "poll" not in features:
        need("off:poll", not any(k in poll_item(r) for r in polls.values() for k in POLL_KEYS), "no poll detail")
    else:
        def it(i):
            return poll_item(polls.get(i, {}))

        def votes(i):
            return [o.get("voters_state") for o in polls.get(i, {}).get("poll_options", [])]

        need("X50", (it(50).get("options_total"), it(50).get("options_truncated"), len(polls.get(50, {}).get("poll_options", [])))
             == (65, True, 64), "65 options, 64 rows")
        need("X110", it(90).get("kind_state") == "element-hash-mismatch" and "kind" not in it(90), "kn of another hash")
        need("X111", (it(91).get("kind_state"), it(91).get("kind_value")) == ("unknown-value", 7), "_v 7")
        need("X112", (it(92).get("recent_voters_total"), it(92).get("recent_voters_truncated"), len(polls.get(92, {}).get("poll_recent_voters", [])))
             == (65, True, 64), "65 recent voters, 64 rows")
        need("X113", votes(93) == ["ambiguous", "ambiguous"], "two options, one id")
        need("X114", it(94).get("kind_state") == "absent" and "mixed-type-key" in it(94).get("value_flags", ""), "kn an Int32")
        need("X115", (it(95).get("public_state"), it(95).get("public_value")) == ("unknown-value", 5), "pb 5")
        need("X116", it(96).get("results_state") == "element-hash-mismatch" and "total_voters" not in it(96), "rs of another hash")
        need("X117", votes(97) == ["undecided", "undecided"], "an rs.v entry whose i cannot be read")
        need("X118", it(98).get("poll_id_state") == "malformed" and "poll_id" not in it(98), "a 4-byte poll i")
        need("X119", it(99).get("kind_state") == "conflict", "kn twice, differing")
        need("X125", votes(86) == ["undecided", "undecided"], "an option whose i cannot be read: P8 undecidable (T6c)")
    cs = contacts_of(exp)
    if "about" not in features:
        need("off:about", not any(k in c for c in cs.values() for k in ABOUT_KEYS), "no about")
    else:
        def ab(n):
            return cs.get(uid(n), {})

        need("X120", ab(1000010).get("about_state") == "type-mismatch", "a TEXT value")
        need("X121", ab(1000011).get("about_state") == "undecided", "a root cut")
        need("X122", (ab(1000012).get("about_state"), ab(1000012).get("about_hash")) == ("sealed", "0x%08x" % P.type_hash("SecretChatState")),
             "a sealed class's root")
        need("X123", ab(1000013).get("about") == "" and "about_state" not in ab(1000013), "an empty about is kept")
        a124 = ab(1000014).get("about", "")
        need("X124", len(a124.encode()) == 4096 and "about" in ab(1000014).get("text_flags", "").split(","), "cut at 4 KiB")
    if bad:
        raise SystemExit("the oracle disagrees with the hostile rows:\n" + "\n".join(bad))


def check_recover(name, obj, log, exp, features):
    """The plan 4I6c recover rows (PF-F3): tgios-indextrace's IT1-IT16, tgios-securedelete's t4 rows and tgios-deleted
    (no t4 table) against the recover oracle's records and the reason of each t4 row (log, from recover_expect). With
    index-traces off, t4 is not claimed and no t4 row is mapped. The ft41_content rows are check_stage_d's."""
    bad = []
    log = [x for x in log if x[0] == "t4"]

    def need(what, cond):
        if not cond:
            bad.append("%s: %s" % (name, what))

    traces = [x for x in obj["records"] if x["table"] == "t4"]
    if "index-traces" not in features:
        need("t4 unclaimed", "t4" not in obj["claimed"] and not traces and not log)
    if "about" in features and name != "tgios-deleted":
        need("no cached data table", all(c.get("about_state") == "no-cached-data-table" for c in contacts_of(exp).values()))
    for x in traces:
        r = x["record"]
        raw = r["payload"]["raw"]
        need("a trace claims no deletion and no content", x["relation"] == "absent-from-live" and r["body"] is None
             and r["payload"]["kind"] == "unknown" and r["payload"]["status"] == "unknown"
             and (raw.get("trace"), raw.get("content_state"), raw.get("live_index_state"), raw.get("live_message_state"))
             == ("message-index", "not-in-index", "absent", "absent")
             and (raw.get("supersession"), raw.get("supersession_basis")) == ("not-excluded", P.fact("t4.supersession")))
    if name == "tgios-deleted":
        need("no t4 table, no t4 row", not traces and not log)
    if name == "tgios-securedelete" and "index-traces" in features:
        got = sorted({(x["record"]["payload"]["raw"]["namespace"], x["record"]["payload"]["raw"]["id"]) for x in traces})
        want = sorted((SCENARIOS[n]["ns"], SCENARIOS[n]["id"]) for n in ("SD3", "SD4"))
        need("SD3 and SD4 traced (SD1 and SD2 secure-deleted and checkpointed)", got == want and all(not isinstance(g, str) for *_, g in log))
    if name != "tgios-indextrace" or "index-traces" not in features:
        if bad:
            raise SystemExit("the recover oracle disagrees with the scenario:\n" + "\n".join(bad))
        return
    # the written versions of this variant include live ones (its fit labels, plan 4I6c Task 8 fix round 1): no typed
    # t7 record may still be a live t7 row, the same key and the same whole entry (the live expectation's records)
    def t7row(raw):
        return tuple(raw.get(k) for k in ("peer_packed", "namespace", "timestamp", "id", "entry_sha256"))

    live = {t7row(r["payload"]["raw"]) for r in exp["records"] if "entry_sha256" in r["payload"].get("raw", {})}
    need("the live expectation names live t7 rows", bool(live))
    need("no typed t7 record is a live t7 row", not [x for x in obj["records"]
                                                     if x["table"] == "t7" and t7row(x["record"]["payload"]["raw"]) in live])
    names = {it_index(IT[n])[0]: n for n in IT}
    names.update({k: n for n, (k, _) in IT_T4.items()})
    by = {}
    for _, key, value, relation, got in log:
        # an entry of t7's automatic index (a 20-byte t7 key and the t7 rowid) that the reader labels t4 by fit
        n = "IX" if isinstance(key, bytes) and len(key) == 20 and isinstance(value, int) else names.get(key, "?")
        by.setdefault(n, []).append((relation, got))
    need("every t4 row named", "?" not in by)
    need("t7's index entries fit to t4: unmapped by the key reason, relation unknown",
         all(rel == "unknown" and got == P.TRACE_REASONS["key"] for rel, got in by.get("IX", [])))
    need("IT7 not recovered (checkpointed, its cell in a live page's free space)", "IT7" not in by)
    reasons = {"IT2": "its key is in the live t4", "IT3": "its key is in the live t4", "IT5": "its t7 key is live",
               "IT6": "live index state undecided", "IT10": "entry type 1", "IT11": "the key is not", "IT16": "the key is not",
               "IT12": "the value is not", "IT13": "the value is not"}
    for n, words in reasons.items():
        rows = by.get(n, [])
        need("%s unmapped: %s" % (n, words), rows and all(isinstance(g, str) and words in g for _, g in rows))
    need("IT6 uncommitted (C2)", all(rel == "uncommitted" for rel, _ in by.get("IT6", [])))
    trace = {}
    for x in traces:
        raw = x["record"]["payload"]["raw"]
        n = next((k for k, v in IT.items() if (v["ns"], v["id"]) == (raw["namespace"], raw["id"])), "?")
        trace.setdefault(n, []).append(x)
    need("traces of IT1, IT4, IT8, IT9, IT14, IT15, IT17 only", sorted(trace) == ["IT1", "IT14", "IT15", "IT17", "IT4", "IT8", "IT9"])

    def one(n):
        return (trace.get(n) or [{"record": {"payload": {"raw": {}}}}])[0]["record"]

    def parts(r):
        return [(q["role"], q["address"]) for q in r["payload"].get("participants", [])]

    need("IT1 one trace per frame image (Q21)", len({(x["file"], x["page"], x["offset"]) for x in trace.get("IT1", [])}) >= 2
         and all(x["record"]["payload"]["direction"] == "out" and parts(x["record"]) == [("to", "user:1000007")] for x in trace.get("IT1", [])))
    need("IT4 the old key, not excluded", one("IT4")["payload"]["raw"].get("namespace") == 1)
    need("IT8 incoming", one("IT8")["payload"].get("direction") == "in" and parts(one("IT8")) == [("from", "user:1000007")])
    r9 = one("IT9")["payload"]["raw"]
    need("IT9 flags 254, 3 tail bytes", (r9.get("flags"), r9.get("tail_len"), one("IT9")["payload"].get("direction")) == (254, 3, "in"))
    need("IT14 a secret chat", one("IT14").get("summary", "").startswith("telegram secret ") and parts(one("IT14")) == [])
    r17 = one("IT17")
    need("IT17 an incoming group trace: the author is not reached (T6d)", r17["payload"].get("direction") == "in"
         and parts(r17) == [] and r17["payload"].get("participants_unknown") is True and "sender_state" not in r17["payload"]["raw"])
    r15 = one("IT15")
    need("IT15 no time", r15.get("time") is None and (r15["payload"]["raw"].get("timestamp"), r15["payload"]["raw"].get("timestamp_status"))
         == (0, "sentinel"))
    need("no key material", K16.hex() not in json.dumps(obj))
    if bad:
        raise SystemExit("the recover oracle disagrees with the scenario:\n" + "\n".join(bad))


# The plan 4I6d scenario rows as their oracle must state them ("Fixture scenario additions", as ruling T1a amends W1, W2
# and W4). A residue record: row -> (guid, Body, relation, supersession, basis, live message state). Every record of a
# variant must be one of these, and every unmapped version one of RESIDUE_UNMAPPED.
GONE = ("absent-from-live", "not-excluded", "id-change-unjoinable", "absent")
EARLIER = ("superseded-version", "earlier-version", "item-live-in-index", "present")
RESIDUE_ROWS = {
    "tgios-main": {},
    "tgios-fts": {"F1": ("0:1", "harbor lantern out") + GONE, "F2": ("0:2", "meet at noon") + EARLIER, "F4": ("1:4", "before") + GONE,
                  "F5": ("0:5", "amber cup") + GONE, "F9": ("0:9", LONG_TEXT) + GONE, "F10 first": ("0:10", "first draft") + EARLIER,
                  "F10 second": ("0:10", "second draft") + EARLIER},
    "tgios-fts-sd": {"S1A": ("0:1", "umbrella first") + GONE},
    "tgios-fts-undecided": {},
    "tgios-fts-wal": {"W1": ("0:1", "vanished note") + GONE, "W2": ("0:2", "early plan") + EARLIER, "W4": ("0:4", "last in main") + GONE,
                      "W6": ("0:6", "kestrel nest") + GONE},
    "tgios-fts-hostile": {"H6": ("0:6", "see p4000002a0b10 there") + GONE, "H7": ("0:7", "odd tags") + GONE,
                          "H8": ("0:8", "plain chat") + GONE, "H9": ("0:9", "other chat") + GONE, "H10": ("0:10", "no chat") + GONE,
                          "H12": ("0:12", "orphan words", "absent-from-live", "undecided", "live-message-unindexed", "present")},
}
RESIDUE_UNMAPPED = {"tgios-fts": ["equal"], "tgios-fts-wal": ["equal"],  # F3, W3
                    "tgios-fts-hostile": ["none", "unique", "form", "form", "form"]}  # H5, H3, then H1, H2 and H4
# recovered ft41_content rows of tgios-fts-wal: itemId number -> (contents, reason, relation)
CONTENT_ROWS = {1: ("vanished note", "live", "absent-from-live"), 2: ("early plan", "live", "absent-from-live"),
                3: ("green door", "equal", "absent-from-live"),
                4: ("last in main", "live", "superseded-version"), 5: ("never committed", "relation", "uncommitted"),
                6: ("kestrel nest", "live", "absent-from-live")}


def check_stage_d(name, features, log, residue):
    """The plan 4I6d rows of one variant: its recovered ft41_content rows (log, from recover_expect) under fts-content and
    its residue expectation under fts-residue; a feature not named leaves no row and no expectation."""
    bad = []

    def need(what, cond):
        if not cond:
            bad.append("%s: %s" % (name, what))

    content = [x[1:] for x in log if x[0] == "ft41_content"]
    if "fts-content" not in features or name != "tgios-fts-wal":
        need("no recovered content row (F1-F10: checkpointed under secure delete)", not content)
    else:
        rows = {}
        for item, text, relation, got in content:
            rows.setdefault(item, set()).add((text, relation, got))
        need("the content rows of W1-W6", set(rows) == {item_id(IT_SECRET, 0, i) for i in CONTENT_ROWS})
        for i, (text, why, relation) in CONTENT_ROWS.items():
            got = rows.get(item_id(IT_SECRET, 0, i), set())
            need("W%d unmapped: %s" % (i, why), got and all(t == text and g == P.CONTENT_REASONS[why] and r == relation
                                                            for t, r, g in got))
    if name not in residue_variants(features):
        need("no residue expectation", residue is None)
    else:
        check_residue(name, residue, need)
    if bad:
        raise SystemExit("the oracle disagrees with the plan 4I6d scenario:\n" + "\n".join(bad))


def check_residue(name, residue, need):
    """The residue records, unmapped versions, notes and warnings of one variant."""
    notes, recs = residue["notes"], residue["records"]
    by = {}
    for x in recs:
        r, raw = x["record"], x["record"]["payload"]["raw"]
        row = next((n for n, w in RESIDUE_ROWS[name].items() if w == (
            r["payload"]["guid"], r["body"], x["relation"], raw["supersession"], raw["supersession_basis"], raw["live_message_state"])), "?")
        need("one record for %s" % row, row not in by and row != "?")
        by[row] = x
        need("%s: an index-token message that claims no time, text source or deletion" % row,
             (raw["trace"], raw["body_form"], raw["time_state"], raw["counterparty_state"], raw["token_coverage"])
             == ("text-index", "fts5-index-tokens", "not-in-index", "not-joined-recovered", "no-gap-seen")
             and [r["payload"][k] for k in ("channel", "kind", "direction", "status")] == ["telegram", "unknown", "unknown", "unknown"]
             and r["time"] is None and not r["deleted"] and "text_source" not in r["payload"]
             and (x["method"], x["confidence"], x["origin"], x["table"]) == ("fts5-segment-residue", 50, "live-structure", "ft41_data"))
        need("%s: every word counted" % row, raw["content_tokens_total"] == len(r["body"].split()))
        present = x["relation"] == "superseded-version"
        need("%s: the live item" % row, (raw["live_item_state"], raw.get("live_item_rowids_total")) == (("present", 1) if present else ("absent", None)))
        special = {"H7": ([1], "unexpected-term", 1)}.get(row, ([1], None, None))
        need("%s: tags" % row, (raw["tags"], raw.get("tags_state"), raw.get("tags_unexpected_total")) == special)
        need("%s: collection" % row, raw["collection_state"] == {"H9": "mismatch", "H10": "absent"}.get(row, "match"))
        secret = row != "H8"
        need("%s: the dialog" % row, (raw["peer_packed"], raw.get("peer_namespace_state")) == ((IT_SECRET, None) if secret else (U2, "not-in-pinned-seed"))
             and r["summary"].startswith("telegram secret " if secret else "telegram unknown"))
        need("%s: secure delete" % row, raw.get("index_secure_delete") == ("used" if name == "tgios-fts-sd" else None))
    need("every residue row has its record", set(by) == set(RESIDUE_ROWS[name]))
    need("the unmapped versions, in place order", [x["contains"] for x in sorted(
        residue["unmapped"], key=lambda x: (x["rowid"], x["blob_offset"]))] == [P.RESIDUE_REASONS[k] for k in RESIDUE_UNMAPPED.get(name, [])])
    if name == "tgios-fts-undecided":
        need("U1 undecided by its version", notes == {"ft41_residue_state": "undecided"} and residue["warnings"] == [
            {"locator": "sqlite:table=ft41_config", "contains": "text index format version 6 is not 4 or 5"}])
        return
    need("the index was read whole", notes["ft41_residue_state"] == "read" and notes["ft41_data_rows_unreferenced"] == "0"
         and not residue["warnings"] and "live_key_undecided.residue.t4.key" not in notes)
    need("the config options (H11)", notes.get("ft41_config_options")
         == {"tgios-fts-hostile": "automerge=8", "tgios-fts-sd": "secure-delete=1"}.get(name))
    if set(by) != set(RESIDUE_ROWS[name]):
        return  # stated above; the checks below read the rows
    if name == "tgios-fts":
        need("F7 and F5: versions of markers only", notes["ft41_marker_only_versions"] == "2")
        need("F8: a doclist index", int(notes["ft41_dlidx_rows"]) >= 1)
        need("F6 and F7: merged away", not any(w in json.dumps(residue) for w in ("quenched", "yonder")))
        need("F9: 3,000 words", by["F9"]["record"]["payload"]["raw"]["content_tokens_total"] == 3000)
        need("F10: one record per version", by["F10 first"]["record"]["payload"]["raw"]["segment"]
             != by["F10 second"]["record"]["payload"]["raw"]["segment"])
    if name == "tgios-fts-wal":
        need("W6: its leaf is live in a WAL frame", by["W6"]["file"] == "wal" and by["W6"]["frame"] > 0)


# the variants of RECOVER_SCENARIOS
RECOVER_VARIANTS = ("tgios-deleted", "tgios-securedelete", "tgios-indextrace", "tgios-fts", "tgios-fts-wal")
# the variants that get a <variant>.residue.expect.json once fts-residue is on (plan 4I6d Task 9); tgios-main holds an
# ft41 no row was removed from
RESIDUE_VARIANTS = ("tgios-main",) + tuple(FTS_VARIANTS)

VARIANTS = {"tgios-main": variant_main, "tgios-deleted": variant_deleted, "tgios-v24": variant_v24,
            "tgios-noversion": variant_noversion, "tgios-nosig": variant_nosig, "tgios-sigmismatch": variant_sigmismatch,
            "tgios-walonly": variant_walonly, "tgios-hostile": variant_hostile, "tgios-securedelete": variant_securedelete,
            "tgios-indextrace": variant_indextrace, **FTS_VARIANTS}

# ---------------------------------------------------------------- header fixtures (design 5; synthetic only)

MAGIC = b"SQLite format 3\x00"


def small_db(work):
    path = os.path.join(work, "header.db")
    for suffix in ("", "-wal", "-shm"):
        if os.path.exists(path + suffix):
            os.remove(path + suffix)
    st = base_store([], [n for n in PEER_ROWS if n in ("U1", "U2", "G1")])
    # the header shapes keep the plan 4I6b source (plan 4I6c Task 5): no t18, and t6 without MR9
    del st["t18"]
    st["t6"] = [(k, v) for k, v in st["t6"] if k != bytes.fromhex(SCENARIOS["MR9"]["key"])]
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


# ruling F13: the entropy hint of the shapes without the magic is stated here, by construction (random bytes; one
# sentence repeated), as sqlitefile.Sniff would give it (sniffMax 4096 bytes read, sniffMinEntropy 512 bytes,
# entropyThreshold 7.2 bits per byte, no known container magic); the oracle checks it against its own estimate.
ENTROPY_HINT = {"random": True, "text": False}


def header_expect(files):
    """{name: {verdict, failed, reserved}} of every header shape through the oracle's gate (design 5; E3 judges the
    shape's own size as the main file's). The plan's verdicts are asserted, so a changed shape fails here."""
    out = {n: P.gate(d, len(d), ENTROPY_HINT.get(n)) for n, d in files.items()}
    want = {"plaintext": "plaintext", "cipher": "encrypted", "random": "encrypted-hint", "text": "not-sqlite", "short": "not-sqlite"}
    for n, g in out.items():
        if g["verdict"] != want.get(n, "undecided") or (g["verdict"] == "undecided") != bool(g["failed"]):
            raise SystemExit("header %s: the oracle gives %s" % (n, g))
    if out["cipher"]["reserved"] != 80:
        raise SystemExit("header cipher: reserve %s" % out["cipher"]["reserved"])
    return out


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
    with open(os.path.join(out, "headers.expect.json"), "w", encoding="utf-8", newline="\n") as f:
        json.dump(header_expect(files), f, ensure_ascii=False, sort_keys=True, indent=1)
        f.write("\n")
    print("wrote headers.expect.json")
    return files


HEADERS = ("plaintext", "cipher", "cipher-pagetype", "cipher-odd-size", "cipher-reserve-12", "bad-pagesize", "bad-fractions",
           "mixed-high-entropy", "random", "text", "short")


def check_committed_headers(files, hdir):
    """Ruling T5d (plan 4I6c Task 6): the committed headers/<name>.bin.gz are the generated header shapes byte for byte,
    no other shape is committed, and headers.expect.json is the oracle's verdict of each. Returns the failures."""
    bad = []
    names = sorted(f[:-len(".bin.gz")] for f in os.listdir(hdir) if f.endswith(".bin.gz"))
    if names != sorted(files):
        bad.append("headers: committed %s, generated %s" % (names, sorted(files)))
    for name, data in files.items():
        path = os.path.join(hdir, name + ".bin.gz")
        if os.path.exists(path):
            with gzip.open(path, "rb") as f:
                if f.read() != data:
                    bad.append("headers/%s.bin.gz is not the generated shape" % name)
    with open(os.path.join(hdir, "headers.expect.json"), encoding="utf-8") as f:
        if json.load(f) != json.loads(json.dumps(header_expect(files))):
            bad.append("headers/headers.expect.json is not the oracle's verdict of the generated shapes")
    return bad


def check():
    """Generates every variant and header twice and compares the bytes; the committed header shapes must be the
    generated ones (check_committed_headers); also the type-hash self-check."""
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
    header_expect(h1)
    print("deterministic headers", sorted(h1))
    bad = check_committed_headers(h1, os.path.join(TESTDATA, "headers"))
    if bad:
        raise SystemExit("\n".join(bad))
    print("committed headers are the generated ones")


TESTDATA = os.path.join(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))),
                        "internal", "parsers", "iostelegram", "testdata")


def features_self_test(features, out, testdata=TESTDATA, names=None):
    """The oracle self-test of plan 4I6b (P5): the expectations of the committed fixtures with the named oracle
    features, written to out as <variant>.expect.json (a scratch directory: nothing committed is written). Each
    variant's files must be the ones its committed expect.json pins; tgios-main is checked against the scenario table
    for those features (check_scenario), tgios-hostile against its rows (check_hostile). The refused variants and
    tgios-walonly state no record and are skipped. Each variant with a recover scenario (plan 4I6c Task 6, PF-F3) is
    generated again with the features (its claimed tables follow them), and its <variant>.recover.expect.json is
    computed from the committed files and checked (check_recover). With fts-residue on, each of RESIDUE_VARIANTS gets its
    <variant>.residue.expect.json; the plan 4I6d rows are checked over all of them (check_stage_d)."""
    features = P.check_features(features)
    os.makedirs(out, exist_ok=True)
    for name in names or [n for n in VARIANTS if n not in REFUSED and n != "tgios-walonly"]:
        with open(os.path.join(testdata, name + ".expect.json"), encoding="utf-8") as f:
            exp = json.load(f)
        files = {}
        for role, suffix in (("db", ".db.gz"), ("wal", ".db-wal.gz")):
            path = os.path.join(testdata, name + suffix)
            if os.path.exists(path):
                with gzip.open(path, "rb") as f:
                    files[role] = f.read()
        if {r: hashlib.sha256(d).hexdigest() for r, d in files.items()} != exp["generator"]["files"]:
            raise SystemExit("%s: the committed files do not match %s.expect.json" % (name, name))
        exp.update(P.expect(files["db"], files.get("wal"), ACCOUNT, features))
        if name == "tgios-main":
            check_scenario(exp, features)
        if name == "tgios-hostile":
            check_hostile(exp, features)
        exp["oracle_features"] = list(features)
        with open(os.path.join(out, name + ".expect.json"), "w", encoding="utf-8", newline="\n") as f:
            json.dump(exp, f, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
            f.write("\n")
        print("self-test", name, len(exp["records"]), "records, features", ",".join(features) or "-")
        log, residue = [], None
        if name in RECOVER_VARIANTS:
            work = tempfile.mkdtemp(prefix="telegram-ios-selftest-")
            try:
                again, _ = VARIANTS[name](work, features)  # for its recover scenario, claimed as the features say
            finally:
                shutil.rmtree(work, ignore_errors=True)
            if again != files:  # the scenario is the committed files' only when they are the bytes generated again
                raise SystemExit("%s: the files generated again are not the committed ones" % name)
            obj = recover_expect(name, files, features, log)
            check_recover(name, obj, log, exp, features)
            C.write_recover_expect(out, name, obj)
            print("self-test", name, "recover", len(obj["records"]), "records,", len(obj.get("unmapped", [])), "unmapped")
        if name in residue_variants(features):
            residue = residue_expect(name, files, features)
            C.write_residue_expect(out, name, residue)
            print("self-test", name, "residue", len(residue["records"]), "records,", len(residue["unmapped"]), "unmapped")
        check_stage_d(name, features, log, residue)


def guard_self_test(lines, work):
    """fts_guard accepts a facts file that pins this host's own FTS5 and refuses another check-in and a missing pin, each
    by name. It says nothing about the committed pin, which create_db checks, so it passes on any host."""
    con = sqlite3.connect(":memory:")
    try:
        own = con.execute("select fts5_source_id()").fetchone()[0]
    except sqlite3.OperationalError:
        own = None  # no FTS5: every pin is refused for that
    finally:
        con.close()
    rest, bad = [x for x in lines if not x.startswith("fts5.source_id\t")], []

    def pin(value):
        return rest + ["\t".join(["fts5.source_id", value, "24638bc", "self-test", "self-test"])]

    cases = [("this host's FTS5", pin(own or "none"), None if own else "no FTS5"),
             ("another FTS5", pin("fts5: another check-in"), "are written by" if own else "no FTS5"),
             ("no pinned FTS5", rest, "0 fts5.source_id rows")]
    path = os.path.join(work, "guard.tsv")
    for name, body, refusal in cases:
        with open(path, "w", encoding="utf-8", newline="\n") as f:
            f.write("\n".join(body))
        got = None
        try:
            fts_guard(path)
        except SystemExit as e:
            got = str(e)
        if (got is None) != (refusal is None) or (refusal and refusal not in got):
            bad.append("fts_guard, %s: %r, want %r" % (name, got, refusal))
    return bad


def self_test():
    """The guard of fts_guard (guard_self_test) and the guards of secure_flags (plan 4I6c Task 5, ruling T2a; Task 2's
    M2): the committed facts.tsv gives the pinned flags; a facts file that adds secure.fts.remove's kind of row (no
    remove site) still does; a secure.<table> row that is not secure.<table>.<n>, two remove sites of one table that
    disagree, another secure.pragma and a missing table each stop the generator. Returns the failures (empty when every
    case holds)."""
    with open(os.path.join(E.SCHEMAS, "facts.tsv"), encoding="utf-8") as f:
        lines = f.read().split("\n")
    bad = []
    want = {"t4": False, "t6": False, "t7": True, "t14": False, "ft41": True}
    if secure_flags() != want:
        bad.append("facts.tsv: secure_flags %s, want %s" % (secure_flags(), want))

    def row(key, value):
        return "\t".join([key, value, "24638bc", "self-test", "self-test"])

    def drop(prefix):
        return [x for x in lines if not x.startswith(prefix + "\t")]

    cases = [  # (name, the facts lines, the words of the refusal or None for an accepted file)
        ("a second follows-argument row", lines + [row("secure.fts.remove", "follows-argument")], None),
        ("a malformed secure row", lines + [row("secure.t4.x", "false")], "is not secure.<table>.<n>"),
        ("a secure row of four parts", lines + [row("secure.t4.1.2", "false")], "is not secure.<table>.<n>"),
        ("disagreeing remove sites", lines + [row("secure.t7.9", "false")], "disagree"),
        ("another pragma model", drop("secure.pragma") + [row("secure.pragma", "always")], "not pinned"),
        ("a table missing", drop("secure.t14.1"), "not pinned"),
    ]
    work = tempfile.mkdtemp(prefix="telegram-ios-selftest-")
    try:
        for name, body, refusal in cases:
            path = os.path.join(work, "facts.tsv")
            with open(path, "w", encoding="utf-8", newline="\n") as f:
                f.write("\n".join(body))
            try:
                got = secure_flags(path)
            except SystemExit as e:
                if refusal is None or refusal not in str(e):
                    bad.append("%s: refused with %r" % (name, str(e)))
                continue
            if refusal is not None:
                bad.append("%s: accepted (%s), want a refusal naming %r" % (name, got, refusal))
            elif got != want:
                bad.append("%s: %s, want %s" % (name, got, want))
        bad += guard_self_test(lines, work)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    return bad


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("--headers", help="write testdata/headers/<name>.bin.gz into this directory")
    ap.add_argument("--check", action="store_true")
    ap.add_argument("--self-test", action="store_true", help="the oracle's self-test and the generator's guards (secure_flags, fts_guard)")
    ap.add_argument("--features", help="comma-separated oracle features: the self-test, written to --out")
    ap.add_argument("--out", help="the scratch directory of --features")
    ap.add_argument("--testdata", default=TESTDATA, help="the committed fixtures --features reads")
    ap.add_argument("--variant", nargs="*", help="the variants --features reads (default: every one with records)")
    a = ap.parse_args(argv)
    if a.features is not None:
        if not a.out:
            ap.error("--features needs --out (a scratch directory)")
        features_self_test([f for f in a.features.split(",") if f], a.out, a.testdata, a.variant)
    if a.headers:
        write_headers(a.headers)
    if a.check:
        check()
    if a.self_test:
        P.self_test()  # here too: the oracle run by itself under -I does not find its sibling fts5_oracle
        bad = self_test()
        for b in bad:
            sys.stderr.write("self-test: %s\n" % b)
        if bad:
            raise SystemExit("self-test: %d failures" % len(bad))
        print("self-test ok")
    if not (a.headers or a.check or a.self_test or a.features is not None):
        ap.error("--headers <dir>, --check, --self-test or --features <list> --out <dir>")


if __name__ == "__main__":
    main(sys.argv[1:])
