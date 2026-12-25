"""Android media provider (external.db) fixtures: DDL variants, the rows, the literal oracle (plan 4K1).

    py -3 -I tools/fixtures/telephony_gen.py --family gallery-android --out internal/parsers/androidgallery/testdata \\
        --pins-go internal/parsers/androidgallery/pins_test.go --pins-package androidgallery_test
    py -3 -I tools/fixtures/telephony_gen.py --family gallery-android --recover-oracle --out internal/parsers/androidgallery/testdata

The databases are built from the DDL snapshots of tools/fixtures/schemas/gallery-android, extracted from the public AOSP
media provider. The oracle reads the stored values back from the engine on a copy of the finished files and states the
expected parser output from the spec of plan 4K1. It shares no code with the Go parser, but both follow the same text.

Every value here is fictional.
"""
import base64
import os
import re

import telephony_common as C

FAMILY = "gallery-android"
CLAIMED = ("files",)
SCENARIOS = {}
SCHEMAS = os.path.join(C.HERE, "schemas", "gallery-android")
LEGACY = "/data/data/com.android.providers.media/databases/external.db"
MODULE = "/data/data/com.android.providers.media.module/databases/external.db"

T = 1700000000  # 2023-11-14T22:13:20Z
DCIM = "/storage/emulated/0/DCIM/Camera/"
MAX_TEXT = 4 << 10
MEDIA = {1: "image", 3: "video"}
NOT_MEDIA = {0: "none", 2: "audio", 4: "playlist", 5: "subtitle", 6: "document"}
MAPPED = ["_data", "_display_name", "_size", "mime_type", "media_type", "date_added", "date_modified", "datetaken", "duration",
          "width", "height", "latitude", "longitude", "bucket_display_name", "owner_package_name", "is_favorite", "is_trashed",
          "is_pending", "date_expires", "orientation", "volume_name", "relative_path", "download_uri", "referer_uri",
          "generation_added", "generation_modified", "_user_id", "format"]
RAW_INT = ("media_type", "date_expires", "orientation", "generation_added", "generation_modified", "_user_id")
RAW_TEXT = ("volume_name", "relative_path", "download_uri", "referer_uri")
# The files of the case, by the path the case knows them under: /data/media/<user> is /storage/emulated/<user>.
PRESENT = {"/data/media/0/DCIM/Camera/IMG_1.jpg": b"one", DCIM + "VID_2.mp4": b"two",
           DCIM + "IMG_13.jpg": b"thirteen", "/data/media/0/DCIM/Camera/IMG_13.jpg": b"thirteen again"}


def is_int(v):
    return isinstance(v, int) and not isinstance(v, bool)


def is_text(v):
    return isinstance(v, bytes) and not isinstance(v, C.Blob)


def text(raw, unknown, p, key, col, v, dst=None):
    """A stored text, cleaned and cut; dst (default p) gets it under key."""
    dst = p if dst is None else dst
    if v is None:
        return
    if not is_text(v):
        unknown[col] = "type-mismatch"
        return
    c = C.clean(v, MAX_TEXT)
    if c.flags:
        C.mark(raw, key)
    if c.b64:
        raw[key + "_raw_b64"] = c.b64
    if c.sha:
        raw[key + "_raw_sha256"], raw[key + "_raw_len"] = c.sha, c.rawlen
    if c.truncated:
        raw[key + "_total_bytes"] = c.total
        p.setdefault("truncated_fields", []).append(key)
    if c.text:
        dst[key] = c.text


