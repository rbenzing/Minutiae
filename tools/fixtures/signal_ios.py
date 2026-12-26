"""Signal for iOS signal.sqlite (decrypted) fixtures: DDL variants, the rows, the literal oracle (plan 4L2).

    py -3 -I tools/fixtures/telephony_gen.py --family signal-ios --out internal/parsers/iossignal/testdata \\
        --pins-go internal/parsers/iossignal/pins_test.go --pins-package iossignal_test
    py -3 -I tools/fixtures/telephony_gen.py --family signal-ios --recover-oracle --out internal/parsers/iossignal/testdata

The databases are built from the DDL snapshots of tools/fixtures/schemas/signal-ios, whose facts were read in the
published source of the app; the archives are written here with the standard library. The oracle reads the stored values
back from the engine on a copy of the finished files and states the expected parser output from the rules of plan 4L
(R1-R15). It shares no code with the Go parser, but both follow the same text. No database of a real device was available.

Every value here is fictional. The values that stand for keys (KEYS) protect nothing; no output may hold one.
"""
import json
import os
import plistlib

import telephony_common as C
from signal_android import Cells, cleaned, is_int, participant, set_body

FAMILY = "signal-ios"
CLAIMED = ("model_TSInteraction", "CallRecord", "model_SignalRecipient")
SCENARIOS = {}
SCHEMAS = os.path.join(C.HERE, "schemas", "signal-ios")
ROOT = "HomeDomain/Containers/Shared/AppGroup/5E1F0000-0000-4000-8000-000000000001/"
REMOTE = ROOT + "grdb/signal.sqlite"
REMOTE_MOVED = ROOT + "grdb_1700000000000_42/signal.sqlite"
MAX_TEXT, MAX_MEMBERS, MAX_LIST = 256 << 10, 64, 1000
T = 1700000000000  # 2023-11-14T22:13:20Z
KEYS = {n: ("NOT-A-KEY-%s-" % n).encode().ljust(32, b"#") for n in ("group", "profile", "file", "link", "admin", "pack", "transit", "master")}


# ------------------------------------------------------------------------------------------------ archives
class Obj:
    def __init__(self, cls, **f):
        self.cls, self.f = cls, f


def Dict(*pairs):  # noqa: N802
    return Obj("NSDictionary", **{"NS.keys": [k for k, _ in pairs], "NS.objects": [v for _, v in pairs]})


def Arr(*items):  # noqa: N802
    return Obj("NSArray", **{"NS.objects": list(items)})


class Inline:
    """A value stored in the field itself, as encodeInteger and encodeBytes do; every other one is an object of its own."""

    def __init__(self, v):
        self.v = v


def uuid_bytes(s):
    return bytes.fromhex(s.replace("-", ""))


def Uuid(s):  # noqa: N802
    return Obj("NSUUID", **{"NS.uuidbytes": Inline(uuid_bytes(s))})


def archive(root):
    objs = ["$null"]

    def add(v):
        if v is None:
            return plistlib.UID(0)
        at = len(objs)
        objs.append(None)
        if isinstance(v, Obj):
            f = {}
            for k, x in v.f.items():
                f[k] = x.v if isinstance(x, Inline) else [add(e) for e in x] if isinstance(x, list) else add(x)
            f["$class"] = add({"$classname": v.cls, "$classes": [v.cls, "NSObject"]})
            objs[at] = f
        else:
            objs[at] = v
        return plistlib.UID(at)
    top = add(root)
    return plistlib.dumps({"$version": 100000, "$archiver": "NSKeyedArchiver", "$top": {"root": top}, "$objects": objs}, fmt=plistlib.FMT_BINARY)


def unarchive(b):
    """The object graph: Obj with resolved fields, lists and plain values. None when b is no archive."""
    try:
        d = plistlib.loads(bytes(b), fmt=plistlib.FMT_BINARY)
        objs, root = d["$objects"], d["$top"]["root"]
    except Exception:  # noqa: BLE001 (any failure means the same here)
        return None

    def res(v):
        if isinstance(v, list):
            return [res(e) for e in v]
        if not isinstance(v, plistlib.UID):
            return v
        if v.data == 0:
            return None
        o = objs[v.data]
        if not isinstance(o, dict):
            return o
        cls = objs[o["$class"].data]["$classname"]
        return Obj(cls.rsplit(".", 1)[-1], **{k: res(x) for k, x in o.items() if k != "$class"})
    return res(root)


def opened(blob, *classes):
    """(object, state) of an archive that should hold one of the classes."""
    o = unarchive(blob)
    if o is None:
        return None, "undecodable"
    if not isinstance(o, Obj) or o.cls not in classes:
        return None, "unexpected"
    return o, None


def sid(b):
    if isinstance(b, Obj):
        b = b.f["NS.uuidbytes"]
    if b is None:
        return ""
    pre = ""
    if len(b) == 17:
        pre, b = "PNI:" if b[0] == 1 else "", b[1:]
    h = b.hex().upper()
    return pre + "-".join((h[:8], h[8:12], h[12:16], h[16:20], h[20:]))


def addr_of(o):
    """(service id, phone) of an archived address."""
    return sid(o.f.get("backingUuid")), o.f.get("backingPhoneNumber") or ""


# ------------------------------------------------------------------------------------------------ people (R6)
class Env:
    def __init__(self, view):
        self.t = {n.lower(): {r["rowid"]: r for r in rows} for n, rows in view.items()}
        self.local = self._local()

    def rows(self, table, col, v):
        return [r for _, r in sorted(self.t.get(table.lower(), {}).items()) if v is not None and r.get(col) == v and isinstance(v, C.Blob) == isinstance(r.get(col), C.Blob)]

    def row(self, table, rid):
        return self.t.get(table.lower(), {}).get(rid)

    def _local(self):
        out = {}
        for key, name in ((b"TSStorageRegisteredUUIDKey", "aci"), (b"TSStorageRegisteredNumberKey", "phone"), (b"TSAccountManager_RegisteredPNIKey", "pni")):
            for r in self.rows("keyvalue", "KEY", key):
                if r["collection"] != b"TSStorageUserAccountCollection":
                    continue
                v = r["VALUE"]
                v = unarchive(v) if isinstance(v, C.Blob) else v.decode()
                if isinstance(v, str):
                    out[name] = ("PNI:" if name == "pni" and not v.startswith("PNI:") else "") + v
                else:
                    out["unreadable"] = True
        return out


class Who:
    addr = name = ""


def joined(*parts):
    return " ".join(p for p in parts if p)


def account_name(env, d, un, r):
    c = Cells(r, d, un, "model_SignalAccount.")
    n = c.text("fullName") or joined(c.text("givenName"), c.text("familyName")) or c.text("nickname")
    b = c.blob("contact")
    if not n and b:
        o, st = opened(b, "Contact")
        if st:
            d["address_book_state"] = st
        else:
            n = o.f.get("fullName") or joined(o.f.get("firstName"), o.f.get("lastName")) or o.f.get("nickname") or ""
    return n


def of_person(env, table, d):
    """The first row of table for the person: by account id, else by phone number, when that row is no other account's."""
    hits = env.rows(table, "recipientUUID", d["aci"].encode()) if d.get("aci") else []
    if not hits and d.get("phone"):
        hits = [r for r in env.rows(table, "recipientPhoneNumber", d["phone"].encode()) if not d.get("aci") or not r["recipientUUID"]]
    return hits[:1]


def names_of(env, d, rid, un):
    """[(source, name)] in the order of R6."""
    out = []
    if rid is not None:
        r = env.row("NicknameRecord", rid)
        if r:
            c = Cells(r, d, un, "NicknameRecord.")
            out.append(("nickname", joined(c.text("givenName"), c.text("familyName"))))
    for r in of_person(env, "model_SignalAccount", d):
        out.append(("address_book", account_name(env, d, un, r)))
    prof = of_person(env, "model_OWSUserProfile", d)
    if not prof and d.get("local_user"):
        prof = env.rows("model_OWSUserProfile", "recipientPhoneNumber", b"kLocalProfileUniqueId")[:1]
    for r in prof:
        c = Cells(r, d, un, "model_OWSUserProfile.")
        out.append(("profile", joined(c.text("profileName"), c.text("familyName"))))
    if d.get("aci"):
        for r in env.rows("UsernameLookupRecord", "aci", C.Blob(uuid_bytes(d["aci"])))[:1] if len(d["aci"]) == 36 else []:
            out.append(("username", Cells(r, d, un, "UsernameLookupRecord.").text("username")))
    if rid is not None:
        r = env.row("AciContactShareName", rid)
        if r:
            c = Cells(r, d, un, "AciContactShareName.")
            out.append(("contact_card", joined(c.text("givenName"), c.text("familyName"))))
    return [(s, n) for s, n in out if n]


def is_local(env, d):
    lo = env.local
    if d.get("aci") and lo.get("aci"):
        return d["aci"] == lo["aci"]
    if d.get("pni") and lo.get("pni"):
        return d["pni"] == lo["pni"]
    return bool(d.get("phone")) and d.get("phone") == lo.get("phone")


def describe(env, d, r):
    """Fills the raw object d of a person from the recipient row r (or None) and the name tables."""
    un, w = {}, Who()
    rid = None
    if r is not None:
        rid = d["recipient_id"] = r["rowid"]
        c = Cells(r, d, un)
        for k, col in (("aci", "recipientUUID"), ("pni", "pni"), ("phone", "recipientPhoneNumber")):
            v = c.text(col)
            if v and k not in d:
                d[k] = v
    if is_local(env, d):
        d["local_user"] = True
    names = names_of(env, d, rid, un)
    if names:
        d["name_source"], d["name"] = names[0]
        w.name = d["name"]
    for s, n in names:
        if s == "username":
            d["username"] = n
    for k in ("phone", "aci", "pni", "username"):
        w.addr = w.addr or d.get(k, "")
    if not w.addr:
        d["state"] = "address-unreadable" if any(k in un for k in ("recipientUUID", "pni", "recipientPhoneNumber")) else "no-address"
    if un:
        d["unknown_columns"] = ",".join("%s:%s" % kv for kv in sorted(un.items()))
    if "text_flags" in d:
        d["text_flags"] = ",".join(d["text_flags"])
    return w, d


