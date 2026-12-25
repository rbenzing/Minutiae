"""iOS photo library (Photos.sqlite) fixtures: DDL variants, the rows, the literal oracle (plan 4K1).

    py -3 -I tools/fixtures/telephony_gen.py --family photos-ios --out internal/parsers/iosphotos/testdata \\
        --pins-go internal/parsers/iosphotos/pins_test.go --pins-package iosphotos_test
    py -3 -I tools/fixtures/telephony_gen.py --family photos-ios --recover-oracle --out internal/parsers/iosphotos/testdata

The databases are built from the reduced snapshots of tools/fixtures/schemas/photos-ios. The oracle reads the stored values back
from the engine on a copy of the finished files and states the expected parser output from the spec of plan 4K1. It shares no
code with the Go parser, but both follow the same text.

Every value here is fictional.
"""
import base64
import math
import os
import re

import gallery_android as G
import ios_common as I
import telephony_common as C

FAMILY = "photos-ios"
CLAIMED = ("ZASSET", "ZGENERICASSET")
SCENARIOS = {}
SCHEMAS = os.path.join(C.HERE, "schemas", "photos-ios")
ROOT = "ios:CameraRollDomain/Media/"
REMOTE = I.backup_remote_path("UDID1", "CameraRollDomain", "Media/PhotoData/Photos.sqlite")
ATTRS = "ZADDITIONALASSETATTRIBUTES"

T = 721692800  # Cocoa seconds: 2023-11-14T22:13:20Z
SUBTYPES = {1: "panorama", 2: "live_photo", 10: "screenshot", 101: "slow_motion", 102: "time_lapse", 103: "screen_recording"}
ASSET_COLS = ["Z_PK", "ZDIRECTORY", "ZFILENAME", "ZKIND", "ZKINDSUBTYPE", "ZDATECREATED", "ZADDEDDATE", "ZMODIFICATIONDATE",
              "ZTRASHEDDATE", "ZTRASHEDSTATE", "ZHIDDEN", "ZFAVORITE", "ZWIDTH", "ZHEIGHT", "ZDURATION", "ZLATITUDE", "ZLONGITUDE",
              "ZUNIFORMTYPEIDENTIFIER", "ZUUID", "ZAVALANCHEUUID", "ZORIENTATION", "ZSAVEDASSETTYPE", "ZCLOUDLOCALSTATE",
              "ZVISIBILITYSTATE", "ZTRASHEDREASON", "ZLASTSHAREDDATE", "ZADDITIONALATTRIBUTES"]
RAW_INT = ("ZORIENTATION", "ZSAVEDASSETTYPE", "ZCLOUDLOCALSTATE", "ZVISIBILITYSTATE", "ZTRASHEDREASON")
# The files of the case, by their path below the Media folder.
PRESENT = {"DCIM/100APPLE/IMG_0001.HEIC": b"one", "DCIM/100APPLE/IMG_0004.MOV": b"four"}

is_int, is_text, js = G.is_int, G.is_text, G.js


def is_num(v):
    return isinstance(v, (int, float)) and not isinstance(v, bool)


