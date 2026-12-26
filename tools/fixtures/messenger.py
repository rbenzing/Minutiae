"""Facebook Messenger fixtures: the msys database (both phones) and threads_db2 (older Android), and their oracle (plan 4M3).

    python -B -I tools/fixtures/telephony_gen.py --family messenger --out internal/parsers/messenger/testdata \\
        --pins-go internal/parsers/messenger/pins_test.go --pins-package messenger_test
    python -B -I tools/fixtures/telephony_gen.py --family messenger --recover-oracle --out internal/parsers/messenger/testdata

The schemas are those of four public reference images; every value here is fictional. The oracle reads the stored rows back
from the engine and shares no code with the Go parser.
"""
import json
import os
import urllib.parse

import chat_common as H
import telephony_common as C

FAMILY, APP = "messenger", "facebook"
SCHEMAS = os.path.join(C.HERE, "schemas", "messenger")
OWNER, ANN, BOB, CAT = 100000000000001, 100000000000002, 100000000000003, 100000000000004
MSYS_A = "/data/data/com.facebook.orca/databases/msys_database_%d" % OWNER
MSYS_I = "HomeDomain/Containers/Shared/AppGroup/1A2B0000-0000-4000-8000-000000000001/Library/Application Support/lightspeed-userDatabases/%d.db" % OWNER
OLD = "/data/user/10/com.facebook.orca/databases/threads_db2"
T = 1700000000000  # 2023-11-14T22:13:20Z
NEVER = -(2**63)
KEY = "KEY-MATERIAL-NEVER-IN-A-RECORD.."  # wherever the application stores a key, a token or a signed address
SIGNED = "https://media.invalid/p.jpg?oh=" + KEY
GROUP, LOST, SAFE, LEFT = 2001, 999, 3001, 2002  # LEFT: a group all but one other left


def b2s(v):
    return v.decode() if isinstance(v, bytes) else v


def when(v):
    return C.iso(v, "ms") if v and v > 0 else None


def stamp(raw, r, col, zero=False):
    """A time of a row stands in raw as stored; zero: also one that is not set."""
    if r.get(col) or zero and r.get(col) is not None:
        raw[col] = r[col]
        if r[col] in C.SENTINELS:
            raw[col + "_status"] = "sentinel"


def kept(raw, r, *cols):
    for k in cols:
        if r.get(k) not in (None, 0, -1):
            raw[k] = r[k]


def texts(raw, r, *cols):
    for k in cols:
        H.put(raw, k, b2s(r.get(k)))


# ------------------------------------------------------------------------------------------------ the open conversations

def msg(n, thread, sender, text, **more):
    return dict(dict(thread_key=thread, timestamp_ms=T + 60000 * n, message_id="mid.%d" % n, offline_threading_id="70%d" % n, sender_id=sender, text=text,
                     send_status_v2=2, is_admin_message=0, is_unsent=0, viewed_plugin_key=KEY), **more)


def att(n, thread, typ, **more):
    return dict(dict(thread_key=thread, message_id="mid.%d" % n, attachment_fbid="90%d" % n, attachment_type=typ, playable_url=SIGNED, preview_url=SIGNED, decryption_key=KEY), **more)


def cta(n, thread, typ, native):
    return dict(cta_id=n, attachment_fbid="90%d" % n, attachment_index=0, thread_key=thread, message_id="mid.%d" % n, title="Open", type=typ, native_url=native)


def call(pk, thread, media, state, way, seconds, **more):
    return dict(dict(pk=pk, thread_key=thread, call_type=1, call_encryption_type=0, call_media_type=media, call_state=state, call_direction=way, thread_type=1,
                     call_timestamp_ms=T + 60000 * (30 + pk), call_duration=seconds, has_been_seen=1), **more)


