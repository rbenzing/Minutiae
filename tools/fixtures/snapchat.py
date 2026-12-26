"""Snapchat fixtures: arroyo.db (both phones), main.db (Android) and primary.docobjects (iOS), and their oracle (plan 4M2).

    python -B -I tools/fixtures/telephony_gen.py --family snapchat --out internal/parsers/snapchat/testdata \\
        --pins-go internal/parsers/snapchat/pins_test.go --pins-package snapchat_test
    python -B -I tools/fixtures/telephony_gen.py --family snapchat --recover-oracle --out internal/parsers/snapchat/testdata

The schemas and the field numbers are those of four public reference images; every value here is fictional. The oracle reads
the stored rows back from the engine. What a binary content says is what its writer below was told: the oracle has no
decoder, and shares no code with the Go parser.
"""
import os
import struct

import chat_common as H
import telephony_common as C

FAMILY, APP = "snapchat", "snapchat"
SCENARIOS, COLUMNS = {}, {}
SCHEMAS = os.path.join(C.HERE, "schemas", "snapchat")
ARROYO_A = "/data/data/com.snapchat.android/databases/arroyo.db"
MAIN = "/data/user/10/com.snapchat.android/databases/main.db"
SCOPED = "HomeDomain/Containers/Data/Application/1A2B0000-0000-4000-8000-000000000001/Documents/user_scoped/0a1b2c3d/"
ARROYO_I, DOC = SCOPED + "arroyo/arroyo.db", SCOPED + "DocObjects/primary.docobjects"
T = 1700000000000  # 2023-11-14T22:13:20Z
KEY = b"KEY-MATERIAL-NEVER-IN-A-RECORD.."  # wherever the application stores a key


def uid(n):
    return "1a2b3c4d-0000-4000-8000-%012d" % n


OWNER, ANN, BOB, CAT = uid(1), uid(2), uid(3), uid(4)
PAIR, GROUP, LOST = "c0000000-0000-4000-8000-000000000001", "c0000000-0000-4000-8000-000000000002", "c0000000-0000-4000-8000-000000000009"


# ------------------------------------------------------------------------------------------------ writers

def vint(n):
    out = bytearray()
    while n > 127:
        out.append(n & 127 | 128)
        n >>= 7
    return bytes(out + bytes([n]))


def num(field, n):
    return vint(field << 3) + vint(n)


def sub(path, body):
    """body in the nested messages of path, as (4, 4, 2)."""
    for field in reversed(path):
        body = vint(field << 3 | 2) + vint(len(body)) + body
    return body


def ident(path, user):
    return sub(path + (1,), bytes.fromhex(user.replace("-", "")))


SAID = {}  # what each content says


def content(typ, sender, text=None, media=(), captions=(), typed=(), ids=(), deleted_by=None, saved=None, opened=(), saved_by=(), shot=(),
            reactions=(), layers=(3, 3, 5), extra=b"", state=None):
    body = (num(2, typ) if typ else b"") + sub((3,), KEY)
    for i in ids:
        body += sub((5, 1, 3, 2, 2), i.encode())
    item = b""
    if text is not None:
        item += sub((2, 1), text)
    lay = b""
    for m in media:
        lay += sub((1, 1), num(2, 1) + sub((4,), KEY) + sub((5,), num(1, m["width"]) + num(2, m["height"])) + sub((6, 2, 1), m["url"].encode()) +
                   num(15, m["timer_ms"]) + sub((19,), KEY))
    for c in captions:
        lay += sub((1, 3, 2, 1), c)
    for c in typed:
        lay += sub((1, 2, 1), c)
    if lay:
        item += sub(layers, lay)
    if deleted_by:
        item += ident((8, 5, 1), deleted_by)
    if saved:
        item += sub((8, 7), ident((1,), saved[0]) + num(2, saved[1]))
    meta = b"".join(ident((n,), u) for n, users in ((4, opened), (6, saved_by), (8, shot)) for u in users)
    meta += b"".join(sub((14,), ident((1,), u) + sub((2,), num(1, code)) + num(3, 7)) for u, code in reactions)
    b = ident((2,), sender) + sub((4,), body + sub((4,), item)) + (sub((6,), meta) if meta else b"") + extra
    SAID[b] = dict(typ=typ, sender=sender, text=text, media=list(media), captions=list(captions) + list(typed), ids=ids, deleted_by=deleted_by,
                   saved=saved, opened_by=opened, saved_by=saved_by, screenshot_by=shot, reactions=reactions, state=state)
    return b


