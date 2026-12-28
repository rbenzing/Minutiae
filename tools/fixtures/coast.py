#!/usr/bin/env python3
"""Makes internal/draw/coast.bin, the coast lines behind the map of the case window.

  python3 -I tools/fixtures/coast.py ne_110m_coastline.geojson internal/draw/coast.bin

The source is Natural Earth 1:110 million, coastline, v5.1.2 (public domain):
https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_110m_coastline.geojson
The file is a list of lines, all numbers little-endian int16: the number of points of the line, then longitude and
latitude of each in hundredths of a degree.
"""
import hashlib
import json
import pathlib
import struct
import sys

SHA256 = "851f581ff5ffb844deed8ae1a9ce22e3c4bb3d74fa342cadb5d8e39b41ae7c3c"


def main(source, target):
    raw = pathlib.Path(source).read_bytes()
    if hashlib.sha256(raw).hexdigest() != SHA256:
        sys.exit("the source is not the file this program was written for")
    out = b""
    for feature in json.loads(raw)["features"]:
        shape = feature["geometry"]
        lines = [shape["coordinates"]] if shape["type"] == "LineString" else shape["coordinates"]
        for line in lines:
            out += struct.pack("<h", len(line))
            for lon, lat in line:
                out += struct.pack("<hh", round(lon * 100), round(lat * 100))
    pathlib.Path(target).write_bytes(out)
    print(len(out), hashlib.sha256(out).hexdigest())


main(*sys.argv[1:])