def expect_asset(table, r, attrs, file, recovered=False):
    """The record of an asset row. attrs: {Z_PK: row} of the attribute table, None when the store has none."""
    raw, unknown, p, times = {}, {}, {"source": "ios_photos", "source_id": str(r["rowid"])}, {}

    def text(key, col, v, dst=None):
        G.text(raw, unknown, p, key, col, v, dst)

    def count(key, col, v):
        if is_int(v) and v >= 0:
            p[key] = v
        elif is_int(v):
            unknown[col], raw[col] = "out-of-range", v
        elif v is not None:
            unknown[col] = "type-mismatch"

    def time(col):
        v = r.get(col)
        if v is None:
            return None
        if not is_num(v):
            unknown[col] = "type-mismatch"
            return None
        raw[col] = js(v)
        st = I.cocoa_status(v, "s")
        if st != "valid":
            raw[col + "_status"] = st
            return None
        return I.cocoa_iso(v, "s")

    def number(col, v):
        if is_int(v):
            raw[col] = v
            return v
        if v is not None:
            unknown[col] = "type-mismatch"
        return None

    p["kind"] = {0: "image", 1: "video"}.get(number("ZKIND", r.get("ZKIND")), "unknown")
    sub = SUBTYPES.get(number("ZKINDSUBTYPE", r.get("ZKINDSUBTYPE")))
    if sub:
        p["subtype"] = sub
    text("directory", "ZDIRECTORY", r.get("ZDIRECTORY"), raw)
    text("name", "ZFILENAME", r.get("ZFILENAME"))
    if raw.get("directory") and p.get("name") and not p.get("truncated_fields"):  # a path made of a cut folder is no stored path
        p["path"] = raw["directory"] + "/" + p["name"]
    text("uti", "ZUNIFORMTYPEIDENTIFIER", r.get("ZUNIFORMTYPEIDENTIFIER"))
    text("uuid", "ZUUID", r.get("ZUUID"), raw)
    text("burst_uuid", "ZAVALANCHEUUID", r.get("ZAVALANCHEUUID"), raw)
    count("width", "ZWIDTH", r.get("ZWIDTH"))
    count("height", "ZHEIGHT", r.get("ZHEIGHT"))
    for key, col in (("favorite", "ZFAVORITE"), ("trashed", "ZTRASHEDSTATE"), ("hidden", "ZHIDDEN")):
        v = r.get(col)
        if is_int(v) and v in (0, 1):
            p[key] = v == 1
        elif is_int(v):
            unknown[col], raw[col] = "out-of-set", v
        elif v is not None:
            unknown[col] = "type-mismatch"
    for col in RAW_INT:
        number(col, r.get(col))
    when = time("ZDATECREATED")
    for kind, col in (("added", "ZADDEDDATE"), ("modified", "ZMODIFICATIONDATE"), ("trashed", "ZTRASHEDDATE")):
        t = time(col)
        if t and (kind != "trashed" or p.get("trashed")):
            times[kind] = t
    time("ZLASTSHAREDDATE")
    if p.get("trashed"):
        p["deleted"] = {"source": "ZTRASHEDSTATE"}
    v = r.get("ZDURATION")
    if is_num(v):
        raw["ZDURATION"] = js(v)
        if v < 0:
            unknown["ZDURATION"] = "out-of-range"
        elif v > 0 or p["kind"] != "image":
            p["duration_ms"] = int(math.floor(v * 1000 + 0.5))
    elif v is not None:
        unknown["ZDURATION"] = "type-mismatch"
    lat, lon = r.get("ZLATITUDE"), r.get("ZLONGITUDE")
    for col, v in (("ZLATITUDE", lat), ("ZLONGITUDE", lon)):
        if is_num(v):
            raw[col] = js(v)
        elif v is not None:
            unknown[col] = "type-mismatch"
    if lat is None and lon is None:
        raw["location_state"] = "not-stored"
    elif lat == -180 and lon == -180:
        raw["location_state"] = "none-recorded"
    else:
        good = [is_num(v) and abs(v) <= lim for v, lim in ((lat, 90), (lon, 180))]
        if any(v is not None and not g for v, g in zip((lat, lon), good)):
            p["location"] = {"coordinate_state": "invalid"}
        elif None in (lat, lon):
            p["location"] = {"coordinate_state": "partial"}
        else:
            p["location"] = {"latitude": js(lat), "longitude": js(lon)}
    # the attributes, used only when the row points back
    key, row = r.get("ZADDITIONALATTRIBUTES"), None
    if recovered:
        state = "not-joined-recovered"
    elif key is None:
        state = "no-key"
    elif not is_int(key) or attrs is None:
        state = "undecided"
        if not is_int(key):
            unknown["ZADDITIONALATTRIBUTES"] = "type-mismatch"
    elif key not in attrs:
        state = "no-row"
    elif attrs[key].get("ZASSET") != r["rowid"]:
        state = "mismatch"
    else:
        state, row = "joined", attrs[key]
    raw["attributes_state"] = state
    if is_int(key):
        raw["ZADDITIONALATTRIBUTES"] = key
    if row:
        text("original_name", "ZORIGINALFILENAME", row.get("ZORIGINALFILENAME"))
        count("size", "ZORIGINALFILESIZE", row.get("ZORIGINALFILESIZE"))
        for col in ("ZIMPORTEDBYBUNDLEIDENTIFIER", "ZCREATORBUNDLEID"):
            if "creator_app" not in p:
                text("creator_app", col, row.get(col))
        off = row.get("ZTIMEZONEOFFSET")
        if is_int(off) and abs(off) <= 86400:
            p["utc_offset_s"] = off
        elif is_int(off):
            unknown["ZTIMEZONEOFFSET"], raw["ZTIMEZONEOFFSET"] = "out-of-range", off
        number("ZIMPORTEDBY", row.get("ZIMPORTEDBY"))
        number("ZINFERREDTIMEZONEOFFSET", row.get("ZINFERREDTIMEZONEOFFSET"))
        for k, col in (("imported_by_name", "ZIMPORTEDBYDISPLAYNAME"), ("timezone_name", "ZTIMEZONENAME"),
                       ("exif_time", "ZEXIFTIMESTAMPSTRING"), ("title", "ZTITLE")):
            text(k, col, row.get(col), raw)
    path = p.get("path")
    if recovered:
        raw["file_state"] = "not-joined-recovered"
    elif not path:
        raw["file_state"] = "not-searchable" if p.get("name") and raw.get("directory") else "no-path"
    elif path.startswith("/") or "/" in p["name"] or "*" in path or "\\" in path or \
            any(e in ("", ".", "..") for e in path.split("/")) or {"directory", "name"} & set(raw.get("text_flags", [])):
        raw["file_state"] = "not-searchable"
    elif path in PRESENT:
        raw["file_state"] = "linked"
        p["file"] = {"artifact_id": "@id:" + ROOT + path, "sha256": "@sha256:" + ROOT + path}
    else:
        raw["file_state"] = "missing"
    if unknown:
        raw["unknown_columns"] = unknown
    if "truncated_fields" in p:
        p["truncated_fields"].sort()
    p["raw"] = raw
    name = p.get("name") or p.get("original_name") or ""
    plain = name.isprintable() and len(name) <= 120
    parts = [p["kind"]] + ([re.sub(r"\.\d+Z$", "Z", when)] if when else []) + ([name] if name else [])
    parts += (["[trashed]"] if p.get("trashed") else []) + (["[hidden]"] if p.get("hidden") else [])
    body = "\n".join(s for s in (path or p.get("name"), p.get("original_name"), raw.get("title")) if s)
    return {"table": table, "rowid": r["rowid"], "file": file, "type": "media", "source_path": REMOTE if file != "any" else "",
            "time": when, "time_end": None, "times": times, "deleted": bool(p.get("trashed")),
            "summary": " ".join(parts) if plain else None, "body": body, "payload": p}