def flat(fields):
    """A FlatBuffer whose root has fields: bytes, an int of 4 bytes, or a list of tables."""
    buf = bytearray(4)

    def table(fields):
        while len(buf) % 4:
            buf.append(0)
        n, v = max(fields) + 1, len(buf)
        at = v + (4 + 2 * n + 3) // 4 * 4
        buf.extend(bytes(at - v + 4 + 4 * n))
        struct.pack_into("<HH", buf, v, 4 + 2 * n, 4 + 4 * n)
        struct.pack_into("<i", buf, at, at - v)
        for i, x in fields.items():
            slot = at + 4 + 4 * i
            struct.pack_into("<H", buf, v + 4 + 2 * i, slot - at)
            if isinstance(x, int):
                struct.pack_into("<i", buf, slot, x)
                continue
            while len(buf) % 4:
                buf.append(0)
            here = len(buf)
            struct.pack_into("<I", buf, slot, here - slot)
            buf.extend(struct.pack("<I", len(x)))
            if isinstance(x, bytes):
                buf.extend(x + b"\0")
                continue
            buf.extend(bytes(4 * len(x)))
            for j, t in enumerate(x):
                p = here + 4 + 4 * j
                struct.pack_into("<I", buf, p, table(t) - p)
        return at
    struct.pack_into("<I", buf, 0, table(fields))
    return bytes(buf)


def told(b, **says):
    SAID[b] = says
    return b


# ------------------------------------------------------------------------------------------------ arroyo.db

def msg(n, conv, blob, typ, sender, state="COMMITTED", server=True, **more):
    r = dict(client_conversation_id=conv, client_message_id=n, server_message_id=n + 1000 if server else None, message_content=blob, message_state_type=state,
             creation_timestamp=T + 60000 * n, read_timestamp=0, is_saved=0, is_viewed_by_user=1, remote_media_count=0, content_type=typ,
             content_read_release_policy=0, released_by_count=0, sender_id=sender, is_released_by_user=0, has_eel_re_encryption_requests=0)
    return dict(r, **more)


def text_msg(n, conv, sender, text, state="COMMITTED", server=True, **more):
    return msg(n, conv, content(1, sender, text.encode()), 1, sender, state, server, **more)