def kind_of(r):
    """(kind, hidden or None) of a media row, a string for a row that is none, None when it cannot be decided."""
    mt, mime = r.get("media_type"), r.get("mime_type")
    if is_int(mt) and mt in MEDIA:
        return MEDIA[mt], False
    by_mime = None
    if is_text(mime):
        low = mime.lower()
        by_mime = "image" if low.startswith(b"image/") else "video" if low.startswith(b"video/") else None
    if by_mime and mt == 0 and is_int(mt):
        return by_mime, True
    if by_mime:
        return by_mime, None
    if is_int(mt) and mt in NOT_MEDIA:
        return NOT_MEDIA[mt]
    if is_text(mime):
        return "other"
    if mt is None and mime is None and is_int(r.get("format")) and r["format"] == 0x3001:  # FORMAT_ASSOCIATION
        return "folder"
    return None


def js(v):
    """A number as the record store writes it: a whole REAL has no fraction."""
    return int(v) if isinstance(v, float) and v.is_integer() else v


def forms(path):
    """The paths one file of the shared storage of a user is known under."""
    m = re.match(r"^/storage/emulated/(\d+)/(.+)$", path)
    if not m:
        return [path]
    return [pre + m.group(1) + "/" + m.group(2) for pre in ("/storage/emulated/", "/data/media/", "/media/")]


def number_status(dst, col, v, unit):
    st = C.classify(v, unit)
    dst[col] = v
    if st != "valid":
        dst[col + "_status"] = st
        return None
    return C.iso(v, unit)


def expect_file(r, remote, file, recovered=False):
    """The record of a files row; a string (the reason it is not media) or None (undecidable)."""
    k = kind_of(r)
    if k is None or isinstance(k, str):
        return k
    kind, hidden = k
    raw, unknown, p, times = {}, {}, {"source": "android_gallery", "kind": kind}, {}
    if hidden is not None:
        p["hidden"] = hidden
    p["source_id"] = str(r["rowid"])
    for key, col in (("path", "_data"), ("name", "_display_name"), ("mime", "mime_type"), ("album", "bucket_display_name"),
                     ("creator_app", "owner_package_name")):
        text(raw, unknown, p, key, col, r.get(col))
    for key, col in (("size", "_size"), ("width", "width"), ("height", "height"), ("duration_ms", "duration")):
        v = r.get(col)
        if is_int(v) and v >= 0:
            p[key] = v
        elif is_int(v):
            unknown[col], raw[col] = "out-of-range", v
        elif v is not None:
            unknown[col] = "type-mismatch"
    for key, col in (("favorite", "is_favorite"), ("trashed", "is_trashed"), ("pending", "is_pending")):
        v = r.get(col)
        if is_int(v) and v in (0, 1):
            p[key] = v == 1
        elif is_int(v):
            unknown[col], raw[col] = "out-of-set", v
        elif v is not None:
            unknown[col] = "type-mismatch"
    if p.get("trashed"):
        p["deleted"] = {"source": "files.is_trashed"}
    when = None
    for col, kind_t, unit in (("datetaken", None, "ms"), ("date_added", "added", "s"), ("date_modified", "modified", "s")):
        v = r.get(col)
        if is_int(v):
            t = number_status(raw, col, v, unit)
            if t and unit == "ms" and v < 10**11:  # seconds in a milliseconds column, or before 1973-03-03: not told apart
                t, raw[col + "_status"] = None, "invalid"
            if t and kind_t:
                times[kind_t] = t
            elif t:
                when = t
        elif v is not None:
            unknown[col] = "type-mismatch"
    lat, lon = r.get("latitude"), r.get("longitude")
    if lat is None and lon is None:
        raw["location_state"] = "not-indexed"
    else:
        good = [isinstance(v, (int, float)) and abs(v) <= lim for v, lim in ((lat, 90), (lon, 180))]
        if any(v is not None and not g for v, g in zip((lat, lon), good)):
            p["location"] = {"coordinate_state": "invalid"}
        elif None in (lat, lon):
            p["location"] = {"coordinate_state": "partial"}
        else:
            p["location"] = {"latitude": js(lat), "longitude": js(lon)}
        for col, v in (("latitude", lat), ("longitude", lon)):
            if isinstance(v, (int, float)):
                raw[col] = js(v)
            elif v is not None:
                unknown[col] = "type-mismatch"
    for col in RAW_INT:
        v = r.get(col)
        if is_int(v):
            raw[col] = v
        elif v is not None:
            unknown[col] = "type-mismatch"
    for col in RAW_TEXT:
        text(raw, unknown, p, col, col, r.get(col), raw)
    if recovered:
        raw["file_state"] = "not-joined-recovered"
    elif "path" not in p:
        raw["file_state"] = "no-path"
    elif not p["path"].startswith("/") or "*" in p["path"] or any(e in ("", ".", "..") for e in p["path"][1:].split("/")) or "path" in raw.get("text_flags", []):
        raw["file_state"] = "not-searchable"
    else:
        hits = [f for f in forms(p["path"]) if f in PRESENT]
        if len(hits) == 1:
            raw["file_state"], p["file"] = "linked", {"artifact_id": "@id:" + hits[0], "sha256": "@sha256:" + hits[0]}
        else:
            raw["file_state"] = "ambiguous" if hits else "missing"
    if "/com.android.providers.media/" in remote:
        raw["store"] = "legacy"
    if unknown:
        raw["unknown_columns"] = unknown
    if "truncated_fields" in p:
        p["truncated_fields"].sort()
    p["raw"] = raw
    name = p.get("name") or p.get("path") or ""
    plain = name.isprintable() and len(name) <= 120
    parts = [kind] + ([re.sub(r"\.\d+Z$", "Z", when)] if when else []) + ([name] if name else [])
    parts += (["[trashed]"] if p.get("trashed") else []) + (["[hidden]"] if hidden else [])
    body = "\n".join(p[k] for k in ("path", "name", "album") if p.get(k))
    return {"table": "files", "rowid": r["rowid"], "file": file, "type": "media", "source_path": remote if file != "any" else "",
            "time": when, "time_end": None, "times": times, "deleted": bool(p.get("trashed")),
            "summary": " ".join(parts) if plain else None, "body": body, "payload": p}