def msys_rows():
    return dict(client_rows(), **{
        "_user_info": [dict(id=1, facebook_user_id=OWNER)],
        "contacts": [
            dict(id=OWNER, name="Olive Owner", username="olive", profile_picture_url=SIGNED, contact_type=1),
            dict(id=ANN, name="Ann \u202eExample", username="ann.ex", profile_picture_url=SIGNED, contact_type=1, phone_number="+15550100", email_address="ann@example.invalid"),
            dict(id=BOB, name="Bob", profile_picture_url=SIGNED, contact_type=2, blocked_by_viewer_status=1, blocked_since_timestamp_ms=T),
        ],
        "threads": [dict(thread_key=ANN, thread_type=1), dict(thread_key=GROUP, thread_type=2, thread_name="Weekend"), dict(thread_key=SAFE, thread_type=15),
                    dict(thread_key=LEFT, thread_type=2)],
        "participants": [dict(thread_key=t, contact_id=c) for t, c in ((ANN, OWNER), (ANN, ANN), (GROUP, OWNER), (GROUP, ANN), (GROUP, BOB), (SAFE, OWNER), (SAFE, BOB), (LEFT, OWNER), (LEFT, ANN))],
        "messages": [
            msg(1, ANN, ANN, "hello from Ann", device_received_timestamp_ms=T + 60500),
            msg(2, ANN, OWNER, "hello Ann", edit_count=1),
            msg(3, ANN, ANN, "You can now message each other", is_admin_message=1),
            msg(4, ANN, ANN, None),
            msg(5, ANN, OWNER, None),
            msg(6, ANN, ANN, None),
            msg(7, ANN, ANN, "Ann shared a live location"),
            msg(8, ANN, OWNER, None, is_unsent=1, unsent_timestamp_ms=T + 500000),
            msg(9, ANN, ANN, None, sticker_id=369),
            msg(10, GROUP, BOB, "hello all", is_forwarded=1),
            msg(11, LOST, ANN, "a lost conversation"),
            msg(12, ANN, OWNER, "an answer", reply_source_id="mid.1", reply_message_text="hello from Ann"),
            msg(13, ANN, ANN, "no time", timestamp_ms=0),
            msg(14, GROUP, CAT, "from a former member", send_status_v2=0),
            msg(15, ANN, OWNER, "another state", send_status_v2=4),
            msg(16, ANN, ANN, None),
            msg(17, ANN, ANN, None),
        ],
        "attachments": [
            att(4, ANN, 2, filename="image-90.jpg", filesize=52000, preview_url_mime_type="image/jpeg", preview_width=1080, preview_height=1920),
            att(5, ANN, 7, default_cta_type="xma_rtc_ended_audio", title_text="Audio call", subtitle_text="2 mins"),
            att(6, ANN, 7, default_cta_type="xma_live_location_sharing", default_cta_id=6, title_text="Pinned location", subtitle_text="1 Example Street"),
            att(7, ANN, 7, title_text="Location sharing ended"),
            att(17, ANN, 4, filename="clip.mp4", playable_url_mime_type="video/mp4", preview_url_mime_type="image/jpeg", playable_duration_ms=7000),
        ],
        "attachment_ctas": [cta(5, ANN, "xma_rtc_ended_audio", None), dict(cta(6, ANN, "other", "1,1"), cta_id=2),
                            cta(6, ANN, "xma_live_location_sharing", "52.5,-13.25")],
        "reactions": [
            dict(thread_key=ANN, message_id="mid.1", actor_id=OWNER, reaction="\U0001f44d", timestamp_ms=T + 60000, reaction_creation_timestamp_ms=T + 70000),
            dict(thread_key=GROUP, message_id="mid.77", actor_id=ANN, reaction="\u2764", timestamp_ms=T + 60000),
        ],
        "reactions_v2": [dict(thread_key=ANN, message_id="mid.1", message_timestamp=T, reaction_fbid=1, count=1, viewer_is_reactor=1)],
        "call_log": [
            call(1, ANN, 1, 1, 1, 65), call(2, ANN, 2, 2, 2, 0), call(3, ANN, 1, 3, 1, None), call(4, SAFE, 2, 5, 2, 12, thread_type=15),
            call(5, GROUP, 1, 1, 2, 30, thread_type=2), call(6, LOST, 9, 9, 9, 5), call(7, LEFT, 1, 2, 2, 0, thread_type=2), call(8, LEFT, 1, 1, 1, 9, thread_type=2),
        ],
        "pending_tasks": [dict(task_id=1, queue_name="q", task_value=KEY)],
    })


NAMES = {}  # the accounts of the contacts rows of the store that is read


def name_people(env):
    NAMES.clear()
    NAMES.update({r["id"]: r for r in env["contacts"]})


def person(account, owner):
    r = NAMES.get(account, {})
    return {"id": str(account), "name": C.clean(r["name"], H.MAX_TEXT).text if r.get("name") else None, "username": b2s(r.get("username")), "local": str(account) == owner}


def owner_of(env):
    return next((str(r["facebook_user_id"]) for r in env["_user_info"] if r["id"] == 1), None)


def altered(raw, who, field):
    """A name whose direction marks were taken out is named in text_flags."""
    if any(C.clean(NAMES[int(p["id"])]["name"], H.MAX_TEXT).flags for p in who if int(p["id"]) in NAMES):
        raw["text_flags"] = sorted(set(raw.get("text_flags", [])) | {field})


def open_thread(env, key, raw):
    owner = owner_of(env)
    row = next((r for r in env["threads"] if r["thread_key"] == key), None)
    ids = [r["contact_id"] for r in env["participants"] if r["thread_key"] == key]
    t = dict(id=str(key), title=None, group=None, people=[person(i, owner) for i in ids if str(i) != owner], known=owner in map(str, ids) and len(ids) > 1)
    if row is None:
        raw["thread_state"] = "no-thread-row"
    else:
        raw["thread_type"], t["title"] = row["thread_type"], b2s(row["thread_name"])
        if row["thread_type"] in (1, 15):
            t["group"] = False
    H.put(raw, "owner", owner)
    return t, owner


def strangers(t, sender):
    """The present members are not all there were when one of them wrote who is none."""
    if sender and not sender["local"] and sender["id"] not in [p["id"] for p in t["people"]]:
        t["known"] = False


def way_status(raw, r, col, sender, owner):
    H.put(raw, col, r[col])
    if r[col] == 2 and sender:
        return {"in": "received", "out": "sent"}.get(H.direction(sender, owner))
    return None


def file_of(ref, name, mime, size):
    d = {}
    for k, v in (("source_ref", ref), ("name", name), ("mime", mime), ("size", size)):
        H.put(d, k, b2s(v))
    return d


def place(kind, lat, lon, address):
    d = {"kind": kind, "latitude": lat, "longitude": lon}
    H.put(d, "address", b2s(address))
    return d