def arroyo_rows():
    pic = dict(width=1080, height=1920, url="https://media.invalid/a", timer_ms=5000)
    ms = [
        text_msg(1, PAIR, ANN, "hello from Ann", read_timestamp=T + 61500),
        msg(2, PAIR, content(1, OWNER, b"hello Ann", opened=(ANN,), saved_by=(ANN, OWNER), reactions=((ANN, 3), (OWNER, 1))), 1, OWNER, is_saved=1),
        msg(3, PAIR, content(0, ANN, media=(pic,), ids=("bucket~one",), layers=(11, 5), shot=(OWNER,)), 0, ANN, remote_media_count=1),
        msg(4, PAIR, content(2, OWNER, media=(pic, dict(pic, url="https://media.invalid/b")), captions=(b"written on it",), typed=(b"typed", b"written on it"),
                             ids=("bucket~two", "bucket~three")), 2, OWNER, remote_media_count=2),
        msg(5, PAIR, content(6, ANN, deleted_by=ANN), 6, ANN),
        msg(6, PAIR, content(9, OWNER, saved=(ANN, 1001)), 9, OWNER),
        text_msg(7, GROUP, BOB, "hello all", quoted_server_message_id=1001, quoted_message_status=1),
        text_msg(8, GROUP, OWNER, "not sent yet", "PREPARING", False),
        msg(9, GROUP, content(33, CAT), 33, CAT),
        msg(10, PAIR, content(1, ANN), 1, ANN),
        msg(11, PAIR, told(b"\xff\xff\xff", state="undecodable"), 1, ANN),
        text_msg(12, LOST, ANN, "a lost conversation"),
        msg(13, PAIR, content(1, ANN, b"bad \xff byte"), 1, ANN),
        msg(14, PAIR, content(1, BOB, b"two answers"), 2, ANN),
        msg(15, PAIR, content(1, ANN, b"one part is damaged", extra=sub((6, 4, 1), b"short"), state="partly-decoded"), 1, ANN),
        text_msg(16, PAIR, OWNER, "failed", "FAILED", False),
        msg(17, PAIR, content(0, ANN), 0, ANN),
        msg(18, PAIR, content(1, ANN, b"the sender is only in the content"), 1, None),
        text_msg(19, PAIR, ANN, "no time", creation_timestamp=0),
    ]
    SAID[ms[14]["message_content"]]["opened_total"] = 1
    members = [(OWNER, PAIR, 0), (ANN, PAIR, 0), (OWNER, GROUP, 1), (ANN, GROUP, 1), (BOB, GROUP, 1)]
    return {
        "conversation_message": ms,
        "user_conversation": [dict(user_id=u, client_conversation_id=c, conversation_type=k) for u, c, k in members],
        "feed_entry": [dict(client_conversation_id=PAIR, conversation_type=0), dict(client_conversation_id=GROUP, conversation_type=1, conversation_title="Weekend")],
        "required_values": [dict(key="SOMETHING", value="x"), dict(key="USERID", value=OWNER)],
        "local_message_content": [dict(local_message_content_id=1, content=b"x", metrics_message_type=1, metrics_message_media_type=0, task_queue_id="q", state="PREPARING",
                                       client_resolution_id=1, send_timestamp=T, content_type=1)],
    }


def b2s(v):
    return v.decode() if isinstance(v, bytes) else v


def when(v):
    return C.iso(v, "ms") if v else None


def stamp(raw, r, col, zero=False):
    """A time of a row stands in raw as stored; zero: also one that is not set."""
    if r[col] or zero and r[col] is not None:
        raw[col] = r[col]
        if r[col] in C.SENTINELS:
            raw[col + "_status"] = "sentinel"


def members_of(env, conv):
    """The thread of a conversation, and the account it belongs to."""
    owner = next((b2s(r["value"]) for r in env.get("required_values", []) if r["key"] == b"USERID"), None)
    rows = [r for r in env["user_conversation"] if b2s(r["client_conversation_id"]) == conv]
    feed = next((r for r in env["feed_entry"] if b2s(r["client_conversation_id"]) == conv), None)
    users = [b2s(r["user_id"]) for r in rows]
    kind = feed["conversation_type"] if feed else rows[0]["conversation_type"] if rows else None
    t = dict(id=conv, title=b2s(feed["conversation_title"]) if feed else None, group=None if kind is None else kind == 1,
             people=[{"id": u} for u in users if u != owner], known=owner in users and len(users) > 1)
    return t, owner, bool(rows)


KEPT = ("quoted_message_status", "is_saved", "is_viewed_by_user", "remote_media_count", "hidden_from_platform", "last_decryption_failure")
TYPES = {0: "snap", 1: "text", 2: "chat_media", 6: "deleted", 9: "saved_a_message"}


