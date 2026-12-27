#!/usr/bin/env python3
"""Makes the files of the browser test of the case window: internal/cli/testdata/media.

  python3 tools/fixtures/window_media.py FFMPEG OUTDIR

FFMPEG is an ffmpeg with libx265 and libx264. Files:

  hevc.mp4        1 s of testsrc, 64x48, HEVC, as phones record it
  heic-grid.heic  a HEIC picture of 160x112 made of 3x2 tiles of 64x64, each of one colour, with the properties irot 1
                  (a quarter turn against the clock) and imir 1 (left to right), in this order
  long.mp4        20 s of testsrc, 64x48, H.264 with a whole picture every second, the index first: long enough to be
                  played before its end is read

No tool at hand writes a HEIC with a chosen grid, so the boxes are written here, after ISO/IEC 23008-12. The colours of
the tiles, in the order of the grid: red, green, blue, yellow, magenta, cyan.
"""
import pathlib
import struct
import subprocess
import sys

COLOURS = ["red", "lime", "blue", "yellow", "magenta", "cyan"]
X265 = "log-level=none:pools=none:frame-threads=1:info=0"


def ffmpeg(tool, source, *out):
    r = subprocess.run([tool, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", source, "-c:v", "libx265",
                        "-pix_fmt", "yuv420p", "-threads", "1", "-fflags", "+bitexact", "-flags:v", "+bitexact", *out], check=True, capture_output=True)
    return r.stdout


def box(typ, *parts):
    b = b"".join(parts)
    return struct.pack(">I", 8 + len(b)) + typ + b


def full(typ, version, *parts):
    return box(typ, struct.pack(">I", version << 24), *parts)


def units(stream):
    """The NAL units of an Annex B stream."""
    out = []
    for x in stream.replace(b"\0\0\0\1", b"\0\0\1").split(b"\0\0\1")[1:]:
        out.append(x)
    return out


def unescaped(b):
    return b.replace(b"\0\0\3", b"\0\0")


def main():
    tool, out = sys.argv[1], pathlib.Path(sys.argv[2])
    out.mkdir(parents=True, exist_ok=True)
    ffmpeg(tool, "testsrc=size=64x48:rate=10:duration=1", "-x265-params", X265, "-tag:v", "hvc1", "-map_metadata", "-1", str(out / "hevc.mp4"))
    subprocess.run([tool, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=64x48:rate=10:duration=20", "-c:v", "libx264", "-g", "10",
                    "-pix_fmt", "yuv420p", "-threads", "1", "-fflags", "+bitexact", "-flags:v", "+bitexact", "-map_metadata", "-1", "-movflags", "+faststart", str(out / "long.mp4")], check=True)
    tiles, sets = [], None
    for c in COLOURS:
        nal = units(ffmpeg(tool, "color=c=%s:size=64x64:rate=1:duration=1" % c, "-x265-params", X265, "-frames:v", "1", "-f", "hevc", "-"))
        kind = lambda n: n[0] >> 1 & 63
        mine = [n for n in nal if kind(n) in (32, 33, 34)]
        if sets not in (None, mine):
            sys.exit("the tiles do not share one decoder configuration")
        sets = mine
        tiles.append(b"".join(struct.pack(">I", len(n)) + n for n in nal if kind(n) < 32))
    ptl = unescaped(next(n for n in sets if n[0] >> 1 & 63 == 33))[3:15]  # profile, compatibility, constraints, level
    config = b"\1" + ptl + bytes([0xF0, 0, 0xFC, 0xFD, 0xF8, 0xF8, 0, 0, 0x0F, len(sets)])
    for n in sets:
        config += bytes([0x80 | n[0] >> 1 & 63]) + struct.pack(">HH", 1, len(n)) + n

    ids = list(range(2, 2 + len(tiles)))
    infe = lambda i, typ: full(b"infe", 2, struct.pack(">HH", i, 0), typ, b"\0")
    ispe = lambda w, h: full(b"ispe", 0, struct.pack(">II", w, h))
    props = box(b"ipco", box(b"hvcC", config), ispe(64, 64), ispe(160, 112), box(b"irot", b"\1"), box(b"imir", b"\1"))
    links = struct.pack(">I", 1 + len(ids)) + struct.pack(">HB", 1, 3) + bytes([3, 0x84, 0x85])
    for i in ids:
        links += struct.pack(">HB", i, 2) + bytes([0x81, 2])

    def meta(data):
        locs = struct.pack(">HHHHII", 1, 1, 0, 1, 0, 8)
        for i, t in zip(ids, tiles):
            locs += struct.pack(">HHHHII", i, 0, 0, 1, data, len(t))
            data += len(t)
        n = struct.pack(">H", 1 + len(ids))
        return full(b"meta", 0, full(b"hdlr", 0, b"\0" * 4 + b"pict" + b"\0" * 13), full(b"pitm", 0, struct.pack(">H", 1)),
                    full(b"iinf", 0, n, infe(1, b"grid"), *[infe(i, b"hvc1") for i in ids]), full(b"iloc", 1, b"\x44\0", n, locs),
                    full(b"iref", 0, box(b"dimg", struct.pack(">HH", 1, len(ids)), *[struct.pack(">H", i) for i in ids])),
                    box(b"iprp", props, full(b"ipma", 0, links)), box(b"idat", struct.pack(">BBBBHH", 0, 0, 1, 2, 160, 112)))

    head = box(b"ftyp", b"heic", b"\0" * 4, b"mif1heic")
    start = len(head) + len(meta(0)) + 8
    (out / "heic-grid.heic").write_bytes(head + meta(start) + box(b"mdat", *tiles))


main()
