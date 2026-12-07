"""PostboxEncoder values, message entries, keys and PeerIds (plan 4I6, Task 4).

Written from design sections 4.4-4.7 and the pinned facts in schemas/telegram-ios (typehashes.tsv,
keys.tsv); it reads no Go code and shares nothing with the Go decoder. Plan 4I6b Task 4 adds the t6 media entries,
the t14 read states, the t4 index rows and the MediaId (facts.tsv layout.t6.*, layout.t14.*, layout.t4.*,
layout.media_id at the pin). Value integers are little-endian
(native on the devices), key integers big-endian. Used only by telegram_ios.py.

An object is a plain, JSON-able spec so the generator's SCENARIOS can hold literals:

    {"cls": "TelegramUser" | <int hash>, "f": [[key, type, value], ...], "codable": False}

A field may carry a fourth item "unchecked": the hostile and mixed-type rows write a key in a type keys.tsv does not
give it (plan 4I6b M55: a count written as Int32 and as String). "hash" (an int) replaces the class hash on the wire
while the keys are still checked against "cls" (plan 4I6b M52: a site-typed element whose stored hash is another
class's).

type is one of i32 i64 bool double str obj i32a i64a objs objd bytes nil stra bytesa, or wire. A bytes value is a
hex string, or {"root": <object spec>} (the encode-codable form: a root object stored in a Data value); objs is a list
of object specs; objd a list of [key object, value object] pairs; bytesa a list of hex strings. A wire value is
[<type>, <hex>]: the field head of that type, then those bytes as they are, unchecked (plan 4I6c Task 5: a hostile
value cut inside, such as a poll's rs whose v element runs past the object's end).
"""
import os
import struct

SCHEMAS = os.path.join(os.path.dirname(os.path.abspath(__file__)), "schemas", "telegram-ios")

T_I32, T_I64, T_BOOL, T_DOUBLE, T_STR, T_OBJ, T_I32A, T_I64A, T_OBJS, T_OBJD, T_BYTES, T_NIL, T_STRA, T_BYTESA = range(14)
TYPE_CODE = {"i32": T_I32, "i64": T_I64, "bool": T_BOOL, "double": T_DOUBLE, "str": T_STR, "obj": T_OBJ,
             "i32a": T_I32A, "i64a": T_I64A, "objs": T_OBJS, "objd": T_OBJD, "bytes": T_BYTES, "nil": T_NIL,
             "stra": T_STRA, "bytesa": T_BYTESA}
# keys.tsv names its types with the plan's words; the encoder's own short names map onto them
FACT_TYPE = {"i32": "int32", "i64": "int64", "bool": "bool", "double": "double", "str": "string", "obj": "object",
             "objs": "objectarray", "i32a": "int32array", "i64a": "int64array", "objd": "objectdict", "bytes": "bytes",
             "nil": "nil", "stra": "stringarray", "bytesa": "bytesarray"}

SEED = 0xF7CA7FD2


def murmur3_32(data, seed=SEED):
    """MurmurHash3 x86-32 (the published algorithm), the Postbox type hash of a class name."""
    c1, c2, m = 0xCC9E2D51, 0x1B873593, 0xFFFFFFFF

    def rotl(x, r):
        return ((x << r) | (x >> (32 - r))) & m

    h = seed & m
    n = len(data) // 4 * 4
    for i in range(0, n, 4):
        k = struct.unpack_from("<I", data, i)[0]
        k = rotl(k * c1 & m, 15) * c2 & m
        h = (rotl(h ^ k, 13) * 5 + 0xE6546B64) & m
    k = 0
    tail = data[n:]
    if tail:
        for j in range(len(tail) - 1, -1, -1):
            k = (k << 8) | tail[j]
        k = rotl(k * c1 & m, 15) * c2 & m
        h ^= k
    h ^= len(data)
    h ^= h >> 16
    h = h * 0x85EBCA6B & m
    h ^= h >> 13
    h = h * 0xC2B2AE35 & m
    h ^= h >> 16
    return h


def _load_tsv(name):
    with open(os.path.join(SCHEMAS, name), encoding="utf-8") as f:
        rows = [line.rstrip("\n").split("\t") for line in f]
    return rows[0], rows[1:]