def expect_message(r, env, path, file):
    raw, times = {"source_table": "messages"}, {}
    t, owner = open_thread(env, r["thread_key"], raw)
    sender = person(r["sender_id"], owner)
    stamp(raw, r, "timestamp_ms", True)
    for col, kind in (("device_received_timestamp_ms", "received"), ("unsent_timestamp_ms", "unsent")):
        stamp(raw, r, col)
        if r.get(col):
            times[kind] = when(r[col])
    kept(raw, r, "sticker_id", "is_admin_message", "is_unsent", "edit_count", "is_forwarded")
    texts(raw, r, "offline_threading_id", "reply_message_text")
    more = {"target_guid": b2s(r["reply_source_id"]), "status": way_status(raw, r, "send_status_v2", sender, owner)}
    files, places, cards, is_call, other = [], [], [], False, False
    for a in [a for a in env["attachments"] if a["message_id"] == r["message_id"]]:
        d = {"type": a["attachment_type"]}
        texts(d, a, "default_cta_type", "title_text", "subtitle_text", "description_text")
        kept(d, a, "preview_width", "preview_height", "playable_duration_ms")
        cards.append(d)
        link = d.get("default_cta_type", "")
        if d["type"] != 7:
            files.append(file_of(a["attachment_fbid"], a["filename"], a["playable_url_mime_type"] or (a["preview_url_mime_type"] if d["type"] == 2 else None), a["filesize"]))
        elif "rtc" in link:
            is_call = True
        elif "location" in link:
            c = next(c for c in env["attachment_ctas"] if c["cta_id"] == a["default_cta_id"])
            lat, lon = b2s(c["native_url"]).split(",")
            places.append(place("unknown", float(lat), float(lon), a["subtitle_text"]))
        else:
            other = True
    kind = "system" if is_call else "media" if files or places or r["sticker_id"] else "text" if r["text"] else "unknown"
    rec = H.base("messages", r["rowid"], file, path, "message", when(r["timestamp_ms"]), times)
    if is_call:
        raw["item_type"] = "call"
    if r["is_unsent"]:
        kind, rec["deleted"], more["deleted"] = "unknown", True, {"source": "messages.is_unsent"}
    elif r["is_admin_message"]:
        kind = "system"
    elif kind == "unknown":
        other = True
    return finish(rec, raw, t, owner, sender, kind, b2s(r["message_id"]), r["text"], files, places, cards, other, more)


def finish(rec, raw, t, owner, sender, kind, guid, text, files, places, cards, other, more):
    H.put(raw, "attachment_details", cards)
    if files:
        raw["media_state"] = "on-server"
    if other:
        raw["content_state"] = "not-read"
    more.update(attachments=files, locations=places)
    strangers(t, sender)
    return message(rec, kind, guid, sender, owner, t, text, raw, **more)


def message(rec, kind, guid, sender, owner, t, text, raw, **more):
    altered(raw, [sender] if sender else [], "from")
    altered(raw, t["people"], "thread")
    return H.message(APP, rec, kind, guid, sender, owner, t, text, raw, **more)


def expect_reaction(r, env, path, file):
    raw, times = {"source_table": "reactions"}, {}
    t, owner = open_thread(env, r["thread_key"], raw)
    sender = person(r["actor_id"], owner)
    stamp(raw, r, "reaction_creation_timestamp_ms", True)
    stamp(raw, r, "timestamp_ms")
    if r["timestamp_ms"]:
        times["message_sent"] = when(r["timestamp_ms"])
    rec = H.base("reactions", r["rowid"], file, path, "message", when(r["reaction_creation_timestamp_ms"]), times)
    return message(rec, "reaction", None, sender, owner, t, r["reaction"], raw, target_guid=b2s(r["message_id"]))


def expect_contact(r, env, path, file):
    raw, times = {"source_table": "contacts", "owner": owner_of(env)}, {}
    texts(raw, r, "email_address")
    H.put(raw, "email", raw.pop("email_address", None))
    kept(raw, r, "contact_type", "blocked_by_viewer_status")
    stamp(raw, r, "blocked_since_timestamp_ms")
    if r["blocked_since_timestamp_ms"]:
        times["blocked"] = when(r["blocked_since_timestamp_ms"])
    p = person(r["id"], raw["owner"])
    altered(raw, [p], "contact")
    rec = H.contact(APP, H.base("contacts", r["rowid"], file, path, "contact", None, times), p, raw)
    if r["phone_number"]:
        phone = b2s(r["phone_number"])
        rec["payload"]["phones"], rec["body"] = [{"value": phone}], rec["body"] + "\n" + phone
    return rec


