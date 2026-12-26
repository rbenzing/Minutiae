"""Instagram fixtures: direct.db (Android) and DirectSQLiteDatabase/<account>.db (iOS), and their oracle (plan 4M1).

    python -B -I tools/fixtures/telephony_gen.py --family instagram --out internal/parsers/instagram/testdata \\
        --pins-go internal/parsers/instagram/pins_test.go --pins-package instagram_test
    python -B -I tools/fixtures/telephony_gen.py --family instagram --recover-oracle --out internal/parsers/instagram/testdata

The schemas and the keys of the JSON texts and archives are those of four public reference images; every value here is
fictional. The oracle reads the stored values back from the engine and shares no code with the Go parser.
"""
import json
import os

import chat_common as H
import telephony_common as C
from signal_ios import Arr, Inline, Obj, archive, unarchive

FAMILY = "instagram"
CLAIMED = ("messages", "threads")
SCENARIOS = {}
SCHEMAS = os.path.join(C.HERE, "schemas", "instagram")
ANDROID = "/data/data/com.instagram.android/databases/direct.db"
ANDROID10 = "/data/user/10/com.instagram.android/databases/direct.db"
IOS = "HomeDomain/Containers/Data/Application/1A2B0000-0000-4000-8000-000000000001/Library/Application Support/DirectSQLiteDatabase/1001.db"
OWNER, ANN, BOB, CAT, OTHER = "1001", "2002", "3003", "4004", "9009"
T = 1700000000000000  # 2023-11-14T22:13:20Z in microseconds
COCOA = 978307200
NAMES = {OWNER: ("Olive Owner", "olive"), ANN: ("Ann Example", "ann.ex"), BOB: ("", "bob"), CAT: ("Cat \u202eExample", "cat"), OTHER: ("Second Account", "second")}