def expect_message(r, env, path, file):
    says, conv = SAID[bytes(r["message_content"])], b2s(r["client_conversation_id"])
    t, owner, there = members_of(env, conv)
    good = says["state"] != "undecodable"
    typ = r.get("content_type", says.get("typ"))
    sender = b2s(r.get("sender_id")) or says.get("sender")
    raw = {"source_table": "conversation_message", "client_message_id": r["client_message_id"], "message_state_type": b2s(r["message_state_type"])}
    H.put(raw, "content_type", typ)
    for k in KEPT:
        if r.get(k):  # 0 is what the application writes for "nothing"
            raw[k] = r[k]
    stamp(raw, r, "creation_timestamp", True)
    stamp(raw, r, "read_timestamp")
    H.put(raw, "owner", owner)
    H.put(raw, "item_type", TYPES.get(typ))
    H.put(raw, "message_state", says["state"])
    if not there:
        raw["thread_state"] = "no-thread-row"
    server = r["server_message_id"]
    guid = "%s:%d" % (conv, server) if server is not None else "%s:local:%d" % (conv, r["client_message_id"])
    more, kind, body = {}, "unknown", None
    if r.get("quoted_server_message_id") is not None:
        raw["quoted_server_message_id"] = r["quoted_server_message_id"]
        more["target_guid"] = "%s:%d" % (conv, r["quoted_server_message_id"])
    rec = H.base("conversation_message", r["rowid"], file, path, "message", when(r["creation_timestamp"]), {"read": when(r["read_timestamp"])} if r["read_timestamp"] else {})
    if good:
        if says["typ"] != typ:
            raw["content_type_in_content"] = says["typ"]
        if says["sender"] != sender:
            raw["sender_id_in_content"] = says["sender"]
        H.put(raw, "deleted_by", says["deleted_by"])
        if says["saved"]:
            raw["saved_message"] = {"author_id": says["saved"][0], "message_number": says["saved"][1]}
        for k in ("opened_by", "saved_by", "screenshot_by"):
            H.put(raw, k, list(says[k]))
        if says.get("opened_total"):
            raw["opened_by"], raw["opened_by_total"] = [], says["opened_total"]
        H.put(raw, "reactions", [{"user_id": u, "code": c} for u, c in says["reactions"]])
        H.put(raw, "media", says["media"])
        if says["ids"]:
            raw["media_state"], more["attachments"] = "on-server", [{"source_ref": i} for i in says["ids"]]
        if typ != 1 and says["text"]:
            raw["text_in_content"] = says["text"].decode()
        if typ == 1:
            kind, body = "text", says["text"]
            if not body:
                raw["content_state"] = "no-text"
        elif typ in (0, 2):
            kind = "media"
            if says["captions"]:
                body, raw["text_from"] = b"\n".join(dict.fromkeys(says["captions"])), "caption"
            if not says["media"] and not says["ids"]:
                raw["content_state"] = "not-read"
        elif typ == 6:
            rec["deleted"], more["deleted"] = True, {"source": "conversation_message.content_type"}
        elif typ == 9:
            kind = "system"
        else:
            raw["content_state"] = "not-read"
    if sender and sender not in [owner] + [p["id"] for p in t["people"]]:
        t["known"] = False  # the present members are not all there were
    way = H.direction({"id": sender}, owner)
    more["status"] = status(way, b2s(r["message_state_type"]))
    return H.message(APP, rec, kind, guid, sender and {"id": sender, "local": sender == owner}, owner, t, body, raw, **more)


def status(way, state):
    if state == "COMMITTED":
        return {"in": "received", "out": "sent"}.get(way)
    return {"FAILED": "failed", "PREPARING": "queued", "SENDING": "queued"}[state]


# ------------------------------------------------------------------------------------------------ main.db

NAMES = {1: (OWNER, "olive", "Olive Owner"), 2: (ANN, "ann.ex", "Ann Example"), 3: (BOB, "bob", None), 4: (CAT, "cat", "Cat \u202eExample")}


def friend(i, **more):
    u, name, shown = NAMES[i]
    return dict(dict(_id=i, userId=u, username=name, displayName=shown, friendLinkType=0, addedTimestamp=0, combinedUsernameRowId=i, fideliusKeys=KEY), **more)


def friend_rows():
    return [friend(1), friend(2, phone="+15550100", addedTimestamp=T, reverseAddedTimestamp=T + 1000, serverDisplayName="Ann E."), friend(3, friendLinkType=5, serverDisplayName="bob"),
            friend(4, friendLinkType=5, addedTimestamp=-1)]


