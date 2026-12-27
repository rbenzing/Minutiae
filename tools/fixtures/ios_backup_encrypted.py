#!/usr/bin/env python3
"""An encrypted iOS backup, and its plain contents as the oracle (plan 10B).

Usage: python -B -I tools/fixtures/ios_backup_encrypted.py --sms internal/parsers/iossms/testdata/ios17-wal \
           --out internal/decode/backupcrypt/testdata/backup.zip

The cipher here is written from FIPS 197 and RFC 3394 and shares nothing with the Go code: it checks itself against the
vectors of both documents, and AES-GCM (SP 800-38D) against those of its specification, before it writes. Python's sqlite3 writes Manifest.db. The output is byte-reproducible for one
SQLite version. The password and all keys are test values and protect nothing.
"""

import argparse
import datetime
import gzip
import hashlib
import io
import json
import plistlib
import sqlite3
import struct
import tempfile
import zipfile
from pathlib import Path

PASSWORD = "NOT-A-REAL-pässword 1"
UDID = "00008030-000000000000001E"


def _tables():
    sbox, p, q = [0] * 256, 1, 1
    while True:
        p = p ^ ((p << 1) & 0xFF) ^ (0x1B if p & 0x80 else 0)
        q ^= (q << 1) & 0xFF
        q ^= (q << 2) & 0xFF
        q ^= (q << 4) & 0xFF
        if q & 0x80:
            q ^= 0x09
        x = q
        for n in range(1, 5):
            x ^= ((q << n) | (q >> (8 - n))) & 0xFF
        sbox[p] = x ^ 0x63
        if p == 1:
            break
    sbox[0] = 0x63
    return sbox


SBOX = _tables()
DOUBLE = [((v << 1) ^ (0x1B if v & 0x80 else 0)) & 0xFF for v in range(256)]


class AES:
    def __init__(self, key):
        nk = len(key) // 4
        self.rounds = nk + 6
        w = [list(key[i : i + 4]) for i in range(0, len(key), 4)]
        rcon = 1
        for i in range(nk, 4 * (self.rounds + 1)):
            t = list(w[i - 1])
            if i % nk == 0:
                t = [SBOX[b] for b in t[1:] + t[:1]]
                t[0] ^= rcon
                rcon = DOUBLE[rcon]
            elif nk > 6 and i % nk == 4:
                t = [SBOX[b] for b in t]
            w.append([a ^ b for a, b in zip(w[i - nk], t)])
        self.keys = [sum(w[i : i + 4], []) for i in range(0, len(w), 4)]

    def block(self, data):
        s = [a ^ b for a, b in zip(data, self.keys[0])]
        for r in range(1, self.rounds + 1):
            s = [SBOX[s[(i + 4 * (i % 4)) % 16]] for i in range(16)]
            if r < self.rounds:
                out = []
                for c in range(0, 16, 4):
                    a = s[c : c + 4]
                    x = a[0] ^ a[1] ^ a[2] ^ a[3]
                    out += [a[i] ^ x ^ DOUBLE[a[i] ^ a[(i + 1) % 4]] for i in range(4)]
                s = out
            s = [a ^ b for a, b in zip(s, self.keys[r])]
        return bytes(s)


def cbc(key, data):
    """AES-CBC with a zero IV over data, which the caller has padded."""
    aes, prev, out = AES(key), bytes(16), bytearray()
    for i in range(0, len(data), 16):
        prev = aes.block(bytes(a ^ b for a, b in zip(data[i : i + 16], prev)))
        out += prev
    return bytes(out)


def pad(data):
    n = 16 - len(data) % 16
    return data + bytes([n]) * n


def wrap(kek, key):
    """RFC 3394 key wrap."""
    aes, a = AES(kek), b"\xa6" * 8
    r = [key[i : i + 8] for i in range(0, len(key), 8)]
    for j in range(6):
        for i in range(len(r)):
            b = aes.block(a + r[i])
            a = (int.from_bytes(b[:8], "big") ^ (len(r) * j + i + 1)).to_bytes(8, "big")
            r[i] = b[8:]
    return a + b"".join(r)