def who(env, ident, phone):
    """The person with that service id, else phone number. A number beside an id is what was stored then: it can be another
    person's now, so it is told as stored_phone unless it is still the person's."""
    w, d = who_by(env, ident, "" if ident else phone)
    if ident and phone and d.get("phone") != phone:
        d["stored_phone"] = phone
    return w, d


def who_by(env, ident, phone):
    d = {}
    if not ident and not phone:
        return Who(), {"state": "no-id"}
    if ident:
        d["pni" if ident.startswith("PNI:") else "aci"] = ident
    if phone:
        d["phone"] = phone
    col, v = ("pni", ident) if ident.startswith("PNI:") else ("recipientUUID", ident) if ident else ("recipientPhoneNumber", phone)
    hits = env.rows("model_SignalRecipient", col, v.encode())
    if len(hits) != 1:
        d["state"] = "several-recipient-rows" if hits else "no-recipient-row"
        st = d["state"]
        w, d = describe(env, d, None)
        d["state"] = st
        return w, d
    return describe(env, d, hits[0])


def who_row(env, rid):
    """The person of a model_SignalRecipient row."""
    if rid is None:
        return Who(), {"state": "no-id"}
    if not is_int(rid):
        return Who(), {"state": "unreadable-id"}
    r = env.row("model_SignalRecipient", rid)
    if r is None:
        return Who(), {"recipient_id": rid, "state": "no-recipient-row"}
    return describe(env, {}, r)


# ------------------------------------------------------------------------------------------------ threads (R15)
def group_of(env, b, th, raw):
    g = raw["group"] = {}
    if not b:
        g["state"] = "no-group-model"
        return
    o, st = opened(b, "TSGroupModel", "TSGroupModelV2")
    if st:
        g["state"] = st
        return
    f = o.f
    if f.get("groupId"):
        g["id"] = f["groupId"].hex()
    if f.get("groupName"):
        th["title"] = cleaned(raw, "group.name", f["groupName"].encode())
    if f.get("descriptionText"):
        g["about"] = cleaned(raw, "group.about", f["descriptionText"].encode())
    full, n = None, [0, 0, 0]
    ms = f.get("membership")
    if o.cls == "TSGroupModel":
        if f.get("groupMembers"):
            full = [(addr_of(a), None) for a in f["groupMembers"].f["NS.objects"] if a.cls.endswith("SignalServiceAddress")]
            if len(full) != len(f["groupMembers"].f["NS.objects"]):
                full, g["state"] = None, "partly-decoded"
        elif f.get("groupMemberIds"):
            full = [(("", p), None) for p in f["groupMemberIds"].f["NS.objects"]]
    elif ms is not None and ms.f.get("memberStates") is not None:
        try:
            j = json.loads(ms.f["memberStates"])
            full = []
            for who_, s in zip(j[::2], j[1::2], strict=True):
                n[s["typeKey"]] += 1
                if s["typeKey"] == 0:
                    full.append(((who_.get("backingUuid") or "", who_.get("backingPhoneNumber") or ""), s["role"]))
        except ValueError:
            full, n, g["state"] = None, [0, 0, 0], "partly-decoded"
    elif ms is not None and ms.f.get("memberStateMap") is not None:
        full = []
        d = ms.f["memberStateMap"].f
        for a, s in zip(d["NS.keys"], d["NS.objects"]):
            if s.f["isPending"]:
                n[1] += 1
            else:
                full.append((addr_of(a), s.f["role"]))
    if full is None:
        g["members_state"] = "unknown"
        return
    if n[1]:
        g["invited"] = n[1]
    if n[2]:
        g["requesting"] = n[2]
    g["members_total"] = len(full)
    addrs, admins = [], []
    for (i, p), role in full[:MAX_MEMBERS]:
        a = who(env, i, p)[0].addr
        addrs.append(a)
        if role == 1:
            admins.append(a)
    if len(full) > MAX_MEMBERS:
        g["members_unlisted"] = len(full) - MAX_MEMBERS
    if addrs:
        th["members"] = addrs
    if admins:
        g["admins"] = admins
    odd = sum(role not in (0, 1, None) for _, role in full)
    if odd:
        g["roles_unknown"] = odd


THREADS = {27: "contact", 26: "group", 72: "story_list", 80: "release_notes"}


def thread_of(env, r, raw):
    """(payload thread, Who of a contact thread) of a model_TSThread row."""
    c = Cells(r, raw, raw.setdefault("_unknown", {}), "model_TSThread.")
    th, w = {"id": c.text("uniqueId")}, Who()
    t = c.int("recordType")
    raw["thread_kind"] = THREADS.get(t, "unknown")
    if t == 27:
        w, raw["thread_contact"] = who(env, c.text("contactUUID"), c.text("contactPhoneNumber"))
        th["group"] = False
        if w.name:
            th["title"] = w.name
    elif t == 26:
        th["group"] = True
        group_of(env, c.blob("groupModel"), th, raw)
    return th, w


def thread_by_id(env, uid, raw):
    if not uid:
        return None, Who()
    hits = env.rows("model_TSThread", "uniqueId", uid.encode())
    if len(hits) != 1:
        raw["thread_state"] = "no-thread-row"
        return {"id": uid}, Who()
    return thread_of(env, hits[0], raw)


# ------------------------------------------------------------------------------------------------ message
MSG_REQ = ["recordType", "uniqueId", "timestamp", "uniqueThreadId"]
MSG_TIMES = ["receivedAtTimestamp", "serverTimestamp", "serverDeliveryTimestamp"]
MSG_KEPT = ["editState", "expireStartedAt", "expiresAt", "expiresInSeconds", "hasSyncedTranscript", "isGroupStoryReply", "isPoll",
            "isSmsMessageRestoredFromBackup", "isViewOnceComplete", "isViewOnceMessage", "isVoiceMessage", "viewed", "wasNotCreatedLocally",
            "isFromLinkedDevice", "wasRemotelyDeleted", "legacyMessageState", "legacyWasDelivered"]
MSG_EVENT = ["configurationIsEnabled", "configurationDurationSeconds", "verificationState"]
MSG_TEXTS = ["createdByRemoteName", "customMessage", "mostRecentFailureText", "serverGuid"]
MSG_MAPPED = MSG_REQ + ["body", "authorUUID", "authorPhoneNumber"] + MSG_TIMES + MSG_KEPT + MSG_TEXTS + \
    ["read", "storedMessageState", "messageType", "errorType", "callType", "offerType", "eraId", "hasEnded", "creatorUuid", "storyAuthorUuidString",
     "storyTimestamp", "storyReactionEmoji", "recipientAddressStates", "infoMessageUserInfo", "quotedMessage", "bodyRanges", "contactShare",
     "linkPreview", "messageSticker", "giftBadge", "deprecated_attachmentIds", "attachmentIds", "joinedMemberUuids"] + MSG_EVENT
MESSAGES = {19: ("in", None), 21: ("out", None), 68: ("out", "payment"), 75: ("in", "payment"), 78: ("in", "archived_payment"), 79: ("out", "archived_payment")}
CALLROWS = {20: "call", 65: "group_call"}
SCREEN = {4: "unread_marker", 5: "block_offer", 7: "profile_offer", 25: "contact_offer"}
SYSTEM = {1: "invalid_key_receiving", 9: "error", 10: "info", 13: "verification_change", 17: "invalid_key", 23: "invalid_key_sending",
          28: "expiration_timer_update", 54: "unknown_protocol_version", 70: "undecrypted_message", 81: "release_notes"}
INFO = ["session_ended", "user_not_registered", "unsupported_message", "group_update", "group_quit", "expiration_timer_update", "contact_offer",
        "verification_change", "user_profile_offer", "group_profile_offer", "unknown_protocol_version", "contact_joined", "synced_thread",
        "profile_update", "number_change", "recipient_hidden", "payment_activation_request", "payments_activated", "thread_merge", "session_switchover",
        "reported_spam", "learned_profile_name", "blocked", "blocked_group", "unblocked", "unblocked_group", "message_request_accepted",
        "session_ended_by_other", "poll_ended", "message_pinned"]
ERRORS = ["no_session", "wrong_trusted_key", "invalid_key", "missing_key_id", "invalid_message", "duplicate_message", "invalid_version",
          "identity_change", "block_offer", "group_creation_failed", "session_refresh", "decryption_failure"]
STATES = {0: ("queued", "sending"), 1: ("failed", "failed"), 2: ("sent", "sent_obsolete"), 3: ("delivered", "delivered_obsolete"), 4: ("sent", "sent"), 5: ("queued", "pending")}
DELIVERY = ["failed", "sending", "skipped", "sent", "pending", "delivered", "read", "viewed"]
INFOKEY = "InfoMessageUserInfoKey"
DETAILS = [("previous_phone", "ChangePhoneNumberOld"), ("new_phone", "ChangePhoneNumberNew"), ("merged_phone", "ThreadMergePhoneNumber"),
           ("session_phone", "SessionSwitchoverPhoneNumber"), ("known_as_phone", "PhoneNumberDisplayNameBeforeLearningProfileName"),
           ("known_as_username", "UsernameDisplayNameBeforeLearningProfileName"), ("known_as", "SharedNameDisplayNameBeforeLearningProfileName")]
NOT_SHOWN = "row is a marker of the app, not a message (%s)"


def label(names, v):
    return names[v] if v is not None and 0 <= v < len(names) else None


def put(d, k, v):
    if v:
        d[k] = v