def old(i, feed, sender, typ, blob, **more):
    return dict(dict(_id=i, key="m-%d" % i, feedRowId=feed, timestamp=T + 60000 * i, seenTimestamp=0, senderId=sender, clientStatus="OK", type=typ, content=blob, preserved=0,
                     savedStates="", snapServerStatus="NONE", cryptoKey=KEY, cryptoIV=KEY), **more)


def old_text(t):
    return told(flat({0: t}), text=t)


def old_media(*media):
    b = flat({0: [{0: m[0], 1: m[1], 2: KEY, 3: KEY, 4: m[2], 5: m[3]} for m in media]})
    return told(b, media=media)


def old_rows():
    return {
        "Friend": friend_rows(),
        "Feed": [dict(_id=1, key="ann.ex~olive", friendRowId=2, kind=0, authToken=KEY), dict(_id=2, key="group-1", specifiedName="Weekend", kind=1),
                 dict(_id=3, key="cat~someone", friendRowId=4, kind=0)],
        "Message": [
            old(1, 1, 2, "text", old_text(b"hello from Ann"), seenTimestamp=T + 90000, savedStates="ann.ex"),
            old(2, 1, 1, "text", old_text(b"hello Ann")),
            old(3, 1, 2, "media_v4", old_media((b"media-1", b"IMAGE", 1920, 1080), (b"media-2", b"VIDEO", 640, 480))),
            old(4, 1, 2, "snap", told(b"\x01\x02")),
            old(5, 2, 3, "text", old_text(b"in the group")),
            old(6, 3, 4, "text", old_text(b"whose is it?")),
            old(7, 1, 77, "text", old_text(b"from nobody known")),
            old(8, 1, 2, "text", told(b"\xff\xff\xff\xff\xff", state="undecodable")),
            old(9, 9, 2, "text", old_text(b"no conversation")),
            old(10, 1, 1, "text", told(flat({1: b"x"}), text=None), clientStatus="SENDING"),
        ],
    }


def person_of(env, rowid):
    r = next((r for r in env["Friend"] if r["rowid"] == rowid), None)
    return r and {"id": b2s(r["userId"]), "username": b2s(r["username"]), "name": b2s(r["displayName"])}


def expect_friend(r, path, file):
    times, raw = {}, {"source_table": "Friend", "friend_link_type": r["friendLinkType"]}
    for col, kind in (("addedTimestamp", "added"), ("reverseAddedTimestamp", "added_by_them")):
        stamp(raw, r, col)
        if r[col] is not None and r[col] > 0:
            times[kind] = when(r[col])
    p = {"id": b2s(r["userId"]), "username": b2s(r["username"]), "name": b2s(r["displayName"])}
    if r["serverDisplayName"] and r["serverDisplayName"] != r["displayName"]:
        raw["server_display_name"] = b2s(r["serverDisplayName"])
    rec = H.contact(APP, H.base("Friend", r["rowid"], file, path, "contact", None, times), p, raw)
    if r["phone"]:
        rec["payload"]["phones"], rec["body"] = [{"value": b2s(r["phone"])}], rec["body"] + "\n" + b2s(r["phone"])
    return rec


