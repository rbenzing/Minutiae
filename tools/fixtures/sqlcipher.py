#!/usr/bin/env python3
"""Encrypted database fixtures written by the real SQLCipher library (plans 10A and 4L).

Usage: python -B sqlcipher.py --module-dir DIR --out internal/decode/sqlcipher/testdata
       python -B sqlcipher.py --module-dir DIR --out OUT --encrypt PLAIN.db.gz --profile NAME --text TABLE.COLUMN

The second form writes OUT/PLAIN.encrypted.db.gz and its log from a plain fixture (and its .db-wal.gz): the
library copies every table, and the texts of TABLE.COLUMN reach their final values only in the log.

DIR holds the unpacked wheel sqlcipher3 0.7.0 (see tools/fixtures/README.md for its SHA-256).
The library makes random salts and IVs, so the files are not byte-reproducible; expect.json is
written by the library's own reader in the same run and is the oracle of the Go tests.
The keys are test values and protect nothing.
"""

import argparse
import gzip
import hashlib
import json
import pathlib
import shutil
import sys
import tempfile

SECRET = bytes(range(32)).hex()
KEYSPEC = bytes(range(0x40, 0x70)).hex()

PROFILES = {
    # A 64-digit text passphrase, one KDF round, compatibility 3.
    "passphrase-v3": {
        "key": SECRET,
        "pragmas": [
            "PRAGMA cipher_default_kdf_iter = 1",
            "PRAGMA cipher_default_page_size = 4096",
            f"PRAGMA key = '{SECRET}'",
            "PRAGMA cipher_compatibility = 3",
            "PRAGMA kdf_iter = '1'",
            "PRAGMA cipher_page_size = 4096",
        ],
    },
    # A raw 32-byte key and 16-byte salt, SQLCipher 4 defaults, 32 plain header bytes.
    "rawkey-v4": {
        "key": KEYSPEC,
        "pragmas": [f"PRAGMA key = \"x'{KEYSPEC}'\"", "PRAGMA cipher_plaintext_header_size = 32"],
    },
}


def rows(con):
    return [list(r) for r in con.execute("SELECT id, body FROM note ORDER BY id")]


def build(sqlite, name, profile, out, tmp):
    path = tmp / f"{name}.db"
    con = opened(sqlite, path, profile)
    con.execute("CREATE TABLE note (id INTEGER PRIMARY KEY, body TEXT)")
    con.execute("BEGIN")
    for i in range(1, 41):
        con.execute("INSERT INTO note VALUES (?, ?)", (i, f"first {i} " + "x" * 300))
    con.execute("COMMIT")
    con.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchall()
    main_rows = rows(con)
    # Generation 1 of the log, checkpointed but not truncated; generation 2 overwrites its start,
    # so the log ends in frames of an older generation.
    con.execute("BEGIN")
    for i in range(41, 81):
        con.execute("INSERT INTO note VALUES (?, ?)", (i, f"second {i} " + "y" * 300))
    con.execute("COMMIT")
    con.execute("PRAGMA wal_checkpoint(RESTART)").fetchall()
    con.execute("UPDATE note SET body = 'changed in the log' WHERE id = 1")
    con.execute("DELETE FROM note WHERE id = 80")
    files = {}
    for suffix in ("", "-wal"):
        dst = out / f"{name}.db{suffix}"
        shutil.copyfile(str(path) + suffix, dst)
        files[dst.name] = hashlib.sha256(dst.read_bytes()).hexdigest()
    entry = {
        "key": profile["key"],
        "cipher_version": con.execute("PRAGMA cipher_version").fetchone()[0],
        "files": files,
        "rows": rows(con),
        "first_rows": len(main_rows),
    }
    con.close()
    return entry


def opened(sqlite, path, profile):
    con = sqlite.connect(str(path), isolation_level=None)
    for p in profile["pragmas"]:
        con.execute(p).fetchall()
    con.execute("PRAGMA journal_mode = WAL").fetchall()
    con.execute("PRAGMA wal_autocheckpoint = 0").fetchall()
    return con


def dump(con, schema):
    """Every table with its columns and stored values; blobs and invalid text compare as bytes."""
    con.text_factory = bytes
    names = [r[0].decode() for r in con.execute(f"SELECT name FROM {schema}.sqlite_master WHERE type = 'table' ORDER BY name")]
    return {n: con.execute(f'SELECT rowid, * FROM {schema}."{n}" ORDER BY rowid').fetchall() for n in names}


def encrypt(sqlite, source, profile, text, out, tmp):
    table, column = text.split(".")
    name = source.name.removesuffix(".db.gz")
    plain = tmp / "plain.db"
    for suffix in ("", "-wal"):
        packed = source.with_name(f"{name}.db{suffix}.gz")
        if packed.exists():
            pathlib.Path(str(plain) + suffix).write_bytes(gzip.decompress(packed.read_bytes()))
    path = tmp / "encrypted.db"
    con = opened(sqlite, path, profile)
    con.execute("ATTACH DATABASE ? AS plain KEY ''", (str(plain),))
    con.execute("SELECT sqlcipher_export('main', 'plain')").fetchall()
    version = con.execute("PRAGMA plain.user_version").fetchone()[0]
    con.execute(f"PRAGMA main.user_version = {version}")
    con.execute(f"UPDATE main.{table} SET {column} = 'only before the log' WHERE {column} IS NOT NULL")
    con.execute("PRAGMA main.wal_checkpoint(TRUNCATE)").fetchall()
    con.execute(f"UPDATE main.{table} SET {column} = (SELECT p.{column} FROM plain.{table} p WHERE p.rowid = main.{table}.rowid)")
    if dump(con, "main") != dump(con, "plain"):
        sys.exit("the encrypted copy does not hold the rows of the plain database")
    for suffix in ("", "-wal"):
        data = pathlib.Path(str(path) + suffix).read_bytes()
        (out / f"{name}.encrypted.db{suffix}.gz").write_bytes(gzip.compress(data, mtime=0))
    con.close()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--module-dir", required=True)
    ap.add_argument("--out", required=True, type=pathlib.Path)
    ap.add_argument("--encrypt", type=pathlib.Path)
    ap.add_argument("--profile", choices=sorted(PROFILES))
    ap.add_argument("--text", default="message.body")
    args = ap.parse_args()
    if bool(args.encrypt) != bool(args.profile):
        ap.error("--encrypt and --profile go together")
    sys.path.insert(0, args.module_dir)
    from sqlcipher3 import dbapi2 as sqlite

    with tempfile.TemporaryDirectory(dir=args.out) as tmp:
        if args.encrypt:
            encrypt(sqlite, args.encrypt, PROFILES[args.profile], args.text, args.out, pathlib.Path(tmp))
            return
        expect = {n: build(sqlite, n, p, args.out, pathlib.Path(tmp)) for n, p in PROFILES.items()}
    (args.out / "expect.json").write_text(json.dumps(expect, indent=1) + "\n", encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