def recipients_of(env, c, raw):
    """[(Who, delivery number)] and raw.recipients."""
    b = c.blob("recipientAddressStates")
    if not b:
        return []
    o, st = opened(b, "NSDictionary")
    if st:
        raw["recipients_state"] = st
        return []
    out, lst = [], []
    pairs = list(zip(o.f["NS.keys"], o.f["NS.objects"]))
    for a, s in pairs[:MAX_LIST]:
        s = s.f
        state, at = s["state"], s.get("statusTimestamp")
        if at is None:
            for k, n in (("viewedTimestamp", 7), ("readTimestamp", 6), ("deliveryTimestamp", 5)):
                if s.get(k) is not None:
                    state, at = n, s[k]
                    break
        w, d = who(env, *addr_of(a))
        d = dict(d, delivery=label(DELIVERY, state) or state)
        put(d, "delivery_time", at)
        put(d, "delivery_error", s.get("errorCode"))
        out.append((w, state))
        lst.append(d)
    raw["recipients_total"] = len(pairs)
    if lst:
        raw["recipients"] = lst[:MAX_MEMBERS]
    return out


def same_person(a, b):
    """Whether two (service id, phone) are one person; None when that cannot be told."""
    if a[0] and b[0]:
        return a[0] == b[0]
    if a[1] and b[1]:
        return a[1] == b[1]
    return None


def quote_of(env, c, raw):
    b = c.blob("quotedMessage")
    if not b:
        return
    q = raw["quote"] = {}
    o, st = opened(b, "TSQuotedMessage")
    if st:
        q["state"] = st
        return
    f = o.f
    author = addr_of(f["authorAddress"]) if f.get("authorAddress") else ("", f.get("authorId") or "")
    q["author"] = who(env, *author)[1]
    if f.get("body"):
        q["body"] = cleaned(raw, "quote.body", f["body"].encode())
    put(q, "source", label([None, "local", "remote", "story"], f.get("bodySource")))
    if f.get("isGiftBadge"):
        q["type"] = "gift_badge"
    elif f.get("isPoll"):
        q["type"] = "poll"
    if f.get("isTargetMessageViewOnce"):
        q["view_once"] = True
    info = f.get("quotedAttachment") or (f["quotedAttachments"].f["NS.objects"] if f.get("quotedAttachments") else [None])[0]
    if info:
        put(q, "file_type", info.f.get("contentType"))
        put(q, "file_name", info.f.get("sourceFilename"))
    sent = f.get("timestamp")
    if not sent:
        q["target_state"] = "undecided"
        return
    q["quoted_sent"] = sent
    there = env.rows("model_TSInteraction", "timestamp", sent)
    lo = env.local
    hits, open_ = [], False
    for r in there:
        t = r["recordType"]
        if t not in MESSAGES:
            open_ = open_ or not (t in CALLROWS or t in SYSTEM or t in SCREEN)
            continue
        by = ((r["authorUUID"] or b"").decode(), (r["authorPhoneNumber"] or b"").decode()) if MESSAGES[t][0] == "in" else (lo.get("aci", ""), lo.get("phone", ""))
        s = same_person(author, by)
        open_ = open_ or s is None
        if s:
            hits.append(r)
    if len(there) > MAX_LIST:
        q["target_state"] = "too-many-candidates"
    elif open_:
        q["target_state"] = "undecided"
    elif len(hits) == 1:
        q["target_guid"] = hits[0]["uniqueId"].decode()
    else:
        q["target_state"] = "several" if hits else "not-stored"


PARTS = {1: "long_text", 2: "link_preview", 4: "sticker", 5: "shared_contact"}
CONTENT = ["invalid", "file", "image", "video", "animated_image", "audio"]
RENDER = [None, "voice_message", "borderless", "loop"]


def attachments_of(env, rid, c, raw, un):
    atts, detail, quoted, media = [], [], 0, False
    rows = env.rows("MessageAttachmentReference", "ownerRowId", rid)
    if len(rows) > MAX_LIST:
        raw["attachments_total"], rows = len(rows), rows[:MAX_LIST]
    rows.sort(key=lambda r: (r["orderInMessage"] if is_int(r["orderInMessage"]) else 0, r["rowid"]))
    for r in rows:
        rc = Cells(r, raw, un, "MessageAttachmentReference.")
        ot = rc.int("ownerType")
        if ot == 3:
            quoted += 1
            continue
        d, a = {}, {}
        aid = rc.int("attachmentRowId")
        put(d, "id", aid)
        if ot in PARTS:
            d["part_of"] = PARTS[ot]
        elif ot != 0:
            d["part_of"] = "unknown"
            put(d, "owner_type", ot)
        media = media or ot in (0, 4)
        row = env.row("Attachment", aid) if is_int(aid) else None
        ac = Cells(row or {}, raw, un, "Attachment.")
        put(a, "name", rc.text("sourceFilename"))
        put(a, "mime", rc.text("mimeType") or ac.text("mimeType"))
        put(a, "source_ref", ac.text("localRelativeFilePath"))
        size = ac.int("unencryptedByteCount")
        if size is None:
            size = rc.int("sourceUnencryptedByteCount")
        if size is not None and size >= 0:
            a["size"] = size
        d["file"] = "no-attachment-row" if row is None else "encrypted" if a.get("source_ref") else "not-stored"
        put(d, "content", label(CONTENT, ac.int("contentType")))
        put(d, "shown_as", label(RENDER, rc.int("renderingFlag")))
        for k, x, y in (("width", "cachedMediaWidthPixels", "sourceMediaWidthPixels"), ("height", "cachedMediaHeightPixels", "sourceMediaHeightPixels")):
            put(d, k, ac.int(x) or rc.int(y))
        put(d, "caption", rc.text("caption"))
        put(d, "sticker_id", rc.int("stickerId"))
        put(d, "view_once", rc.int("isViewOnce"))
        if ot == 1:
            raw["body_state"] = "the full text is in an attachment"
            for x in env.rows("BackupOversizeTextCache", "attachmentRowId", aid)[:1]:
                raw["full_text"], raw["full_text_source"] = cleaned(raw, "full_text", x["text"]), "BackupOversizeTextCache"
        atts.append(a)
        detail.append(d)
    b = c.blob("deprecated_attachmentIds") or c.blob("attachmentIds")
    if b:
        o, st = opened(b, "NSArray")
        put(raw, "legacy_attachments_state", st)
        missing = 0
        for u in o.f["NS.objects"] if o else []:
            hit = env.rows("model_TSAttachment", "uniqueId", u.encode())
            if len(hit) != 1:
                missing += 1
                continue
            lc = Cells(hit[0], raw, un, "model_TSAttachment.")
            a, d = {}, {"legacy_id": u}
            put(a, "name", lc.text("sourceFilename"))
            put(a, "mime", lc.text("contentType"))
            put(a, "source_ref", lc.text("localRelativeFilePath"))
            size = lc.int("byteCount")
            if size:
                a["size"] = size
            d["file"] = "unknown-form" if a.get("source_ref") else "not-stored"
            put(d, "caption", lc.text("caption"))
            media = True
            atts.append(a)
            detail.append(d)
        put(raw, "legacy_attachments_missing", missing)
    put(raw, "attachments", detail)
    put(raw, "quoted_attachments", quoted)
    return atts, media


def group_call(env, c):
    g = {}
    ident = c.text("creatorUuid")
    if ident:
        g["creator"] = who(env, ident, "")[1]
    e = c.int("hasEnded")
    if e is not None:
        g["ended"] = e != 0
    b = c.blob("joinedMemberUuids")
    if b:
        o, st = opened(b, "NSArray")
        if st:
            g["joined_state"] = st
        else:
            g["joined_total"] = len(o.f["NS.objects"])
    return g


def finish(raw, un):
    un.update(raw.pop("_unknown", {}))
    if un:
        raw["unknown_columns"] = un