def gf_mul(x, y):
    """The product in GF(2^128) as SP 800-38D, 6.3 defines it, on integers whose highest bit is bit 0."""
    z = 0
    for i in range(127, -1, -1):
        if x >> i & 1:
            z ^= y
        y = y >> 1 ^ (0xE1 << 120 if y & 1 else 0)
    return z


def ghash(h, data):
    y = 0
    for i in range(0, len(data), 16):
        y = gf_mul(y ^ int.from_bytes(data[i : i + 16], "big"), h)
    return y


def gcm(key, nonce, data):
    """AES-GCM without further data (SP 800-38D, 7.1): the ciphertext and the 16-byte tag. The nonce may be empty."""
    aes = AES(key)
    h = int.from_bytes(aes.block(bytes(16)), "big")
    fill = lambda b: b + bytes(-len(b) % 16)
    j0 = nonce + b"\0\0\0\1" if len(nonce) == 12 else ghash(h, fill(nonce) + struct.pack(">QQ", 0, 8 * len(nonce))).to_bytes(16, "big")
    count, out = int.from_bytes(j0[12:], "big"), bytearray()
    for i in range(0, len(data), 16):
        count = (count + 1) & 0xFFFFFFFF
        out += bytes(a ^ b for a, b in zip(data[i : i + 16], aes.block(j0[:12] + struct.pack(">I", count))))
    tag = ghash(h, fill(bytes(out)) + struct.pack(">QQ", 0, 8 * len(data)))
    return bytes(out) + (tag ^ int.from_bytes(aes.block(j0), "big")).to_bytes(16, "big")


def self_check():
    # the GCM specification, test cases 13 and 14
    assert gcm(bytes(32), bytes(12), b"").hex() == "530f8afbc74536b9a963b4f1c4cb738b"
    assert gcm(bytes(32), bytes(12), bytes(16)).hex() == "cea7403d4d606b6e074ec5d3baf39d18d0d1c8a799996bf0265b98b5d48ab919"
    k = bytes(range(32))
    pt = bytes.fromhex("00112233445566778899aabbccddeeff")
    assert AES(k).block(pt).hex() == "8ea2b7ca516745bfeafc49904b496089"  # FIPS 197, C.3
    got = wrap(k, pt + bytes(range(16)))  # RFC 3394, 4.6
    assert got.hex() == "28c9f404c4b810f4cbccb35cfb87f8263f5786e2d80ed326cbc7f0e71a99f43bfb988b9b7a02dd21"


def secret(label):
    return hashlib.sha256(b"test key " + label.encode()).digest()


def tlv(tag, value):
    if isinstance(value, int):
        value = struct.pack(">I", value)
    return tag.encode("ascii") + struct.pack(">I", len(value)) + value


CLASSES = {1: 2, 2: 2, 3: 2, 4: 2, 6: 2, 7: 2, 9: 3, 11: 3}  # protection class: WRAP; bit 1 means bound to the device


def class_key(c):
    return secret(f"class {c}")


def key_bag(double, password=PASSWORD):
    salt, dpsl = secret("salt")[:20], secret("dpsl")[:20]
    k = password.encode("utf-8")
    bag = tlv("VERS", 5) + tlv("TYPE", 1) + tlv("UUID", secret("bag")[:16]) + tlv("HMCK", secret("hmck")) + tlv("WRAP", 1)
    bag += tlv("SALT", salt) + tlv("ITER", 100)
    if double:
        bag += tlv("DPWT", 1) + tlv("DPIC", 1000) + tlv("DPSL", dpsl)
        k = hashlib.pbkdf2_hmac("sha256", k, dpsl, 1000, 32)
    k = hashlib.pbkdf2_hmac("sha1", k, salt, 100, 32)
    for c, w in CLASSES.items():
        bag += tlv("UUID", secret(f"uuid {c}")[:16]) + tlv("CLAS", c) + tlv("WRAP", w) + tlv("KTYP", 0)
        bag += tlv("WPKY", wrap(k, class_key(c)))
    return bag


def wrapped(c, key):
    return struct.pack("<I", c) + wrap(class_key(c), key)