def asset(i, **kw):
    base = {"Z_PK": i, "Z_ENT": 3, "Z_OPT": 1, "ZDIRECTORY": "DCIM/100APPLE", "ZFILENAME": "IMG_%04d.HEIC" % i, "ZKIND": 0,
            "ZKINDSUBTYPE": 0, "ZDATECREATED": T - i, "ZADDEDDATE": T + i + 0.25, "ZMODIFICATIONDATE": T + 2 * i, "ZTRASHEDSTATE": 0,
            "ZHIDDEN": 0, "ZFAVORITE": 0, "ZWIDTH": 4032, "ZHEIGHT": 3024, "ZDURATION": 0.0, "ZLATITUDE": -180.0, "ZLONGITUDE": -180.0,
            "ZUNIFORMTYPEIDENTIFIER": "public.heic", "ZUUID": "00000000-0000-4000-8000-%012d" % i, "ZORIENTATION": 1,
            "ZSAVEDASSETTYPE": 3, "ZCLOUDLOCALSTATE": 0, "ZVISIBILITYSTATE": 0, "ZADDITIONALATTRIBUTES": 100 + i}
    base.update(kw)
    return base


def attributes(i, **kw):
    base = {"Z_PK": 100 + i, "Z_ENT": 1, "Z_OPT": 1, "ZASSET": i, "ZORIGINALFILENAME": "IMG_%04d.HEIC" % i, "ZORIGINALFILESIZE": 2000 + i,
            "ZCREATORBUNDLEID": "com.example.camera", "ZIMPORTEDBYBUNDLEIDENTIFIER": "com.example.camera",
            "ZIMPORTEDBYDISPLAYNAME": "Camera", "ZIMPORTEDBY": 1, "ZTIMEZONEOFFSET": -28800, "ZTIMEZONENAME": "GMT-0800",
            "ZINFERREDTIMEZONEOFFSET": -28800, "ZEXIFTIMESTAMPSTRING": "2023:11:14 14:13:19"}
    base.update(kw)
    return base


