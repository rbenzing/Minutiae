"""Signal for Android signal.db (decrypted) fixtures: DDL variants, the rows, the literal oracle (plan 4L1).

    py -3 -I tools/fixtures/telephony_gen.py --family signal-android --out internal/parsers/androidsignal/testdata \\
        --pins-go internal/parsers/androidsignal/pins_test.go --pins-package androidsignal_test
    py -3 -I tools/fixtures/telephony_gen.py --family signal-android --recover-oracle --out internal/parsers/androidsignal/testdata

The databases are built from the DDL snapshots of tools/fixtures/schemas/signal-android, whose facts were read in the
published source of the app. The oracle reads the stored values back from the engine on a copy of the finished files and
states the expected parser output from the rules of plan 4L (R1-R15). It shares no code with the Go parser, but both
follow the same text. No database of a real device was available.

Every value here is fictional. The values that stand for keys (KEYS) protect nothing; no output may hold one.
"""
import base64
import json
import os
import re

import telephony_common as C

FAMILY = "signal-android"
CLAIMED = ("message", "call", "recipient")
SCENARIOS = {}
SCHEMAS = os.path.join(C.HERE, "schemas", "signal-android")
REMOTE = "/data/data/org.thoughtcrime.securesms/databases/signal.db"
REMOTE_USER = "/data/user/10/org.thoughtcrime.securesms/databases/signal.db"
MAX_TEXT = 256 << 10
MAX_MEMBERS = 64
MAX_LIST = 1000
T = 1700000000000  # 2023-11-14T22:13:20Z
KEYS = {n: ("NOT-A-KEY-%s-" % n).encode().ljust(32, b"#") for n in ("master", "profile", "root", "admin", "remote", "random", "redeem", "avatar")}

# ------------------------------------------------------------------------------------------------ the type number (R3)
SECURE = 0x800000 | 0x200000
IN, OUT, SENDING, FAILED, DRAFT, SKIPPED = 20 | SECURE, 23 | SECURE, 22 | SECURE, 24 | SECURE, 27, 28 | SECURE
S = 1 << 32
STATUS = {20: "received", 21: "queued", 22: "queued", 23: "sent", 24: "failed", 25: "queued", 26: "queued", 27: "draft", 28: "unknown"}
EVENTS = {1: ("call", "in", "incoming_audio_call"), 2: ("call", "out", "outgoing_audio_call"), 3: ("call", "in", "missed_audio_call"),
          8: ("call", "in", "missed_video_call"), 10: ("call", "in", "incoming_video_call"), 11: ("call", "out", "outgoing_video_call"),
          12: ("call", "unknown", "group_call"), 4: ("system", "unknown", "contact_joined"), 5: ("system", "unknown", "unsupported_message"),
          6: ("system", "unknown", "invalid_message"), 7: ("system", "unknown", "profile_change"), 9: ("system", "unknown", "group_v1_migration"),
          13: ("system", "unknown", "bad_decrypt"), 14: ("system", "unknown", "number_change"), 15: ("system", "unknown", "donation_request"),
          16: ("system", "unknown", "thread_merge"), 17: ("system", "unknown", "sms_export"), 18: ("system", "unknown", "session_switchover")}
SPECIAL = {1: "story_reaction", 2: "gift_badge", 3: "payment", 4: "payment_activation_request", 5: "reported_spam",
           6: "message_request_accepted", 8: "payments_activated", 9: "payment_tombstone", 10: "blocked", 11: "unblocked",
           12: "poll_ended", 13: "message_pinned"}
FLAGS = [(0x20000, "group_leave"), (0x10000, "group_update"), (0x40000, "expiration_timer_update"), (0x400000, "end_session"),
         (0x200, "identity_changed"), (0x4000, "identity_verified"), (0x2000, "identity_unverified"), (0x8C00, "key_exchange"),
         (0x3E000000, "session_refresh")]
KNOWN_BITS = 0x1F | 0x40 | 0x80 | 0xEE00 | 0x70000 | 0xE00000 | 0x3E000000 | 0xF << 32
ENCODED = {"gift_badge", "payment_tombstone", "group_leave", "group_update", "key_exchange", "group_v1_migration"}


def type_of(v):
    """(class, direction, status, label) of a message.type."""
    if not is_int(v) or v < 0 or v >> 36:
        return "unknown", "unknown", None, None
    base = v & 0x1F
    if base < 20:
        c, d, l = EVENTS.get(base, ("unknown", "unknown", None)) if v == base else ("unknown", "unknown", None)
        return c, d, None, l
    if base not in STATUS:
        return "unknown", "unknown", None, None
    d = "in" if base == 20 else "unknown" if base == 27 else "out"
    if v >> 32:
        l = SPECIAL.get(v >> 32)
        return ("unknown" if l is None else "reaction" if l == "story_reaction" else "system"), d, STATUS[base], l
    for mask, l in FLAGS:
        if v & mask:
            return "system", d, STATUS[base], l
    return "message", d, STATUS[base], "draft" if base == 27 else None


# ------------------------------------------------------------------------------------------------ values
def is_int(v):
    return isinstance(v, int) and not isinstance(v, bool)


def is_text(v):
    return isinstance(v, bytes) and not isinstance(v, C.Blob)


class Cells:
    """The cells of one row: a value of another class is listed in unknown_columns, never read as absent."""

    def __init__(self, row, raw, unknown, prefix=""):
        self.r, self.raw, self.unknown, self.prefix = row, raw, unknown, prefix

    def _get(self, col, ok):
        v = self.r.get(col)
        if v is None:
            return None
        if ok(v):
            return v
        self.unknown[self.prefix + col] = "type-mismatch"
        return None

    def int(self, col):
        return self._get(col, is_int)

    def bytes(self, col):
        return self._get(col, is_text)

    def blob(self, col):
        return self._get(col, lambda v: isinstance(v, C.Blob))

    def text(self, col, field=None):
        b = self.bytes(col)
        return cleaned(self.raw, field or self.prefix + col, b) if b else ""

    def kept(self, *cols):
        """Integers kept as stored unless they hold the column's idle value (0 or -1)."""
        for c in cols:
            v = self.int(c)
            if v is not None and v not in (0, -1):
                self.raw[c] = v

    def time(self, col, key=None):
        v = self.int(col)
        if v is None:
            return None
        key = key or col
        self.raw[key] = v
        st = C.classify_sms_date(v)
        if st != "valid":
            self.raw[key + "_status"] = st
            return None
        return C.iso(v, "ms")


def cleaned(raw, field, b):
    c = C.clean(b, MAX_TEXT)
    if c.flags:
        C.mark(raw, field)
    return c.text


def varint(n):
    n &= (1 << 64) - 1
    out = b""
    while n > 0x7F:
        out += bytes([n & 0x7F | 0x80])
        n >>= 7
    return out + bytes([n])


def pb(*fields):
    """Encodes (number, int | bytes | str) pairs."""
    out = b""
    for n, v in fields:
        if is_int(v):
            out += varint(n << 3) + varint(v)
        else:
            v = v.encode() if isinstance(v, str) else v
            out += varint(n << 3 | 2) + varint(len(v)) + v
    return out