def expect_message(r, env, remote, file, recovered=False):
    rid = r["rowid"]
    un = {}
    raw = {"source_table": "model_TSInteraction", "row_id": rid, "_unknown": un}
    c = Cells(r, raw, un)
    t = c.int("recordType")
    if t in SCREEN:
        return C.Unmapped(NOT_SHOWN % SCREEN[t])
    if t in CALLROWS and env.rows("CallRecord", "interactionRowId", rid):
        return None  # the call table has the call
    if t is not None:
        raw["type"] = t
    direction, lab = MESSAGES.get(t, ("unknown", CALLROWS.get(t) or SYSTEM.get(t)))
    put(raw, "type_label", lab)
    known = t in MESSAGES or t in CALLROWS or t in SYSTEM
    guid = c.text("uniqueId")
    when, times = c.time("timestamp"), {}
    for col, key in zip(MSG_TIMES, ("received", "server", "server_delivery")):
        v = c.int(col)
        if v:
            v = c.time(col)
            if v and (key != "received" or direction == "in"):
                times[key] = v
    c.kept(*MSG_KEPT)
    for col in MSG_TEXTS:
        put(raw, col, c.text(col))
    uid = c.text("uniqueThreadId")
    th, tw = thread_by_id(env, uid, raw)
    if t in CALLROWS:
        return call_row(env, r, c, raw, un, t, uid, tw, when, times, remote, file)
    p = {"channel": "signal", "service": "signal", "direction": direction, "guid": guid, "participants": []}
    if th:
        p["thread"] = th
    if direction == "in":
        w, raw["from"] = who(env, c.text("authorUUID"), c.text("authorPhoneNumber"))
        if w.addr:
            p["participants"] = [participant("from", w)]
        p["status"] = "received"
    elif direction == "out":
        rec = recipients_of(env, c, raw)
        if raw.get("thread_kind") == "contact":
            p["participants"] = [participant("to", tw)] if tw.addr else []
        else:
            p["participants"] = [participant("to", w) for w, _ in rec[:MAX_MEMBERS] if w.addr]
        s = c.int("storedMessageState")
        p["status"], sl = STATES.get(s, ("unknown", None))
        if s is not None:
            raw["state"] = s
        put(raw, "state_label", sl)
        if p["status"] == "sent" and any(5 <= x <= 7 for _, x in rec):
            p["status"] = "delivered"
    if not p["participants"]:
        p["participants_unknown"] = True
    rd = c.int("read")
    if t in MESSAGES and direction == "in" and rd in (0, 1):
        p["read"] = rd == 1
    elif rd is not None and direction != "out":
        raw["read"] = rd
    if t in SYSTEM:
        for col, k, names in (("messageType", "event", INFO), ("errorType", "error", ERRORS)):
            v = c.int(col)
            if v is not None:
                raw[k] = v
                put(raw, k + "_label", label(names, v))
        for col in MSG_EVENT:
            v = c.int(col)
            if v is not None:
                raw[col] = v
    details = {}
    b = c.blob("infoMessageUserInfo")
    if b:
        o, st = opened(b, "NSDictionary")
        put(raw, "details_state", st)
        kv = dict(zip(o.f["NS.keys"], o.f["NS.objects"])) if o else {}
        for k, key in DETAILS:
            if kv.get(INFOKEY + key):
                details[k] = cleaned(raw, "details." + k, kv[INFOKEY + key].encode())
        put(raw, "details", details)
    sa, st, emoji = c.text("storyAuthorUuidString"), c.int("storyTimestamp"), c.bytes("storyReactionEmoji")
    if sa or st:
        raw["story"] = {}
        if sa:
            raw["story"]["author"] = who(env, sa, "")[1]
        put(raw["story"], "sent", st)
    dele = None
    adm = env.row("AdminDelete", rid)
    if raw.get("editState") == 2:
        raw["revision_state"], dele = "superseded", "model_TSInteraction.editState"
        hit = env.rows("EditRecord", "pastRevisionId", rid)
        last = env.row("model_TSInteraction", hit[0]["latestRevisionId"]) if len(hit) == 1 else None
        if last:
            raw["latest_revision"] = last["uniqueId"].decode()
        else:
            raw["latest_revision_state"] = "not-stored"
    if raw.get("wasRemotelyDeleted", 0) > 0:
        dele = "model_TSInteraction.wasRemotelyDeleted"
    if adm:
        dele, raw["deleted_by"] = "AdminDelete.interactionId", who_row(env, adm["deleteAuthorId"])[1]
    if dele:
        p["deleted"] = {"source": dele}
    if raw.get("isViewOnceComplete", 0) > 0:
        raw["view_once_state"] = "viewed"
    quote_of(env, c, raw)
    atts, media = attachments_of(env, rid, c, raw, un)
    if atts:
        p["attachments"] = atts
    b = c.blob("bodyRanges")
    if b:
        o, st = opened(b, "MessageBodyRanges")
        put(raw, "mentions_state", st)
        n = o.f["mentionsCount"] if o else 0
        ms = []
        for i in range(n):
            v = o.f["mentions.range.%d" % i].f
            ms.append(dict(who(env, sid(o.f["mentions.uuid.%d" % i]), "")[1], start=v["NS.rangeval.location"], length=v["NS.rangeval.length"]))
        put(raw, "mentions", ms)
    out, text = "", None
    body = c.bytes("body")
    if body:
        if known:
            text = body
        else:
            raw["body_state"], raw["body_len"] = "not-shown-unknown-type", len(body)
    elif emoji:
        text = emoji
    b = c.blob("contactShare")
    if b:
        o, st = opened(b, "OWSContact")
        s = raw["shared_contact"] = {}
        put(s, "state", st)
        if o:
            nm = o.f["name"].f if o.f.get("name") else {}
            put(s, "name", joined(*(nm.get(k) for k in ("namePrefix", "givenName", "middleName", "familyName", "nameSuffix"))) or nm.get("nickname"))
            put(s, "organization", nm.get("organizationName"))
            for k, key, sub in (("phones", "phoneNumbers", "phoneNumber"), ("emails", "emails", "email")):
                put(s, k, [x.f[sub] for x in o.f[key].f["NS.objects"]] if o.f.get(key) else None)
            put(s, "note", o.f.get("note"))
            put(s, "service_id", o.f.get("aci"))
            out = s.get("name", "")
    b = c.blob("linkPreview")
    if b:
        o, st = opened(b, "OWSLinkPreview")
        s = raw["link_preview"] = {}
        put(s, "state", st)
        for k, key in (("url", "urlString"), ("title", "title"), ("about", "previewDescription")):
            put(s, k, o.f.get(key) if o else None)
    b = c.blob("messageSticker")
    if b:
        o, st = opened(b, "MessageSticker")
        s = raw["sticker"] = {}
        put(s, "state", st)
        put(s, "emoji", o.f.get("emoji") if o else None)
    if c.blob("giftBadge"):
        raw["gift_badge"] = True
    if details:
        out = "\n".join(details[k] for k, _ in DETAILS if k in details)
    elif raw.get("customMessage"):
        out = raw["customMessage"]
    if text:
        cl = C.clean(text, MAX_TEXT)
        set_body(p, cl)
        out, p["text_source"] = cl.text, "text"
    poll = env.rows("Poll", "interactionId", rid)
    if poll:
        pc = Cells(poll[0], raw, un, "Poll.")
        d = raw["poll"] = {}
        for k, col in (("ended", "isEnded"), ("multiple", "allowsMultiSelect")):
            v = pc.int(col)
            if v is not None:
                d[k] = v
        d["options"] = [cleaned(raw, "poll.option", o["option"]) for o in sorted(env.rows("PollOption", "pollId", poll[0]["rowid"]), key=lambda o: (o["optionIndex"], o["rowid"]))]
    p["kind"] = "unknown" if not known else "system" if t in SYSTEM or lab else "reaction" if emoji else "media" if media else "text" if out else "unknown"
    finish(raw, un)
    p["raw"] = raw
    return {"table": "model_TSInteraction", "rowid": rid, "file": file, "type": "message", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": dele is not None, "summary": None, "body": out, "payload": p}


# ------------------------------------------------------------------------------------------------ call
CALLTYPES = {1: ("in", "answered", "incoming"), 2: ("out", "answered", "outgoing"), 3: ("in", "missed", "incoming_missed"), 4: ("out", "unknown", "outgoing_incomplete"),
             5: ("in", "unknown", "incoming_incomplete"), 6: ("in", "missed", "missed_identity_changed"), 7: ("in", "rejected", "incoming_declined"),
             8: ("out", "unknown", "outgoing_missed"), 9: ("in", "answered", "answered_elsewhere"), 10: ("in", "rejected", "declined_elsewhere"),
             11: ("in", "missed", "busy_elsewhere"), 12: ("in", "missed", "missed_do_not_disturb"), 13: ("in", "missed", "missed_blocked_contact")}
CALL_MAPPED = ["type", "direction", "status", "callId", "interactionRowId", "threadRowId", "callLinkRowId", "unreadStatus", "callBeganTimestamp", "timestamp",
               "callEndedTimestamp", "groupCallRingerAci"]
ONE = {0: ("pending", None), 1: ("accepted", "answered"), 2: ("not_accepted", None), 3: ("incoming_missed", "missed")}
MANY = {4: ("generic", None), 5: ("joined", "answered"), 6: ("ringing_accepted", None), 7: ("ringing_declined", "rejected"), 8: ("ringing_missed", "missed"),
        9: ("ringing", None), 10: ("ringing_missed_notification_profile", "missed")}
LINK = {11: ("generic", None), 12: ("joined", "answered")}


def call_row(env, r, c, raw, un, t, uid, tw, when, times, remote, file):
    """The call of a conversation row that no CallRecord names (R14)."""
    p = {"direction": "unknown", "outcome": "unknown", "service": "signal", "kind": "unknown"}
    raw["call_source"] = "interaction-row"
    put(raw, "thread_id", uid)
    rd = c.int("read")
    if rd is not None:
        raw["read"] = rd
    if t == 20:
        v = c.int("callType")
        if v is not None:
            raw["call_type"] = v
        if v in CALLTYPES:
            p["direction"], p["outcome"], raw["call_type_label"] = CALLTYPES[v]
        p["kind"] = {0: "voice", 1: "video"}.get(c.int("offerType"), "unknown")
    else:
        put(raw, "group_call", group_call(env, c))
    put(p, "address", tw.addr)
    finish(raw, un)
    p["raw"] = raw
    return {"table": "model_TSInteraction", "rowid": r["rowid"], "file": file, "type": "call", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": False, "summary": None, "body": "", "payload": p}


def expect_call(r, env, remote, file):
    un = {}
    raw = {"source_table": "CallRecord", "row_id": r["rowid"], "_unknown": un}
    c = Cells(r, raw, un)
    p = {"service": "signal"}
    put(raw, "call_id", c.text("callId"))
    t, d, s = c.int("type"), c.int("direction"), c.int("status")
    for k, v in (("type", t), ("direction", d), ("status", s)):
        if v is not None:
            raw[k] = v
    p["direction"] = {0: "in", 1: "out"}.get(d, "unknown")
    p["kind"] = {0: "voice", 1: "video"}.get(t, "unknown")
    put(raw, "type_label", label(["audio", "video", "group", "call_link"], t))
    sl, outcome = {0: ONE, 1: ONE, 2: MANY, 3: LINK}.get(t, {}).get(s, (None, None))
    if p["direction"] == "in" and (sl == "not_accepted" or sl == "ringing_accepted"):
        outcome = "rejected" if sl == "not_accepted" else "answered"
    put(raw, "status_label", sl)
    p["outcome"] = outcome or "unknown"
    began = "callBeganTimestamp" if "callBeganTimestamp" in r else "timestamp"
    when, end = c.time(began), None
    if c.int("callEndedTimestamp"):
        end = c.time("callEndedTimestamp")
        if not when or r["callEndedTimestamp"] < r[began]:
            end = None
    u = c.int("unreadStatus")
    if p["direction"] == "in" and u in (0, 1):
        p["read"] = u == 0
    b = c.blob("groupCallRingerAci")
    if b:
        if len(b) == 16:
            raw["ringer"] = who(env, sid(b), "")[1]
        else:
            raw["ringer"] = {"state": "unreadable-id"}
    tid = c.int("threadRowId")
    if tid is not None:
        tr = env.row("model_TSThread", tid)
        if tr is None:
            raw["thread_state"] = "no-thread-row"
        else:
            th, w = thread_of(env, tr, raw)
            raw["thread_id"] = th["id"]
            put(raw, "thread_title", th.get("title"))
            put(p, "address", w.addr)
    iid = c.int("interactionRowId")
    if iid is not None:
        raw["interaction_id"] = iid
        i = env.row("model_TSInteraction", iid)
        if i is None:
            raw["interaction_state"] = "no-interaction-row"
        else:
            ic = Cells(i, raw, un, "model_TSInteraction.")
            put(raw, "interaction_guid", ic.text("uniqueId"))
            v = ic.int("callType")
            if v in CALLTYPES:
                raw["interaction_call_type"] = CALLTYPES[v][2]
            if ic.int("recordType") == 65:
                put(raw, "group_call", group_call(env, ic))
    lid = c.int("callLinkRowId")
    if lid is not None:
        lk = env.row("CallLink", lid)
        o = raw["call_link"] = {"id": lid}
        if lk is None:
            o["state"] = "no-link-row"
        else:
            lc = Cells(lk, raw, un, "CallLink.")
            put(o, "name", lc.text("name"))
            for k in ("revoked", "expiration", "adminDeletedAtTimestampMs"):
                v = lc.int(k)
                if v is not None:
                    o[k] = v
    finish(raw, un)
    p["raw"] = raw
    return {"table": "CallRecord", "rowid": r["rowid"], "file": file, "type": "call", "source_path": remote, "time": when, "time_end": end,
            "times": {}, "deleted": False, "summary": None, "body": "", "payload": p}


# ------------------------------------------------------------------------------------------------ reaction
NEW_REACTION = ["messageId", "reactorId", "emoji", "sentTimestamp", "threadId", "isRead"]
OLD_REACTION = ["uniqueId", "uniqueMessageId", "emoji", "reactorUUID", "reactorE164", "sentAtTimestamp", "receivedAtTimestamp", "read"]


def expect_reaction(r, env, remote, old):
    un = {}
    table = "model_OWSReaction" if old else "Reaction"
    raw = {"source_table": table, "_unknown": un}
    c = Cells(r, raw, un)
    p = {"channel": "signal", "service": "signal", "kind": "reaction", "direction": "unknown", "participants": []}
    times = {}
    if old:
        p["guid"] = "reaction:" + c.text("uniqueId")
        w, raw["from"] = who(env, c.text("reactorUUID"), c.text("reactorE164"))
        when = c.time("sentAtTimestamp")
        v = c.time("receivedAtTimestamp")
        put(times, "received", v)
        target = env.rows("model_TSInteraction", "uniqueId", c.bytes("uniqueMessageId"))[:1]
        p["target_guid"] = c.text("uniqueMessageId")
        rd = c.int("read")
    else:
        p["guid"] = "reaction:%d" % r["rowid"]
        w, raw["from"] = who_row(env, c.int("reactorId"))
        when = c.time("sentTimestamp")
        mid = c.int("messageId")
        raw["message_row_id"] = mid
        target = [x for x in [env.row("model_TSInteraction", mid)] if x]
        if target:
            p["target_guid"] = target[0]["uniqueId"].decode()
        rd = c.int("isRead")
    if rd is not None:
        raw["read"] = rd
    if raw["from"].get("local_user"):
        p["direction"] = "out"
    elif w.addr and env.local.get("aci") and raw["from"].get("aci"):
        p["direction"] = "in"
    if w.addr:
        p["participants"] = [participant("from", w)]
    else:
        p["participants_unknown"] = True
    if target:
        th, _ = thread_by_id(env, target[0]["uniqueThreadId"].decode(), raw)
        p["thread"] = th
    else:
        raw["target_state"] = "no-message-row"
        if not old:
            tr = env.row("model_TSThread", c.int("threadId"))
            if tr:
                p["thread"] = thread_of(env, tr, raw)[0]
    b, out = c.bytes("emoji"), ""
    if b:
        cl = C.clean(b, MAX_TEXT)
        set_body(p, cl)
        out, p["text_source"] = cl.text, "text"
    finish(raw, un)
    p["raw"] = raw
    return {"table": table, "rowid": r["rowid"], "file": "any", "type": "message", "source_path": remote, "time": when, "time_end": None,
            "times": times, "deleted": False, "summary": None, "body": out, "payload": p}


# ------------------------------------------------------------------------------------------------ recipient
REC_MAPPED = ["recipientPhoneNumber", "recipientUUID", "pni", "status", "blockedAtMs", "unregisteredAtTimestamp"]
NOBODY = "recipient row has no address and no name"


def expect_recipient(r, env, remote, file):
    w, d = describe(env, {}, r)
    if not w.addr:
        return C.Unmapped("recipient row has no readable address or name" if d["state"] == "address-unreadable" else NOBODY)
    raw, un = {"source_table": "model_SignalRecipient"}, {}
    c = Cells(r, raw, un)
    p = {"source_id": str(r["rowid"]), "raw": raw}
    for k in ("name_source", "local_user", "address_book_state", "text_flags", "unknown_columns"):
        put(raw, "person_" + k if k in ("text_flags", "unknown_columns") else k, d.get(k))
    put(p, "display_name", w.name)
    if d.get("phone"):
        p["phones"] = [{"value": d["phone"]}]
    ims = [{"value": d[k], "kind": "signal_" + k} for k in ("aci", "pni", "username") if d.get(k)]
    put(p, "ims", ims)
    names = dict(names_of(env, dict(d), r["rowid"], {}))
    put(raw, "names", names)
    n = env.row("NicknameRecord", r["rowid"])
    if n:
        put(raw, "note", Cells(n, raw, un, "NicknameRecord.").text("note"))
    prof = of_person(env, "model_OWSUserProfile", d) or (env.rows("model_OWSUserProfile", "recipientPhoneNumber", b"kLocalProfileUniqueId")[:1] if d.get("local_user") else [])
    for x in prof:
        pc = Cells(x, raw, un, "model_OWSUserProfile.")
        put(raw, "about", pc.text("bio"))
        put(raw, "about_emoji", pc.text("bioEmoji"))
    c.kept("status", "blockedAtMs", "unregisteredAtTimestamp")
    put(raw, "status_label", {1: "whitelisted", 2: "blocked"}.get(raw.get("status")))
    lines = []
    for x in [w.name] + [d.get(k) for k in ("phone", "aci", "pni", "username")] + [names.get(k) for k in ("nickname", "address_book", "profile", "username", "contact_card")] + [raw.get("about"), raw.get("note")]:
        if x and x not in lines:
            lines.append(x)
    finish(raw, un)
    return {"table": "model_SignalRecipient", "rowid": r["rowid"], "file": file, "type": "contact", "source_path": remote, "time": None, "time_end": None,
            "times": {}, "deleted": False, "summary": None, "body": "\n".join(lines), "payload": p}


# ------------------------------------------------------------------------------------------------ the rows
def U(n):  # noqa: N802
    return "0000000A-0000-4000-8000-%012d" % n


GID, GID1 = bytes(range(32)), bytes(range(16))
GTHREAD = "gAAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="


def Addr(n=None, phone=None, pni=False):  # noqa: N802
    b = b"\x01" + uuid_bytes(U(n)) if pni else Uuid(U(n)) if n else None
    return Obj("SignalServiceKit.SignalServiceAddress", backingUuid=b, backingPhoneNumber=phone)


def State(state, at=None, **kw):  # noqa: N802
    f = dict(state=state, wasSentByUD=True, **kw)
    if at is not None:
        f["statusTimestamp"] = at
    return Obj("SignalServiceKit.TSOutgoingMessageRecipientState", **f)


def sent_to(*pairs):
    return archive(Dict(*pairs))


def group_model(name, states=None, about=None, cls="TSGroupModelV2", membership=True):
    if states is None:
        states = json.dumps([{"backingUuid": U(1)}, {"typeKey": 0, "role": 1}, {"backingUuid": U(2)}, {"typeKey": 0, "role": 0},
                             {"backingPhoneNumber": "+15550000003", "backingUuid": None}, {"typeKey": 0, "role": 0},
                             {"backingUuid": "PNI:" + U(104)}, {"typeKey": 1, "role": 0, "addedByUuid": U(1)}, {"backingUuid": U(77)}, {"typeKey": 2}])
    m = Obj("SignalServiceKit.GroupMembership", memberStates=states.encode() if isinstance(states, str) else None, bannedMembers=Dict((Uuid(U(66)), 5)))
    if isinstance(states, Obj):
        m = Obj("SignalServiceKit.GroupMembership", memberStateMap=states)
    return archive(Obj(cls, groupId=GID, groupName=name, descriptionText=about, membership=m if membership else None, secretParamsData=KEYS["group"], revision=Inline(3)))


def ranges(*ms):
    f = {"mentionsCount": Inline(len(ms)), "stylesCount": Inline(0)}
    for i, (n, at, size) in enumerate(ms):
        f["mentions.uuid.%d" % i] = Uuid(U(n))
        f["mentions.range.%d" % i] = Obj("NSValue", **{"NS.special": Inline(4), "NS.rangeval.location": Inline(at), "NS.rangeval.length": Inline(size)})
    return Obj("SignalServiceKit.MessageBodyRanges", **f)


def quoting(author, sent, body, **kw):
    return archive(Obj("TSQuotedMessage", authorAddress=author, timestamp=sent, body=body, **dict(dict(bodySource=1, isGiftBadge=False, isPoll=False, isTargetMessageViewOnce=False), **kw)))


def key(i, prefix="M"):
    return "%s0000000-0000-4000-8000-%012d" % ("0A" if prefix == "M" else "0B", i)


def msg(i, typ, thread=1, body=None, author=None, **kw):
    r = dict(id=i, recordType=typ, uniqueId=key(i), timestamp=T + i * 1000, receivedAtTimestamp=T + i * 1000 + 250, uniqueThreadId={1: key(1, "T"), 2: GTHREAD}.get(thread, key(thread, "T")), body=body)
    if typ == 19:
        r.update(authorUUID=U(author or 2), read=1, serverTimestamp=T + i * 1000 + 100, serverDeliveryTimestamp=T + i * 1000 + 200, serverGuid=key(i + 500))
    if typ == 21:
        r.update(storedMessageState=4, recipientAddressStates=sent_to((Addr(2), State(3, T + i * 1000 + 50))))
    r.update(kw)
    return r


def account(new):
    enc = (lambda s: s) if new else (lambda s: archive(s))
    col = "TSStorageUserAccountCollection"
    return [dict(KEY="TSStorageRegisteredUUIDKey", collection=col, VALUE=enc(U(1))), dict(KEY="TSStorageRegisteredNumberKey", collection=col, VALUE=enc("+15550000001")),
            dict(KEY="TSAccountManager_RegisteredPNIKey", collection=col, VALUE=enc(U(101))), dict(KEY="TSStorageRegisteredUUIDKey", collection="other", VALUE=enc(U(9)))]


def rows_of(new, invalid=False):
    """Every row. invalid: with texts that are no UTF-8 (the page walker of the recovery oracle reads none)."""
    bad = C.Raw(b"bad \xff\x00 bytes") if invalid else "bad bytes"
    pk = KEYS["profile"]
    t = {
        "keyvalue": account(new),
        "model_SignalRecipient": [
            dict(id=1, recipientPhoneNumber="+15550000001", recipientUUID=U(1), pni="PNI:" + U(101)),
            dict(id=2, recipientPhoneNumber="+15550000002", recipientUUID=U(2), pni="PNI:" + U(102), status=1),
            dict(id=3, recipientPhoneNumber="+15550000003", recipientUUID=U(3)),
            dict(id=4, pni="PNI:" + U(104), status=2, blockedAtMs=T),
            dict(id=5),
            dict(id=6, recipientUUID=U(6), unregisteredAtTimestamp=T),
            dict(id=7, recipientPhoneNumber=b"\x01\x02"),
            dict(id=8, recipientUUID=U(8), recipientPhoneNumber="+15550000008"),
        ],
        "model_SignalAccount": [
            dict(id=1, recordType=30, uniqueId=key(1), recipientUUID=U(2), recipientPhoneNumber="+15550000002", givenName="Ann", familyName="Smith", fullName="Ann Smith",
                 contact=None if new else archive(Obj("Contact", firstName="Ann", lastName="Smith", fullName="Ann Smith", nickname=""))),
            dict(id=2, recordType=30, uniqueId=key(2), recipientPhoneNumber="+15550000003", contact=archive(Obj("Contact", firstName="Bob", lastName="Brown", fullName="", nickname=""))),
            dict(id=3, recordType=30, uniqueId=key(3), recipientUUID=U(8), contact=b"no archive"),
        ],
        "model_OWSUserProfile": [
            dict(id=1, recordType=41, uniqueId=key(1), recipientPhoneNumber="kLocalProfileUniqueId", profileName="Sam", familyName="Self", profileKey=pk),
            dict(id=2, recordType=41, uniqueId=key(2), recipientUUID=U(2), profileName="Annie", bio="Busy", bioEmoji="\U0001F41D", profileKey=pk),
            dict(id=3, recordType=41, uniqueId=key(3), recipientUUID=U(6), profileName=C.Raw(b"Di\x00na\xff") if invalid else "Dina", profileKey=pk),
        ],
        "UsernameLookupRecord": [dict(aci=uuid_bytes(U(6)), username="dina.42")],
        "NicknameRecord": [dict(recipientRowID=2, givenName="Ann from", familyName="work", note="met in May")],
        "AciContactShareName": [dict(recipientRowID=8, givenName="Hal", familyName="Card")],
        "model_TSThread": [
            dict(id=1, recordType=27, uniqueId=key(1, "T"), contactUUID=U(2), contactPhoneNumber="+15550000002", messageDraft="unsent words"),
            dict(id=2, recordType=26, uniqueId=GTHREAD, groupModel=group_model("Hikers", about="On Sundays")),
            dict(id=3, recordType=27, uniqueId=key(3, "T"), contactUUID=U(1), contactPhoneNumber="+15550000001"),
            dict(id=4, recordType=26, uniqueId=key(4, "T"), groupModel=group_model("cut")[:-40]),
            dict(id=5, recordType=26, uniqueId=key(5, "T"), groupModel=group_model("Broken list", states='[{"backingUuid":')),
            dict(id=6, recordType=26, uniqueId=key(6, "T"), groupModel=archive(Obj("TSGroupModel", groupId=GID1, groupName="Old group", groupMembers=Arr(Addr(1), Addr(None, "+15550000003"))))),
            dict(id=7, recordType=26, uniqueId=key(7, "T"), groupModel=group_model("Legacy states", states=Dict(
                (Addr(1), Obj("_TtCC16SignalServiceKit15GroupMembership11MemberState", isPending=False, role=1)),
                (Addr(2), Obj("_TtCC16SignalServiceKit15GroupMembership11MemberState", isPending=True, role=0))))),
            dict(id=8, recordType=80, uniqueId="00000000-0000-5000-8000-00000000000A"),
            dict(id=9, recordType=26, uniqueId=key(9, "T")),
            dict(id=10, recordType=26, uniqueId=key(10, "T"), groupModel=group_model("No membership", membership=False)),
            dict(id=11, recordType=26, uniqueId=key(11, "T"), groupModel=archive(Obj("TSGroupModel", groupId=GID1, groupName="Old, damaged", groupMembers=Arr(Addr(1), Obj("Other"))))),
            dict(id=12, recordType=26, uniqueId=key(12, "T"), groupModel=group_model("Odd role", states=json.dumps([{"backingUuid": U(1)}, {"typeKey": 0, "role": 7}]))),
        ],
        "GroupRecord": [dict(rowId=1, groupId=GID, threadId=2, masterKey=KEYS["master"])],
    }
    hi = "Hi Sam"
    m = [
        msg(1, 19, body=hi),
        msg(2, 21, body="Hello Ann", recipientAddressStates=sent_to((Addr(2), State(6, T + 3000)))),
        msg(3, 21, body="not through", storedMessageState=1, mostRecentFailureText="no network", recipientAddressStates=sent_to((Addr(2), State(0, T + 3100, errorCode=777)))),
        msg(4, 21, body="on its way", storedMessageState=0, recipientAddressStates=sent_to((Addr(2), State(1, T + 4000)))),
        msg(5, 19, read=0),
        msg(6, 19, isViewOnceMessage=1, isViewOnceComplete=1),
        msg(7, 21, body="yes, that", quotedMessage=quoting(Addr(2), T + 1000, hi)),
        msg(8, 19, body="no such quote", quotedMessage=quoting(Addr(3), T + 777, "gone", bodySource=2, isPoll=True,
                                                              quotedAttachment=Obj("OWSAttachmentInfo", contentType="image/png", sourceFilename="a.png"))),
        msg(9, 21, 2, "to the group", recipientAddressStates=sent_to((Addr(2), State(5, T + 9500)), (Addr(None, "+15550000003"), State(3, T + 9100)), (Addr(77), State(4, 0)), (Addr(104, pni=True), State(2, T + 9000)))),
        msg(10, 19, 2, "hi \ufffc see you", bodyRanges=archive(ranges((3, 3, 1)))),
        msg(11, 19, 2, "from nobody we know", author=77),
        msg(12, 19, 2, "by number only", authorUUID=None, authorPhoneNumber="+15550000003"),
        msg(13, 19, body="first version", editState=2),
        msg(14, 19, body="second version", editState=1),
        msg(15, 19, body="a long text, cut"),
        msg(16, 21, messageSticker=archive(Obj("MessageSticker", emoji="\U0001F600", info=Obj("StickerInfo", packId=b"p", packKey=KEYS["pack"], stickerId=3)))),
        msg(17, 19, 2, wasRemotelyDeleted=1, author=3),
        msg(18, 19, 2, wasRemotelyDeleted=1),
        msg(19, 21, 3, "note to self", recipientAddressStates=sent_to((Addr(1), State(6, T + 19000)))),
        msg(20, 19, body=bad, timestamp=0, serverTimestamp=12345),
        msg(21, 19, body="timed", expiresInSeconds=60, expireStartedAt=T + 22000, expiresAt=T + 82000),
        msg(22, 10, messageType=14, infoMessageUserInfo=archive(Dict((INFOKEY + "ChangePhoneNumberOld", "+15550000022"), (INFOKEY + "ChangePhoneNumberNew", "+15550000002")))),
        msg(23, 10, 2, messageType=3, infoMessageUserInfo=archive(Dict((INFOKEY + "NewGroupModel", Obj("TSGroupModelV2", secretParamsData=KEYS["group"])))), read=0),
        msg(24, 10, messageType=99, customMessage="something the app wrote"),
        msg(25, 9, errorType=7, read=1),
        msg(26, 28, configurationIsEnabled=0, configurationDurationSeconds=0),
        msg(27, 4), msg(28, 5),
        msg(29, 70, 2, errorType=11),
        msg(30, 81, 8, "What is new", read=0),
        msg(31, 97, body="secret of an unknown kind"),
        msg(32, 19, 2, "Where to?", isPoll=1),
        msg(33, 19, giftBadge=archive(Obj("OWSGiftBadge", redemptionCredential=KEYS["admin"]))),
        msg(34, 79, archivedPaymentInfo=archive(Obj("TSArchivedPaymentInfo", amount="1")), storedMessageState=4),
        msg(35, 75),
        msg(36, 19, storyAuthorUuidString=U(1), storyTimestamp=T + 5, storyReactionEmoji="\U0001F525"),
        msg(37, 19, body="about your story", storyAuthorUuidString=U(1), storyTimestamp=T + 5),
        msg(38, 19, contactShare=archive(Obj("OWSContact", name=Obj("OWSContactName", givenName="Eve", familyName="Adams", organizationName="Org"),
                                             phoneNumbers=Arr(Obj("OWSContactPhoneNumber", phoneNumber="+15550000099", phoneType=1)), emails=Arr(), note="n", aci=None))),
        msg(39, 19, body="look: https://example.test", linkPreview=archive(Obj("SignalServiceKit.OWSLinkPreview", urlString="https://example.test", title="T", previewDescription="D"))),
        msg(40, 20, callType=3, offerType=0, read=1),
        msg(41, 20, callType=2, offerType=1),
        msg(42, 65, 2, eraId="e", hasEnded=1, creatorUuid=U(2), joinedMemberUuids=archive(Arr(U(1), U(2)))),
        msg(43, 65, 2, eraId="f", hasEnded=0, creatorUuid=U(77)),
        msg(44, 20, 77, callType=44),
        msg(45, 21, 4, "to a group that cannot be read", recipientAddressStates=b"no archive"),
        msg(46, 21, 5, "to a group with a broken list", recipientAddressStates=archive(Arr())),
        msg(47, 19, 6, "in an old group", author=3),
        msg(48, 19, 7, "in a group with old states"),
        msg(49, 19, 77, "no thread row"),
        msg(50, 19, 9, "a group without a model", authorUUID=None),
        msg(51, 19, 10, "a group without members"),
        msg(52, 19, body=C.Blob(b"\x00\x01"), receivedAtTimestamp="late"),
        msg(53, 21, body="in the old form", recipientAddressStates=sent_to((Addr(2), State(3, readTimestamp=T + 53500, deliveryTimestamp=T + 53400)))),
        msg(54, 19, body="broken parts", quotedMessage=b"x", bodyRanges=b"x", contactShare=b"x", linkPreview=archive(Arr()), messageSticker=b"x"),
        msg(55, 19, body="deleted and superseded", editState=2, wasRemotelyDeleted=1),
        msg(56, 21, body="quotes myself", quotedMessage=quoting(None, T + 2000, "Hello Ann", authorId="+15550000001")),
        msg(57, 21, storedMessageState=None, hasLegacyMessageState=1, body="no state"),
        msg(58, 20, callType=1, offerType=0),
        msg(59, 21, body="with an old file", **({} if new else {"attachmentIds": archive(Arr("old-1", "old-2"))})),
        msg(63, 19, 2, "the number is somebody else's now", author=6, authorPhoneNumber="+15550000002"),
        msg(64, 19, 11, "in an old group with a damaged list"),
        msg(65, 19, body="quotes what this parser does not know", quotedMessage=quoting(Addr(2), T + 31000, "?")),
        msg(66, 13, verificationState=2),
        msg(67, 19, 12, "in a group with an unknown role"),
        msg(68, 21, body="an old state", storedMessageState=None, legacyMessageState=2, legacyWasDelivered=1),
    ]
    t["model_TSInteraction"] = m
    t["EditRecord"] = [dict(id=1, latestRevisionId=14, pastRevisionId=13)]
    t["AdminDelete"] = [dict(interactionId=18, deleteAuthorId=1)]
    t["Poll"] = [dict(id=1, interactionId=32, isEnded=0, allowsMultiSelect=1)]
    t["PollOption"] = [dict(id=1, pollId=1, option="Lake", optionIndex=1), dict(id=2, pollId=1, option="Hill", optionIndex=0)]
    t["PollVote"] = [dict(id=1, optionId=1, voteAuthorId=2, voteCount=1, voteState=1)]
    sec = dict(encryptionKey=KEYS["file"] * 2, transitEncryptionKey=KEYS["transit"])
    t["Attachment"] = [
        dict(sec, id=1, mimeType="image/jpeg", unencryptedByteCount=1234, encryptedByteCount=1400, localRelativeFilePath="AB/AB000000-1", contentType=2, cachedMediaWidthPixels=640, cachedMediaHeightPixels=480),
        dict(sec, id=2, mimeType="audio/aac", unencryptedByteCount=99, localRelativeFilePath="AC/AC000000-2", contentType=5),
        dict(sec, id=3, mimeType="image/jpeg"), dict(sec, id=4, mimeType="text/x-signal-plain", unencryptedByteCount=9000, localRelativeFilePath="AD/AD000000-4"),
        dict(sec, id=5, mimeType="image/webp"), dict(sec, id=6, mimeType="image/png", localRelativeFilePath="AE/AE000000-6"),
    ]
    t["MessageAttachmentReference"] = [
        dict(ownerType=0, ownerRowId=5, attachmentRowId=1, orderInMessage=1, sourceFilename="beach.jpg", caption="At the beach", mimeType="image/jpeg"),
        dict(ownerType=0, ownerRowId=5, attachmentRowId=2, orderInMessage=0, renderingFlag=1),
        dict(ownerType=3, ownerRowId=7, attachmentRowId=3),
        dict(ownerType=1, ownerRowId=15, attachmentRowId=4),
        dict(ownerType=4, ownerRowId=16, attachmentRowId=5, stickerId=3, stickerPackId=b"p"),
        dict(ownerType=2, ownerRowId=39, attachmentRowId=6),
        dict(ownerType=5, ownerRowId=38, attachmentRowId=99, sourceUnencryptedByteCount=7, sourceMediaWidthPixels=10),
        dict(ownerType=42, ownerRowId=1, attachmentRowId=3),
    ]
    t["BackupOversizeTextCache"] = [dict(id=1, attachmentRowId=4, text="a long text, cut here no more")]
    t["model_TSAttachment"] = [dict(id=1, recordType=3, uniqueId="old-1", contentType="image/png", byteCount=55, sourceFilename="old.png", localRelativeFilePath="x/old.png", encryptionKey=KEYS["file"])]
    t["CallLink"] = [dict(id=1, roomId=b"r" * 32, rootKey=KEYS["link"][:16], adminPasskey=KEYS["admin"], name="Weekly", revoked=0, expiration=T + 90000)]
    call = lambda i, typ, d, s, inter=None, thread=1, end=0, **kw: dict(dict(  # noqa: E731
        id=i, callId=str(2**63 + i), interactionRowId=inter, threadRowId=thread, type=typ, direction=d, status=s, unreadStatus=0,
        callBeganTimestamp=T + 60000 + i * 1000, timestamp=T + 60000 + i * 1000, callEndedTimestamp=end), **kw)
    t["CallRecord"] = [
        call(1, 1, 1, 1, 41, end=T + 90000), call(2, 2, 0, 6, 42, 2, groupCallRingerAci=uuid_bytes(U(2))), call(3, 0, 0, 3, 58, unreadStatus=1),
        call(4, 0, 0, 2, 999), call(5, 0, 1, 2, None, 77, end=T), call(6, 2, 1, 6, None, 2, groupCallRingerAci=b"short"), call(8, 9, 7, 44),
    ]
    if new:
        t["CallRecord"] += [call(7, 3, 1, 12, None, None, callLinkRowId=1), call(9, 3, 0, 11, None, None, callLinkRowId=5)]
    t["DeletedCallRecord"] = [dict(id=1, callId="5", threadRowId=1, deletedAtTimestamp=T)]
    t["Reaction"] = [dict(id=1, messageId=1, reactorId=1, threadId=1, emoji="\U0001F44D", sentTimestamp=T + 5000, isRead=1),
                     dict(id=2, messageId=10, reactorId=2, threadId=2, emoji="\u2764\ufe0f", sentTimestamp=T + 6000, isRead=0),
                     dict(id=3, messageId=9999, reactorId=99, threadId=2, emoji="?", sentTimestamp=0)]
    t["model_OWSReaction"] = [dict(id=1, recordType=5, uniqueId="r1", emoji="\U0001F44D", reactorUUID=U(1), sentAtTimestamp=T + 5000, receivedAtTimestamp=T + 5100, uniqueMessageId=key(1), read=1),
                              dict(id=2, recordType=5, uniqueId="r2", emoji="!", reactorE164="+15550000003", sentAtTimestamp=T + 6000, receivedAtTimestamp=T + 6100, uniqueMessageId=key(9999))]
    t["model_StoryMessage"] = [dict(id=1, recordType=74, uniqueId="s1", timestamp=T, authorUuid=U(2), direction=0, manifest=b"{}", attachment=b"{}")]
    t["MessageSendLog_Payload"] = [dict(payloadId=1, plaintextContent=b"copy", sentTimestamp=T, uniqueThreadId=key(1, "T"))]
    t["model_TSMention"] = [dict(id=1, recordType=49, uniqueId="m1", uniqueMessageId=key(10), uniqueThreadId=GTHREAD, uuidString=U(3))]
    t["grdb_migrations"] = [dict(identifier="createInitialSchema"), dict(identifier="addReaction")]
    for name in ("model_SignalRecipient",):
        for r in t[name]:
            r.update(recordType=31, uniqueId=key(r["id"]))
    if not new:
        for r in m:
            if r["id"] == 42:
                r["hasEnded"] = 1
    return t


# ------------------------------------------------------------------------------------------------ the oracle
UNMAPPED = ("DeletedCallRecord", "MessageSendLog_Payload", "PollVote", "model_StoryMessage", "model_TSMention")
TABLES = tuple(dict.fromkeys(CLAIMED + ("keyvalue", "model_SignalAccount", "model_OWSUserProfile", "UsernameLookupRecord", "NicknameRecord", "AciContactShareName", "model_TSThread",
                                        "EditRecord", "AdminDelete", "Poll", "PollOption", "Attachment", "MessageAttachmentReference", "BackupOversizeTextCache",
                                        "model_TSAttachment", "CallLink", "Reaction", "model_OWSReaction") + UNMAPPED))


def env_of(files):
    return Env(C.engine_view(files, TABLES))


COLUMNS = {}


def oracle(files, ddl, variant, remote):
    exp = C.expect_header(FAMILY, variant, ddl)
    env = env_of(files)
    path, file = (remote, "db") if set(files) == {"db"} else ("", "any")
    every = {t: [r for _, r in sorted(env.t.get(t.lower(), {}).items())] for t in CLAIMED + ("Reaction", "model_OWSReaction")}
    notes, unmapped = exp["notes"], {}
    odd = 0

    def take(table, rowid, e):
        if isinstance(e, C.Unmapped):
            exp["warnings"].append({"table": table, "rowid": rowid, "contains": e.reason})
            unmapped[table] = unmapped.get(table, 0) + 1
        elif e:
            exp["records"].append(dict(e, file=file))
    for r in every["model_SignalRecipient"]:
        take("model_SignalRecipient", r["rowid"], expect_recipient(r, env, path, file))
    for r in every["model_TSInteraction"]:
        take("model_TSInteraction", r["rowid"], expect_message(r, env, path, file))
        t = r["recordType"]
        odd += not (t in MESSAGES or t in CALLROWS or t in SYSTEM or t in SCREEN)
    for r in every["CallRecord"]:
        take("CallRecord", r["rowid"], expect_call(r, env, path, file))
    for t in ("Reaction", "model_OWSReaction"):
        for r in every[t]:
            take(t, r["rowid"], expect_reaction(r, env, path, t != "Reaction"))
    if odd:
        exp["warnings"].append({"locator": "sqlite:table=model_TSInteraction", "contains": "%d message rows have a type this parser does not know" % odd})
    for t, n in unmapped.items():
        notes["unmapped_rows." + t] = str(n)
    notes["database_directory"] = remote.rsplit("/", 2)[1]
    lo = env.local
    notes["local_user"] = lo.get("phone") or lo.get("aci") or ("unknown: the account entries cannot be read" if lo.get("unreadable") else "unknown: no account entry")
    have = sorted(t for t in UNMAPPED if t.lower() in env.t)
    if have:
        notes["unmapped_tables"] = ",".join(have)
    for t, k in (("model_StoryMessage", "stories"), ("DeletedCallRecord", "deleted_call_records")):
        if t.lower() in env.t:
            notes[k] = str(len(env.t[t.lower()]))
    for t, mapped, req in (("model_SignalRecipient", REC_MAPPED, REC_MAPPED[:2]), ("model_TSInteraction", MSG_MAPPED, MSG_REQ), ("CallRecord", CALL_MAPPED, CALL_MAPPED[:3]),
                           ("Reaction", NEW_REACTION, NEW_REACTION[:4]), ("model_OWSReaction", OLD_REACTION, OLD_REACTION[:3])):
        if COLUMNS[ddl][t]:
            C.note_columns(COLUMNS[ddl][t], [(n, n in req) for n in mapped], t, notes, alias="id")
    return exp


def build(work, ddl, tables, page_size=4096):
    path = os.path.join(work, "s.db")
    con = C.connect(path, page_size=page_size)
    con.executescript(C.load_ddl(ddl, SCHEMAS)[0])
    COLUMNS[ddl] = {t: C.columns(con, t) for t in CLAIMED + ("Reaction", "model_OWSReaction")}
    with C.batch(con):
        for t, rows in tables.items():
            if C.columns(con, t):
                for r in rows:
                    C.insert(con, t, {k: (bytes(v) if isinstance(v, C.Blob) else v) for k, v in r.items()})
    return path, con


def scenario():
    return C.Scenario(CLAIMED, alias={t: "id" for t in CLAIMED})


def variant_old(work):
    path, con = build(work, "first-v2.sql", rows_of(False, invalid=True))
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "first-v2.sql", "signal-ios-old", REMOTE)


def variant_new(work):
    """Every case. In the WAL only: message 60, a changed text of message 2, and the deletion of message 61."""
    t = rows_of(True)
    t["model_TSInteraction"] += [msg(61, 19, body="deleted in the log"), msg(62, 19, body="keeps the page of 61 in use " * 60)]
    path, con = build(work, "head.sql", t)
    con.execute("pragma journal_mode = wal")
    con.close()
    scen = SCENARIOS["signal-ios-new"] = scenario()
    con = C.connect(path)
    for tab in CLAIMED:
        scen.write(tab, scen.snap(con, tab))
    scen.want("model_TSInteraction", scen.snap(con, "model_TSInteraction", "id in (2, 61)"))
    con.execute("pragma wal_checkpoint(truncate)")
    con.close()
    r = msg(60, 19, body="only in the log", author=3)
    C.kill_child(path, ["pragma wal_autocheckpoint = 0",
                        "insert into model_TSInteraction(%s) values (%s)" % (",".join(r), ",".join(C.lit(v) for v in r.values())),
                        "update model_TSInteraction set body = 'Hello Ann!' where id = 2",
                        "delete from model_TSInteraction where id = 61"])
    files = {"db": C.read(path), "wal": C.read(path + "-wal")}
    return files, oracle(files, "head.sql", "signal-ios-new", REMOTE_MOVED)


def variant_deleted(work):
    """Messages 100 to 159, calls 50 to 169 and recipients 30 to 89 deleted, so their pages go to the freelist. A recipient
    row there has the shape of a row of CallLink too: which table it is from is unknown, so no typed record is expected."""
    t = rows_of(True)
    t["model_TSInteraction"] = t["model_TSInteraction"][:2] + [msg(i, 19 if i % 2 else 21, body="gone number %d %s" % (i, "z" * 60)) for i in range(100, 160)]
    t["CallRecord"] = t["CallRecord"][:1] + [dict(id=i, callId=str(i), interactionRowId=1000 + i, threadRowId=1, type=0, direction=i % 2, status=1, unreadStatus=0,
                                                  callBeganTimestamp=T + i * 1000, callEndedTimestamp=0) for i in range(50, 170)]
    t["model_SignalRecipient"] = t["model_SignalRecipient"][:3] + [dict(id=i, recordType=31, uniqueId=key(i), recipientPhoneNumber="+1555001%04d" % i, recipientUUID=U(i)) for i in range(30, 90)]
    for n in ("Reaction", "Attachment", "MessageAttachmentReference", "EditRecord", "AdminDelete", "Poll", "PollOption"):
        t[n] = []
    path, con = build(work, "head.sql", t, page_size=1024)
    scen = SCENARIOS["signal-ios-deleted"] = scenario()
    gone = {"model_TSInteraction": "id >= 100", "CallRecord": "id >= 50", "model_SignalRecipient": "id >= 30"}
    for tab in CLAIMED:
        scen.write(tab, scen.snap(con, tab))
        if tab != "model_SignalRecipient":
            scen.want(tab, scen.snap(con, tab, gone[tab]), label=tab)
    with C.batch(con):
        for tab in CLAIMED:
            con.execute("delete from %s where %s" % (tab, gone[tab]))
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "head.sql", "signal-ios-deleted", REMOTE)