def rows():
    """[(asset row, attribute row or None)]"""
    return [
        (asset(1, ZFAVORITE=1, ZLATITUDE=48.8583701, ZLONGITUDE=2.2944813), attributes(1, ZTITLE="Tower")),
        (asset(2, ZKINDSUBTYPE=2), attributes(2)),
        (asset(3, ZKINDSUBTYPE=10, ZFILENAME="IMG_0003.PNG", ZUNIFORMTYPEIDENTIFIER="public.png"), attributes(3)),
        (asset(4, ZKIND=1, ZKINDSUBTYPE=100, ZFILENAME="IMG_0004.MOV", ZDURATION=12.3456), attributes(4)),
        (asset(5, ZKIND=2, ZKINDSUBTYPE=77), attributes(5)),
        (asset(6, ZTRASHEDSTATE=1, ZTRASHEDDATE=T + 5000.5, ZTRASHEDREASON=2), attributes(6)),
        (asset(7, ZHIDDEN=1), attributes(7)),
        (asset(8, ZLATITUDE=-180.0, ZLONGITUDE=12.5), attributes(8)),
        (asset(9, ZLATITUDE=-33.8567844, ZLONGITUDE=-70.6482709), attributes(9)),
        (asset(10, ZDATECREATED=T + 0.5, ZLATITUDE=0.0, ZLONGITUDE=0.0), attributes(10, ZTIMEZONEOFFSET=None, ZTIMEZONENAME=None)),
        (asset(11, ZDIRECTORY="PhotoData/CPLAssets/group7", ZSAVEDASSETTYPE=6), attributes(11, ZORIGINALFILENAME="Holiday.JPG")),
        (asset(12), attributes(12, ZASSET=1)),
        (asset(13), None),
        (asset(14, ZADDITIONALATTRIBUTES=None, ZDATECREATED=None, ZMODIFICATIONDATE=None), None),
        (asset(15, ZDIRECTORY="../../Library/SMS", ZFILENAME="sms.db"), attributes(15)),
        (asset(16, ZDIRECTORY="/private/etc", ZFILENAME="passwd"), attributes(16)),
        (asset(17, ZFILENAME="a/b.JPG"), attributes(17)),
        (asset(18, ZFILENAME=C.Raw(b"bad\xff\x00.JPG"), ZWIDTH=-1, ZHIDDEN=4), attributes(18, ZTIMEZONEOFFSET=999999)),
        (asset(19, ZDIRECTORY=None, ZTRASHEDDATE=T), attributes(19)),
        (asset(20, ZFILENAME=None, ZKIND=None, ZDATECREATED=0), attributes(20)),
        (asset(21, ZFILENAME="star*.JPG", ZLATITUDE=None, ZLONGITUDE=None, ZDATECREATED=-1.0), attributes(21, ZCREATORBUNDLEID=None, ZIMPORTEDBYBUNDLEIDENTIFIER=None)),
        (asset(22, ZLATITUDE=None, ZLONGITUDE=5.5, ZDURATION=-2.5, ZADDITIONALATTRIBUTES=C.Raw(b"x")), None),
        (asset(23, ZDATECREATED=9000000000, ZLASTSHAREDDATE=T + 9, ZDIRECTORY="DCIM/" + "y" * 5000), attributes(23)),
        (asset(24, ZKIND=1, ZKINDSUBTYPE=103, ZFILENAME="RPReplay.MP4", ZDURATION=3, ZAVALANCHEUUID="burst-1"), attributes(24)),
        (asset(25, ZKIND=C.Raw(b"photo"), ZDATECREATED=C.Raw(b"today"), ZLATITUDE=C.Raw(b"north"), ZLONGITUDE=8.5), attributes(25)),
    ]