def expect_old(r, env, path, file):
    says, typ = SAID[bytes(r["content"])], b2s(r["type"])
    raw = {"source_table": "Message", "item_type": typ, "clientStatus": b2s(r["clientStatus"]), "sender_row_id": r["senderId"], "feed_row_id": r["feedRowId"]}
    for k in ("seenTimestamp", "preserved", "released"):
        H.put(raw, k, r[k] or None)
    stamp(raw, r, "timestamp", True)
    for k in ("savedStates", "snapServerStatus"):
        H.put(raw, k, b2s(r[k]))
    feed, t, owner = next((f for f in env["Feed"] if f["rowid"] == r["feedRowId"]), None), dict(people=[], known=False), None
    if feed is None:
        raw["thread_state"] = "no-thread-row"
    else:
        t.update(id=b2s(feed["key"]), title=b2s(feed["specifiedName"]), group=feed["kind"] == 1)
        other = person_of(env, feed["friendRowId"])
        if other:
            t.update(people=[other], known=True)
            mine = [n for n in t["id"].split("~") if n != other["username"]]
            owner = next((b2s(f["userId"]) for f in env["Friend"] if b2s(f["username"]) == mine[0]), None)
    H.put(raw, "owner", owner)
    more, kind, body = {}, {"text": "text"}.get(typ, "media"), None
    if typ == "snap":
        raw["content_state"] = "not-read"
    elif says.get("state"):
        raw["message_state"] = says["state"]
    elif typ == "text":
        body = says["text"]
        if not body:
            raw["content_state"] = "no-text"
    else:
        raw["media"] = [{"type": m[1].decode(), "stored_size": "%dx%d" % (m[2], m[3])} for m in says["media"]]
        raw["media_state"], more["attachments"] = "on-server", [{"source_ref": m[0].decode()} for m in says["media"]]
    sender = person_of(env, r["senderId"])
    if sender:
        sender["local"] = sender["id"] == owner
    else:
        raw["sender_state"] = "no-friend-row"
    if r["clientStatus"] == b"OK":
        more["status"] = status(H.direction(sender, owner), "COMMITTED")
    rec = H.base("Message", r["rowid"], file, path, "message", when(r["timestamp"]))
    return H.message(APP, rec, kind, b2s(r["key"]), sender, owner, t, body, raw, **more)


# ------------------------------------------------------------------------------------------------ primary.docobjects

def profile(i, stored=True, **more):
    u, name, shown = NAMES[i]
    f = {0: u, 1: name, 2: shown, 14: name, 15: name}
    f.update({int(k[1:]): v for k, v in more.items()})
    f = {k: v for k, v in f.items() if v is not None}
    return dict(rowid=i, userId=u if stored else None, p=told(flat({k: v.encode() for k, v in f.items()}), fields=f))


def doc_rows():
    return {"snapchatter": [profile(1), profile(2, f14="ann.new", f15="ann.old"), profile(3), profile(4, stored=False),
                            dict(rowid=5, userId=uid(5), p=told(b"\x00", state="undecodable")), dict(rowid=6, userId=uid(6), p=profile(3)["p"]),
                            dict(rowid=7, userId=None, p=told(flat({1: b"nobody"}), fields={1: "nobody"}))]}


def expect_snapchatter(r, path, file):
    says, raw = SAID[bytes(r["p"])], {"source_table": "snapchatter"}
    H.put(raw, "profile_state", says.get("state"))
    f = says.get("fields", {})
    p = {"id": b2s(r["userId"]) or f.get(0), "username": f.get(1), "name": f.get(2)}
    if not p["id"]:
        return C.Unmapped("the account has no usable id")
    if f.get(0) and f[0] != p["id"]:
        raw["id_in_profile"] = f[0]
    for i, k in ((14, "mutable_username"), (15, "legacy_username")):
        if f.get(i) != f.get(1):
            H.put(raw, k, f.get(i))
    return H.contact(APP, H.base("snapchatter", r["rowid"], file, path, "contact", None), p, raw)


# ------------------------------------------------------------------------------------------------ stores

ARROYO_COLS = [("client_conversation_id", True), ("client_message_id", True), ("message_content", True), ("message_state_type", True), ("creation_timestamp", True),
               ("server_message_id", False), ("read_timestamp", False), ("sender_id", False), ("content_type", False), ("quoted_server_message_id", False), ("quoted_message_status", False),
               ("is_saved", False), ("is_viewed_by_user", False), ("remote_media_count", False), ("hidden_from_platform", False), ("last_decryption_failure", False)]
FRIEND_COLS = [("userId", True), ("username", True), ("displayName", False), ("serverDisplayName", False), ("phone", False), ("friendLinkType", False), ("addedTimestamp", False),
               ("reverseAddedTimestamp", False)]