def expect_call(r, env, path, file):
    raw = {"source_table": "call_log"}
    t, owner = open_thread(env, r["thread_key"], raw)
    for k in ("call_type", "call_encryption_type", "has_been_seen", "call_media_type", "call_duration", "call_direction", "call_state"):
        H.put(raw, k, r[k])
    stamp(raw, r, "call_timestamp_ms", True)
    seconds = r["call_duration"] or None
    if seconds:
        raw["time_of"] = "end"
    out, state = r["call_direction"] == 1, r["call_state"]
    t["known"] = t["known"] and t["group"] is False  # a group does not say who called
    sender = {"id": owner, "local": True} if out else t["people"][0] if r["call_direction"] == 2 and t["known"] and len(t["people"]) == 1 else None
    outcome = "answered" if state in (1, 5) and seconds else "missed" if state == 2 and r["call_direction"] == 2 else "unknown"
    altered(raw, [sender] if sender and not out else [], "from")
    altered(raw, t["people"], "thread")
    rec = H.base("call_log", r["rowid"], file, path, "call", when(r["call_timestamp_ms"]))
    return H.call(APP, rec, None, "call", {1: "voice", 2: "video"}.get(r["call_media_type"], "unknown"), outcome, sender, owner, t, raw, duration=seconds)


# ------------------------------------------------------------------------------------------------ the encrypted conversations

def enc(pk, thread, sender, text, typ=0, **more):
    return dict(dict(pk=pk, thread_pk=thread, sort_order=pk, authoritative_ts_ms=T + 60000 * (50 + pk), display_ts_ms=T + 60000 * (50 + pk), sender_contact_pk=sender, text=text,
                     persistent_id="3EB0%012d" % pk, message_content_type=typ, send_status=2, streaming_token=KEY), **more)


def eatt(pk, message, typ, **more):
    return dict(dict(pk=pk, message_pk=message, attachment_type=typ, preview_mime_type="image/jpeg", persistent_id="att-%d" % pk, preview_content_token=KEY, content_token=KEY,
                     media_transport_key=KEY, local_plaintext_hash=KEY), **more)


def xma(pk, attachment, target, **more):
    return dict(dict(pk=pk, attachment_pk=attachment, xma_layout_type=0, target_type=target, content_attribution_icon=0, gating_type=0), **more)


def client_rows():
    react = [
        dict(thread_pk=1, message_pk=2, reactor_contact_pk=2, reaction="\U0001f600", authoritative_ts_ms=T + 9000000, display_ts_ms=T + 9000000, has_pending_optimistic_reaction=0),
        dict(thread_pk=1, message_pk=88, reactor_contact_pk=1, reaction="\u2764", display_ts_ms=T + 9100000, has_pending_optimistic_reaction=0),
        dict(thread_pk=9, message_pk=89, reactor_contact_pk=2, authoritative_reaction="\u2764", display_ts_ms=T + 9200000, has_pending_optimistic_reaction=1),
    ]
    return {
        "fb_transport_contacts": [dict(pk=i, client_contact_pk=i, server_contact_id=u) for i, u in ((1, OWNER), (2, ANN), (3, CAT))],
        "client_threads": [dict(pk=1, persistent_id="t-ann", default_thread_name="Ann Example", is_group_thread=0, transport_key=KEY),
                           dict(pk=2, persistent_id="t-group", thread_name="Secret club", default_thread_name="Ann, Cat", is_group_thread=1, transport_key=KEY)],
        "client_participants": [dict(pk=10 * t + c, thread_pk=t, contact_pk=c) for t, c in ((1, 1), (1, 2), (2, 1), (2, 2), (2, 3))],
        "client_messages": [
            enc(1, 1, 1, None, 4, authoritative_ts_ms=NEVER, display_ts_ms=NEVER, send_status=0),
            enc(2, 1, 1, "hello, in private"),
            enc(3, 1, 2, "hello back", reply_message_pk=2, reply_message_text="hello, in private"),
            enc(4, 1, 2, "Ann changed the theme", 1),
            enc(5, 1, 2, None, 2),
            enc(6, 1, 1, None, 3),
            enc(7, 1, 2, None, 3),
            enc(8, 1, 2, None, 3),
            enc(9, 1, 2, "Ann unsent a message", 5),
            enc(10, 1, 2, "still here", is_tombstoned=1),
            enc(11, 2, 3, "in the club", 0, is_edited=1, edit_count=2, message_expire_authoritative_ts_ms=T + 99000000),
            enc(12, 9, 9, "nobody knows where"),
            enc(13, 1, 2, "only a shown time", authoritative_ts_ms=None),
            enc(14, 1, 2, "a new kind", 77),
            enc(15, 1, 2, "an answer to what is gone", reply_message_pk=88),
            enc(16, 1, 2, "a caption without its picture", 2, is_reply_only=1),
        ],
        "client_attachments": [eatt(1, 5, 2, filename="photo.jpg", mime_type="image/jpeg", filesize=4096, width=800, height=600), eatt(2, 6, 7), eatt(3, 7, 7), eatt(4, 8, 7)],
        "client_xmas": [
            xma(1, 2, 4000, title_text="Audio call", subtitle_text="1 min"),
            xma(2, 3, 3003, title_text="Location", subtitle_text="2 Example Street", default_cta="messenger://location_share?lat=-1.5&long=36.25&id=1"),
            xma(3, 4, 9999, title_text="Something new", default_cta=SIGNED),
        ],
        "client_reactions": react, "client_reactions_v2": react,
    }


def account_of(env, pk):
    return next((r["server_contact_id"] for r in env["fb_transport_contacts"] if r["client_contact_pk"] == pk), None)