def table_of(ddl):
    return "ZASSET" if "CREATE TABLE ZASSET " in C.load_ddl(ddl, SCHEMAS)[0] else "ZGENERICASSET"


def notes_of(states):
    return ",".join("%s:%d" % kv for kv in sorted(states.items()))


def oracle(files, ddl, variant):
    exp = C.expect_header(FAMILY, variant, ddl)
    exp["extra_files"] = [{"remote_path": I.backup_remote_path("UDID1", "CameraRollDomain", "Media/" + k), "domain": "CameraRollDomain",
                           "relative_path": "Media/" + k, "content_b64": base64.b64encode(v).decode()} for k, v in sorted(PRESENT.items())]
    view = C.engine_view(files, ["ZASSET", "ZGENERICASSET", ATTRS])
    table = next((t for t in CLAIMED if t in view), None)
    if table is None:
        return exp
    attrs = {r["rowid"]: r for r in view[ATTRS]} if ATTRS in view else None
    joins, found = {}, {}
    for r in view[table]:
        e = expect_asset(table, r, attrs, "db" if set(files) == {"db"} else "any")
        exp["records"].append(e)
        for states, key in ((joins, "attributes_state"), (found, "file_state")):
            st = e["payload"]["raw"][key]
            states[st] = states.get(st, 0) + 1
    notes = exp["notes"]
    notes["attributes"], notes["files"] = notes_of(joins), notes_of(found)
    bad = sum(joins.get(k, 0) for k in ("mismatch", "undecided", "no-row"))
    if bad:
        exp["warnings"].append({"table": "", "rowid": 0, "locator": "sqlite:table=" + ATTRS, "contains": "photos-attributes-not-joined: %d" % bad})
    C.note_columns(list(view[table][0])[1:], [(n, n in ASSET_COLS[:3]) for n in ASSET_COLS], table, notes)
    return exp


def build(work, ddl, some, page_size=4096):
    path = os.path.join(work, "p.db")
    con = C.connect(path, page_size=page_size)
    con.executescript(C.load_ddl(ddl, SCHEMAS)[0])
    table = table_of(ddl)
    with C.batch(con):
        for a, b in some:
            C.insert(con, table, a)
            if b:
                C.insert(con, ATTRS, b)
        ents = [(1, "AdditionalAssetAttributes", 0, 200)]
        ents += [(3, "Asset", 0, 60)] if table == "ZASSET" else [(34, "GenericAsset", 0, 60), (35, "Asset", 34, 0)]
        con.executemany("insert into Z_PRIMARYKEY values (?, ?, ?, ?)", ents)
    return path, con


def plain(ddl, variant):
    def make(work):
        path, con = build(work, ddl, rows())
        con.close()
        files = {"db": C.read(path)}
        return files, oracle(files, ddl, variant)
    return make