def _load_hashes():
    _, rows = _load_tsv("typehashes.tsv")
    return {r[0]: (int(r[1], 16), r[2], r[3]) for r in rows}  # class -> (hash, rendering, status)


def _load_keys():
    """(class, key) -> the type keys.tsv states, for every row: a key read at the pin is typed even when every older
    tag lacks it."""
    _, rows = _load_tsv("keys.tsv")
    return {(r[0], r[1]): r[2] for r in rows}


HASHES = _load_hashes()
KEYS = _load_keys()
KEY_CLASSES = {c for c, _ in KEYS}


def class_hash(cls):
    """cls is a class name from typehashes.tsv, an unlisted name (hashed here) or an int literal."""
    if isinstance(cls, int):
        return cls
    if cls in HASHES:
        return HASHES[cls][0]
    return murmur3_32(cls.encode("utf-8"))


def check_table_hashes():
    """Self-check: every top-level row of typehashes.tsv equals the hash computed from its name."""
    for name, (h, rendering, _) in HASHES.items():
        if rendering == "top-level" and murmur3_32(name.encode("utf-8")) != h:
            raise SystemExit("typehashes.tsv: %s is %#x, the algorithm gives %#x" % (name, h, murmur3_32(name.encode("utf-8"))))


def i32(v):
    return struct.pack("<i", v)


def u32(v):
    return struct.pack("<I", v)


def i64(v):
    return struct.pack("<q", v)


def lenbytes(b):
    return i32(len(b)) + b


def field_head(key, t):
    kb = key.encode("utf-8")
    if len(kb) >= 0x80:
        raise ValueError("key too long for an Int8 length")
    return bytes([len(kb)]) + kb + bytes([t])


def obj_body(spec):
    """The body of an object spec: its fields in order."""
    cls = spec["cls"]
    out = bytearray()
    for field in spec["f"]:
        if len(field) not in (3, 4) or (len(field) == 4 and field[3] != "unchecked"):
            # a fourth item is only the "unchecked" marker (a key of another wire type, written on purpose)
            raise ValueError("%s: a field is (key, type, value[, \"unchecked\"]), not %r" % (cls, field))
        key, typ, val = field[:3]
        if typ == "wire":
            out += field_head(key, TYPE_CODE[val[0]]) + bytes.fromhex(val[1])
            continue
        unchecked = len(field) == 4
        known = KEYS.get((cls, key)) if isinstance(cls, str) else None
        # an optional key may be written as Nil (design 10.4: "bi present and not Nil"); any other type must match
        if known is not None and known != FACT_TYPE[typ] and typ != "nil" and not unchecked:
            raise ValueError("%s.%s is %s in keys.tsv, not %s" % (cls, key, known, FACT_TYPE[typ]))
        if spec.get("codable") and typ == "nil":
            raise ValueError("the Codable adapter omits a nil optional, it never writes Nil")
        out += field_head(key, TYPE_CODE[typ]) + value_bytes(typ, val)
    return bytes(out)


def obj_wire(spec):
    """hash + length + body, the form of an Object value and of an array element."""
    body = obj_body(spec)
    h = spec["hash"] if spec.get("hash") is not None else class_hash(spec["cls"])
    return u32(h) + i32(len(body)) + body


def root(spec):
    """A root object: the field "_" of type Object (design 4.5)."""
    return field_head("_", T_OBJ) + obj_wire(spec)


def value_bytes(typ, v):
    if typ == "i32":
        return i32(v)
    if typ == "i64":
        return i64(v)
    if typ == "bool":
        return bytes([1 if v else 0])
    if typ == "double":
        return struct.pack("<d", v)
    if typ == "str":
        return lenbytes(v.encode("utf-8"))
    if typ == "obj":
        return obj_wire(v)
    if typ == "i32a":
        return i32(len(v)) + b"".join(i32(x) for x in v)
    if typ == "i64a":
        return i32(len(v)) + b"".join(i64(x) for x in v)
    if typ == "objs":
        return i32(len(v)) + b"".join(obj_wire(x) for x in v)
    if typ == "objd":
        return i32(len(v)) + b"".join(obj_wire(k) + obj_wire(x) for k, x in v)
    if typ == "bytes":
        return lenbytes(root(v["root"]) if isinstance(v, dict) else bytes.fromhex(v))
    if typ == "nil":
        return b""
    if typ == "stra":
        return i32(len(v)) + b"".join(lenbytes(x.encode("utf-8")) for x in v)
    if typ == "bytesa":
        return i32(len(v)) + b"".join(lenbytes(bytes.fromhex(x)) for x in v)
    raise ValueError(typ)