def variant_lists(work):
    """A group of 70 members, a message to 70 people and one with 1005 files: the lists are cut and the totals stated. No
    account entry: the local user is unknown."""
    everyone = json.dumps([x for i in range(100, 170) for x in ({"backingUuid": U(i)}, {"typeKey": 0, "role": 1})])
    t = {"model_SignalRecipient": [dict(id=i, recordType=31, uniqueId=key(i), recipientUUID=U(i)) for i in range(100, 170)],
         "model_TSThread": [dict(id=2, recordType=26, uniqueId=GTHREAD, groupModel=group_model("Many", states=everyone))],
         "model_TSInteraction": [msg(1, 19, 2, "many", author=100), msg(2, 21, 2, "to all", recipientAddressStates=sent_to(*((Addr(i), State(3, T)) for i in range(100, 170)))),
                                 msg(3, 21, 2, "quotes an own one", quotedMessage=quoting(Addr(100), T + 2000, "x"))],
         "Attachment": [dict(id=1, mimeType="image/png", encryptionKey=KEYS["file"])],
         "MessageAttachmentReference": [dict(ownerType=0, ownerRowId=1, attachmentRowId=1, orderInMessage=-i) for i in range(1, 1006)]}
    path, con = build(work, "head.sql", t)
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "head.sql", "signal-ios-lists", REMOTE)