def row(i, **kw):
    name = kw.get("_display_name", "IMG_%d.jpg" % i)
    base = {"_id": i, "_data": DCIM + name if isinstance(name, str) else None, "_display_name": name, "_size": 1000 + i,
            "mime_type": "image/jpeg", "media_type": 1, "date_added": T + i, "date_modified": T + 2 * i, "datetaken": (T - i) * 1000 + 123,
            "width": 4032, "height": 3024, "orientation": 90, "bucket_display_name": "Camera", "format": 14337,
            "volume_name": "external_primary", "relative_path": "DCIM/Camera/", "owner_package_name": "com.example.camera"}
    base.update(kw)
    return base


def rows():
    trash = ".trashed-%d-IMG_7.jpg" % (T + 2592000)
    return [
        row(1, is_favorite=1),
        row(2, _display_name="VID_2.mp4", mime_type="video/mp4", media_type=3, duration=61500),
        row(3, _data="/storage/emulated/0/Music/a.mp3", _display_name="a.mp3", mime_type="audio/mpeg", media_type=2),
        row(4, _data="/storage/emulated/0/DCIM", _display_name="DCIM", mime_type=None, media_type=0, format=12289, datetaken=None),
        row(5, _data="/storage/emulated/0/Music/l.m3u", _display_name="l.m3u", mime_type="audio/x-mpegurl", media_type=4),
        row(6, _data="/storage/emulated/0/.private/IMG_6.png", mime_type="image/png", media_type=0, bucket_display_name=".private"),
        row(7, _data=DCIM + trash, is_trashed=1, date_expires=T + 2592000),
        row(8, _data=DCIM + ".pending-%d-IMG_8.jpg" % (T + 604800), is_pending=1, date_expires=T + 604800),
        row(9, datetaken=None),
        row(10, datetaken=0, date_added=0),
        row(11, datetaken=-1, date_modified=-5),
        row(12, owner_package_name=None, orientation=None, bucket_display_name=None),
        row(13, latitude=-33.8567844, longitude=-70.6482709),
        row(14, latitude=0.0, longitude=0.0),
        row(15, latitude=12.5),
        row(16, latitude=91.0, longitude=10.0),
        row(17, media_type=None, mime_type=None),
        row(18, media_type=C.Raw(b"photo")),
        row(19, _data=C.Raw(DCIM.encode() + b"bad\xff\x00name.jpg"), _display_name=C.Raw(b"bad\xff\x00name.jpg"), _size=-4, is_favorite=7),
        row(20, media_type=9, mime_type="VIDEO/3GPP", _display_name="c.3gp"),
        row(21, _data=DCIM + "star*.jpg", _display_name="star*.jpg"),
        row(22, _data=None, _display_name="\u202egpj.exe"),
        row(23, _data="/storage/1A2B-3C4D/DCIM/" + "x" * 5000 + ".jpg", _display_name="card.jpg", volume_name="1a2b-3c4d"),
        row(24, media_type=6, mime_type="application/pdf", _data="/storage/emulated/0/a.pdf", _display_name="a.pdf"),
        row(25, media_type=9, mime_type="text/plain", _data="/storage/emulated/0/b.txt", _display_name="b.txt"),
        row(26, _data="/storage/emulated/0/Pictures", _display_name="Pictures", mime_type=None, media_type=None, format=12289,
            _size=None, date_added=None, datetaken=None, width=None, height=None),  # as insertDirectory writes it
        row(27, datetaken=T),
        row(28, media_type=2, mime_type="video/mp4", _display_name="VID_28.mp4"),
    ]


