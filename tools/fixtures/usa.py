#!/usr/bin/env python3
"""Makes internal/draw/usa.bin, the map of the United States behind the map of the case window.

  python3 -I tools/fixtures/usa.py <folder with the sources> internal/draw/coast.bin internal/draw/usa.bin

The sources are of the United States Census Bureau (public domain), under https://www2.census.gov/geo/:
  tiger/GENZ2023/shp/cb_2023_us_county_500k.zip                              borders, 1:500,000
  tiger/TIGER2023/PRISECROADS/tl_2023_<state>_prisecroads.zip, 56 files      primary and secondary roads
  docs/maps-data/data/gazetteer/2023_Gazetteer/2023_Gaz_place_national.zip   towns
  docs/maps-data/data/gazetteer/Gaz_places_national.zip                      their population in 2010, for the order alone
SOURCES is the SHA-256 of the list of their names and SHA-256 sums.

The file is gzip. Its numbers are varints as in encoding/binary, signed ones zigzag; positions are in 1/2000 degree, each the
difference from the one before it, longitude first. It holds
  the road numbers: how many, then of each the length and the text;
  the lines: how many, then of each its kind (0 outline, 1 state, 2 county, 3 motorway, 4 highway), its road number (0 for
    none, else its place in the list from 1), the number of its points and the points;
  the towns, the largest first: how many, then of each the position, the length of the name and the name;
  the parts of coast.bin that the outline replaces: how many, then the place of each among all parts of all lines, as the
    difference from the one before.
"""
import collections
import concurrent.futures
import gzip
import hashlib
import math
import pathlib
import re
import struct
import sys
import zipfile

SOURCES = "394f12bd1a1569a16da1662fdba6a352fe6a0407b4e4ea762d0a77691456e88d"
UNIT = 2000          # positions in a degree
OFF = 500            # how far a line may leave its source, in millionths of a degree
OUTLINE, STATE, COUNTY, MOTORWAY, HIGHWAY = range(5)


def shapes(path):
    """The records of a shapefile, each with its lines in millionths of a degree."""
    with zipfile.ZipFile(path) as z:
        name = next(n for n in z.namelist() if n.endswith(".shp"))
        shp, dbf = z.read(name), z.read(name[:-3] + "dbf")
    count, head, size = struct.unpack("<IHH", dbf[4:12])
    fields, p, at = [], 32, 1
    while dbf[p] != 13:
        fields.append((dbf[p:p + 11].split(b"\0")[0].decode(), at, dbf[p + 16]))
        at, p = at + dbf[p + 16], p + 32
    p = 100
    for i in range(count):
        row = dbf[head + i * size:head + (i + 1) * size]
        body = shp[p + 8:p + 8 + 2 * struct.unpack(">I", shp[p + 4:p + 8])[0]]
        p += 8 + len(body)
        parts, points = struct.unpack("<ii", body[36:44])
        starts = [*struct.unpack(f"<{parts}i", body[44:44 + 4 * parts]), points]
        xy = struct.unpack(f"<{2 * points}d", body[44 + 4 * parts:44 + 4 * parts + 16 * points])
        dots = [(round(x * 1e6), round(y * 1e6)) for x, y in zip(xy[::2], xy[1::2])]
        yield ({n: row[a:a + w].decode("utf-8").strip() for n, a, w in fields},
               [dots[a:b] for a, b in zip(starts, starts[1:])])


def edges(lines):
    for line in lines:
        for a, b in zip(line, line[1:]):
            if a != b:
                yield (a, b) if a < b else (b, a)


def chains(kinds):
    """The edges joined to the longest lines that are of one kind and pass no crossing."""
    near = collections.defaultdict(list)
    for a, b in kinds:
        near[a].append(b)
        near[b].append(a)
    kind = lambda a, b: kinds[(a, b) if a < b else (b, a)]
    through = {p for p, n in near.items() if len(n) == 2 and kind(p, n[0]) == kind(p, n[1])}
    left = dict.fromkeys(kinds)

    def walk(a, b):
        line = [a, b]
        left.pop((a, b) if a < b else (b, a))
        while b in through:
            c = near[b][0] if near[b][0] != a else near[b][1]
            edge = (b, c) if b < c else (c, b)
            if edge not in left:
                break
            left.pop(edge)
            line.append(c)
            a, b = b, c
        return kind(line[0], line[1]), line

    for p in sorted(near):
        if p not in through:
            for q in near[p]:
                if ((p, q) if p < q else (q, p)) in left:
                    yield walk(p, q)
    while left:  # rings
        yield walk(*next(iter(left)))