def safe_thread(env, pk, raw):
    owner = owner_of(env)
    H.put(raw, "owner", owner)
    if pk is None:
        return dict(people=[], known=False), owner
    raw["thread_pk"] = pk
    row = next((r for r in env["client_threads"] if r["pk"] == pk), None)
    ids = [account_of(env, r["contact_pk"]) for r in env["client_participants"] if r["thread_pk"] == pk]
    t = dict(id=None, title=None, group=None, people=[person(i, owner) for i in ids if str(i) != owner], known=owner in map(str, ids) and len(ids) > 1)
    raw["encrypted"] = True
    if row is None:
        raw["thread_state"] = "no-thread-row"
    else:
        t.update(id=b2s(row["persistent_id"]), title=b2s(row["thread_name"] or row["default_thread_name"]), group=row["is_group_thread"] != 0)
    return t, owner


def sent_at(raw, r):
    stamp(raw, r, "authoritative_ts_ms", True)
    stamp(raw, r, "display_ts_ms", True)
    if r["authoritative_ts_ms"] is None and when(r["display_ts_ms"]):
        raw["time_from"] = "display_ts_ms"
        return when(r["display_ts_ms"])
    return when(r["authoritative_ts_ms"])


def safe_person(env, raw, r, col, owner):
    account = account_of(env, r[col])
    if account is None:
        raw["sender_state"], raw[col] = "no-account-row", r[col]
        return None
    return person(account, owner)


def expect_client(r, env, path, file):
    raw, times, typ = {"source_table": "client_messages", "message_content_type": r["message_content_type"]}, {}, r["message_content_type"]
    t, owner = safe_thread(env, r["thread_pk"], raw)
    sender = safe_person(env, raw, r, "sender_contact_pk", owner)
    at = sent_at(raw, r)
    stamp(raw, r, "message_expire_authoritative_ts_ms")
    if r["message_expire_authoritative_ts_ms"]:
        times["expires"] = when(r["message_expire_authoritative_ts_ms"])
    kept(raw, r, "message_content_subtype", "is_hidden", "is_tombstoned", "is_edited", "edit_count", "is_forwarded", "is_reply_only")
    texts(raw, r, "reply_message_text")
    more, text = {"status": way_status(raw, r, "send_status", sender, owner)}, r["text"]
    if r["reply_message_pk"] is not None:
        raw["reply_message_pk"] = r["reply_message_pk"]
        more["target_guid"] = target_of(env, r["reply_message_pk"], raw)[0]
    files, places, cards, is_call, other = [], [], [], False, False
    for a in [a for a in env["client_attachments"] if a["message_pk"] == r["pk"]]:
        d = {"type": a["attachment_type"]}
        cards.append(d)
        if d["type"] != 7:
            kept(d, a, "width", "height", "playable_duration_ms")
            files.append(file_of(a["persistent_id"], a["filename"], a["mime_type"], a["filesize"]))
            continue
        x = next(x for x in env["client_xmas"] if x["attachment_pk"] == a["pk"])
        d["target_type"] = x["target_type"]
        texts(d, x, "title_text", "subtitle_text")
        if x["target_type"] == 3003:
            q = urllib.parse.parse_qs(urllib.parse.urlsplit(b2s(x["default_cta"])).query)
            places.append(place("shared", float(q["lat"][0]), float(q["long"][0]), x["subtitle_text"]))
        elif x["target_type"] in (4000, 4001):
            is_call = True
        else:
            other = True
    rec = H.base("client_messages", r["rowid"], file, path, "message", at, times)
    kind = "system" if is_call else "media" if files or places else "text" if text else "unknown"
    if typ == 5:
        kind, rec["deleted"], more["deleted"], text = "unknown", True, {"source": "client_messages.message_content_type"}, None
        raw["app_text"] = b2s(r["text"])
    elif r["is_tombstoned"]:
        kind, rec["deleted"], more["deleted"] = "unknown", True, {"source": "client_messages.is_tombstoned"}
    elif typ in (1, 4):
        kind = "system"
        if typ == 4:
            raw["item_type"] = "conversation-start"
    else:
        other = other or typ not in (0, 2, 3) or kind == "unknown" or typ in (2, 3) and not (files or places or is_call)
        if is_call:
            raw["item_type"] = "call"
    return finish(rec, raw, t, owner, sender, kind, b2s(r["persistent_id"]), text, files, places, cards, other, more)


def target_of(env, pk, raw):
    row = next((r for r in env["client_messages"] if r["pk"] == pk), None)
    if row is None:
        raw["target_state"] = "no-message-row"
        return None, None
    return b2s(row["persistent_id"]), row["thread_pk"]


def expect_client_reaction(table, r, env, path, file):
    raw = {"source_table": table, "message_pk": r["message_pk"]}
    target, thread = target_of(env, r["message_pk"], raw)
    t, owner = safe_thread(env, r.get("thread_pk", thread), raw)
    sender = safe_person(env, raw, r, "reactor_contact_pk", owner)
    kept(raw, r, "has_pending_optimistic_reaction")
    if r["authoritative_reaction"] != r["reaction"]:
        texts(raw, r, "authoritative_reaction")
    if not r["reaction"]:
        raw["content_state"] = "not-read"
    rec = H.base(table, r["rowid"], file, path, "message", sent_at(raw, r))
    return message(rec, "reaction", None, sender, owner, t, r["reaction"], raw, target_guid=target)


# ------------------------------------------------------------------------------------------------ threads_db2