def archive(rel, size, c, enc):
    uid = plistlib.UID
    root = {
        "$class": uid(3), "LastModified": 1700000000, "Flags": 0, "GroupID": 501, "UserID": 501, "Mode": 0o100644,
        "InodeNumber": 7, "Birth": 1700000000, "LastStatusChange": 1700000000, "Size": size, "ProtectionClass": c,
        "RelativePath": uid(2),
    }
    objs = ["$null", root, rel, {"$classname": "MBFile", "$classes": ["MBFile", "NSObject"]}]
    if enc is not None:
        root["EncryptionKey"] = uid(4)
        objs += [{"$class": uid(5), "NS.data": enc}, {"$classname": "NSMutableData", "$classes": ["NSMutableData", "NSData", "NSObject"]}]
    top = {"$version": 100000, "$archiver": "NSKeyedArchiver", "$top": {"root": uid(1)}, "$objects": objs}
    return plistlib.dumps(top, fmt=plistlib.FMT_BINARY)


def manifest_db(rows):
    with tempfile.TemporaryDirectory(dir=".") as d:
        p = Path(d) / "m.db"
        con = sqlite3.connect(p)
        con.execute("CREATE TABLE Files (fileID TEXT PRIMARY KEY, domain TEXT, relativePath TEXT, flags INTEGER, file BLOB)")
        con.execute("CREATE TABLE Properties (key TEXT PRIMARY KEY, value BLOB)")
        con.executemany("INSERT INTO Files VALUES (?,?,?,?,?)", rows)
        con.commit()
        con.close()
        return p.read_bytes()


