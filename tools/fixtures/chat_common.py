"""The expected records of the chat applications whose parsers share internal/decode/chat (plan 4M).

It restates the rules of that package for the fixture oracles and shares no code with it. A person is a dict with id,
name, username, local and raw; a thread is a dict with id, title, group, people and known.
"""
import json
import os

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


# ------------------------------------------------------------------------------------------------ stores

class Store:
    """One database of an application: mapped is {table: [(column, required)]} in the order of the Go mappings."""

    def __init__(self, mapped, alias, joined, unmapped, notes):
        self.mapped, self.alias, self.joined, self.unmapped, self.notes = mapped, alias, joined, unmapped, notes

    def env(self, files):
        return C.engine_view(files, tuple(self.mapped) + tuple(t for t in self.joined if t not in self.mapped) + self.unmapped)

    def alias_of(self, table):
        return self.alias[table] if isinstance(self.alias, dict) else self.alias


class Kit:
    """The variants of a family whose stores are Store. expect(table, row, env, path, file) is the record of a row, a list
    of them, or Unmapped."""

    def __init__(self, family, schemas, expect):
        self.family, self.schemas, self.expect, self.columns, self.scenarios = family, schemas, expect, {}, {}

    def oracle(self, files, store, ddl, variant, remote):
        exp, env = C.expect_header(self.family, variant, ddl), store.env(files)
        path, file = (remote, "db") if set(files) == {"db"} else ("", "any")
        recs, notes = [], exp["notes"]
        for t in store.mapped:
            bad = 0
            for r in env.get(t, []):
                e = self.expect(t, r, env, path, file)
                if isinstance(e, C.Unmapped):
                    exp["warnings"].append({"table": t, "rowid": r["rowid"], "contains": e.reason})
                    bad += 1
                else:
                    recs.append(e)
            if bad:
                notes["unmapped_rows." + t] = str(bad)
            if t in env:
                C.note_columns(self.columns[ddl][t], store.mapped[t], t, notes, alias=store.alias_of(t))
        exp["records"] = finish(recs, notes)
        rest = ["%s=%d" % (t, len(env[t])) for t in store.unmapped if env.get(t)]
        if rest:
            notes["unmapped_tables"] = ",".join(rest)
        with open(os.path.join(self.schemas, ddl), encoding="utf-8") as f:
            notes["database_version"] = f.read().split("user_version = ")[-1].rstrip(";\n")
        notes.update(store.notes)
        for k, v in notes.items():
            if len(v) > 1024:  # the contract's limit of a note
                notes[k] = v[:1021] + "..."
        return exp

    def build(self, work, store, ddl, tables, page_size=4096):
        path = os.path.join(work, "s.db")
        con = C.connect(path, page_size=page_size)
        con.executescript(C.load_ddl(ddl, self.schemas)[0])
        self.columns[ddl] = {t: C.columns(con, t) for t in store.mapped}
        with C.batch(con):
            for t, rows in tables.items():
                need = {c[1]: 0 for c in con.execute("pragma table_info(%s)" % t) if c[3] and c[4] is None and not c[5]}  # NOT NULL without a default
                for r in rows if C.columns(con, t) else ():
                    C.insert(con, t, dict(need, **r))
        return path, con

    def whole(self, variant, store, ddl, remote, rows):
        def make(work):
            path, con = self.build(work, store, ddl, rows())
            con.close()
            files = {"db": C.read(path)}
            return files, self.oracle(files, store, ddl, variant, remote)
        return make

    def logged(self, variant, store, ddl, remote, rows, table, last):
        """The row last, which must name every required column, is in the log only."""
        def make(work):
            path, con = self.build(work, store, ddl, rows())
            con.execute("pragma journal_mode = wal")
            con.close()
            r = {k: v for k, v in last.items() if k in self.columns[ddl][table]}
            vals = ["x'%s'" % v.hex() if isinstance(v, bytes) else C.lit(v) for v in r.values()]
            C.kill_child(path, ["pragma wal_autocheckpoint = 0", "insert into %s(%s) values (%s)" % (table, ",".join(r), ",".join(vals))])
            files = {"db": C.read(path), "wal": C.read(path + "-wal")}
            return files, self.oracle(files, store, ddl, variant, remote)
        return make

    def deleted(self, variant, store, ddl, remote, rows, gone, freed=()):
        """gone: {table: condition} of the rows that are deleted; the pages of the tables in freed go to the freelist."""
        def make(work):
            path, con = self.build(work, store, ddl, rows(), page_size=1024)
            there = [t for t in store.mapped if self.columns[ddl][t]]
            scen = self.scenarios[variant] = C.Scenario(tuple(there), alias={t: store.alias_of(t) for t in there})
            for t in there:
                scen.write(t, scen.snap(con, t))
            for t, where in gone.items():
                scen.want(t, scen.snap(con, t, where), **({"label": t} if t in freed else {}))
            with C.batch(con):
                for t, where in gone.items():
                    con.execute("delete from %s where %s" % (t, where))
            con.close()
            files = {"db": C.read(path)}
            return files, self.oracle(files, store, ddl, variant, remote)
        return make

    def other(self, statements):
        """Another layout under the names of the tables."""
        def make(work):
            path = os.path.join(work, "b.db")
            con = C.connect(path)
            con.executescript(statements)
            con.close()
            return {"db": C.read(path)}, C.expect_header(self.family, "other", "")
        return make

    def recover_expect(self, variant, files, store):
        return C.recover_oracle(variant, files, self.scenarios[variant], store.env, lambda t, r, env, file: self.expect(t, r, env, "", file))