def unpb(b):
    """[(number, value)] of a protobuf message with varint and length-delimited fields, None when it is not one."""
    out, i = [], 0

    def vint():
        nonlocal i
        n = s = 0
        while True:
            if i >= len(b) or s > 63:
                raise ValueError
            c = b[i]
            i += 1
            n |= (c & 0x7F) << s
            s += 7
            if c < 0x80:
                return n
    try:
        while i < len(b):
            tag = vint()
            if tag >> 3 == 0:
                return None
            if tag & 7 == 0:
                n = vint()
                out.append((tag >> 3, n - (1 << 64) if n >> 63 else n))
            elif tag & 7 == 2:
                n = vint()
                if i + n > len(b):
                    return None
                out.append((tag >> 3, b[i:i + n]))
                i += n
            else:
                return None
    except ValueError:
        return None
    return out


def unb64(b):
    try:
        return base64.b64decode(b, validate=True)
    except ValueError:
        return None


# ------------------------------------------------------------------------------------------------ people (R6)
PERSON_COLS = ("e164", "aci", "pni", "username", "email")
GROUP_TYPES = {1: "group_mms", 2: "group_v1", 3: "group_v2"}
KINDS = {0: "person", 4: "distribution_list", 5: "call_link", **GROUP_TYPES}


class Env:
    def __init__(self, view):
        self.t = {n: {r["rowid"]: r for r in rows} for n, rows in view.items()}

    def rows(self, table, col, v):
        return [r for _, r in sorted(self.t.get(table, {}).items()) if r.get(col) == v and v is not None]


class Who:
    addr = name = ""
    group = None
    row = None


def names_of(cells, r):
    """(name, source): the first stored of nickname, address book, profile, username."""
    for pre, source in (("nickname", "nickname"), ("system", "address_book"), ("profile", "profile")):
        n = cells.text(pre + "_joined_name")
        if not n:
            n = " ".join(x for x in (cells.text(pre + "_given_name"), cells.text(pre + "_family_name")) if x)
        if n:
            return n, source
    u = cells.text("username")
    return (u, "username") if u else ("", None)


def who(env, rid):
    """The recipient rid as (Who, the raw object that describes it)."""
    w, d = Who(), {}
    if rid is None:
        return w, {"state": "no-id"}
    d["recipient_id"] = rid
    if not is_int(rid):
        return w, {"state": "unreadable-id"}
    r = env.t["recipient"].get(rid)
    if r is None:
        to = [x["new_id"] for x in env.rows("remapped_recipients", "old_id", rid)]
        if len(to) > 1 or to and to[0] is not None and not is_int(to[0]):
            d["state"] = "undecided"
            return w, d
        if to and to[0] is not None:
            d["remapped_to"] = to[0]
            r = env.t["recipient"].get(to[0])
    if r is None:
        d["state"] = "no-recipient-row"
        return w, d
    unknown = {}
    c = Cells(r, d, unknown)
    w.row = r
    t = c.int("type")
    d["kind"] = KINDS.get(t, "unknown")
    if t not in KINDS and t is not None:
        d["type"] = t
    if t in GROUP_TYPES:
        w.group = True
        g = c.text("group_id")
        if g:
            d["group_id"] = w.addr = g
            hit = env.rows("groups", "group_id", r["group_id"])
            if len(hit) == 1:
                gc = Cells(hit[0], d, unknown, "groups.")
                w.name = gc.text("title")
                a = gc.int("active")
                if a is not None:
                    d["group_active"] = a
            else:
                d["group_state"] = "no-groups-row"
        if w.name:
            d["name"], d["name_source"] = w.name, "group"
    elif t == 5:
        x = c.text("call_link_room_id")
        if x:
            d["call_link_room_id"] = w.addr = x
    elif t == 0:
        w.group = False
        for col in PERSON_COLS:
            v = c.text(col)
            if v:
                d[col] = v
                w.addr = w.addr or v
        w.name, src = names_of(c, r)
        if w.name:
            d["name"], d["name_source"] = w.name, src
    elif t not in KINDS:
        for col in PERSON_COLS:
            v = c.text(col)
            if v:
                d[col] = v
    if unknown:  # as texts: raw holds four levels, and a person stands at the third of a quote
        d["unknown_columns"] = ",".join("%s:%s" % kv for kv in sorted(unknown.items()))
    if "text_flags" in d:
        d["text_flags"] = ",".join(d["text_flags"])
    if not w.addr:
        lost = any(k in unknown for k in PERSON_COLS + ("group_id", "call_link_room_id"))
        d["state"] = "unknown-kind" if t not in KINDS else "address-unreadable" if lost else "no-address"
    return w, d


def participant(role, w):
    p = {"role": role, "address": w.addr, "kind": C.addr_kind(w.addr)}
    if w.name:
        p["name"] = w.name
    return p


# ------------------------------------------------------------------------------------------------ message
MSG_TIMES = ["date_received", "date_server"]
MSG_KEPT = ["from_device_id", "receipt_timestamp", "has_delivery_receipt", "has_read_receipt", "viewed", "expires_in", "expire_started",
            "view_once", "remote_deleted", "scheduled_date", "latest_revision_id", "original_message_id", "revision_number",
            "story_type", "parent_story_id", "story_archived", "starred", "pinned_at", "pinned_until"]
MSG_REQ = ["type", "date_sent", "from_recipient_id", "to_recipient_id", "thread_id"]
MSG_TEXTS = ["server_guid", "shared_contacts", "link_previews"]
MSG_MAPPED = MSG_REQ + ["body", "read", "deleted_by"] + MSG_TIMES + MSG_KEPT + \
    ["quote_id", "quote_author", "quote_body", "quote_type", "quote_missing"] + MSG_TEXTS + ["message_extras"]
TRANSFER = {0: "done", 1: "started", 2: "pending", 3: "failed", 4: "permanent_failure", 5: "needs_restore", 6: "restore_in_progress", 7: "offloaded"}
VIEWED_MIME, LONG_TEXT = b"application/x-signal-view-once", b"text/x-signal-plain"


def profile_event(b):
    """ProfileChangeDetails as facts, None when it holds none."""
    f = unpb(b)
    if f is None:
        return None
    ev = {}
    for n, v in f:
        sub = unpb(v) if isinstance(v, bytes) else None
        if sub is None:
            continue
        for k, x in sub:
            key = {(1, 1): "previous_name", (1, 2): "new_name", (3, 1): "previous_e164", (3, 2): "previous_username", (3, 3): "previous_shared_name"}.get((n, k))
            if key and isinstance(x, bytes) and x:
                ev[key] = x
    return ev or None


EVENT_ORDER = ["previous_name", "new_name", "previous_e164", "previous_username", "previous_shared_name", "e164"]


def group_call(b):
    """The facts of the value, or the state that says why there is none."""
    d = unb64(b)
    f = unpb(d) if d is not None else None
    if f is None:
        return "undecodable"
    out = {}
    for n, v in f:
        if n in (3, 7) and is_int(v) and v:
            k = "started" if n == 3 else "ended"
            out[k + "_timestamp"] = v
            st = C.classify_sms_date(v)
            if st != "valid":
                out[k + "_timestamp_status"] = st
        elif n in (5, 6) and is_int(v):
            out["full" if n == 5 else "local_user_joined"] = v != 0
        elif n == 4 and isinstance(v, bytes):
            out["in_call"] = out.get("in_call", 0) + 1
    return out or "no-known-field"