def variant_17(work):
    """The rows in the database file; row 30, its attributes and the trashing of row 2 only in the WAL."""
    path, con = build(work, "photos-17.sql", rows())
    con.execute("pragma journal_mode = wal")
    con.close()
    a, b = asset(30, ZADDEDDATE=T + 30, ZDURATION=0, ZLATITUDE=-180, ZLONGITUDE=-180), attributes(30)
    b.pop("ZCREATORBUNDLEID")
    ins = "insert into %s(%s) values (%s)"
    C.kill_child(path, ["pragma wal_autocheckpoint = 0"] +
                 [ins % (t, ",".join(r), ",".join(C.lit(v) for v in r.values())) for t, r in (("ZASSET", a), (ATTRS, b))] +
                 ["update ZASSET set ZTRASHEDSTATE = 1, ZTRASHEDDATE = %d where Z_PK = 2" % (T + 100)])
    files = {"db": C.read(path), "wal": C.read(path + "-wal")}
    return files, oracle(files, "photos-17.sql", "photos-17")


def deleted(ddl, variant):
    def make(work):
        """Rows 1 and 2 live; rows 50 to 57 deleted, so their pages go to the freelist. Their attribute rows survive, and a
        file lies at the path of row 50's name: a recovered row must use neither."""
        # no whole number in a FLOAT column: the page walker compares the stored form, an INTEGER, with the engine's REAL
        gone = [(asset(i, ZADDEDDATE=T + i, ZDURATION=1.5, ZLATITUDE=10.5 + i / 7, ZLONGITUDE=-20.25 - i / 7,
                       ZAVALANCHEUUID="burst " + "r" * 300, ZTRASHEDSTATE=1, ZTRASHEDDATE=T + 9 * i), attributes(i)) for i in range(50, 58)]
        gone[0][0]["ZFILENAME"] = "IMG_0001.HEIC"
        path, con = build(work, ddl, [(dict(a, ZDURATION=0.5, ZLATITUDE=1.5, ZLONGITUDE=2.5), b) for a, b in rows()[:2]] + gone, page_size=1024)
        t = table_of(ddl)
        scen = SCENARIOS[variant] = C.Scenario((t,), alias="Z_PK")
        scen.write(t, scen.snap(con, t))  # a split leaves old copies of the live rows in freed pages too
        scen.want(t, scen.snap(con, t, "Z_PK >= 50"), label=t)
        con.execute("create table scratch(k integer primary key, v text)")  # its page becomes the freelist trunk, which overwrites cells
        con.execute("insert into scratch values (1, 'scratch')")
        con.execute("drop table scratch")
        with C.batch(con):
            con.execute("delete from %s where Z_PK >= 50" % t)
        if con.execute("pragma freelist_count").fetchone()[0] < 3:
            raise SystemExit(variant + ": no freelist pages")
        con.close()
        files = {"db": C.read(path)}
        return files, oracle(files, ddl, variant)
    return make


def variant_noasset(work):
    path = os.path.join(work, "p.db")
    con = C.connect(path)
    con.execute("create table ZPERSON (Z_PK INTEGER PRIMARY KEY, ZFULLNAME VARCHAR)")
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "photos-17.sql", "photos-noasset")


def recover_expect(variant, files):
    def expect_fn(table, d, env, file):
        return expect_asset(table, d, None, file, recovered=True)
    return C.recover_oracle(variant, files, SCENARIOS[variant], lambda f: None, expect_fn)


VARIANTS = {"photos-12": plain("photos-12.sql", "photos-12"), "photos-13": plain("photos-13.sql", "photos-13"),
            "photos-15": plain("photos-15.sql", "photos-15"), "photos-17": variant_17,
            "photos-deleted": deleted("photos-17.sql", "photos-deleted"),
            "photos-deleted-12": deleted("photos-12.sql", "photos-deleted-12"), "photos-noasset": variant_noasset}