def iso(us):
    return C.iso(us // 1000, "ms") if us % 1000 == 0 else C.iso(us // 1000000, "s")[:-1] + (".%06d" % (us % 1000000)).rstrip("0") + "Z"


# ------------------------------------------------------------------------------------------------ Android rows
def user(i, **kw):
    n, u = NAMES[i]
    return dict({"username": u, "full_name": n, "id": i}, **kw)


def amsg(i, sender, typ="text", text=None, thread="501", owner=OWNER, at=None, js=None, **kw):
    at = T + i * 1000000 + 123456 if at is None else at
    j = {"status": "UPLOADED", "item_type": typ, "item_id": "88%04d" % i, "client_context": "77%04d" % i, "timestamp": str(at), "timestamp_in_micro": at,
         "user_id": sender, "hide_in_thread": False}
    if text is not None:
        j["text"] = text
    j.update(kw)
    return dict(_id=i, user_id=owner, server_item_id="88%04d" % i, client_item_id="77%04d" % i, thread_id=thread, recipient_ids=ANN, timestamp=at, message_type=typ,
                text=text, message=json.dumps(j, ensure_ascii=False).encode() if js is None else js)


def acall(action, ident, join, end=None, **kw):
    return dict(video_call_event=dict({"action": "video_call_" + action, "vc_id": ident, "description": "Video chat " + action, "did_join": join}, **(dict(call_end_time=end) if end is not None else {}), **kw))


def athread(i, tid, people, owner=OWNER, js=None, **kw):
    j = dict({"thread_id": tid, "recipients": [user(p) for p in people], "left_users": [], "thread_title": "", "canonical": len(people) == 1, "inviter": user(owner)}, **kw)
    return dict(_id=i, user_id=owner, thread_id=tid, recipient_ids=",".join(people), last_activity_time=T, is_permitted=1,
                thread_info=json.dumps(j, ensure_ascii=False).encode() if js is None else js)


def android_rows(new):
    pic = {"id": "555", "media_type": 1, "original_width": 800, "original_height": 600, "image_versions2": {"candidates": [
        {"url": "https://media.example/small.jpg", "width": 80, "height": 60}, {"url": "https://media.example/large.jpg", "width": 800, "height": 600}]}}
    ms = [amsg(1, OWNER, text="Hello Ann"), amsg(2, ANN, text="Hi \U0001F600"),
          amsg(3, ANN, "video_call_event", **acall("started", "c1", False)), amsg(4, ANN, "video_call_event", **acall("ended", "c1", True, T // 1000000 + 90)),
          amsg(5, OWNER, "video_call_event", **acall("started", "c2", False, thread_has_audio_only_call=True)), amsg(6, OWNER, "video_call_event", **acall("ended", "c2", True, 0)),
          amsg(7, ANN, "video_call_event", **acall("ended", "c3", False)),  # its start is not in the cache
          amsg(8, ANN, "video_call_event", **acall("paused", "c4", False)),  # an event nobody has seen
          amsg(9, ANN, "media", media=pic), amsg(10, ANN, "reel_share", reel_share={"text": "x"}),
          amsg(11, ANN, js=b"{\"text\": "), amsg(12, ANN, text="no conversation row", thread="999"),
          amsg(13, BOB, text="in the group", thread="502"), amsg(14, OWNER, text="to the group", thread="502"),
          amsg(15, OWNER, text="from the other account", owner=OTHER), amsg(16, ANN, text="seconds, not microseconds", at=T // 1000000)]
    film = {"id": "556", "media_type": 2, "original_width": 800, "original_height": 600, "image_versions2": pic["image_versions2"]}
    ms += [amsg(18, ANN, "media", media=film), amsg(19, ANN)]  # a video, and a text message without its text
    if new:
        ms += [amsg(17, ANN, text="hidden", hide_in_thread=True, is_shh_mode=True, edit_count=2, is_sent_by_viewer=False, user_based_emoji_reactions={"a": 1})]
    ts = [athread(1, "501", [ANN], thread_title="Ann Example"), athread(2, "502", [ANN, BOB, CAT], thread_title="Weekend", left_users=[user(OTHER)], **({"is_group": True} if new else {})),
          athread(3, "501", [OWNER], owner=OTHER)]
    return {"messages": ms, "threads": ts, "mutations": [dict(user_id=OWNER, mutation_type="send", mutation="{}")]}


# ------------------------------------------------------------------------------------------------ iOS rows
def Date(us):  # noqa: N802
    return Obj("NSDate", **{"NS.time": Inline((us - COCOA * 1000000) / 1000000.0)})


def iuser(i):
    n, u = NAMES[i]
    return Obj("IGUser", pk=i, userName=u, fullName=n, interop_messaging_user_fbid="7" + i)


def content(sub, **kw):
    return Obj("IGDirectPublishedMessageContent", **dict({"codedSubtype": sub}, **kw))


def text(s, **kw):
    return content("SUBTYPE_TEXT", **dict({"NSString*string": s}, **kw))


def activity(sub, **kw):
    return content("SUBTYPE_THREAD_ACTIVITY", **{"IGDirectThreadActivityAnnouncement*threadActivity": Obj("IGDirectThreadActivityAnnouncement", **dict({"codedSubtype": sub}, **kw))})


def voip(ident, event, join, audio=False):
    return activity("SUBTYPE_VOIP", **{"NSString*videoCallId": ident, "NSString*voipTitle": "Video chat", "IGDirectVideoCallEventTypevoipEventType": Inline(event),
                                       "BOOLdidJoin": Inline(join), "BOOLthreadHasAudioOnlyCall": Inline(audio)})


def photo(ident):
    def version(name, w, h):
        return Obj("IGImageURL", width=Inline(float(w)), height=Inline(float(h)), url=Obj("NSURL", **{"NS.base": None, "NS.relative": "https://media.example/" + name}))
    img = Obj("IGPhoto", kIGPhotoMediaID=ident, imageVersions=Arr(version("small.jpg", 80, 60), version("large.jpg", 800, 600)))
    pm = Obj("IGDirectPublishedMessagePermanentMedia", **{"codedSubtype": "SUBTYPE_PHOTO", "IGPhoto*photo": img})
    return content("SUBTYPE_MEDIA", **{"IGDirectPublishedMessageMedia*media": Obj("IGDirectPublishedMessageMedia", **{
        "codedSubtype": "SUBTYPE_PERMANENT_MEDIA", "IGDirectPublishedMessagePermanentMedia*permanentMedia": pm})})


def meta(i, sender, at=None):
    return Obj("IGDirectPublishedMessageMetadata", **{"NSString*senderPk": sender, "NSString*threadId": "501", "NSDate*serverTimestamp": Date(T + i * 1000000 + 123456 if at is None else at),
                                                      "NSString*clientContext": "77%04d" % i, "NSString*serverId": "88%04d" % i})


def imsg(i, sender, body, thread="501", blob=None, **kw):
    root = Obj("IGDirectPublishedMessage", **dict({"IGDirectPublishedMessageMetadata*metadata": meta(i, sender), "IGDirectPublishedMessageContent*content": body}, **kw))
    return dict(row_id=i, message_id="88%04d" % i, thread_id=thread, archive=archive(root) if blob is None else blob, class_name="IGDirectPublishedMessage")


def ithread(i, tid, people, title=None, group=False, blob=None, **kw):
    root = Obj("IGDirectThreadMetadata", **dict({"NSArray<IGUser *>*users": Arr(*[iuser(p) for p in people]), "IGUser*inviter": iuser(OWNER), "NSString*threadTitle": title,
                                                 "BOOLisGroup": Inline(group)}, **kw))
    return dict(row_id=i, thread_id=tid, viewer_id=OWNER, metadata=archive(root) if blob is None else blob)


def ios_rows():
    react = Obj("IGDirectMessageReaction", USER_BASED_REACTION_SERVER_TIMESTAMP=Date(T + 5000000), USER_BASED_REACTION_EMOJI_UNICODE="\u2764", USER_BASED_REACTION_USER_ID=OWNER)
    quoted = Obj("IGDirectEmbeddedPublishedMessage", **{"IGDirectPublishedMessageMetadata*metadata": meta(1, OWNER), "IGDirectPublishedMessageContent*content": text("Hello Ann")})
    ms = [imsg(1, OWNER, text("Hello Ann")), imsg(2, ANN, text("Hi \U0001F600"), **{"NSArray<IGDirectMessageReaction *>*reactions": Arr(react)}),
          imsg(3, ANN, voip("c1", 1, False)), imsg(4, ANN, voip("c1", 4, True)), imsg(5, OWNER, voip("c2", 1, False, True)), imsg(6, OWNER, voip("c2", 4, True, True)),
          imsg(7, ANN, voip("c3", 4, False)), imsg(8, ANN, voip("c4", 2, False)), imsg(9, ANN, photo("555")),
          imsg(10, ANN, content("SUBTYPE_REEL_SHARE")), imsg(11, ANN, None, blob=b"bplist00 not one"), imsg(12, ANN, text("no conversation row"), thread="999"),
          imsg(13, BOB, text("in the group"), thread="502"), imsg(14, OWNER, text("to the group"), thread="502"),
          imsg(15, ANN, activity("SUBTYPE_ACTION", **{"NSString*actionLogTitle": "Liked a message", "BOOLhiddenInThread": Inline(True)})),
          imsg(16, ANN, text("an answer", NSUIntegereditCount=Inline(1)), **{"IGDirectEmbeddedPublishedMessage*quotedMessage": quoted, "BOOLisShhMode": Inline(True), "NSString*encryptedPayload": "AAAA"}),
          imsg(17, ANN, None, blob=archive(Obj("IGOtherThing"))), imsg(18, ANN, activity("SUBTYPE_POLL"))]
    ts = [ithread(1, "501", [ANN]), ithread(2, "502", [ANN, BOB, CAT], "Weekend", True, **{"NSArray<IGUser *>*leftUsers": Arr(iuser(OTHER))}), ithread(3, "503", [], blob=b"none")]
    return {"messages": ms, "threads": ts, "mutations": []}


# ------------------------------------------------------------------------------------------------ oracle
def s(b):
    return b.decode() if isinstance(b, bytes) else b


def aperson(u, owner):
    p = {"id": u["id"], "name": u["full_name"], "username": u["username"], "raw": {}, "local": u["id"] == owner}
    return p


def iperson(u, owner):
    f = u.f
    return {"id": f["pk"], "name": f["fullName"], "username": f["userName"], "raw": {"interop_messaging_user_fbid": f["interop_messaging_user_fbid"]}, "local": f["pk"] == owner}


def thread_android(r):
    o, owner = json.loads(r["thread_info"]), s(r["user_id"])
    group = o.get("is_group", False if o.get("canonical") else None)
    return {"id": s(r["thread_id"]), "title": o["thread_title"], "group": group, "people": [aperson(u, None) for u in o["recipients"]], "known": True,
            "all": [aperson(u, owner) for u in o["recipients"] + o["left_users"] + [o["inviter"]]], "owner": owner}


def thread_ios(r):
    o, owner = unarchive(r["metadata"]), s(r["viewer_id"])
    if o is None:
        return {"id": s(r["thread_id"]), "title": "", "group": None, "people": [], "known": False, "all": None, "owner": owner, "state": "undecodable"}
    f = o.f
    left = f.get("NSArray<IGUser *>*leftUsers")
    users = f["NSArray<IGUser *>*users"].f["NS.objects"]
    return {"id": s(r["thread_id"]), "title": f["NSString*threadTitle"], "group": f["BOOLisGroup"], "people": [iperson(u, None) for u in users], "known": True,
            "all": [iperson(u, owner) for u in users + (left.f["NS.objects"] if left else []) + [f["IGUser*inviter"]]], "owner": owner}


def expect_thread(r, remote, file, ios):
    t = (thread_ios if ios else thread_android)(r)
    if t["all"] is None:
        return C.Unmapped("the thread cannot be read (%s)" % t["state"])
    out, seen = [], set()
    for p in t["all"]:
        if p["id"] not in seen:
            seen.add(p["id"])
            out.append(H.contact("instagram", H.base("threads", r["rowid"], file, remote, "contact", None), p, {"source_table": "threads", "owner": t["owner"]}))
    return out or C.Unmapped("the thread names nobody")


def sender_of(ident, t, owner):
    for p in t["people"]:
        if p["id"] == ident:
            return p
    return {"id": ident, "local": ident == owner} if ident else None


def event(raw, rec, guid, sender, owner, t, ident, ev, audio, join, title, end):
    raw["guid"], raw["description"] = guid, title
    if audio is not None:
        raw["audio_only"] = audio
    raw["did_join"] = join
    if end:
        raw["call_end_time"] = end
        if ev == "ended":
            rec["time"] = C.iso(end, "s")
    return H.call("instagram", rec, ident, ev, "voice" if audio else "video", "unknown", sender, owner, t, raw)


def media_of(raw, ident, kind, size):
    raw["media"] = {"id": ident, "type": kind, "state": "on-server", **size}
    return [{"source_ref": "https://media.example/large.jpg"}]


def expect_android(r, env, remote, file):
    owner, tid, at, typ = s(r["user_id"]), s(r["thread_id"]), r["timestamp"], s(r["message_type"])
    raw = {"source_table": "messages", "timestamp": at, "owner": owner, "item_type": typ, "client_item_id": s(r["client_item_id"]), "recipient_ids": s(r["recipient_ids"])}
    rec = H.base("messages", r["rowid"], file, remote, "message", iso(at) if at >= 10**14 else None)
    if at < 10**14:
        raw["timestamp_status"] = "invalid"
    rows = [x for x in env["threads"] if s(x["thread_id"]) == tid and s(x["user_id"]) == owner]
    t = thread_android(rows[0]) if rows else {"id": tid, "people": [{"id": s(r["recipient_ids"])}], "known": True}
    if not rows:
        raw["thread_state"] = "no-thread-row"
    try:
        o = json.loads(r["message"])
    except ValueError:
        raw["message_state"] = "unreadable"
        return H.message("instagram", rec, "text", s(r["server_item_id"]), None, owner, t, r["text"], raw)
    raw["status"] = o["status"]
    for k, n in (("hide_in_thread", "hidden_in_thread"), ("is_shh_mode", "vanish_mode")):
        if o.get(k):
            raw[n] = True
    if "is_sent_by_viewer" in o:
        raw["sent_by_viewer"] = o["is_sent_by_viewer"]
    if o.get("edit_count"):
        raw["edit_count"] = o["edit_count"]
    if o.get("user_based_emoji_reactions"):
        raw["reactions_state"] = "not-read"
    who, guid = sender_of(o["user_id"], t, owner), s(r["server_item_id"])
    ev = o.get("video_call_event")
    if ev and ev["action"] in ("video_call_started", "video_call_ended"):
        rec["type"] = "call"
        return event(raw, rec, guid, who, owner, t, ev["vc_id"], ev["action"][11:], ev.get("thread_has_audio_only_call"), ev["did_join"], ev["description"], ev.get("call_end_time"))
    if ev:
        raw["call_action"], raw["call_id"] = ev["action"], ev["vc_id"]
    att = None
    if typ == "media" and o["media"]["media_type"] == 1:
        att = media_of(raw, "555", "1", {"width": 800, "height": 600})
    elif typ == "media":
        raw["media"], raw["content_state"] = {"id": o["media"]["id"], "type": str(o["media"]["media_type"])}, "not-read"
    elif typ != "text":
        raw["content_state"] = "not-read"
    elif not r["text"]:
        raw["content_state"] = "no-text"
    return H.message("instagram", rec, typ if typ in ("text", "media") else "unknown", guid, who, owner, t, r["text"], raw, attachments=att)


def expect_ios(r, env, remote, file):
    tid, guid = s(r["thread_id"]), s(r["message_id"])
    rows = [x for x in env["threads"] if s(x["thread_id"]) == tid]
    t = thread_ios(rows[0]) if rows else {"id": tid, "people": [], "known": False, "owner": "1001"}
    owner = t["owner"]
    raw = {"source_table": "messages", "owner": owner}
    if not rows:
        raw["thread_state"] = "no-thread-row"
    rec = H.base("messages", r["rowid"], file, remote, "message", None)
    o = unarchive(r["archive"])
    if o is None or o.cls != "IGDirectPublishedMessage":
        raw["message_state"] = "undecodable" if o is None else "unexpected"
        return H.message("instagram", rec, "unknown", guid, None, owner, t, None, raw)
    md, ct = o.f["IGDirectPublishedMessageMetadata*metadata"].f, o.f["IGDirectPublishedMessageContent*content"].f
    rec["time"] = iso(round(md["NSDate*serverTimestamp"].f["NS.time"] * 1000000) + COCOA * 1000000)
    raw["client_item_id"] = md["NSString*clientContext"]
    who = sender_of(md["NSString*senderPk"], t, owner)
    if o.f.get("BOOLisShhMode"):
        raw["vanish_mode"] = True
    if o.f.get("NSString*encryptedPayload"):
        raw["encrypted_payload_state"] = "not-read"
    if ct.get("NSUIntegereditCount"):
        raw["edit_count"] = ct["NSUIntegereditCount"]
    target = None
    q = o.f.get("IGDirectEmbeddedPublishedMessage*quotedMessage")
    if q:
        qm = q.f["IGDirectPublishedMessageMetadata*metadata"].f
        target = qm["NSString*serverId"]
        raw["quote"] = {"guid": target, "sender_id": qm["NSString*senderPk"], "text": q.f["IGDirectPublishedMessageContent*content"].f["NSString*string"]}
    rs = o.f.get("NSArray<IGDirectMessageReaction *>*reactions")
    if rs:
        raw["reactions"] = [{"user_id": x.f["USER_BASED_REACTION_USER_ID"], "emoji": x.f["USER_BASED_REACTION_EMOJI_UNICODE"],
                             "time": iso(round(x.f["USER_BASED_REACTION_SERVER_TIMESTAMP"].f["NS.time"] * 1000000) + COCOA * 1000000)} for x in rs.f["NS.objects"]]
        raw["reactions_total"] = len(raw["reactions"])
    sub, kind, body, att = ct["codedSubtype"], "unknown", None, None
    if sub == "SUBTYPE_TEXT":
        raw["item_type"], kind, body = "text", "text", ct["NSString*string"].encode()
    elif sub == "SUBTYPE_MEDIA":
        raw["item_type"], kind, att = "media", "media", media_of(raw, "555", "photo", {})
    elif sub == "SUBTYPE_THREAD_ACTIVITY":
        act = ct["IGDirectThreadActivityAnnouncement*threadActivity"].f
        if act.get("BOOLhiddenInThread"):
            raw["hidden_in_thread"] = True
        if act["codedSubtype"] == "SUBTYPE_ACTION":
            raw["item_type"], kind, body = "action_log", "system", act["NSString*actionLogTitle"].encode()
        elif act["codedSubtype"] == "SUBTYPE_VOIP":
            raw["item_type"], n = "video_call_event", act["IGDirectVideoCallEventTypevoipEventType"]
            raw["voip_event_type"] = n
            if n in (1, 4):
                rec["type"] = "call"
                return event(raw, rec, guid, who, owner, t, act["NSString*videoCallId"], "started" if n == 1 else "ended", act["BOOLthreadHasAudioOnlyCall"],
                             act["BOOLdidJoin"], act["NSString*voipTitle"], None)
            raw["call_id"] = act["NSString*videoCallId"]
        else:
            raw["item_type"], raw["activity_type"] = sub, act["codedSubtype"]
    else:
        raw["item_type"] = sub
    if kind == "unknown":
        raw["content_state"] = "not-read"
    return H.message("instagram", rec, kind, guid, who, owner, t, body, raw, attachments=att, target_guid=target)


COLUMNS = {}
MAPPED = {False: {"messages": ["user_id", "server_item_id", "client_item_id", "thread_id", "recipient_ids", "timestamp", "message_type", "text", "message"],
                  "threads": ["user_id", "thread_id", "thread_info"]},
          True: {"messages": ["message_id", "thread_id", "archive"], "threads": ["thread_id", "viewer_id", "metadata"]}}
OPTIONAL = ("client_item_id", "recipient_ids", "text")


def env_of(files):
    return C.engine_view(files, CLAIMED + ("mutations",))


def oracle(files, ddl, variant, remote):
    ios = ddl == "ios.sql"
    exp, env = C.expect_header(FAMILY, variant, ddl), env_of(files)
    path, file = (remote, "db") if set(files) == {"db"} else ("", "any")
    recs, bad = [], 0
    for r in env["threads"]:
        e = expect_thread(r, path, file, ios)
        if isinstance(e, C.Unmapped):
            exp["warnings"].append({"table": "threads", "rowid": r["rowid"], "contains": e.reason})
            bad += 1
        else:
            recs += e
    recs += [(expect_ios if ios else expect_android)(r, env, path, file) for r in env["messages"]]
    notes = exp["notes"]
    exp["records"] = H.finish(recs, notes)
    if bad:
        notes["unmapped_rows.threads"] = str(bad)
    if env["mutations"]:
        notes["unmapped_tables"] = "mutations=%d" % len(env["mutations"])
    notes["coverage"] = "the app keeps only the last messages of each conversation"
    if ios:
        notes["account"], notes["database_version"] = "1001", "1702410265"
    else:
        notes["database_user"], notes["database_version"] = "10" if "/user/10/" in remote else "0", ddl[8:10]
    for t in CLAIMED:
        C.note_columns(COLUMNS[ddl][t], [(n, n not in OPTIONAL) for n in MAPPED[ios][t]], t, notes, alias="row_id" if ios else "_id")
    return exp


def build(work, ddl, tables, page_size=4096):
    path = os.path.join(work, "i.db")
    con = C.connect(path, page_size=page_size)
    con.executescript(C.load_ddl(ddl, SCHEMAS)[0])
    COLUMNS[ddl] = {t: C.columns(con, t) for t in CLAIMED}
    with C.batch(con):
        for t, rows in tables.items():
            for r in rows:
                C.insert(con, t, r)
    return path, con


def variant_android10(work):
    path, con = build(work, "android-10.sql", android_rows(False))
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "android-10.sql", "android-10", ANDROID)


def variant_android11(work):
    """In the log only: message 60."""
    rows = android_rows(True)
    rows["messages"] = [m for m in rows["messages"] if m["message_type"] != "video_call_event"]
    path, con = build(work, "android-11.sql", rows)
    con.execute("pragma journal_mode = wal")
    con.close()
    r = dict(amsg(60, ANN, text="only in the log"))
    r["message"] = r["message"].decode()
    C.kill_child(path, ["pragma wal_autocheckpoint = 0", "insert into messages(%s) values (%s)" % (",".join(r), ",".join(C.lit(v) for v in r.values()))])
    files = {"db": C.read(path), "wal": C.read(path + "-wal")}
    return files, oracle(files, "android-11.sql", "android-11", ANDROID10)


def variant_ios(work):
    path, con = build(work, "ios.sql", ios_rows())
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "ios.sql", "ios-17", IOS)


def deleted(name, ddl, remote, rows, many, thread, alias, freed):
    """Messages 100 to 129 and thread 40 deleted; the pages of the tables in freed go to the freelist."""
    def make(work):
        t = rows()
        t["messages"], t["threads"] = t["messages"][:2] + [many(i) for i in range(100, 130)], t["threads"][:1] + [thread]
        path, con = build(work, ddl, t, page_size=1024)
        scen = SCENARIOS[name] = C.Scenario(CLAIMED, alias={x: alias for x in CLAIMED})
        for tab, gone in (("messages", alias + " >= 100"), ("threads", alias + " = 40")):
            scen.write(tab, scen.snap(con, tab))
            scen.want(tab, scen.snap(con, tab, gone), **({"label": tab} if tab in freed else {}))
        with C.batch(con):
            con.execute("delete from messages where %s >= 100" % alias)
            con.execute("delete from threads where %s = 40" % alias)
        con.close()
        files = {"db": C.read(path)}
        return files, oracle(files, ddl, name, remote)
    return make


def bare(variant, sql):
    def make(work):
        path = os.path.join(work, "b.db")
        con = C.connect(path)
        con.executescript(sql)
        con.close()
        return {"db": C.read(path)}, C.expect_header(FAMILY, variant, "")
    return make


def recover_expect(variant, files):
    ios = variant.startswith("ios")

    def one(table, r, env, file):
        if table == "threads":
            return expect_thread(r, "", file, ios)
        return (expect_ios if ios else expect_android)(r, env, "", file)
    return C.recover_oracle(variant, files, SCENARIOS[variant], env_of, one)


VARIANTS = {
    "android-10": variant_android10, "android-11": variant_android11, "ios-17": variant_ios,
    "android-deleted": deleted("android-deleted", "android-10.sql", ANDROID, lambda: android_rows(False), lambda i: amsg(i, ANN if i % 2 else OWNER, text="gone %d" % i), athread(40, "540", [BOB]), "_id", ("messages",)),
    "ios-deleted": deleted("ios-deleted", "ios.sql", IOS, ios_rows, lambda i: imsg(i, ANN if i % 2 else OWNER, text("gone %d" % i)), ithread(40, "540", [BOB]), "row_id", ("messages", "threads")),
    "other": bare("other", "create table messages(_id integer primary key, body text); create table threads(_id integer primary key);"),
}