PAIR, CLUB, GONE = "ONE_TO_ONE:%d:%d" % (ANN, OWNER), "GROUP:4001", "ONE_TO_ONE:%d:%d" % (CAT, OWNER)
OLD_NAMES = {OWNER: ("Olive Owner", "olive"), ANN: ("Ann Example", "ann.ex"), BOB: ("Bob", None)}


def by(account, name):
    return json.dumps({"user_key": "FACEBOOK:%d" % account, "name": name, "email": None})


def om(i, thread, sender, text, typ=0, **more):
    who = by(sender, OLD_NAMES.get(sender, ("Cat",))[0]) if sender else None
    return dict(dict(_id=i, msg_id="m_%d" % i, thread_key=thread, text=text, sender=who, timestamp_ms=T + 60000 * i, timestamp_sent_ms=0, msg_type=typ, attachments=None, shares=None,
                     offline_threading_id="80%d" % i, send_error="NONE", pending_send_media_attachment=KEY), **more)


def event(video, seconds):
    return json.dumps({"event": "one_on_one_call_ended", "caller_id": str(ANN), "callee_id": str(ANN), "video": video, "call_duration": seconds})


MAPS = "https://maps.invalid/?q=" + urllib.parse.quote("52.25,-7.5") + "&key=" + KEY


def link(to):
    return "https://l.invalid/l.php?u=" + urllib.parse.quote(to, safe="") + "&h=" + KEY


def old_rows():
    return {
        "messages": [
            om(1, PAIR, None, None, -1, timestamp_ms=T),
            om(2, PAIR, ANN, "hello from Ann", timestamp_sent_ms=T + 119000),
            om(3, PAIR, OWNER, "hello Ann"),
            om(4, PAIR, ANN, "You can now call each other", 8),
            om(5, PAIR, ANN, "Ann called you.", 9, generic_admin_message_extensible_data=event(False, 42)),
            om(6, PAIR, OWNER, "You missed a video chat.", 9, generic_admin_message_extensible_data=event(True, 0)),
            om(7, PAIR, ANN, "The theme was changed", 9, generic_admin_message_extensible_data=json.dumps({"event": "change_theme", "x": KEY})),
            om(8, PAIR, ANN, None, attachments=json.dumps([{"id": "att_1", "fbid": "901", "mime_type": "image/jpeg", "filename": "image-1", "file_size": 2048, "image_data_width": 640,
                                                           "image_data_height": 480, "urls": SIGNED}])),
            om(9, PAIR, ANN, None, shares=json.dumps([{"name": "Example Town", "description": "Sharing for 60 minutes.", "href": link(MAPS)}])),
            om(10, PAIR, OWNER, "see this", shares=json.dumps([{"name": "A page", "description": "about it", "href": "https://l.invalid/l.php?u=https%3A%2F%2Fexample.invalid&h=" + KEY}])),
            om(11, CLUB, BOB, "in the group"),
            om(12, GONE, CAT, "a lost conversation", message_replied_to_id="m_2"),
            om(13, PAIR, OWNER, None, sticker_id="369"),
            om(14, PAIR, ANN, "taken back", unsent_timestamp_ms=T + 9000000),
            om(15, PAIR, ANN, "damaged lists", attachments="[{", shares='{"name":"x"}'),
            om(16, PAIR, ANN, "a new kind", 1234),
            om(17, PAIR, ANN, "where?", coordinates="{}"),
            om(18, PAIR, None, "nobody wrote this"),
            om(19, PAIR, ANN, "look", shares=json.dumps([{"name": "Search", "href": link("https://www.invalid/search?q=cats%2Cdogs")}])),
            om(20, PAIR, ANN, "here", shares=json.dumps([{"name": "Map", "href": link("https://maps.invalid/?q=1%20Example%20Street%2C%20Town")}])),
        ],
        "threads": [dict(_id=1, thread_key=PAIR), dict(_id=2, thread_key=CLUB, name="Weekend")],
        "thread_participants": [dict(_id=i, thread_key=t, user_key=u, type=k) for i, (t, u, k) in enumerate((
            (PAIR, "FACEBOOK:%d" % OWNER, "PARTICIPANT"), (PAIR, "FACEBOOK:%d" % ANN, "PARTICIPANT"), (CLUB, "FACEBOOK:%d" % OWNER, "PARTICIPANT"),
            (CLUB, "FACEBOOK:%d" % ANN, "PARTICIPANT"), (CLUB, "FACEBOOK:%d" % BOB, "PARTICIPANT"), (CLUB, "FACEBOOK:%d" % CAT, "REQUEST")), 1)],
        "thread_users": [dict(_id=i, user_key="FACEBOOK:%d" % u, name=n, first_name=n.split(" ")[0], username=un, is_friend=int(u == ANN), profile_pic_square=SIGNED)
                         for i, (u, (n, un)) in enumerate(OLD_NAMES.items(), 1)] + [dict(_id=9, user_key="PHONE_CONTACT:7", name="Somebody", first_name="Somebody")],
        "message_reactions": [dict(_id=1, msg_id="m_2", user_key="FACEBOOK:%d" % OWNER, reaction="\u2764")],
    }


def account(key):
    kind, _, n = b2s(key or b"").partition(":")
    return n if kind == "FACEBOOK" else None