# ---------------------------------------------------------------- keys and PeerIds (design 4.4)

MAX_NS = 7


def peer(ns, ident):
    """The packed PeerId: low 32 id bits at bit 0, the namespace at bit 32, the high id bits at bit 35.
    Namespace 7 with id 0 is the special .max peer (0x7fffffff << 32); every other value uses the layout."""
    if ns == MAX_NS and ident == 0:
        return 0x7FFFFFFF << 32
    low, high = ident & 0xFFFFFFFF, (ident >> 32) & 0x1FFFFFFF
    if ns == 3 and -(1 << 31) <= ident < (1 << 31):
        high = 0  # a secret chat's id is the sign-extended low 32 bits
    v = (ns & 7) << 32 | low | high << 35
    return v - (1 << 64) if v >= 1 << 63 else v


def message_key(peer_id, ns, ts, mid):
    """The 20-byte t7 key: peerId int64, namespace, timestamp, id int32, all big-endian."""
    return struct.pack(">qiii", peer_id, ns, ts, mid)


def peer_key8(peer_id):
    """A t16 key: the packed PeerId as an 8-byte big-endian BLOB."""
    return struct.pack(">q", peer_id)


# ---------------------------------------------------------------- the message entry (design 4.7)

FORWARD_SOURCE_PEER, FORWARD_SOURCE_MESSAGE, FORWARD_SIGNATURE, FORWARD_PSA, FORWARD_FLAGS = 2, 4, 8, 16, 32


def message_entry(stable_id, stable_version=1, flags=0, tags=0, forward=None, author=None, text="",
                  attributes=(), media=(), media_refs=(), global_id=None, global_tags=None, grouping_key=None,
                  group_stable_id=None, local_tags=None, thread_id=None, custom_tags=None, etype=0):
    """Returns (bytes, field_offsets): field_offsets is [(name, start, end)] in wire order, the names of
    postbox.EntryField. attributes and media are lists of ready root-object bytes. forward is None or a dict
    {author, date, source_peer?, source_message?(peer, ns, id), signature?, psa?, flags?}; custom_tags None writes
    no tail (the old layout), a list writes the tail."""
    out, offs = bytearray(), []

    def put(name, data):
        offs.append((name, len(out), len(out) + len(data)))
        out.extend(data)

    put("type", bytes([etype]))
    put("stable_id", u32(stable_id))
    put("stable_version", u32(stable_version))
    df = 0
    for bit, v in enumerate((global_id, global_tags, grouping_key, group_stable_id, local_tags, thread_id)):
        if v is not None:
            df |= 1 << bit
    put("data_flags", bytes([df]))
    if global_id is not None:
        put("globally_unique_id", i64(global_id))
    if global_tags is not None:
        put("global_tags", u32(global_tags))
    if grouping_key is not None:
        put("grouping_key", i64(grouping_key))
    if group_stable_id is not None:
        put("group_stable_id", u32(group_stable_id))
    if local_tags is not None:
        put("local_tags", u32(local_tags))
    if thread_id is not None:
        put("thread_id", i64(thread_id))
    put("flags", u32(flags))
    put("tags", u32(tags))
    if forward is None:
        put("forward", b"\x00")
    else:
        fl, b = 0, bytearray()
        b += i64(forward.get("author", 0)) + i32(forward["date"])
        if "source_peer" in forward:
            fl |= FORWARD_SOURCE_PEER
            b += i64(forward["source_peer"])
        if "source_message" in forward:
            fl |= FORWARD_SOURCE_MESSAGE
            p, ns, mid = forward["source_message"]
            b += i64(p) + i32(ns) + i32(mid)
        if "signature" in forward:
            fl |= FORWARD_SIGNATURE
            b += lenbytes(forward["signature"].encode("utf-8"))
        if "psa" in forward:
            fl |= FORWARD_PSA
            b += lenbytes(forward["psa"].encode("utf-8"))
        if "flags" in forward:
            fl |= FORWARD_FLAGS
            b += i32(forward["flags"])
        put("forward", bytes([fl]) + bytes(b))
    put("author", b"\x00" if author is None else b"\x01" + i64(author))
    put("text", lenbytes(text.encode("utf-8")))
    put("attributes", i32(len(attributes)) + b"".join(lenbytes(a) for a in attributes))
    put("media", i32(len(media)) + b"".join(lenbytes(m) for m in media))
    put("media_refs", i32(len(media_refs)) + b"".join(i32(ns) + i64(i) for ns, i in media_refs))
    if custom_tags is not None:
        put("custom_tags", i32(len(custom_tags)) + b"".join(lenbytes(t) for t in custom_tags))
    return bytes(out), offs