def oracle(files, ddl, variant, remote):
    exp = C.expect_header(FAMILY, variant, ddl)
    exp["extra_files"] = [{"remote_path": k, "content_b64": base64.b64encode(v).decode()} for k, v in sorted(PRESENT.items())]
    view = C.engine_view(files, ["files"])
    if "files" not in view:
        return exp
    lone = set(files) == {"db"}
    not_media, states = {}, {}
    for r in view["files"]:
        e = expect_file(r, remote, "db" if lone else "any")
        if e is None:
            exp["warnings"].append({"table": "files", "rowid": r["rowid"], "contains": "neither media_type nor mime_type says what the file is"})
        elif isinstance(e, str):
            not_media[e] = not_media.get(e, 0) + 1
        else:
            exp["records"].append(e)
            st = e["payload"]["raw"]["file_state"]
            states[st] = states.get(st, 0) + 1
    notes = exp["notes"]
    for name, counts in (("not_media", not_media), ("files", states)):
        if counts:
            notes[name] = ",".join("%s:%d" % kv for kv in sorted(counts.items()))
    if "/com.android.providers.media/" in remote:
        notes["store"] = "the store of the provider that Android 11 replaced; no newer store of this Android user is in the case"
    if exp["warnings"]:
        notes["unmapped_rows.files"] = str(len(exp["warnings"]))
    C.note_columns(list(view["files"][0])[1:], [(n, n in ("_data", "media_type")) for n in MAPPED], "files", notes)
    return exp


def version_of(ddl):
    with open(os.path.join(SCHEMAS, ddl), encoding="utf-8") as f:
        return int(re.search(r"^-- user_version (\d+)$", f.read(), re.M).group(1))


def build(work, ddl, some, page_size=4096):
    path = os.path.join(work, "e.db")
    con = C.connect(path, page_size=page_size)
    con.executescript(C.load_ddl(ddl, SCHEMAS)[0])
    con.execute("pragma user_version = %d" % version_of(ddl))
    with C.batch(con):
        for r in some:
            C.insert(con, "files", r)
    return path, con


def plain(ddl, variant, remote):
    def make(work):
        path, con = build(work, ddl, rows())
        con.close()
        files = {"db": C.read(path)}
        return files, oracle(files, ddl, variant, remote)
    return make