def thin(line):
    """The points of the line that are needed for no point to be farther than OFF from it (Douglas and Peucker)."""
    keep, todo = {0, len(line) - 1}, [(0, len(line) - 1)]
    narrow = math.cos(math.radians(line[0][1] / 1e6))
    while todo:
        a, b = todo.pop()
        (ax, ay), (bx, by) = line[a], line[b]
        dx, dy = (bx - ax) * narrow, by - ay
        length, worst, at = dx * dx + dy * dy, OFF * OFF, None
        for i in range(a + 1, b):
            px, py = (line[i][0] - ax) * narrow, line[i][1] - ay
            u = min(1, max(0, (px * dx + py * dy) / length)) if length else 0
            d = (px - u * dx) ** 2 + (py - u * dy) ** 2
            if d > worst:
                worst, at = d, i
        if at is not None:
            keep.add(at)
            todo += [(a, at), (at, b)]
    return [line[i] for i in sorted(keep)]


def coarse(kinds):
    out = []
    for kind, line in chains(kinds):
        dots = [(round(x * UNIT / 1e6), round(y * UNIT / 1e6)) for x, y in thin(line)]
        dots = [p for i, p in enumerate(dots) if i == 0 or p != dots[i - 1]]
        if len(dots) > 1:
            out.append((kind, dots))
    return out


def borders(path):
    beside = collections.defaultdict(list)
    for row, lines in shapes(path):
        for e in edges(lines):
            beside[e].append(row["STATEFP"])
    return coarse({e: (OUTLINE if len(s) == 1 else COUNTY if len(set(s)) == 1 else STATE, "") for e, s in beside.items()})


NUMBER = re.compile(r"(?:[NSEW]{1,2} )?(I-|US Hwy|US Rte|State Hwy|State Rte|State Rd) ?-?(H-?|M ?-?)?([A-Z]?\d{1,4}[A-Za-z]?)"
                    r"(?: ([NSEW]{1,2}))?(?: \(?(?:Hov|Express Lanes?|Express Toll)\)?)?")


# The routes that run in two branches, or three, each with a letter of its own: with the letters, and the states in which they do.
# The letter behind any other number is a direction of travel. The source writes both in the same ways, "35E" and "35 E".
BRANCHES = {("I-", "35"): ("EW", "MN TX"), ("I-", "69"): ("ECW", "TX"), ("US", "9"): ("W", "NJ NY"), ("US", "11"): ("EW", "TN VA"),
            ("US", "19"): ("EW", "NC TN"), ("US", "25"): ("EW", "KY TN"), ("US", "31"): ("EW", "KY TN"), ("US", "45"): ("EW", "TN"),
            ("US", "49"): ("EW", "MS"), ("US", "70"): ("NS", "TN"), ("State", "99"): ("EW", "OR")}


def number(row, state):
    """The number of a road, with how much it says: interstate, US highway, state highway, none. A business road, a bypass or
    an old road has none, as it is not the road of that number."""
    m = NUMBER.fullmatch(row["FULLNAME"])
    if m and row["RTTYP"] in ("I", "U", "S"):
        sign, letter, digits = m[1], (m[2] or "").strip(" -"), m[3].upper()
        letters, states = BRANCHES.get((sign.split()[0], digits.rstrip("NSEWC")), ("", ""))
        if state in states.split() and m[4] and m[4] in letters:
            digits += m[4]
        elif not sign.startswith("State") and digits[-1] in "NSEW" and (state not in states.split() or digits[-1] not in letters):
            digits = digits[:-1]
        if sign == "I-" and letter != "M":
            return 0, "I-" + letter + digits
        if sign.startswith("US") and not letter:
            return 1, "US " + digits
        if sign.startswith("State") and (not letter or (letter, state) == ("M", "MI")):
            return 2, state + " " + digits
    return 3, ""