def set_body(p, c):
    """common.CleanText of the body, stated in the payload."""
    if c.flags:
        p["body_flags"] = c.flags
    if c.truncated:
        p["body_truncated"], p["body_total_bytes"] = True, c.total
    if c.b64:
        p["body_raw_b64"], p["body_raw_len"] = c.b64, c.rawlen
    if c.sha:
        p["body_raw_sha256"], p["body_raw_len"] = c.sha, c.rawlen


def thread_of(env, tid, raw):
    """The payload thread and the Who of its recipient."""
    if tid is None:
        return None, Who()
    th = {"id": str(tid)}
    row = env.t["thread"].get(tid)
    if row is None:
        raw["thread_state"] = "no-thread-row"
        return th, Who()
    w, d = who(env, row["recipient_id"])
    if any(raw.get(k, {}).get("recipient_id") == row["recipient_id"] for k in ("from", "to")):
        d = {"recipient_id": row["recipient_id"]}  # described there
    raw["thread_recipient"] = d
    if w.name:
        th["title"] = w.name
    if w.group is not None:
        th["group"] = w.group
    if w.group and w.addr:
        members = sorted(m["recipient_id"] for m in env.rows("group_membership", "group_id", w.row["group_id"]))
        if members:
            raw["thread_members_total"] = len(members)
            addrs = []
            for m in members[:MAX_MEMBERS]:
                a = who(env, m)[0].addr
                if a:
                    addrs.append(a)
            if len(addrs) < len(members):
                raw["thread_members_unlisted"] = len(members) - len(addrs)
            if addrs:
                th["members"] = addrs
    return th, w


def quote_of(env, c, raw):
    q = c.int("quote_id")
    if not q:
        return
    d = {"quoted_sent": q}
    qa = c.int("quote_author")
    d["author"] = who(env, qa)[1]
    b = c.text("quote_body", "quote.body")
    if b:
        d["body"] = b
    t = c.int("quote_type")
    if t:
        d["type"] = {1: "gift_badge", 2: "poll"}.get(t, t)
    m = c.int("quote_missing")
    if m:
        d["missing"] = m
    there = env.rows("message", "date_sent", q)
    hits = [r for r in there if r["from_recipient_id"] == qa]
    if len(there) > MAX_LIST:
        d["target_state"] = "too-many-candidates"
    elif qa is None or any(not is_int(r["from_recipient_id"]) for r in there):
        d["target_state"] = "undecided"
    elif len(hits) == 1:
        d["target_guid"] = str(hits[0]["rowid"])
    else:
        d["target_state"] = "several" if hits else "not-stored"
    raw["quote"] = d


def files_in(v):
    """The attachment ids a JSON value of the app names: {"rowId": n} at any depth."""
    if isinstance(v, dict):
        own = {v["rowId"]} if is_int(v.get("rowId")) else set()
        return own.union(*map(files_in, v.values()))
    return set().union(*map(files_in, v)) if isinstance(v, list) else set()


def attachments_of(env, rid, raw, unknown):
    """(attachments, facts): the message's own files, in display order; thumbnails of quotes are only counted."""
    rows = env.rows("attachment", "message_id", rid)
    if len(rows) > MAX_LIST:
        raw["attachments_total"], rows = len(rows), rows[:MAX_LIST]
    rows.sort(key=lambda r: (r["display_order"] if is_int(r["display_order"]) else 0, r["rowid"]))
    atts, detail, quoted, facts = [], [], 0, set()
    parts = {i: label for col, label in (("shared_contacts", "shared_contact"), ("link_previews", "link_preview"))
             for i in files_in(json.loads(raw.get(col) or "[]"))}
    for r in rows:
        if r["quote"] == 1:
            quoted += 1
            continue
        d = {"id": r["rowid"]}
        c = Cells(r, raw, unknown, "attachment.")
        a = {}
        mime, name, path = c.text("content_type"), c.text("file_name"), c.text("data_file")
        if mime.encode() == VIEWED_MIME:
            facts.add("viewed")
        if mime.encode() == LONG_TEXT:
            facts.add("long-text")
        elif r["rowid"] in parts:
            d["part_of"] = parts[r["rowid"]]
        else:
            facts.add("media")
        for k, v in (("name", name), ("mime", mime), ("source_ref", path)):
            if v:
                a[k] = v
        size = c.int("data_size")
        if size is not None and size >= 0:
            a["size"] = size
        d["file"] = "encrypted" if path else "not-stored"
        ts = c.int("transfer_state")
        if ts is not None:
            d["transfer_state"] = ts
            if ts in TRANSFER:
                d["transfer_label"] = TRANSFER[ts]
        for col in ("voice_note", "borderless", "video_gif", "width", "height"):
            v = c.int(col)
            if v:
                d[col] = v
        cap = c.text("caption")
        if cap:
            d["caption"] = cap
        sid = c.int("sticker_id")
        if sid is not None and sid >= 0:
            d["sticker_id"] = sid
            e = c.text("sticker_emoji")
            if e:
                d["sticker_emoji"] = e
        atts.append(a)
        detail.append(d)
    if detail:
        raw["attachments"] = detail
    if quoted:
        raw["quoted_attachments"] = quoted
    return atts, facts


