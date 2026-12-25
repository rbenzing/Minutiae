"""Photo and video files with Exif and movie metadata, and the records they must give (plan 4K2).

    py -3 -B -I tools/fixtures/media_files.py internal/parsers/mediafiles/testdata/files.json

Every file is a few hundred bytes: the metadata structures without a real picture. The encoders share no code with the Go
decoder, and the expected values are literals from the spec, not computed from the files. Every value is fictional.

The layouts follow the metadata reader, the item table and the movie writer of the published Android platform source.
"""
import json
import struct
import sys

ASCII, SHORT, LONG, RATIONAL, SRATIONAL, BYTE = 2, 3, 4, 5, 10, 1
MAKE, MODEL, SOFTWARE, DATETIME = 0x10F, 0x110, 0x131, 0x132
ORIGINAL, DIGITIZED, OFFSET_ORIGINAL, SUBSEC_ORIGINAL = 0x9003, 0x9004, 0x9011, 0x9291


def txt(tag, s):
    b = s.encode("latin-1") + b"\0"
    return tag, ASCII, len(b), b


def rat(e, tag, *pairs, typ=RATIONAL):
    return tag, typ, len(pairs), b"".join(struct.pack(e + ("iI" if typ == SRATIONAL else "II"), n, d) for n, d in pairs)


def directory(e, at, entries):
    """One directory at the offset at; values longer than four bytes follow it."""
    entries = sorted(entries)
    tail_at, tail, out = at + 2 + 12 * len(entries) + 4, b"", struct.pack(e + "H", len(entries))
    for tag, typ, count, data in entries:
        out += struct.pack(e + "HHI", tag, typ, count)
        if len(data) <= 4:
            out += data.ljust(4, b"\0")
        else:
            out += struct.pack(e + "I", tail_at + len(tail))
            tail += data + b"\0" * (len(data) % 2)
    return out + struct.pack(e + "I", 0) + tail


def tiff(e, main=(), photo=(), gps=()):
    head = (b"II*\0" if e == "<" else b"MM\0*") + struct.pack(e + "I", 8)
    link = lambda tag, v: (tag, LONG, 1, struct.pack(e + "I", v))
    size = len(directory(e, 8, list(main) + [link(0x8769, 0), link(0x8825, 0)]))
    p = directory(e, 8 + size, photo)
    g_at = 8 + size + len(p)
    links = [link(0x8769, 8 + size)] + ([link(0x8825, g_at)] if gps else [(0x8825 - 1, LONG, 1, b"\0" * 4)])
    return head + directory(e, 8, list(main) + links) + p + (directory(e, g_at, gps) if gps else b"")


def jpeg(x):
    app0 = b"\xff\xe0" + struct.pack(">H", 16) + b"JFIF\0\1\1\0\0\1\0\1\0\0"
    app1 = b"\xff\xe1" + struct.pack(">H", len(x) + 8) + b"Exif\0\0" + x if x is not None else b""
    return b"\xff\xd8" + app0 + app1 + b"\xff\xda\x00\x02" + b"picture" + b"\xff\xd9"


def png(x):
    chunk = lambda t, d: struct.pack(">I", len(d)) + t + d + b"\0\0\0\0"
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", bytes(13)) + chunk(b"eXIf", x) + chunk(b"IDAT", b"pic") + chunk(b"IEND", b"")


def box(typ, *parts):
    d = b"".join(parts)
    return struct.pack(">I", len(d) + 8) + typ + d


def heic(x):
    item = struct.pack(">I", 6) + b"Exif\0\0" + x
    infe = lambda i, t: box(b"infe", b"\2\0\0\1", struct.pack(">HH", i, 0), t, b"\0")
    def head(at):
        loc = lambda i, off, n: struct.pack(">HHHHII", i, 0, 0, 1, off, n)
        return box(b"ftyp", b"heic\0\0\0\0mif1heic") + box(
            b"meta", bytes(4), box(b"hdlr", bytes(8), b"pict", bytes(13)), box(b"pitm", bytes(4), b"\0\1"),
            box(b"iinf", bytes(4), struct.pack(">H", 2), infe(1, b"hvc1"), infe(50, b"Exif")),
            box(b"iloc", b"\1\0\0\0", b"\x44\0", struct.pack(">H", 2), loc(1, 0, 1), loc(50, at, len(item))))
    return head(len(head(0)) + 8) + box(b"mdat", item)