def around(lines):
    xs, ys = zip(*(p for line in lines for p in line))
    return min(xs), min(ys), max(xs), max(ys)


def branched(path, state):
    """The routes that the source writes without a letter also on pieces of their branches, each with the corners around the
    branches: a piece in there is of a branch, and nothing says of which. US 9 and US 70 also run beside their branches."""
    signs = {"I-": "I-", "US": "US ", "State": state + " "}
    names = {signs[sign] + digits + letter: signs[sign] + digits for (sign, digits), (letters, states) in BRANCHES.items()
             if state in states.split() and digits not in ("9", "70") for letter in letters}
    out = {}
    for row, lines in shapes(path) if names else ():
        route = names.get(number(row, state)[1])
        if route:
            a, b = around(lines), out.get(route, around(lines))
            out[route] = (min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3]))
    return out


def roads(job):
    path, state = job
    best, branches = {}, branched(path, state)
    for row, lines in shapes(path):
        rank, text = number(row, state)
        if text in branches:
            a, b = around(lines), branches[text]
            if a[0] >= b[0] and a[1] >= b[1] and a[2] <= b[2] and a[3] <= b[3]:
                rank, text = 3, ""
        this = (MOTORWAY if row["MTFCC"] == "S1100" else HIGHWAY, rank, text[-1:].isdigit(), text)  # a branch before its route
        for e in edges(lines):
            best[e] = min(best.get(e, this), this)
    return coarse({e: (kind, text) for e, (kind, _, _, text) in best.items()})


KIND = re.compile(r" (city and borough|city|town|village|borough|CDP|municipality|zona urbana|comunidad|corporation|"
                  r"(consolidated|metropolitan|unified|metro|metro township|urban county) ?(government)?)$")


NAMES = {"Urban Honolulu": "Honolulu", "Nashville-Davidson": "Nashville", "Louisville/Jefferson County": "Louisville",
         "Athens-Clarke County": "Athens", "Augusta-Richmond County": "Augusta", "San Buenaventura (Ventura)": "Ventura",
         "Hartsville/Trousdale County": "Hartsville"}
# Large towns whose limits take in so much water that the point of the source is far from the town.
MIDDLES = {"0667000": (-122.4194, 37.7749), "2255000": (-90.0715, 29.9511), "4817000": (-97.3964, 27.8006)}


def table(path):
    with zipfile.ZipFile(path) as z:
        raw = z.read(z.namelist()[0])
    try:
        text = raw.decode("utf-8")
    except UnicodeDecodeError:
        text = raw.decode("latin-1")
    rows = [[c.strip() for c in line.split("\t")] for line in text.splitlines()]
    return [dict(zip(rows[0], r)) for r in rows[1:]]


def towns(now, before):
    people = {r["GEOID"].zfill(7): int(r["POP10"]) for r in table(before)}
    out = []
    for r in table(now):
        name = KIND.sub("", r["NAME"].removesuffix(" (balance)"))
        name = NAMES.get(name, name.removesuffix(" Town"))
        lon, lat = float(r["INTPTLONG"]), float(r["INTPTLAT"])
        lon, lat = MIDDLES.get(r["GEOID"], (lon, lat))
        out.append((-people.get(r["GEOID"], 0), r["GEOID"], round(lon * UNIT), round(lat * UNIT), name))
    return [t[2:] for t in sorted(out)]