def bare(variant, sql):
    """A database at the app path that is refused: older than the oldest supported shape, or of another kind."""
    def make(work):
        path = os.path.join(work, "b.db")
        con = C.connect(path)
        con.executescript(sql)
        con.close()
        return {"db": C.read(path)}, C.expect_header(FAMILY, variant, "")
    return make


def recover_expect(variant, files):
    def one(table, r, env, file):
        if table == "model_SignalRecipient":
            return expect_recipient(r, env, "", file)
        return expect_call(r, env, "", file) if table == "CallRecord" else expect_message(r, env, "", file, recovered=True)
    return C.recover_oracle(variant, files, SCENARIOS[variant], env_of, one)


VARIANTS = {
    "signal-ios-old": variant_old, "signal-ios-new": variant_new, "signal-ios-deleted": variant_deleted, "signal-ios-lists": variant_lists,
    "signal-ios-legacy": bare("signal-ios-legacy", "create table model_TSInteraction(id integer primary key, recordType integer, uniqueId text, timestamp integer, uniqueThreadId text, body text);"
                              "create table model_TSThread(id integer primary key, recordType integer, uniqueId text); create table model_TSAttachment(id integer primary key);"),
    "signal-ios-other": bare("signal-ios-other", "create table notes(id integer primary key, body text);"),
}