def expect_message(d, env, remote, file, recovered=False):
    rid = d["rowid"]
    raw, unknown = {"source_table": "message"}, {}
    c = Cells(d, raw, unknown)
    tv = c.int("type")
    cls, direction, status, label = type_of(tv)
    calls = env.rows("call", "message_id", rid) if cls == "call" else []
    if calls:
        return None  # the call table has the call
    if tv is not None:
        raw["type"] = tv
    if label:
        raw["type_label"] = label
    when = c.time("date_sent")
    times = {}
    for col, key in (("date_received", "received"), ("date_server", "server")):
        v = c.time(col)
        if v:
            times[key] = v
    if cls != "unknown" and tv >= 20 and tv & ~KNOWN_BITS:
        raw["type_unknown_bits"] = tv & ~KNOWN_BITS
    c.kept(*MSG_KEPT)
    if c.int("parent_story_id") == -1:
        raw["parent_story_id"] = -1  # the reply to the story in row 1; only 0 is idle here
    for col in MSG_TEXTS:
        v = c.text(col)
        if v:
            raw[col] = v
    frm, fd = who(env, c.int("from_recipient_id"))
    to, td = who(env, c.int("to_recipient_id"))
    raw["from"], raw["to"] = fd, td
    th, tw = thread_of(env, c.int("thread_id"), raw)
    if cls == "call":
        return event_call(d, c, raw, unknown, tv, direction, label, when, times, frm, to, tw, remote, file)
    p = {"channel": "signal", "direction": direction, "guid": str(rid), "service": "signal"}
    if direction == "out" and fd.get("recipient_id") is not None and fd.get("recipient_id") == td.get("recipient_id"):
        raw["sender_state"] = "same-as-recipient"
    if cls == "reaction" and "parent_story_id" in raw:
        p["target_guid"] = str(abs(raw["parent_story_id"]))
    if th:
        p["thread"] = th
    if direction == "in" and frm.addr:
        p["participants"] = [participant("from", frm)]
    elif direction == "out" and to.addr:
        p["participants"] = [participant("to", to)]
    else:
        p["participants"], p["participants_unknown"] = [], True
    if status == "sent" and (raw.get("has_delivery_receipt", 0) > 0 or raw.get("has_read_receipt", 0) > 0):
        status = "delivered"
    sched = raw.get("scheduled_date")
    if sched is not None:
        status, when = "queued", None
        raw["time_state"] = "not-sent"
        if C.classify_sms_date(sched) == "valid":
            times["scheduled"] = C.iso(sched, "ms")
    if status:
        p["status"] = status
    rd = c.int("read")
    if cls not in ("message", "reaction"):  # the app writes 1 for events nobody has looked at
        if rd is not None:
            raw["read"] = rd
    elif direction == "in" and rd in (0, 1):
        p["read"] = rd == 1
    deleted = None
    by = c.int("deleted_by")
    if by is not None:
        deleted, raw["deleted_by"] = "message.deleted_by", who(env, by)[1]
    elif raw.get("remote_deleted", 0) > 0:
        deleted = "message.remote_deleted"
    elif "latest_revision_id" in raw:
        deleted = "message.latest_revision_id"
        raw["revision_state"] = "superseded"
    if deleted:
        p["deleted"] = {"source": deleted}
    quote_of(env, c, raw)
    atts, facts = attachments_of(env, rid, raw, unknown)
    if atts:
        p["attachments"] = atts
    if "viewed" in facts:
        raw["view_once_state"] = "viewed"
    ment = env.rows("mention", "message_id", rid)
    if len(ment) > MAX_LIST:
        raw["mentions_total"], ment = len(ment), ment[:MAX_LIST]
    if ment:
        raw["mentions"] = [dict(who(env, m["recipient_id"])[1], start=m["range_start"], length=m["range_length"]) for m in ment]
    # the body (R4)
    text_, body = None, c.bytes("body")
    ev = None
    ex = c.blob("message_extras")
    if ex:
        f = unpb(ex)
        if f is None:
            raw["message_extras_state"] = "undecodable"
        else:
            raw["message_extras_fields"] = sorted({n for n, _ in f})
            for n, v in f:
                if n == 3 and isinstance(v, bytes):
                    ev = profile_event(v)
    if body:
        if cls == "unknown":
            raw["body_state"], raw["body_len"] = "not-shown-unknown-type", len(body)
        elif label in ENCODED:
            raw["body_state"], raw["body_len"] = "encoded-not-decoded", len(body)
        elif label == "payment":
            raw["payment_id"] = cleaned(raw, "payment_id", body)
        elif label in ("profile_change", "thread_merge", "session_switchover"):
            dec = unb64(body)
            if label == "profile_change":
                got = profile_event(dec) if dec is not None else None
                ev = ev or got
            else:
                f = unpb(dec) if dec is not None else None
                got = {("previous_e164" if label == "thread_merge" else "e164"): v for n, v in f or [] if n == 1 and isinstance(v, bytes) and v} or None
                ev = got
            if got is None:
                raw["body_state"], raw["body_len"] = "undecodable" if dec is None or unpb(dec) is None else "no-known-field", len(body)
        elif raw.get("story_type") in (3, 4):
            dec = unb64(body)
            f = unpb(dec) if dec is not None else None
            got = [v for n, v in f or [] if n == 1 and isinstance(v, bytes)]
            if got:
                text_, raw["body_format"] = got[-1], "story-text"
            else:
                raw["body_state"], raw["body_len"] = "undecodable" if f is None else "no-known-field", len(body)
        else:
            text_ = body
    if "long-text" in facts:
        raw["body_state"] = "the full text is in an attachment"
    out = ""
    if ev:
        raw["event"] = {k: cleaned(raw, "event." + k, v) for k, v in ev.items()}
        out = "\n".join(raw["event"][k] for k in EVENT_ORDER if raw["event"].get(k))
    if text_:
        cl = C.clean(text_, MAX_TEXT)
        set_body(p, cl)
        out, p["text_source"] = cl.text, "text"
    polls = env.rows("poll", "message_id", rid)
    if polls:
        q = polls[0]
        pd = {"options": [cleaned(raw, "poll.option", o["option_text"]) for o in
                          sorted(env.rows("poll_option", "poll_id", q["rowid"]), key=lambda o: (o["option_order"], o["rowid"]))]}
        pd["question"] = cleaned(raw, "poll.question", q["question"])
        pd["multiple"] = q["allow_multiple_votes"]
        raw["poll"] = pd
        if not out:
            out = pd["question"]
    p["kind"] = {"system": "system", "reaction": "reaction", "unknown": "unknown"}.get(cls) or \
        ("media" if "media" in facts else "text" if out else "unknown")
    if unknown:
        raw["unknown_columns"] = unknown
    p["raw"] = raw
    return {"table": "message", "rowid": rid, "file": file, "type": "message", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": deleted is not None, "summary": None, "body": out, "payload": p}


def event_call(d, c, raw, unknown, tv, direction, label, when, times, frm, to, tw, remote, file):
    """The call of an event row that no row of the call table names (R14)."""
    p = {"direction": direction, "outcome": "missed" if tv in (3, 8) else "unknown", "service": "signal"}
    other = tw if tv == 12 else frm if direction == "in" else to
    if other.addr:
        p["address"] = other.addr
    p["kind"] = "unknown" if tv == 12 else "video" if tv in (8, 10, 11) else "voice"
    rd = c.int("read")
    if rd is not None:
        raw["read"] = rd  # the app writes 1 here for a missed call too
    raw["call_source"] = "message-row"
    b = c.bytes("body")
    g = group_call(b) if b and tv == 12 else "not-expected"
    if b and isinstance(g, dict):
        raw["group_call"] = g
    elif b:
        raw["body_state"], raw["body_len"] = g, len(b)
    if unknown:
        raw["unknown_columns"] = unknown
    p["raw"] = raw
    return {"table": "message", "rowid": d["rowid"], "file": file, "type": "call", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": False, "summary": None, "body": "", "payload": p}


# ------------------------------------------------------------------------------------------------ call
CALL_MAPPED = ["peer", "type", "direction", "event", "timestamp", "call_id", "message_id", "ringer", "deletion_timestamp", "read", "local_joined", "group_call_active"]
CALL_TYPES = {0: ("voice", "audio"), 1: ("video", "video"), 3: ("unknown", "group"), 4: ("unknown", "ad_hoc")}
CALL_EVENTS = {0: "ongoing", 1: "accepted", 2: "not_accepted", 3: "missed", 4: "deleted", 5: "generic_group_call", 6: "joined", 7: "ringing",
               8: "declined", 9: "outgoing_ring", 10: "missed_notification_profile"}


def expect_call(d, env, remote, file):
    raw, unknown = {"source_table": "call"}, {}
    c = Cells(d, raw, unknown)
    p = {"service": "signal"}
    t, dr, ev = c.int("type"), c.int("direction"), c.int("event")
    for k, v in (("type", t), ("direction", dr), ("event", ev), ("call_id", c.int("call_id"))):
        if v is not None:
            raw[k] = v
    p["direction"] = {0: "in", 1: "out"}.get(dr, "unknown")
    p["kind"], tl = CALL_TYPES.get(t, ("unknown", None))
    if tl:
        raw["type_label"] = tl
    if ev in CALL_EVENTS:
        raw["event_label"] = CALL_EVENTS[ev]
    p["outcome"] = {1: "answered", 6: "answered", 3: "missed", 10: "missed", 8: "rejected"}.get(ev, "unknown")
    if ev == 2 and p["direction"] == "in":
        p["outcome"] = "rejected"  # the app shows it as declined
    when = c.time("timestamp")
    peer, raw["peer"] = who(env, c.int("peer"))
    if peer.addr:
        p["address"] = peer.addr
    ringer = c.int("ringer")
    if ringer is not None:
        raw["ringer"] = who(env, ringer)[1]
    rd = c.int("read")
    if p["direction"] == "in" and rd in (0, 1):
        p["read"] = rd == 1
    c.kept("local_joined", "group_call_active")
    gone = c.int("deletion_timestamp")
    times = {}
    if gone:
        c.time("deletion_timestamp")
        p["deleted"] = {"source": "call.deletion_timestamp"}
        if "deletion_timestamp_status" not in raw:
            times["deleted"] = C.iso(gone, "ms")
    elif ev == 4:
        p["deleted"] = {"source": "call.event"}
    mid = c.int("message_id")
    if mid is not None:
        raw["message_id"] = mid
        m = env.t["message"].get(mid)
        if m is None:
            raw["message_state"] = "no-message-row"
        else:
            mc = Cells(m, raw, unknown, "message.")
            mt = mc.int("type")
            if mt is not None:
                raw["message_type"] = mt
                b = mc.bytes("body")
                if mt == 12 and b:
                    g = group_call(b)
                    raw["group_call" if isinstance(g, dict) else "message_body_state"] = g
    if t == 4 and peer.row is not None:
        l = env.rows("call_link", "recipient_id", peer.row["rowid"])
        if l:
            lc = Cells(l[0], raw, unknown, "call_link.")
            o = {}
            n = lc.text("name")
            if n:
                o["name"] = n
            for k in ("revoked", "expiration"):
                v = lc.int(k)
                if v is not None:
                    o[k] = v
            raw["call_link"] = o
    if unknown:
        raw["unknown_columns"] = unknown
    p["raw"] = raw
    return {"table": "call", "rowid": d["rowid"], "file": file, "type": "call", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": "deleted" in p, "summary": None, "body": "", "payload": p}


# ------------------------------------------------------------------------------------------------ reaction
REACTION_MAPPED = ["message_id", "author_id", "emoji", "date_sent", "date_received"]


def expect_reaction(d, env, remote):
    raw, unknown = {"source_table": "reaction"}, {}
    c = Cells(d, raw, unknown)
    p = {"channel": "signal", "service": "signal", "kind": "reaction", "direction": "unknown", "guid": "reaction:%d" % d["rowid"]}
    author, raw["from"] = who(env, c.int("author_id"))
    if author.addr:
        p["participants"] = [participant("from", author)]
    else:
        p["participants"], p["participants_unknown"] = [], True
    when, times = c.time("date_sent"), {}
    v = c.time("date_received")
    if v:
        times["received"] = v
    mid = c.int("message_id")
    if mid is not None:
        p["target_guid"] = str(mid)
        m = env.t["message"].get(mid)
        if m is None:
            raw["target_state"] = "no-message-row"
        else:
            th, _ = thread_of(env, m["thread_id"], raw)
            p["thread"] = th
    b, out = c.bytes("emoji"), ""
    if b:
        cl = C.clean(b, MAX_TEXT)
        set_body(p, cl)
        out, p["text_source"] = cl.text, "text"
    if unknown:
        raw["unknown_columns"] = unknown
    p["raw"] = raw
    return {"table": "reaction", "rowid": d["rowid"], "file": "any", "type": "message", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": False, "summary": None, "body": out, "payload": p}


# ------------------------------------------------------------------------------------------------ recipient
REC_KEPT = ["registered", "blocked", "hidden", "profile_sharing"]
REC_TEXT = ["about", "about_emoji", "note", "system_phone_label"]
REC_NAMES = [a + b for a in ("nickname", "system", "profile") for b in ("_joined_name", "_given_name", "_family_name")]
REC_MAPPED = ["type"] + list(PERSON_COLS) + ["group_id", "call_link_room_id"] + REC_NAMES + REC_KEPT + REC_TEXT
NOT_PERSON = "recipient row is not a person (%s)"
NOBODY = "recipient row has no address and no name"


def expect_recipient(d, remote, file):
    """The contact, or the reason (a string) there is none."""
    raw, unknown = {"source_table": "recipient"}, {}
    c = Cells(d, raw, unknown)
    t = c.int("type")
    if t is not None and t != 0:
        return NOT_PERSON % KINDS.get(t, "type %d" % t)
    p = {"source_id": str(d["rowid"])}
    v = {k: c.text(k) for k in PERSON_COLS}
    name, src = names_of(c, d)
    if not name and not any(v.values()):
        return NOBODY
    if name:
        p["display_name"], raw["name_source"] = name, src
    if v["e164"]:
        p["phones"] = [{"value": v["e164"]}]
    if v["email"]:
        p["emails"] = [{"value": v["email"]}]
    ims = [{"value": v[k], "kind": "signal_" + k} for k in ("aci", "pni", "username") if v[k]]
    if ims:
        p["ims"] = ims
    allnames = {}
    for col in REC_NAMES:
        x = c.text(col)
        if x:
            allnames[col] = x
    if allnames:
        raw["names"] = allnames
    c.kept(*REC_KEPT)
    for col in REC_TEXT:
        x = c.text(col)
        if x:
            raw[col] = x
    if unknown:
        raw["unknown_columns"] = unknown
    p["raw"] = raw
    lines = []
    for x in [name] + [v[k] for k in PERSON_COLS] + list(allnames.values()) + [raw.get("about", ""), raw.get("note", "")]:
        if x and x not in lines:
            lines.append(x)
    return {"table": "recipient", "rowid": d["rowid"], "file": file, "type": "contact", "source_path": remote, "time": None, "time_end": None,
            "times": {}, "deleted": False, "summary": None, "body": "\n".join(lines), "payload": p}


# ------------------------------------------------------------------------------------------------ the rows
U = lambda n: "00000000-0000-4000-8000-%012d" % n  # noqa: E731
GROUP = "__signal_group__v2__!" + "ab" * 32
OLDGROUP = "__textsecure_group__!" + "cd" * 16


def b64(b):
    return base64.b64encode(b).decode()


def recipients():
    key = b64(KEYS["profile"])
    return [
        dict(_id=1, e164="+15550000001", aci=U(1), pni="PNI:" + U(101), profile_joined_name="Sam Self", registered=1, profile_key=key),
        dict(_id=2, e164="+15550000002", aci=U(2), pni="PNI:" + U(102), system_joined_name="Ann Smith", system_given_name="Ann",
             system_family_name="Smith", profile_joined_name="Annie", nickname_joined_name="Ann from work", note="met in May",
             registered=1, profile_sharing=1, about="Busy", about_emoji="\U0001F41D", system_phone_label="Mobile", profile_key=key),
        dict(_id=3, aci=U(3), profile_given_name="Bob", profile_family_name="Brown", registered=1),
        dict(_id=4, pni="PNI:" + U(104), username="cyd.42", blocked=1),
        dict(_id=5, type=3, group_id=GROUP),
        dict(_id=6, type=2, group_id=OLDGROUP),
        dict(_id=7, type=5, call_link_room_id="ee" * 32),
        dict(_id=8, type=4, distribution_list_id=1),
        dict(_id=9),
        dict(_id=10, aci=C.Raw(b"bad\xff\x00aci"), profile_joined_name=C.Raw(b"Dee\x00Dot"), hidden=1),
        dict(_id=11, type=99, e164="+15550000011"),
        dict(_id=12, e164=b"\x01\x02", profile_joined_name="Blob Number"),
        dict(_id=13, email="old@example.test"),
    ]


def others():
    t = {
        "remapped_recipients": [dict(_id=1, old_id=20, new_id=2), dict(_id=2, old_id=21, new_id=22), dict(_id=3, old_id=23, new_id=b"\x05")],
        "thread": [dict(_id=1, recipient_id=2, snippet="snippet copy"), dict(_id=2, recipient_id=5), dict(_id=3, recipient_id=1),
                   dict(_id=4, recipient_id=3), dict(_id=5, recipient_id=6), dict(_id=6, recipient_id=20), dict(_id=7, recipient_id=b"\x05")],
        "groups": [dict(_id=1, group_id=GROUP, recipient_id=5, title="Hikers", master_key=KEYS["master"], avatar_key=KEYS["avatar"], active=1)],
        "group_membership": [dict(_id=i, group_id=GROUP, recipient_id=r) for i, r in enumerate((1, 2, 3, 20, 21), 1)],
        "reaction": [dict(_id=1, message_id=1, author_id=1, emoji="\U0001F44D", date_sent=T + 5000, date_received=T + 5100),
                     dict(_id=2, message_id=10, author_id=2, emoji="\u2764\ufe0f", date_sent=T + 6000, date_received=T + 6100),
                     dict(_id=3, message_id=9999, author_id=21, emoji="?", date_sent=0, date_received=T + 6200)],
        "mention": [dict(_id=1, thread_id=2, message_id=10, recipient_id=3, range_start=3, range_length=1)],
        "poll": [dict(_id=1, author_id=2, message_id=32, question="Where to?", allow_multiple_votes=1)],
        "poll_option": [dict(_id=1, poll_id=1, option_text="Lake", option_order=1), dict(_id=2, poll_id=1, option_text="Hill", option_order=0)],
        "call_link": [dict(_id=1, root_key=KEYS["root"], admin_key=KEYS["admin"], room_id="ee" * 32, name="Weekly", restrictions=0, revoked=0,
                           expiration=-1, recipient_id=7)],
        "drafts": [dict(_id=1, thread_id=1, type="text", value="unsent words")],
        "distribution_list": [dict(_id=1, name="Close friends", distribution_id=U(900), recipient_id=8)],
        "payments": [dict(_id=1, uuid=U(500), note="lunch")],
    }
    sec = dict(remote_key=b64(KEYS["remote"]), remote_digest=KEYS["remote"], remote_location="loc/1", data_random=KEYS["random"], cdn_number=3)
    part = "/data/user/0/org.thoughtcrime.securesms/app_parts/part%d.mms"
    t["attachment"] = [
        dict(sec, _id=1, message_id=5, content_type="image/jpeg", file_name="beach.jpg", data_file=part % 1, data_size=1234, transfer_state=0,
             width=640, height=480, caption="At the beach", display_order=1),
        dict(sec, _id=2, message_id=5, content_type="audio/aac", data_file=part % 2, data_size=99, transfer_state=0, voice_note=1, display_order=0),
        dict(sec, _id=3, message_id=6, content_type="application/x-signal-view-once", transfer_state=0, data_size=0),
        dict(sec, _id=4, message_id=7, content_type="image/jpeg", quote=1, data_file=part % 4),
        dict(sec, _id=5, message_id=15, content_type="text/x-signal-plain", data_file=part % 5, data_size=9000, transfer_state=0),
        dict(sec, _id=6, message_id=16, content_type="image/webp", sticker_id=3, sticker_emoji="\U0001F600", sticker_pack_id="p", transfer_state=2,
             sticker_pack_key=b64(KEYS["remote"])),
        dict(sec, _id=7, message_id=17, content_type="video/mp4", file_name=C.Raw(b"a\xffb.mp4"), data_size=-1, transfer_state=42),
        dict(sec, _id=8, message_id=-8675309, content_type="image/png"),
        dict(sec, _id=9, message_id=69, content_type="image/jpeg", data_file=part % 9, data_size=700, transfer_state=0),
    ]
    return t


def msg(i, typ, frm, to, thread, body=None, **kw):
    r = dict(_id=i, type=typ, from_recipient_id=frm, to_recipient_id=to, thread_id=thread, body=body, date_sent=T + i * 1000,
             date_received=T + i * 1000 + 250, date_server=T + i * 1000 + 100 if typ & 0x1F == 20 else -1, from_device_id=1, read=1)
    r.update(kw)
    return r


def messages():
    gc = b64(pb((1, "era"), (2, U(2)), (3, T + 60000), (4, U(1)), (4, U(2)), (6, 1), (7, T + 120000)))
    ext = pb((3, pb((1, pb((1, "Annie"), (2, "Ann S."))))))
    return [
        msg(1, IN, 2, 1, 1, "Hi Sam", server_guid=U(700)),
        msg(2, OUT, 1, 2, 1, "Hello Ann", has_delivery_receipt=1, has_read_receipt=1, receipt_timestamp=T + 3000),
        msg(3, FAILED, 1, 2, 1, "not through"),
        msg(4, SENDING, 1, 3, 4, "on its way"),
        msg(5, IN, 2, 1, 1, None, read=0),
        msg(6, IN, 2, 1, 1, None, view_once=1),
        msg(7, OUT, 1, 2, 1, "yes, that", quote_id=T + 1000, quote_author=2, quote_body="Hi Sam"),
        msg(8, IN, 2, 1, 1, "no such quote", quote_id=T + 777, quote_author=20, quote_body=C.Raw(b"gone\xff"), quote_missing=1, quote_type=2),
        msg(9, OUT, 1, 5, 2, "to the group"),
        msg(10, IN, 2, 5, 2, "hi \ufffc see you"),
        msg(11, IN, 20, 5, 2, "sent by an old id"),
        msg(12, IN, 21, 5, 2, "sent by nobody we know"),
        msg(13, IN, 3, 1, 4, "first version", latest_revision_id=14),
        msg(14, IN, 3, 1, 4, "second version", original_message_id=13, revision_number=1),
        msg(15, IN, 2, 1, 1, "a long text, cut"),
        msg(16, OUT, 1, 2, 1, None),
        msg(17, IN, 2, 1, 1, "a clip"),
        msg(18, IN, 2, 1, 1, None, deleted_by=2, remote_deleted=1),
        msg(19, IN, 3, 5, 2, None, remote_deleted=1),
        msg(20, SENDING, 1, 2, 1, "later", scheduled_date=T + 86400000),
        msg(21, DRAFT, 1, 2, 1, "a draft row"),
        msg(22, SKIPPED, 1, 2, 1, "skipped"),
        msg(23, OUT, 1, 1, 3, "note to self"),
        msg(24, IN, 2, 1, 1, C.Raw(b"bad \xff\x00 bytes"), date_sent=0, date_server=12345),
        msg(25, IN, 2, 1, 1, "timed", expires_in=60000, expire_started=T + 26000),
        msg(26, 7, 2, 1, 1, None, message_extras=ext),
        msg(27, 7, 2, 1, 1, b64(pb((3, pb((2, "ann.01")))))),
        msg(28, 16, 2, 1, 1, b64(pb((1, "+15550000022")))),
        msg(29, 18, 2, 1, 1, "%%% not base64"),
        msg(30, 4, 3, 1, 4),
        msg(31, IN | 12 * S, 2, 1, 1),
        msg(32, IN, 2, 5, 2, None),
        msg(33, IN | 2 * S, 2, 1, 1, b64(pb((1, KEYS["redeem"]), (2, 1)))),
        msg(34, OUT | 3 * S, 1, 2, 1, U(500)),
        msg(35, OUT | 0xB0000, 1, 5, 2, b64(b"\x0a\x20" + KEYS["master"])),
        msg(36, IN | 0x40000, 2, 1, 1, None, expires_in=3600000),
        msg(37, IN | S, 2, 1, 1, "\U0001F525", parent_story_id=-40),
        msg(38, IN | 7 * S, 2, 1, 1, "secret of an unknown kind"),
        msg(39, 19, 2, 1, 1, "unknown base"),
        msg(40, OUT, 1, 8, 6, b64(pb((1, "A text story"), (2, 1))), story_type=3),
        msg(41, 10, 2, 1, 1),
        msg(42, 3, 2, 1, 1, read=0),
        msg(43, 11, 1, 3, 4),
        msg(44, 12, 2, 5, 2, gc),
        msg(45, 12, 2, 5, 2, "!!"),
        msg(46, 12, 3, 5, 2, gc),
        msg(47, IN, 6, 5, 5, "a group as the sender"),
        msg(48, IN, 9, 1, 77, "no address, no thread"),
        msg(49, IN, 10, 1, 1, "odd address"),
        msg(50, IN, 2, 1, 1, C.Blob(b"\x00\x01"), date_received="late"),
        msg(52, IN, 2, 1, 1, "to a damaged author", quote_id=T + 49000, quote_author=10, quote_body="odd address"),
        msg(53, IN, 2, 1, 1, "to another", quote_id=T + 5, quote_author=12),
        msg(62, OUT, 2, 2, 1, "moved while the app did not know itself"),
        msg(63, IN, 2, 1, 1, "to an unreadable author", quote_id=T + 1000, quote_author=b"\x02"),
        msg(64, IN, 2, 1, 1, "about your story", parent_story_id=-1),
        msg(65, 3, 2, 1, 1, read=1),
        msg(66, 1, 2, 1, 1, "text where none is expected"),
        msg(67, OUT, 1, 5, 2, "received by two before it was stored", has_delivery_receipt=2),
        msg(68, IN | 0x1000000, 2, 1, 1, "a bit nobody named"),
        msg(69, IN, 2, 1, 1, "look: https://example.test", link_previews='[{"url":"https://example.test","title":"T","attachmentId":{"rowId":9}}]'),
        msg(70, OUT, 1, 8, 6, b64(pb((2, 1))), story_type=3),
        msg(71, 12, 2, 5, 2, "!!"),
        msg(72, 12, 2, 5, 2, b64(pb((1, "era")))),
        msg(73, IN, 2, 1, 7, "in a conversation with nobody readable"),
        msg(74, IN, 23, 1, 1, "from an id whose new id is damaged"),
        msg(51, IN, 2, 1, 1, "", shared_contacts='[{"name":{"givenName":"Eve"}}]'),
    ]


def calls():
    base = dict(direction=0, event=1, ringer=None)
    return [
        dict(base, _id=1, call_id=9001, message_id=41, peer=2, type=1, timestamp=T + 41000),
        dict(base, _id=2, call_id=-5, message_id=46, peer=5, type=3, event=6, timestamp=T + 46000, ringer=3, local_joined=1),
        dict(base, _id=3, call_id=9003, peer=7, type=4, direction=1, event=5, timestamp=T + 47000),
        dict(base, _id=4, call_id=9004, message_id=888, peer=20, type=0, event=3, timestamp=T + 48000, read=0),
        dict(base, _id=5, call_id=9005, peer=2, type=0, event=4, timestamp=T + 49000, deletion_timestamp=T + 50000),
        dict(base, _id=6, call_id=9006, peer=3, type=0, direction=1, event=2, timestamp=T + 51000),
        dict(base, _id=7, call_id=9007, peer=3, type=1, event=8, timestamp=0),
        dict(base, _id=8, call_id=9008, peer=21, type=2, direction=7, event=44, timestamp=T + 53000),
        dict(base, _id=9, call_id=9009, peer=3, type=0, event=2, timestamp=T + 54000),
        dict(base, _id=11, call_id=9011, message_id=71, peer=5, type=3, event=5, timestamp=T + 71000),
        dict(base, _id=10, call_id=9010, peer=3, type=0, event=10, timestamp=T + 55000),
    ]


# ------------------------------------------------------------------------------------------------ the oracle
UNMAPPED = ("distribution_list", "drafts", "payments")
TABLES = ("recipient", "message", "call", "reaction", "thread", "groups", "group_membership", "attachment", "call_link", "mention", "poll",
          "poll_option", "remapped_recipients") + UNMAPPED


def env_of(files):
    view = C.engine_view(files, TABLES)
    for t in ("message", "recipient", "thread"):
        view.setdefault(t, [])
    return Env(view)


def oracle(files, ddl, variant, remote):
    exp = C.expect_header(FAMILY, variant, ddl)
    env = env_of(files)
    lone = set(files) == {"db"}
    path, file = (remote, "db") if lone else ("", "any")
    rows = {t: [r for _, r in sorted(env.t.get(t, {}).items())] for t in CLAIMED + ("reaction",)}
    odd = 0
    unmapped = 0
    for r in rows["recipient"]:
        e = expect_recipient(r, path, file)
        if isinstance(e, str):
            exp["warnings"].append({"table": "recipient", "rowid": r["rowid"], "contains": e})
            unmapped += 1
        else:
            exp["records"].append(e)
    for r in rows["message"]:
        e = expect_message(r, env, path, file)
        if e:
            exp["records"].append(e)
            odd += type_of(r["type"])[0] == "unknown"
    exp["records"] += [expect_call(r, env, path, file) for r in rows["call"]]
    exp["records"] += [dict(expect_reaction(r, env, path), file=file) for r in rows["reaction"]]
    if odd:
        exp["warnings"].append({"locator": "sqlite:table=message", "contains": "%d message rows have a type this parser does not know" % odd})
    notes = exp["notes"]
    m = re.match(r"^/data/user/(\d+)/", remote)
    notes["database_user"] = m.group(1) if m else "0"
    notes["database_version"] = str(version_of(ddl))
    # a row from a person to the same person is a note to self, or was moved while the app did not know itself
    sent = [r for r in rows["message"] if type_of(r["type"])[1] == "out" and is_int(r["from_recipient_id"])]
    selfs = {r["from_recipient_id"] for r in sent if r["from_recipient_id"] != r["to_recipient_id"]}
    if len(selfs) == 1:
        notes["local_user"] = who(env, selfs.pop())[0].addr or "unknown: the sender of the outgoing messages has no address"
    else:
        notes["local_user"] = "unknown: %s" % ("no outgoing message" if not sent else "every outgoing message has the same sender and recipient" if not selfs else "%d senders of outgoing messages" % len(selfs))
    notes["unmapped_tables"] = ",".join(sorted(t for t in UNMAPPED if t in env.t))
    if unmapped:
        notes["unmapped_rows.recipient"] = str(unmapped)
    for t, mapped, req in (("recipient", REC_MAPPED, REC_MAPPED[:3]), ("message", MSG_MAPPED, MSG_REQ), ("call", CALL_MAPPED, CALL_MAPPED[:5]),
                           ("reaction", REACTION_MAPPED, REACTION_MAPPED[:3])):
        C.note_columns(COLUMNS[ddl][t], [(n, n in req) for n in mapped], t, notes)
    return exp


COLUMNS = {}


def version_of(ddl):
    return int(ddl.split(".")[0])


def build(work, ddl, tables, page_size=4096):
    path = os.path.join(work, "s.db")
    con = C.connect(path, page_size=page_size)
    con.executescript(C.load_ddl(ddl, SCHEMAS)[0])
    con.execute("pragma user_version = %d" % version_of(ddl))
    COLUMNS[ddl] = {t: C.columns(con, t) for t in CLAIMED + ("reaction",)}
    with C.batch(con):
        for t, rows in tables.items():
            if C.columns(con, t):
                for r in rows:
                    C.insert(con, t, {k: (bytes(v) if isinstance(v, C.Blob) else v) for k, v in r.items()})
    return path, con


def everything(invalid=False):
    """Every row. Without invalid the texts that are no UTF-8 are repaired: the page walker of the recovery oracle reads none."""
    t = dict(others(), recipient=recipients(), message=messages(), call=calls())
    if not invalid:
        for rows in t.values():
            for r in rows:
                for k, v in r.items():
                    if isinstance(v, C.Raw):
                        r[k] = v.b.replace(b"\xff", b"").decode()
    return t


def variant_215(work):
    path, con = build(work, "215.sql", everything(invalid=True))
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "215.sql", "signal-215", REMOTE)


def variant_333(work):
    """Every case. In the WAL only: message 60, the edit of message 2 to a superseded one, and the deletion of message 61."""
    t = everything()
    t["message"] = t["message"] + [msg(61, IN, 2, 1, 1, "deleted in the log")]
    path, con = build(work, "333.sql", t)
    con.execute("pragma journal_mode = wal")
    con.close()
    scen = SCENARIOS["signal-333"] = C.Scenario(CLAIMED)
    con = C.connect(path)
    for tab in CLAIMED:
        scen.write(tab, scen.snap(con, tab))
    scen.want("message", scen.snap(con, "message", "_id in (2, 61)"))
    con.execute("pragma wal_checkpoint(truncate)")
    con.close()
    r = msg(60, IN, 3, 1, 4, "only in the log")
    C.kill_child(path, ["pragma wal_autocheckpoint = 0",
                        "insert into message(%s) values (%s)" % (",".join(r), ",".join(C.lit(v) for v in r.values())),
                        "update message set body = 'Hello Ann!', has_read_receipt = 0 where _id = 2",
                        "delete from message where _id = 61"])
    files = {"db": C.read(path), "wal": C.read(path + "-wal")}
    return files, oracle(files, "333.sql", "signal-333", REMOTE_USER)


def variant_deleted(work):
    """Messages 100 to 159, calls 50 to 69 and recipients 30 to 49 deleted, so their pages go to the freelist."""
    t = everything()
    t["message"] = t["message"][:2] + [msg(i, IN if i % 2 else OUT, 2 if i % 2 else 1, 1 if i % 2 else 2, 1, "gone number %d %s" % (i, "z" * 60))
                                      for i in range(100, 160)]
    t["call"] = t["call"][:1] + [dict(_id=i, call_id=i, peer=2, type=0, direction=i % 2, event=1, timestamp=T + i * 1000) for i in range(50, 170)]
    t["recipient"] = t["recipient"][:3] + [dict(_id=i, e164="+1555001%04d" % i, aci=U(i), profile_joined_name="Person %d" % i, about="a" * 60)
                                           for i in range(30, 90)]
    t["reaction"], t["attachment"], t["mention"] = [], [], []
    path, con = build(work, "333.sql", t, page_size=1024)
    scen = SCENARIOS["signal-deleted"] = C.Scenario(CLAIMED)
    gone = {"message": "_id >= 100", "call": "_id >= 50", "recipient": "_id >= 30"}
    for tab in CLAIMED:
        scen.write(tab, scen.snap(con, tab))
        scen.want(tab, scen.snap(con, tab, gone[tab]), label=tab)
    with C.batch(con):
        for tab in CLAIMED:
            con.execute("delete from %s where %s" % (tab, gone[tab]))
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "333.sql", "signal-deleted", REMOTE)


def variant_lists(work):
    """A group of 70 members and a message with 1005 files and as many mentions: the lists are cut and the totals stated."""
    t = {"recipient": recipients()[:5] + [dict(_id=i, aci=U(i)) for i in range(100, 170)], "thread": others()["thread"][:2],
         "groups": others()["groups"], "message": [msg(1, IN, 2, 5, 2, "many")],
         "group_membership": [dict(_id=i, group_id=GROUP, recipient_id=i) for i in range(100, 170)],
         "attachment": [dict(_id=i, message_id=1, content_type="image/png", display_order=-i) for i in range(1, 1006)],
         "mention": [dict(_id=i, thread_id=2, message_id=1, recipient_id=3, range_start=i, range_length=1) for i in range(1, 1006)]}
    path, con = build(work, "333.sql", t)
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "333.sql", "signal-lists", REMOTE)


def bare(variant, version, sql):
    """A database at the app path that is refused: older than the oldest supported shape, or of another kind."""
    def make(work):
        path = os.path.join(work, "b.db")
        con = C.connect(path)
        con.executescript(sql)
        con.execute("pragma user_version = %d" % version)
        con.close()
        return {"db": C.read(path)}, C.expect_header(FAMILY, variant, "")
    return make


def recover_expect(variant, files):
    def one(table, d, env, file):
        if table == "recipient":
            e = expect_recipient(d, "", file)
            return C.Unmapped(e) if isinstance(e, str) else e
        return expect_call(d, env, "", file) if table == "call" else expect_message(d, env, "", file, recovered=True)
    return C.recover_oracle(variant, files, SCENARIOS[variant], env_of, one)


VARIANTS = {
    "signal-215": variant_215, "signal-333": variant_333, "signal-deleted": variant_deleted, "signal-lists": variant_lists,
    "signal-old": bare("signal-old", 184, "create table message(_id integer primary key, recipient_id integer, date_sent integer, type integer, body text);"
                       "create table recipient(_id integer primary key, uuid text, phone text); create table part(_id integer primary key);"),
    "signal-other": bare("signal-other", 1, "create table notes(_id integer primary key, body text);"),
}