def movie(created, *extra, handler=b"vide", brand=b"qt  "):
    mvhd = box(b"mvhd", struct.pack(">IIIII", 0, created, created, 600, 1500), bytes(80))
    trak = box(b"trak", box(b"tkhd", bytes(84)), box(b"mdia", box(b"mdhd", bytes(24)), box(b"hdlr", bytes(8), handler, bytes(13))))
    return box(b"ftyp", brand + bytes(4)) + box(b"mdat", b"frames") + box(b"moov", mvhd, trak, *extra)


def udta(place):
    return box(b"udta", box(b"\xa9xyz", struct.pack(">HH", len(place), 0x15C7), place))


def keys(full, *pairs):
    names = b"".join(box(b"mdta", k) for k, _ in pairs)
    values = b"".join(box(struct.pack(">I", i + 1), box(b"data", struct.pack(">II", 1, 0), v)) for i, (_, v) in enumerate(pairs))
    return box(b"meta", b"\0" * 4 if full else b"", box(b"hdlr", bytes(8), b"mdta", bytes(13)),
               box(b"keys", struct.pack(">II", 0, len(pairs)), names), box(b"ilst", values))


def gps(e, lat, latref, lon, lonref, *more):
    return [txt(1, latref), rat(e, 2, *lat), txt(3, lonref), rat(e, 4, *lon), *more]


CAM = [txt(MAKE, "Acme"), txt(MODEL, "Phone 1")]
TAKEN = [txt(ORIGINAL, "2023:11:14 19:13:20")]
SANTIAGO = ([(33, 1), (27, 1), (0, 1)], "S", [(70, 1), (40, 1), (1200, 100)], "W")
QT = b"com.apple.quicktime."
A = "android:/data/media/0/DCIM/Camera/"
I = "ios:CameraRollDomain/Media/DCIM/100APPLE/"