def old_person(env, ident, owner):
    r = next((r for r in env["thread_users"] if account(r["user_key"]) == ident), {})
    return {"id": ident, "name": b2s(r.get("name")), "username": b2s(r.get("username")), "local": ident == owner}


def loads(raw, r, col, want):
    """The value of a JSON cell; its state is stated when it is not what the parser reads."""
    if r[col] is None:
        return want()
    try:
        v = json.loads(r[col])
    except ValueError:
        raw[col + "_state"] = "unreadable"
        return want()
    if not isinstance(v, want):
        raw[col + "_state"] = "not-read"
        return want()
    return v


def expect_old(r, env, path, file):
    raw, times, key = {"source_table": "messages", "msg_type": r["msg_type"]}, {}, b2s(r["thread_key"])
    owner = key.split(":")[2] if key.startswith("ONE_TO_ONE") else None
    row = next((t for t in env["threads"] if t["thread_key"] == r["thread_key"]), None)
    ids = [account(p["user_key"]) for p in env["thread_participants"] if p["thread_key"] == r["thread_key"] and p["type"] == b"PARTICIPANT"]
    t = dict(id=key, title=row and b2s(row["name"]), group=False if owner else None, people=[old_person(env, i, owner) for i in ids if i != owner], known=owner in ids and len(ids) > 1)
    if row is None:
        raw["thread_state"] = "no-thread-row"
    H.put(raw, "owner", owner)
    stamp(raw, r, "timestamp_ms", True)
    for col, kind in (("timestamp_sent_ms", "sent"), ("unsent_timestamp_ms", "unsent")):
        stamp(raw, r, col)
        if r[col]:
            times[kind] = when(r[col])
    texts(raw, r, "offline_threading_id", "sticker_id", "send_error")
    sender = None
    if r["sender"] is not None:
        s = json.loads(r["sender"])
        sender = {"id": account(s["user_key"].encode()), "name": s["name"]}
        sender["local"] = sender["id"] == owner
        if owner:
            strangers(t, sender)
        else:
            t["known"] = False
    text, typ, more = r["text"], r["msg_type"], {"target_guid": b2s(r["message_replied_to_id"])}
    if typ == 9:
        e = json.loads(r["generic_admin_message_extensible_data"])
        if e["event"] == "one_on_one_call_ended":
            raw.update(event_caller_id=e["caller_id"], event_callee_id=e["callee_id"], text=b2s(text))
            raw["call_duration"], seconds = e["call_duration"], e["call_duration"] or None
            if seconds:
                raw["time_of"] = "end"
            rec = H.base("messages", r["rowid"], file, path, "call", when(r["timestamp_ms"]), times)
            return H.call(APP, rec, b2s(r["msg_id"]), "call", "video" if e["video"] else "voice", "answered" if seconds else "unknown", sender, owner, t, raw,
                          duration=seconds)
        raw["app_event"] = e["event"]
    files, places, cards, other = [], [], [], False
    for a in loads(raw, r, "attachments", list):
        files.append(file_of(a["id"], a["filename"], a["mime_type"], a["file_size"]))
        cards.append({k: a[k] for k in ("image_data_width", "image_data_height")})
    for s in loads(raw, r, "shares", list):
        cards.append({k: s[k] for k in ("name", "caption", "description") if k in s})
        inner = urllib.parse.parse_qs(urllib.parse.urlsplit(s["href"]).query)["u"][0]
        at = urllib.parse.parse_qs(urllib.parse.urlsplit(inner).query).get("q")
        if at and "//maps." in inner and at[0].replace(",", "").replace(".", "").replace("-", "").isdigit():
            places.append(place("unknown", *map(float, at[0].split(",")), None))
        else:
            other = True
    if r["coordinates"]:
        raw["coordinates_state"] = "not-read"
    kind = "media" if files or places or r["sticker_id"] else "text" if text else "unknown"
    rec = H.base("messages", r["rowid"], file, path, "message", when(r["timestamp_ms"]), times)
    if r["unsent_timestamp_ms"]:
        kind, rec["deleted"], more["deleted"] = "unknown", True, {"source": "messages.unsent_timestamp_ms"}
    elif typ != 0 and typ != 1234:
        kind = "system"
        if typ == -1:
            raw["item_type"] = "conversation-start"
    else:
        other = other or typ != 0 or kind == "unknown"
    if sender and H.direction(sender, owner) == "in":
        more["status"] = "received"
    H.put(raw, "attachment_details", cards)
    if files:
        raw["media_state"] = "on-server"
    if other:
        raw["content_state"] = "not-read"
    more.update(attachments=files, locations=places)
    return H.message(APP, rec, kind, b2s(r["msg_id"]), sender, owner, t, text, raw, **more)


def expect_user(r, path, file):
    raw = {"source_table": "thread_users"}
    texts(raw, r, "first_name", "last_name")
    kept(raw, r, "is_friend", "is_blocked_by_viewer", "is_message_blocked_by_viewer")
    ident = account(r["user_key"])
    if not ident:
        return C.Unmapped("the account has no usable id")
    return H.contact(APP, H.base("thread_users", r["rowid"], file, path, "contact", None), {"id": ident, "name": b2s(r["name"]), "username": b2s(r["username"])}, raw)


# ------------------------------------------------------------------------------------------------ stores

def ordered(spec):
    """'a b* c': a and c are required, in this order."""
    return [(c.rstrip("*"), not c.endswith("*")) for c in spec.split()]