OLD_COLS = [("key", True), ("feedRowId", True), ("timestamp", True), ("senderId", True), ("type", True), ("content", True), ("clientStatus", False), ("seenTimestamp", False),
            ("preserved", False), ("savedStates", False), ("released", False), ("screenshottedOrReplayed", False), ("snapServerStatus", False), ("lastInteractionTimestamp", False)]
KNOWN = "every account the app knows: suggestions of the app are among them"


class Store:
    def __init__(self, mapped, alias, joined, unmapped, notes):
        self.mapped, self.alias, self.joined, self.unmapped, self.notes = mapped, alias, joined, unmapped, notes

    def env(self, files):
        return C.engine_view(files, tuple(self.mapped) + self.joined + self.unmapped)


MESSAGES = Store({"conversation_message": ARROYO_COLS}, None, ("user_conversation", "feed_entry", "required_values"), ("local_message_content",),
                 {"coverage": "the app deletes most messages after they were read: an absent one proves nothing"})
ANDROID = Store({"Friend": FRIEND_COLS, "Message": OLD_COLS}, "_id", ("Feed",), ("SuggestedFriend",), {"accounts": KNOWN, "database_user": "10"})
PROFILES = Store({"snapchatter": [("userId", True), ("p", True)]}, "rowid", (), (), {"accounts": KNOWN})


def expect(table, r, env, path, file):
    if table == "conversation_message":
        return expect_message(r, env, path, file)
    if table == "Message":
        return expect_old(r, env, path, file)
    return (expect_friend if table == "Friend" else expect_snapchatter)(r, path, file)


def oracle(files, store, ddl, variant, remote):
    exp, env = C.expect_header(FAMILY, variant, ddl), store.env(files)
    path, file = (remote, "db") if set(files) == {"db"} else ("", "any")
    recs, notes = [], exp["notes"]
    for t in store.mapped:
        bad = 0
        for r in env.get(t, []):
            e = expect(t, r, env, path, file)
            if isinstance(e, C.Unmapped):
                exp["warnings"].append({"table": t, "rowid": r["rowid"], "contains": e.reason})
                bad += 1
            else:
                recs.append(e)
        if bad:
            notes["unmapped_rows." + t] = str(bad)
        if t in env:
            C.note_columns(COLUMNS[ddl][t], store.mapped[t], t, notes, alias=store.alias)
    exp["records"] = H.finish(recs, notes)
    rest = ["%s=%d" % (t, len(env[t])) for t in store.unmapped if env.get(t)]
    if rest:
        notes["unmapped_tables"] = ",".join(rest)
    with open(os.path.join(SCHEMAS, ddl), encoding="utf-8") as f:
        notes["database_version"] = f.read().split("user_version = ")[-1].rstrip(";\n")
    notes.update(store.notes)
    return exp


def build(work, store, ddl, tables, page_size=4096):
    path = os.path.join(work, "s.db")
    con = C.connect(path, page_size=page_size)
    con.executescript(C.load_ddl(ddl, SCHEMAS)[0])
    COLUMNS[ddl] = {t: C.columns(con, t) for t in store.mapped}
    with C.batch(con):
        for t, rows in tables.items():
            need = {c[1]: 0 for c in con.execute("pragma table_info(%s)" % t) if c[3] and c[4] is None and not c[5]}  # NOT NULL without a default
            for r in rows if C.columns(con, t) else ():
                C.insert(con, t, dict(need, **r))
    return path, con


def whole(variant, store, ddl, remote, rows):
    def make(work):
        path, con = build(work, store, ddl, rows())
        con.close()
        files = {"db": C.read(path)}
        return files, oracle(files, store, ddl, variant, remote)
    return make


def variant_arroyo_ios(work):
    """In the log only: message 60."""
    path, con = build(work, MESSAGES, "arroyo-118.sql", arroyo_rows())
    con.execute("pragma journal_mode = wal")
    con.close()
    r = {k: v for k, v in text_msg(60, PAIR, ANN, "only in the log").items() if k in COLUMNS["arroyo-118.sql"]["conversation_message"]}
    vals = ["x'%s'" % v.hex() if isinstance(v, bytes) else C.lit(v) for v in r.values()]
    C.kill_child(path, ["pragma wal_autocheckpoint = 0", "insert into conversation_message(%s) values (%s)" % (",".join(r), ",".join(vals))])
    files = {"db": C.read(path), "wal": C.read(path + "-wal")}
    return files, oracle(files, MESSAGES, "arroyo-118.sql", "arroyo-ios", ARROYO_I)