def truncation_points(offs):
    """Every field boundary (the start of each field) and one byte inside each field longer than one byte,
    in increasing order and without duplicates: the lengths a truncated copy of the entry is cut to."""
    cuts = []
    for _, start, end in offs:
        cuts.append(start)
        if end - start >= 2:
            cuts.append(start + 1)
    return sorted(set(cuts))


# ---------------------------------------------------------------- t6, t14, t4 and the MediaId (plan 4I6b, design 4.2-4.5)

def media_id(ns, ident):
    """A MediaId inside a value (facts.tsv layout.media_id): namespace int32 then id int64, little-endian, 12 bytes."""
    return struct.pack("<iq", ns, ident)


def media_key(ns, ident):
    """The 12-byte t6 key (facts.tsv layout.t6.key): namespace int32 then id int64, big-endian."""
    return struct.pack(">iq", ns, ident)


def t6_direct(spec, ref_count):
    """A Direct t6 entry (facts.tsv layout.t6.direct): type 0, the root object's int32 length, the root, the int32
    message reference count, little-endian."""
    obj = root(spec)
    return bytes([0]) + i32(len(obj)) + obj + i32(ref_count)


def t6_reference(peer_id, ns, mid, ts):
    """A MessageReference t6 entry (facts.tsv layout.t6.reference, 21 bytes): type 1, then the index of the message
    whose entry embeds the medium: peer int64, namespace, id, timestamp int32, little-endian."""
    return bytes([1]) + struct.pack("<qiii", peer_id, ns, mid, ts)


def read_state_id(ns, max_in, max_out, max_known, count, flags=0):
    """A kind-0 (id-based) t14 entry (facts.tsv layout.t14.entry.kind0, 25 bytes)."""
    return struct.pack("<ib", ns, 0) + struct.pack("<iiiii", max_in, max_out, max_known, count, flags)


def read_state_index(ns, max_in, max_out, count, flags=0):
    """A kind-1 (index-based) t14 entry (facts.tsv layout.t14.entry.kind1, 53 bytes, ruling A5); max_in and max_out are
    message indexes (timestamp, peer, namespace, id)."""
    def index(ix):
        ts, p, n, mid = ix
        return struct.pack("<iqii", ts, p, n, mid)
    return struct.pack("<ib", ns, 1) + index(max_in) + index(max_out) + struct.pack("<ii", count, flags)


def read_states(entries, count=None):
    """A t14 value: the int32 entry count (count overrides it for a hostile row), then the entries' bytes."""
    return i32(len(entries) if count is None else count) + b"".join(entries)


def index_key(peer_id, ns, mid):
    """The 16-byte t4 key (facts.tsv layout.t4.key): peer int64, namespace, id int32, big-endian."""
    return struct.pack(">qii", peer_id, ns, mid)


def index_value(incoming, ts):
    """A t4 value (facts.tsv layout.t4.value, for the generator only, ruling A1): flags int8 (bit 0 clear: a message;
    bit 1 incoming), the timestamp int32 little-endian."""
    return bytes([2 if incoming else 0]) + i32(ts)