def variant_1307(work):
    """The rows in the database file; row 30 and the trashing of row 9 only in the WAL."""
    path, con = build(work, "1307.sql", rows())
    con.execute("pragma journal_mode = wal")
    con.close()
    r = row(30)
    C.kill_child(path, ["pragma wal_autocheckpoint = 0",
                        "insert into files(%s) values (%s)" % (",".join(r), ",".join(C.lit(v) for v in r.values())),
                        "update files set is_trashed = 1, date_expires = %d where _id = 9" % (T + 2592000)])
    files = {"db": C.read(path), "wal": C.read(path + "-wal")}
    return files, oracle(files, "1307.sql", "gallery-1307", MODULE)


def variant_upgraded(work):
    """Rows 1 to 14 written at version 1023, before the ALTERs: short records, whose later columns read as their defaults."""
    ddl = "1023-upgraded-1307.sql"
    path = os.path.join(work, "e.db")
    ph = C.load_ddl(ddl, SCHEMAS)
    con = C.connect(path)
    con.executescript(ph[0])
    with C.batch(con):
        for r in rows()[:14]:
            C.insert(con, "files", r)
    con.executescript(ph[1])
    con.execute("pragma user_version = %d" % version_of(ddl))
    with C.batch(con):
        for r in rows()[14:]:
            C.insert(con, "files", r)
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, ddl, "gallery-1023-upgraded-1307", MODULE)


def variant_deleted(work):
    """Rows 1 and 2 live; rows 50 to 59 (56: a folder, 57: undecidable) deleted, so their pages go to the freelist."""
    ddl = "1307.sql"
    pad = "https://example.test/" + "r" * 300
    gone = [row(i, download_uri=pad) for i in range(50, 60)]
    gone[6].update(media_type=0, mime_type=None)
    gone[7].update(media_type=None, mime_type=None)
    path, con = build(work, ddl, rows()[:2] + gone, page_size=1024)
    scen = SCENARIOS["gallery-deleted"] = C.Scenario(CLAIMED)
    scen.write("files", scen.snap(con, "files"))
    scen.want("files", scen.snap(con, "files", "_id between 50 and 59"), label="files")
    con.execute("create table scratch(k integer primary key, v text)")  # its page becomes the freelist trunk, which overwrites cells
    con.execute("insert into scratch values (1, 'scratch')")
    con.execute("drop table scratch")
    with C.batch(con):
        con.execute("delete from files where _id between 50 and 59")
    if con.execute("pragma freelist_count").fetchone()[0] < 4:
        raise SystemExit("gallery-deleted: no freelist pages")
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, ddl, "gallery-deleted", MODULE)


def variant_nofiles(work):
    path = os.path.join(work, "e.db")
    con = C.connect(path)
    con.execute("create table log (time DATETIME, message TEXT)")
    con.close()
    files = {"db": C.read(path)}
    return files, oracle(files, "1307.sql", "gallery-nofiles", MODULE)


def recover_expect(variant, files):
    def expect_fn(table, d, env, file):
        e = expect_file(d, "", file, recovered=True)
        if e is None:
            return C.Unmapped("neither media_type nor mime_type says what the file is")
        return C.Unmapped("the row is no photo or video: " + e) if isinstance(e, str) else e
    return C.recover_oracle(variant, files, SCENARIOS[variant], lambda f: None, expect_fn)


VARIANTS = {"gallery-900": plain("900.sql", "gallery-900", LEGACY), "gallery-1023": plain("1023.sql", "gallery-1023", LEGACY),
            "gallery-1307": variant_1307, "gallery-1023-upgraded-1307": variant_upgraded,
            "gallery-1506": plain("1506.sql", "gallery-1506", MODULE), "gallery-deleted": variant_deleted,
            "gallery-nofiles": variant_nofiles}