def deleted(variant, store, ddl, remote, rows, gone, freed=()):
    """gone: {table: condition} of the rows that are deleted; the pages of the tables in freed go to the freelist."""
    def make(work):
        path, con = build(work, store, ddl, rows(), page_size=1024)
        scen = SCENARIOS[variant] = C.Scenario(tuple(store.mapped), alias={t: store.alias for t in store.mapped})
        for t, where in gone.items():
            scen.write(t, scen.snap(con, t))
            scen.want(t, scen.snap(con, t, where), **({"label": t} if t in freed else {}))
        with C.batch(con):
            for t, where in gone.items():
                con.execute("delete from %s where %s" % (t, where))
        con.close()
        files = {"db": C.read(path)}
        return files, oracle(files, store, ddl, variant, remote)
    return make


def many_messages():
    t = arroyo_rows()
    t["conversation_message"] = t["conversation_message"][:4] + [text_msg(i, PAIR, ANN if i % 2 else OWNER, "gone %d" % i) for i in range(100, 130)]
    return t


def many_old():
    t = old_rows()
    t["Friend"] += [dict(friend(3), _id=i, userId=uid(i), username="user%d" % i, displayName="User %d" % i) for i in range(100, 130)]
    t["Message"] = t["Message"][:3] + [old(i, 1, 1 + i % 2, "text", old_text(b"gone %d" % i)) for i in range(100, 130)]
    return t


def many_profiles():
    t = {"snapchatter": doc_rows()["snapchatter"][:3]}
    for i in range(100, 130):
        NAMES[i] = (uid(i), "user%d" % i, "User %d" % i)
        t["snapchatter"].append(profile(i))
    return t


def other(work):
    path = os.path.join(work, "b.db")
    con = C.connect(path)
    con.executescript("create table conversation_message(_id integer primary key, body text); create table Friend(_id integer primary key); create table snapchatter(p blob);")
    con.close()
    return {"db": C.read(path)}, C.expect_header(FAMILY, "other", "")


def store_of(variant):
    return MESSAGES if variant.startswith("arroyo") else ANDROID if variant.startswith("main") else PROFILES


def recover_expect(variant, files):
    return C.recover_oracle(variant, files, SCENARIOS[variant], store_of(variant).env, lambda t, r, env, file: expect(t, r, env, "", file))


VARIANTS = {
    "arroyo-android": whole("arroyo-android", MESSAGES, "arroyo-131.sql", ARROYO_A, arroyo_rows), "arroyo-ios": variant_arroyo_ios,
    "arroyo-old": whole("arroyo-old", MESSAGES, "arroyo-old.sql", ARROYO_A, arroyo_rows),
    "main-old": whole("main-old", ANDROID, "main-326.sql", MAIN, old_rows),
    "main-new": whole("main-new", ANDROID, "main-506.sql", MAIN, lambda: {"Friend": friend_rows(), "SuggestedFriend": [dict(friendRowId=3, userId=BOB)]}),
    "profiles": whole("profiles", PROFILES, "docobjects.sql", DOC, doc_rows),
    "arroyo-deleted": deleted("arroyo-deleted", MESSAGES, "arroyo-131.sql", ARROYO_A, many_messages, {"conversation_message": "client_message_id >= 100"}, ("conversation_message",)),
    "main-deleted": deleted("main-deleted", ANDROID, "main-326.sql", MAIN, many_old, {"Friend": "_id >= 100", "Message": "_id >= 100"}, ("Friend", "Message")),
    "profiles-deleted": deleted("profiles-deleted", PROFILES, "docobjects.sql", DOC, many_profiles, {"snapchatter": "rowid >= 100"}, ("snapchatter",)),
    "other": other,
}