def cases():
    """(logical path, bytes, expected record or None, reason of the warning or "")."""
    e = "<"
    cam = {"camera_make": "Acme", "camera_model": "Phone 1"}
    yield (A + "zoned.jpg", jpeg(tiff(e, CAM + [txt(SOFTWARE, "os 14"), txt(DATETIME, "2023:11:15 08:00:00")],
                                      TAKEN + [txt(OFFSET_ORIGINAL, "-03:00"), txt(SUBSEC_ORIGINAL, "25")],
                                      gps(e, *SANTIAGO, (5, BYTE, 1, b"\0"), rat(e, 6, (5205, 10)), rat(e, 7, (22, 1), (13, 1), (5, 1)), txt(29, "2023:11:14")))),
           {"time": "2023-11-14T19:13:20.25~local-03:00", "times": {"modified": "2023-11-15T08:00:00~local", "gps_fix": "2023-11-14T22:13:05Z"},
            "payload": dict(cam, kind="image", name="zoned.jpg", path="/data/media/0/DCIM/Camera/zoned.jpg", software="os 14",
                            location={"latitude": -33.45, "longitude": -70.67}),
            "raw": {"format": "jpeg", "datetime_original": "2023:11:14 19:13:20", "datetime_original_offset": "-03:00", "altitude_m": 520.5,
                    "gps_latitude": "33/1 27/1 0/1", "gps_latitude_ref": "S"}}, "")
    e = ">"
    yield (A + "local.JPG", jpeg(tiff(e, CAM, TAKEN)),
           {"time": "2023-11-14T19:13:20~local", "payload": dict(cam, kind="image"), "raw": {"location_state": "none-in-file"}}, "")
    yield (I + "IMG_0001.HEIC", heic(tiff(e, CAM, TAKEN + [txt(OFFSET_ORIGINAL, "+05:30")], gps(e, [(28, 1), (3684, 100), (0, 1)], "N", [(77, 1), (12, 1), (0, 1)], "E"))),
           {"time": "2023-11-14T19:13:20~local+05:30", "payload": {"kind": "image", "name": "IMG_0001.HEIC", "location": {"latitude": 28.614, "longitude": 77.2}},
            "raw": {"format": "heif"}}, "")
    yield (I + "IMG_0002.PNG", png(tiff(e, [], TAKEN)), {"time": "2023-11-14T19:13:20~local", "raw": {"format": "png"}}, "")
    yield (A + "raw.dng", tiff("<", CAM, TAKEN), {"time": "2023-11-14T19:13:20~local", "raw": {"format": "tiff"}}, "")
    yield (A + "null-island.jpg", jpeg(tiff(e, [], [], gps(e, [(0, 1)] * 3, "N", [(0, 1)] * 3, "E"))),
           {"payload": {"location": {"latitude": 0, "longitude": 0}}, "raw": {"time_state": "none-in-file"}}, "")
    yield (A + "no-letter.jpg", jpeg(tiff(e, [], [], [rat(e, 2, (33, 1), (27, 1), (0, 1)), rat(e, 4, (70, 1), (40, 1), (0, 1))])),
           {"payload": {"location": {"coordinate_state": "partial"}}, "raw": {"location_state": "no-hemisphere", "gps_longitude": "70/1 40/1 0/1"}}, "")
    yield (A + "one-letter.jpg", jpeg(tiff(e, [], [], [txt(1, "N"), rat(e, 2, (33, 1), (27, 1), (0, 1)), rat(e, 4, (70, 1), (40, 1), (0, 1))])),
           {"payload": {"location": {"coordinate_state": "partial"}}}, "")
    yield (A + "no-fix.jpg", jpeg(tiff(e, CAM, TAKEN, gps(e, [(0, 0)] * 3, "N", [(0, 0)] * 3, "E", txt(9, "V")))),
           {"payload": {"location": {"coordinate_state": "invalid"}}, "time": "2023-11-14T19:13:20~local", "raw": {"gps_status": "V", "gps_latitude": "0/0 0/0 0/0"}}, "")
    yield (A + "zero-date.jpg", jpeg(tiff(e, CAM, [txt(ORIGINAL, "0000:00:00 00:00:00"), txt(DIGITIZED, "2023:11:14 19:13:20")])),
           {"payload": cam, "raw": {"datetime_original_state": "unreadable", "datetime_original": "0000:00:00 00:00:00", "datetime_digitized": "2023:11:14 19:13:20"}}, "")
    yield (A + "odd-offset.jpg", jpeg(tiff(e, CAM, TAKEN + [txt(OFFSET_ORIGINAL, "+99:00")])),
           {"time": "2023-11-14T19:13:20~local", "raw": {"datetime_original_offset_state": "unreadable", "datetime_original_offset": "+99:00"}}, "")
    yield (A + "latin.jpg", jpeg(tiff(e, [txt(MAKE, "Caf\xe9")], [])),
           {"payload": {"camera_make": "Caf�"}, "raw": {"camera_make_flags": ["invalid_utf8"], "camera_make_raw_b64": "Q2Fm6Q=="}}, "")
    yield (A + "stripped.jpg", jpeg(None), None, "")
    yield (A + "software-only.jpg", jpeg(tiff(e, [txt(SOFTWARE, "editor")])), None, "")
    yield (A + "not-a-photo.jpg", b"SQLite format 3\0" + bytes(64), None, "")
    cut = jpeg(tiff(e, CAM, TAKEN, gps(e, *SANTIAGO)))
    yield (A + "cut.jpg", cut[:170], {"time": "2023-11-14T19:13:20~local", "payload": cam, "raw": {"location_state": "unknown-damaged"}}, "media-file-damaged: ")
    yield (I + "IMG_0003.MOV", movie(3782844800, udta(b"+37.3318-122.0312/"),
                                     keys(False, (QT + b"location.ISO6709", b"+37.3318-122.0312+010.500/"), (QT + b"creationdate", b"2023-11-14T14:13:18-0800"),
                                          (QT + b"make", b"Acme"), (QT + b"model", b"Phone 1"), (QT + b"software", b"17.1"))),
           {"time": "2023-11-14T14:13:18~local-08:00",
            "payload": dict(cam, kind="video", software="17.1", duration_ms=2500, location={"latitude": 37.3318, "longitude": -122.0312}),
            "raw": {"format": "mp4", "time_source": "creation-date", "movie_created": "3782844800", "altitude_m": 10.5}}, "")
    yield (A + "VID_1.mp4", movie(3782844800, udta(b"-33.4500-070.6667/"), brand=b"mp42"),
           {"time": "2023-11-14T22:13:20Z", "payload": {"kind": "video", "location": {"latitude": -33.45, "longitude": -70.6667}},
            "raw": {"time_source": "movie-header"}}, "")
    yield (A + "two-places.mp4", movie(3782844800, udta(b"-33.4500-070.6667/"), keys(True, (QT + b"location.ISO6709", b"+10.0000+020.0000/"))),
           {"time": "2023-11-14T22:13:20Z", "payload": {"location": {"latitude": 10, "longitude": 20}}, "raw": {"location_conflict": True}}, "")
    yield (A + "unix-epoch.mp4", movie(1700000000), {"payload": {"kind": "video"}, "raw": {"movie_created_state": "out-of-range", "movie_created": "1700000000"}}, "")
    # times that only the zone, or the leap second, moves out of 1970 to 2099: no time, and the batch goes on
    yield (A + "before-1970.jpg", jpeg(tiff(e, CAM, [txt(ORIGINAL, "1970:01:01 00:00:00"), txt(OFFSET_ORIGINAL, "+02:00")])),
           {"payload": cam, "raw": {"datetime_original": "1970:01:01 00:00:00", "datetime_original_state": "out-of-range"}}, "")
    yield (A + "after-2099.jpg", jpeg(tiff(e, CAM, [txt(ORIGINAL, "2099:12:31 23:59:59"), txt(OFFSET_ORIGINAL, "-02:00")],
                                           gps(e, *SANTIAGO, rat(e, 7, (23, 1), (59, 1), (60, 1)), txt(29, "2099:12:31")))),
           {"payload": cam, "raw": {"datetime_original_state": "out-of-range", "gps_fix_state": "out-of-range", "gps_date": "2099:12:31"}}, "")
    yield (A + "late.mov", movie(3782844800, keys(False, (QT + b"creationdate", b"2099-12-31T23:59:59-0800"))),
           {"time": "2023-11-14T22:13:20Z", "raw": {"time_source": "movie-header", "creation_date_state": "out-of-range"}}, "")
    yield (A + "height.jpg", jpeg(tiff(e, [], [], gps(e, *SANTIAGO, (5, BYTE, 1, b"\3"), rat(e, 6, (25, 1))))),
           {"payload": {"location": {"latitude": -33.45, "longitude": -70.67}}, "raw": {"altitude_state": "unknown-reference", "gps_altitude": "25/1", "altitude_m": None}}, "")
    yield (A + "two-heights.mp4", movie(0, udta(b"+10+20/"), keys(True, (QT + b"location.ISO6709", b"+95.0+010.0+8850/"))),
           {"payload": {"location": {"latitude": 10, "longitude": 20}}, "raw": {"altitude_m": None}}, "")
    yield (A + "half-place.jpg", jpeg(tiff(e, [], [], [txt(1, "N"), rat(e, 2, (0, 1), (0, 1), (0, 1), (0, 1)), txt(3, "E"), rat(e, 4, (70, 1), (40, 1), (0, 1))])),
           {"payload": {"location": {"coordinate_state": "partial"}}, "raw": {"location_state": "unknown-damaged"}}, "media-file-damaged: exif-gps malformed")
    yield (A + "bad-place.mp4", movie(0, udta(b"somewhere/")), {"payload": {"location": {"coordinate_state": "invalid"}}}, "")
    yield (A + "no-clock.mp4", movie(0), None, "")
    yield (A + "voice.3gp", movie(3782844800, handler=b"soun"), None, "")
    yield (A + "unfinished.mp4", box(b"ftyp", b"mp42" + bytes(4)) + box(b"mdat", b"frames"), None, "media-file-damaged: movie malformed")


def main():
    out = [{"logical": p, "hex": b.hex(), "record": r, "warning": w} for p, b, r, w in cases()]
    with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
        json.dump(out, f, indent=1, ensure_ascii=True, sort_keys=True)
        f.write("\n")


main()