def replaced(coast, outline):
    """The parts of the coarse coast that run along the finer outline: both ends and the middle are within 0.18 degrees of it."""
    size, most = UNIT // 4, 0.18 * UNIT
    cells = collections.defaultdict(list)
    for line in outline:
        for (ax, ay), (bx, by) in zip(line, line[1:]):
            for i in range(min(ax, bx) // size, max(ax, bx) // size + 1):
                for j in range(min(ay, by) // size, max(ay, by) // size + 1):
                    cells[i, j].append((ax, ay, bx, by))

    def near(x, y):
        x, y = x * UNIT / 100, y * UNIT / 100
        narrow = math.cos(math.radians(y / UNIT))
        for i in range(-3, 4):  # three, as a degree of longitude is short in the north
            for j in (-1, 0, 1):
                for ax, ay, bx, by in cells.get((int(x // size) + i, int(y // size) + j), ()):
                    px, py, dx, dy = (x - ax) * narrow, y - ay, (bx - ax) * narrow, by - ay
                    u = min(1, max(0, (px * dx + py * dy) / (dx * dx + dy * dy)))
                    if math.hypot(px - u * dx, py - u * dy) <= most:
                        return True
        return False

    numbers = struct.unpack(f"<{len(coast) // 2}h", coast)
    out, at, part = [], 0, 0
    while at < len(numbers):
        n = numbers[at]
        line = list(zip(numbers[at + 1:at + 1 + 2 * n:2], numbers[at + 2:at + 1 + 2 * n:2]))
        at += 1 + 2 * n
        for (ax, ay), (bx, by) in zip(line, line[1:]):
            if near(ax, ay) and near(bx, by) and near((ax + bx) / 2, (ay + by) / 2):
                out.append(part)
            part += 1
    return out


class Writer:
    def __init__(self):
        self.out, self.x, self.y = bytearray(), 0, 0

    def count(self, n):
        while n > 127:
            self.out.append(n & 127 | 128)
            n >>= 7
        self.out.append(n)

    def point(self, x, y):
        for d in (x - self.x, y - self.y):
            self.count(2 * d if d >= 0 else -2 * d - 1)
        self.x, self.y = x, y

    def text(self, s):
        self.count(len(s.encode()))
        self.out += s.encode()


def main(folder, coast, target):
    folder = pathlib.Path(folder)
    county, now, before = (folder / n for n in ("cb_2023_us_county_500k.zip", "2023_Gaz_place_national.zip", "Gaz_places_national.zip"))
    states = {row["STATEFP"]: row["STUSPS"] for row, _ in shapes(county)}
    jobs = [(folder / f"tl_2023_{n}_prisecroads.zip", s) for n, s in sorted(states.items())]
    names = [county, now, before] + [p for p, _ in jobs]
    sums = hashlib.sha256("".join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n" for p in names).encode()).hexdigest()
    if sums != SOURCES:
        sys.exit(f"the sources are not the files this program was written for: {sums}")
    with concurrent.futures.ProcessPoolExecutor(4) as pool:
        border = pool.submit(borders, county)
        big_first = sorted(jobs, key=lambda j: -j[0].stat().st_size)
        found = dict(zip([s for _, s in big_first], pool.map(roads, big_first)))
        lines = border.result() + [line for _, s in jobs for line in found[s]]
    lines.sort(key=lambda l: l[0][0])
    numbers = sorted({text for (_, text), _ in lines if text})
    place = {text: i + 1 for i, text in enumerate(numbers)} | {"": 0}
    w = Writer()
    w.count(len(numbers))
    for text in numbers:
        w.text(text)
    w.count(len(lines))
    for (kind, text), line in lines:
        w.count(kind)
        w.count(place[text])
        w.count(len(line))
        for x, y in line:
            w.point(x, y)
    found = towns(now, before)
    w.count(len(found))
    for x, y, name in found:
        w.point(x, y)
        w.text(name)
    parts = replaced(pathlib.Path(coast).read_bytes(), [line for (kind, _), line in lines if kind == OUTLINE])
    w.count(len(parts))
    for a, b in zip([0, *parts], parts):
        w.count(b - a)
    out = gzip.compress(bytes(w.out), 9, mtime=0)
    pathlib.Path(target).write_bytes(out)
    for k in range(5):
        of = [line for (kind, _), line in lines if kind == k]
        print("kind", k, len(of), "lines", sum(map(len, of)), "points")
    print(len(numbers), "road numbers", len(found), "towns", len(parts), "parts of the coast")
    print(len(out), hashlib.sha256(out).hexdigest())


if __name__ == "__main__":
    main(*sys.argv[1:])