REACT = ordered("message_pk reactor_contact_pk reaction authoritative_ts_ms* display_ts_ms* thread_pk* authoritative_reaction* has_pending_optimistic_reaction*")
NEW = H.Store({
    "messages": ordered("thread_key timestamp_ms message_id text sender_id offline_threading_id* sticker_id* is_admin_message* is_unsent* unsent_timestamp_ms* send_status_v2* "
                        "reply_source_id* reply_message_text* edit_count* is_forwarded* device_received_timestamp_ms*"),
    "reactions": ordered("thread_key message_id actor_id reaction timestamp_ms* reaction_creation_timestamp_ms*"),
    "contacts": ordered("id name username* phone_number* email_address* contact_type* blocked_by_viewer_status* blocked_since_timestamp_ms*"),
    "call_log": ordered("thread_key call_media_type call_state call_direction call_timestamp_ms call_duration call_type* call_encryption_type* has_been_seen*"),
    "client_messages": ordered("thread_pk authoritative_ts_ms display_ts_ms text sender_contact_pk persistent_id message_content_type message_content_subtype* send_status* "
                               "reply_message_pk* reply_message_text* is_hidden* is_tombstoned* is_edited* edit_count* is_forwarded* is_reply_only* message_expire_authoritative_ts_ms*"),
    "client_reactions": REACT, "client_reactions_v2": REACT,
}, {"messages": "rowid", "reactions": "rowid", "contacts": "id", "call_log": "pk", "client_messages": "pk", "client_reactions": "rowid", "client_reactions_v2": "rowid"},
    ("_user_info", "threads", "participants", "attachments", "attachment_ctas", "client_threads", "client_participants", "fb_transport_contacts", "client_attachments", "client_xmas"),
    ("pending_tasks", "reactions_v2"), {"calls": "the time of a call with a duration is its end"})
OLDER = H.Store({
    "messages": ordered("msg_id thread_key text sender timestamp_ms timestamp_sent_ms* attachments* shares* sticker_id* msg_type* coordinates* offline_threading_id* send_error* "
                        "generic_admin_message_extensible_data* unsent_timestamp_ms* message_replied_to_id*"),
    "thread_users": ordered("user_key name username* first_name* last_name* is_friend* is_blocked_by_viewer* is_message_blocked_by_viewer*"),
}, "_id", ("threads", "thread_participants"), ("message_reactions",), {"calls": "the time of a call with a duration is its end", "database_user": "10"})


def expect(table, r, env, path, file):
    if table == "thread_users":
        return expect_user(r, path, file)
    if "thread_users" in env:
        return expect_old(r, env, path, file)
    name_people(env)
    if table.startswith("client_reactions"):
        return expect_client_reaction(table, r, env, path, file)
    return {"messages": expect_message, "reactions": expect_reaction, "contacts": expect_contact, "call_log": expect_call, "client_messages": expect_client}[table](r, env, path, file)


KIT = H.Kit(FAMILY, SCHEMAS, expect)
SCENARIOS, whole, deleted = KIT.scenarios, KIT.whole, KIT.deleted


def many():
    t = msys_rows()
    t["messages"] = t["messages"][:3] + [msg(i, ANN, ANN if i % 2 else OWNER, "gone %d" % i) for i in range(100, 130)]
    t["client_messages"] = t["client_messages"][:3] + [enc(i, 1, 1 + i % 2, "gone %d" % i) for i in range(100, 130)]
    t["call_log"] += [call(i, ANN, 1, 1, 1 + i % 2, i) for i in range(100, 130)]
    return t


def many_old():
    t = old_rows()
    t["messages"] = t["messages"][:3] + [om(i, PAIR, ANN if i % 2 else OWNER, "gone %d" % i) for i in range(100, 130)]
    t["thread_users"] += [dict(_id=i, user_key="FACEBOOK:%d" % (ANN + i), name="User %d" % i) for i in range(100, 130)]
    return t


other = KIT.other("create table messages(_id integer primary key, body text); create table contacts(id integer primary key); create table thread_users(_id integer primary key);")


def store_of(variant):
    return OLDER if variant.startswith("threads") else NEW


def recover_expect(variant, files):
    return KIT.recover_expect(variant, files, store_of(variant))


VARIANTS = {
    "msys-android": KIT.logged("msys-android", NEW, "msys-17.sql", MSYS_A, msys_rows, "messages", msg(60, ANN, ANN, "only in the log")),
    "msys-ios": whole("msys-ios", NEW, "msys-17.sql", MSYS_I, msys_rows),
    "msys-ios15": whole("msys-ios15", NEW, "msys-15.sql", MSYS_I, msys_rows),
    "threads": whole("threads", OLDER, "threads-200.sql", OLD, old_rows),
    "msys-deleted": deleted("msys-deleted", NEW, "msys-17.sql", MSYS_A, many,
                            {"messages": "timestamp_ms >= %d" % (T + 6000000), "client_messages": "pk >= 100", "call_log": "pk >= 100"}, ("messages", "client_messages", "call_log")),
    "threads-deleted": deleted("threads-deleted", OLDER, "threads-200.sql", OLD, many_old, {"messages": "_id >= 100", "thread_users": "_id >= 100"}, ("messages", "thread_users")),
    "other": other,
}
