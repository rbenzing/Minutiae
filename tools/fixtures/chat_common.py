"""The expected records of the chat applications whose parsers share internal/decode/chat (plan 4M).

It restates the rules of that package for the fixture oracles and shares no code with it. A person is a dict with id,
name, username, local and raw; a thread is a dict with id, title, group, people and known.
"""
import json

import telephony_common as C

MAX_TEXT, MAX_PEOPLE = 256 << 10, 64


def put(d, k, v):
    if v is not None and v != "" and v != {} and v != []:
        d[k] = v


def shown(p):
    return p.get("name") or p.get("username") or ""


def raw_person(p):
    d = dict(p.get("raw") or {})
    for k in ("id", "name", "username"):
        put(d, k, p.get(k))
    if p.get("local"):
        d["local_user"] = True
    return d


def address(app, p):
    return "%s:%s" % (app, p["id"]) if p.get("id") else ""


def thread(app, t):
    d = {}
    put(d, "id", t.get("id"))
    put(d, "title", t.get("title"))
    if t.get("group") is not None:
        d["group"] = t["group"]
    put(d, "members", [address(app, p) for p in t["people"][:MAX_PEOPLE]])
    return d


def direction(sender, owner):
    if not sender or not sender.get("id") or not owner:
        return "unknown"
    return "out" if sender["id"] == owner else "in"


def base(table, rowid, file, remote, typ, when, times=None):
    return {"table": table, "rowid": rowid, "file": file, "type": typ, "source_path": remote, "time": when, "time_end": None, "times": times or {},
            "deleted": False, "summary": None, "body": "", "payload": None}


def message(app, rec, kind, guid, sender, owner, t, text, raw, **more):
    """more: payload fields as they are (status, attachments, target_guid, read, ...)."""
    way = direction(sender, owner)
    p = dict(channel=app, service=app, kind=kind, direction=way, participants=[], thread=thread(app, t), raw=raw)
    p.update({k: v for k, v in more.items() if v not in (None, "", [])})
    put(p, "guid", guid)

    def add(role, who):
        e = {"role": role, "address": address(app, who), "kind": "unknown"}
        put(e, "name", shown(who))
        p["participants"].append(e)
    unknown = way == "unknown" or not t["known"] or len(t["people"]) > MAX_PEOPLE
    if sender:
        add("from", sender)
        raw["from"] = raw_person(sender)
    if way == "in":
        add("to", {"id": owner})
    if way == "out":
        for who in t["people"][:MAX_PEOPLE]:
            add("to", who)
    if len(t["people"]) > MAX_PEOPLE:
        raw["thread_people_total"] = len(t["people"])
    if unknown:
        p["participants_unknown"] = True
    if text:
        c = C.clean(text, MAX_TEXT)
        if c.flags:
            p["body_flags"] = c.flags
        if c.b64:
            p["body_raw_b64"], p["body_raw_len"] = c.b64, c.rawlen
        p["text_source"], rec["body"] = "text", c.text
    rec["payload"] = p
    return rec


def call(app, rec, ident, event, kind, outcome, sender, owner, t, raw, end=None, duration=None):
    way = "unknown" if event == "ended" else direction(sender, owner)
    put(raw, "call_id", ident)
    raw["event"] = event
    if event == "ended":
        raw["time_of"] = "end"
    p = {"direction": way, "outcome": outcome, "kind": kind, "service": app, "raw": raw}
    if sender:
        raw["from"] = raw_person(sender)
    who = sender if way == "in" else t["people"][0] if t["known"] and len(t["people"]) == 1 else None
    if who:
        p["address"] = address(app, who)
        put(p, "name_cached", shown(who))
    put(raw, "thread", thread(app, t))
    if duration is not None:
        p["duration_s"] = duration
    rec["time_end"], rec["payload"] = end, p
    return rec


def contact(app, rec, p, raw):
    raw.update(raw_person(p))
    ims = [{"kind": app, "value": address(app, p)}]
    if p.get("username"):
        ims.append({"kind": app + "_username", "value": p["username"]})
    pay = {"source_id": p["id"], "ims": ims, "raw": raw}
    put(pay, "display_name", shown(p))
    lines = [x for x in (p.get("name"), p.get("username") if p.get("username") != p.get("name") else None, address(app, p)) if x]
    rec["body"], rec["payload"] = "\n".join(lines), pay
    return rec


def joined(s, e):
    """The record of a call from its start s and its end e, None when they are not one."""
    sr, er = s["payload"]["raw"], dict(e["payload"]["raw"])
    if not s["time"] or not e["time"]:
        return None
    same_second = "." not in e["time"] and s["time"][:19] == e["time"][:19]
    before = e["time"][:19] < s["time"][:19] or (e["time"][:19] == s["time"][:19] and frac(e["time"]) < frac(s["time"]))
    if before and not same_second:
        return None
    st, et = sr.get("thread") or {}, er.get("thread") or {}
    if st.get("id") and et.get("id") and st["id"] != et["id"]:
        return None
    if st == et:
        er.pop("thread", None)
    raw = dict(sr, end=er, end_locator="sqlite:table=%s;rowid=%d" % (e["table"], e["rowid"]))
    pay = dict(s["payload"], raw=raw)
    if "audio_only" not in sr and "audio_only" in er:
        pay["kind"] = e["payload"]["kind"]
    if er.get("did_join") and pay["direction"] == "in" and not er.get("message_state"):
        pay["outcome"] = "answered"
    return dict(s, payload=pay, time_end=None if before else e["time"])


def frac(t):
    return float("0" + t[19:].rstrip("Z") if "." in t else 0)


def finish(recs, notes):
    """What the end of a run does: equal people are written once, and the start and the end of a call are one record, after
    all others. The notes count the rows and people that have no record of their own."""
    out, calls, seen, repeated = [], [], set(), 0
    for r in recs:
        raw = r["payload"]["raw"]
        if r["type"] == "contact":
            key = json.dumps(r["payload"], sort_keys=True)
            if key in seen:
                repeated += 1
                continue
            seen.add(key)
        held = r["type"] == "call" and raw["event"] in ("started", "ended") and raw.get("call_id") and raw.get("owner")
        (calls if held else out).append(r)
    by = {}
    for i, r in enumerate(calls):
        raw = r["payload"]["raw"]
        by.setdefault((raw["owner"], raw["call_id"]), {"started": [], "ended": []})[raw["event"]].append(i)
    gone = set()
    for ev in by.values():
        if len(ev["started"]) == 1 and len(ev["ended"]) == 1:
            one = joined(calls[ev["started"][0]], calls[ev["ended"][0]])
            if one:
                calls[ev["started"][0]] = one
                gone.add(ev["ended"][0])
    notes["joined_call_ends"], notes["repeated_contacts"] = str(len(gone)), str(repeated)
    return out + [r for i, r in enumerate(calls) if i not in gone]