def der(tag, body):
    n = len(body)
    size = bytes([n]) if n < 128 else bytes([0x80 + (n.bit_length() + 7) // 8]) + n.to_bytes((n.bit_length() + 7) // 8, "big")
    return bytes([tag]) + size + body


def der_items(attrs):
    out = b""
    for name, v in attrs.items():
        if isinstance(v, int):
            enc = der(2, v.to_bytes(v.bit_length() // 8 + 1, "big"))
        elif isinstance(v, bytes):
            enc = der(4, v)
        elif isinstance(v, datetime.datetime):
            enc = der(24, v.strftime("%Y%m%d%H%M%SZ").encode())
        else:
            enc = der(12, v.encode())
        out += der(0x30, der(12, name.encode()) + enc)
    return der(0x31, out)


def keychain():
    """keychain-backup.plist, and what each item of it must come to."""
    when = datetime.datetime(2024, 5, 6, 7, 8, 9)
    tables = {"genp": [], "inet": [], "cert": [], "keys": []}
    expect = []

    def add(table, label, version, c, attrs, state, change=None, outer=None):
        key, head = secret("item " + label), struct.pack("<II", version, c)
        w = wrap(class_key(c), key)
        if version == 0:
            blob = head + w + cbc(key, pad(attrs["v_Data"]))
        else:
            plain = plistlib.dumps(attrs, fmt=plistlib.FMT_BINARY) if version == 2 else der_items(attrs)
            blob = head + struct.pack("<I", len(w)) + w + gcm(key, b"", plain)
        blob = change(blob) if change else blob
        ref = table.encode() + struct.pack("<Q", len(tables[table]) + 1)
        tables[table].append({**(outer or {}), "v_Data": blob, "v_PersistentRef": ref})
        expect.append({"table": table, "label": label, "version": version, "class": c, "state": state})

    add("genp", "wifi", 3, 7, {"acct": "Cafe Network", "svce": "AirPort", "agrp": "apple", "cdat": when, "tomb": 0,
                               "zzzz": "SECRET-unknown-attribute", "v_Data": b"SECRET-wifi"}, "read")
    add("genp", "mail", 2, 6, {"acct": b"ann@example.org", "svce": "com.example.mail", "agrp": "com.example", "mdat": when,
                               "v_Data": b"SECRET-mail"}, "read")
    add("genp", "device", 3, 9, {"acct": "device", "v_Data": b"SECRET-device"}, "unavailable")
    add("genp", "tag", 3, 6, {"acct": "tag", "v_Data": b"SECRET-tag"}, "damaged", lambda b: b[:-1] + bytes([b[-1] ^ 1]))
    add("genp", "new", 9, 6, {"acct": "new", "v_Data": b"SECRET-new"}, "unsupported")
    add("genp", "short", 3, 6, {"acct": "short", "v_Data": b"SECRET-short"}, "damaged", lambda b: b[:30])
    add("inet", "old", 0, 6, {"v_Data": b"SECRET-old"}, "unverified", outer={"acct": "bob", "srvr": "example.org", "yyyy": "SECRET-outer"})
    add("keys", "key", 3, 7, {"labl": "a key", "kcls": 1, "v_Data": b"SECRET-" + bytes(range(128, 160))}, "read")
    return plistlib.dumps(tables, fmt=plistlib.FMT_BINARY), expect


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--sms", required=True, help="prefix of a .db.gz and .db-wal.gz fixture")
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    self_check()
    sms = [gzip.decompress(Path(a.sms + s).read_bytes()) for s in (".db.gz", ".db-wal.gz")]
    chain, chain_items = keychain()
    photo = b"\xff\xd8\xff\xe0 not a photo " * 40
    H, C = "HomeDomain", "CameraRollDomain"
    # domain, path, content, class, what is special
    files = [
        (H, "Library/SMS/sms.db", sms[0], 3, ""),
        (H, "Library/SMS/sms.db-wal", sms[1], 3, ""),
        (C, "Media/DCIM/100APPLE/IMG_0001.JPG", photo, 3, ""),
        (H, "Library/whole-blocks.bin", bytes(range(32)), 4, ""),
        (H, "Library/empty.bin", b"", 4, ""),
        (H, "Library/empty-no-key.bin", b"", 0, "emptynokey"),
        (H, "Library/other-size.bin", b"longer than the row says", 4, "size"),
        (H, "Library/bad-padding.bin", b"p" * 40, 4, "padding"),
        (H, "Library/cut.bin", b"c" * 100, 4, "cut"),
        (H, "Library/device-only.bin", b"never readable here", 11, ""),
        (H, "Library/no-key.bin", b"held without a key", 4, "nokey"),
        (H, "Library/not-listed.bin", b"held, not in Manifest.db", 4, "unlisted"),
        (H, "Library/bad-row.bin", b"its row is no archive", 4, "badrow"),
        ("KeychainDomain", "keychain-backup.plist", chain, 3, ""),
    ]
    out, rows, expect = {}, [], []
    for domain, rel, data, c, special in files:
        fid = hashlib.sha1(f"{domain}-{rel}".encode()).hexdigest()
        key = secret("file " + rel)
        body = pad(data)
        if special == "padding":
            body = body[:-1] + b"\x00"
        enc = cbc(key, body)
        if special == "cut":
            enc = enc[:-5]
        if special == "emptynokey":
            enc = b""
        size = len(data) - 4 if special == "size" else len(data)
        blob = archive(rel, size, c, None if special in ("nokey", "emptynokey") else wrapped(c, key))
        if special == "badrow":
            blob = b"bplist00 damaged"
        if special != "unlisted":
            rows.append((fid, domain, rel, 1, blob))
        out[f"{fid[:2]}/{fid}"] = enc
        expect.append({"domain": domain, "path": rel, "file_id": fid, "class": c, "special": special,
                       "size": len(data), "sha256": hashlib.sha256(data).hexdigest()})
    rows.append((hashlib.sha1(f"{H}-Library".encode()).hexdigest(), H, "Library", 2, archive("Library", 0, 0, None)))
    db, dbkey = manifest_db(rows), secret("manifest")
    out["Manifest.db"] = cbc(dbkey, pad(db))
    for name, double in (("Manifest.plist", True), ("Manifest-one-round.plist", False)):
        out[name] = plistlib.dumps({"IsEncrypted": True, "Version": "10.0", "BackupKeyBag": key_bag(double),
                                    "ManifestKey": wrapped(3, dbkey), "Lockdown": {"ProductVersion": "17.0"}}, fmt=plistlib.FMT_BINARY)
    out["expect.json"] = json.dumps({"udid": UDID, "password": PASSWORD, "manifest_sha256": hashlib.sha256(db).hexdigest(),
                                     "files": expect, "keychain": chain_items}, indent=1).encode()
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        for name in sorted(out):
            z.writestr(zipfile.ZipInfo(name, (2026, 1, 1, 0, 0, 0)), out[name], zipfile.ZIP_DEFLATED)
    Path(a.out).parent.mkdir(parents=True, exist_ok=True)
    Path(a.out).write_bytes(buf.getvalue())
    print(a.out, len(buf.getvalue()), "bytes;", len(files), "files")


if __name__ == "__main__":
    main()
