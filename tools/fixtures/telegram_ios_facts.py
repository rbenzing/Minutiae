"""Telegram iOS Postbox facts: emit and cross-check (plan 4I6, Task 1; design §4, §8, §12, §19.1; rulings Q6, Q15,
B1, B11).

    py -3 -I tools/fixtures/telegram_ios_facts.py --emit [--kind typehashes|keys|facts] <pin srcdir> [<tag srcdir>...]
    py -3 -I tools/fixtures/telegram_ios_facts.py --check <schemasdir> --pin <name> <srcdir> [--write-report FILE]
    py -3 -I tools/fixtures/telegram_ios_facts.py --assemble <schemasdir> <report.md>...
    py -3 -I tools/fixtures/telegram_ios_facts.py --go <typehashes.go> <schemasdir>

A <srcdir> holds the app source fetched at one pinned commit of the repository TelegramMessenger/Telegram-iOS, under
the repository's own paths, in a directory named after its pin (`24638bc` or a release tag, PINS below). The files
are GPL and untrusted text: this script reads them as text and applies regular expressions to them; nothing in them
is executed, imported, or used as a path or a command, and it never starts a process. Its output holds facts only
(class names, type hashes, key strings, value types, layouts, `file:line`, SHA-256), never source text.

--emit prints one TSV (header first) built from the pin's sources and, for typehashes and keys, the tags' sources:
  typehashes  every class a declareEncodable( or engineDeclareEncodable( line declares (test directories excluded),
              its MurmurHash3 x86-32 type hash (seed 0xF7CA7FD2, the published algorithm), its rendering, status and
              the pins declaring it; a class declared only at a tag is `historical`, cited at the newest such tag; the
              sealed classes of design §12 are `sealed` (named by the spec, never inferred), cited at their
              declaration when no pin declares them; two names of one hash are both `ambiguous`.
  keys        the (class, key) pairs of design §4.8 (TelegramCommunity: every key its init(decoder:) reads at the pin),
              the value type the reading decode call implies, the reading line at the pin and at each tag.
  facts       the facts.tsv rows: table compaction and version and entry layout at every pin (B1, §4.3, §4.7), the
              DDL forms, flags, reasons, namespaces, action raw values, TelegramCommunity's keys, and the hand-read
              rows of HAND_FACTS (units Q15, sealed encode sites B11), each with the line it was read at.
--check recomputes every row of the three TSVs that names the pin (or its column) from that pin's sources and writes
a markdown report: the commit, every file of <srcdir> with its SHA-256, then one row per check, `verified`,
`MISMATCH: <why>`, `MANUAL, read by hand at <file>:<line>` (a HAND_FACTS row whose cited line exists) or
`absent-at-tag`. At a tag it also checks membership: every class declared there is a typehashes row naming that tag.
Exit status 1 on any MISMATCH. --assemble writes <schemasdir>/CROSSCHECK.md from the fixed text below and the reports.
--go (plan 4I6 Task 6, P4, ruling F4) writes the parser's two generated files from the TSVs alone (no source is read):
<typehashes.go> (one typeRow literal per typehashes.tsv row, and the fixed set of the sealed classes' hashes that the
parser hands the decoder as Opts.Sealed) and facts.go beside it (one constant per facts.tsv fact the parser follows:
the Postbox version, the four tables' compaction, the units of ruling Q15, the namespaces, the phone-call action, its
discard reasons and the user flags; a fact whose value differs between two pins is refused). Both are gofmt-stable.
"""
import hashlib
import os
import re
import sys

PINS = {
    "24638bc": "24638bc69bd083981b178dd1e7f921eebbf7fc46",
    "release-5.11": "97eca304f8cee20fad75185bce2189cdb3e98005",
    "release-7.3.1": "42a48b83602fecc6ba2d2173d14b4f0116404b30",
    "release-9.4.1": "5bb8089449f1dbd1558a6cf3501fe05f9d3cf6ae",
    "release-11.5": "8b6389e2a8a5aacba7971fc2fc7cace7fba937f2",
    "release-12.6": "b3d4c97da45b8932dbbfdde498138bf6fb152f27",
}
# The annotated tag objects git ls-remote names (each peels to the commit above).
TAG_OBJECTS = {
    "release-5.11": "5a9a00b3e492dc0936a762479e721ae8fa4bd9e0",
    "release-7.3.1": "a9198e2ab4dd802e6ef2e990b3f51968104e6f24",
    "release-9.4.1": "5ed66395761022c7b04220d32f547ca374e09d7d",
    "release-11.5": "e1e8d8fdd34717d14173d5dc7619e570c5f47156",
    "release-12.6": "7655dacf738061b9187406fdb01d6da76c9131c7",
}
PIN = "24638bc"
TAGS = ("release-5.11", "release-7.3.1", "release-9.4.1", "release-11.5", "release-12.6")
ORDER = (PIN,) + TAGS

TYPEHASHES_HEADER = "class\thash\trendering\tstatus\ttags\tsource"
KEYS_HEADER = "class\tkey\ttype\tsource\t" + "\t".join(TAGS)
FACTS_HEADER = "key\tvalue\tpin\tsource\tnote"

SEED = 0xF7CA7FD2  # -137723950 as uint32

# Design §12: the classes whose bodies the decoder never walks (named by the spec).
SEALED = (
    "SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey",
    "SecretChatIncomingEncryptedOperation", "SecretChatIncomingDecryptedOperation", "SecretChatOutgoingOperation",
    "AuthorizedAccountState", "UnauthorizedAccountState",
)

# Design §4.8: (class, key, scope, design type). scope None = the class's own init(decoder:); a tuple
# (reader, case-label) = the case block of reader's init(decoder:) (the media action and file attribute are enums
# whose kind selects the keys). design type None = the design states none.
COMMUNITY = "TelegramCommunity"
ACTION_SCOPE = ("TelegramMediaActionType", "case 14:")
FILENAME_SCOPE = ("TelegramMediaFileAttribute", "case typeFileName:")
SPEC_KEYS = (
    ("TelegramUser", "i", None, "int64"), ("TelegramUser", "fn", None, "string"),
    ("TelegramUser", "ln", None, "string"), ("TelegramUser", "un", None, "string"),
    ("TelegramUser", "p", None, "string"), ("TelegramUser", "fl", None, "int32"),
    ("TelegramUser", "bi", None, None), ("TelegramUser", "ah", None, None),
    ("TelegramGroup", "i", None, None), ("TelegramGroup", "t", None, "string"),
    ("TelegramGroup", "pc", None, None), ("TelegramGroup", "m", None, None), ("TelegramGroup", "d", None, None),
    ("TelegramChannel", "i", None, None), ("TelegramChannel", "t", None, "string"),
    ("TelegramChannel", "un", None, "string"), ("TelegramChannel", "d", None, None),
    ("TelegramChannel", "ps", None, None), ("TelegramChannel", "fl", None, None),
    ("TelegramSecretChat", "i", None, None), ("TelegramSecretChat", "r", None, None),
    ("TelegramSecretChat", "d", None, None), ("TelegramSecretChat", "o", None, None),
    ("TelegramSecretChat", "s", None, None), ("TelegramSecretChat", "at", None, None),
    ("TelegramSecretChat", "h", None, None),
    ("TelegramMediaAction", "_rawValue", ("TelegramMediaActionType", None), None),
    ("TelegramMediaAction", "i", ACTION_SCOPE, "int64"), ("TelegramMediaAction", "dr", ACTION_SCOPE, None),
    ("TelegramMediaAction", "d", ACTION_SCOPE, "int32"), ("TelegramMediaAction", "vc", ACTION_SCOPE, None),
    ("TelegramMediaFile", "mt", None, "string"), ("TelegramMediaFile", "s64", None, "int64"),
    ("TelegramMediaFile", "s", None, "int32"), ("TelegramMediaFile", "at", None, None),
    ("TelegramMediaFileAttribute", "t", ("TelegramMediaFileAttribute", None), None),
    ("TelegramMediaFileAttribute", "fn", FILENAME_SCOPE, "string"),
    ("EditedMessageAttribute", "d", None, None), ("EditedMessageAttribute", "h", None, None),
    ("ReplyMessageAttribute", "i", None, None), ("ReplyMessageAttribute", "p", None, None),
    ("AutoremoveTimeoutMessageAttribute", "t", None, None), ("AutoremoveTimeoutMessageAttribute", "c", None, None),
)

# The decode call -> the value type (P3 names) the call reads (PB/Coding.swift's PostboxDecoder).
DECODE_TYPES = (
    ("Int32ArrayForKey", "int32array"), ("Int64ArrayForKey", "int64array"),
    ("ObjectArrayWithCustomDecoderForKey", "objectarray"), ("ObjectArrayWithDecoderForKey", "objectarray"),
    ("ObjectArrayForKey", "objectarray"), ("ObjectDictionaryForKey", "objectdict"),
    ("StringArrayForKey", "stringarray"), ("BytesArrayForKey", "bytesarray"),
    ("Int32ForKey", "int32"), ("Int64ForKey", "int64"), ("BoolForKey", "bool"), ("DoubleForKey", "double"),
    ("StringForKey", "string"), ("AnyObjectForKey", "object"), ("ObjectForKey", "object"),
    ("BytesForKeyNoCopy", "bytes"), ("BytesForKey", "bytes"), ("DataForKey", "bytes"), ("Codable", "bytes"),
)
DECODE_RE = re.compile(r'decoder\.decode(?:Optional)?([A-Za-z0-9]*)\(\s*(?:[A-Za-z0-9_.]+\.self\s*,\s*)?'
                       r'(?:forKey:\s*)?"([^"]+)"')

DECLARE_RE = re.compile(r'^\s*(?:engineD|d)eclareEncodable\(\s*([A-Za-z_][A-Za-z0-9_.<>, ]*?)\.self\b')
SKIP_DIRS = ("/Tests/", "/PostboxTests/")

# Hand-read facts at the pin (design §10.5, Q15; §12, B11): key, value, source (path:line), note. --check reports each
# as MANUAL at its cited line, after confirming the line exists and, for a sealed site, that the line holds the
# encoder call of its form.
SC = "submodules/TelegramCore/Sources/SyncCore/"
PB = "submodules/Postbox/Sources/"
HAND_FACTS = (
    ("unit.key_timestamp", "seconds",
     "submodules/TelegramUI/Components/Chat/ChatMessageItemView/Sources/ChatMessageItemView.swift:453",
     "the message timestamp (the t7 key timestamp) goes to Date(timeIntervalSince1970:) and a date formatter; also "
     "submodules/TelegramCore/Sources/State/AccountViewTracker.swift:562-565 subtracts it from the seconds clock "
     "CFAbsoluteTimeGetCurrent() + NSTimeIntervalSince1970"),
    ("unit.edit_date", "seconds", "submodules/LocationUI/Sources/LocationLiveListItem.swift:184",
     "EditedMessageAttribute.date (:178) is formatted relative to the seconds clock CFAbsoluteTimeGetCurrent() + "
     "NSTimeIntervalSince1970 (:183)"),
    ("unit.call_duration", "seconds", "submodules/CallListUI/Sources/CallListCallItem.swift:17",
     "the phone call duration (:392) is formatted as seconds below 60, as minutes (duration / 60) above (:17-20)"),
    ("unit.autoremove_timeout", "seconds", "submodules/GalleryUI/Sources/SecretMediaPreviewController.swift:332",
     "AutoremoveTimeoutMessageAttribute.timeout is the timeout beside the seconds clock CFAbsoluteTimeGetCurrent() + "
     "NSTimeIntervalSince1970, compared with a video duration in seconds"),
    ("unit.autoremove_countdown", "seconds",
     "submodules/TelegramCore/Sources/State/ManagedAutoremoveMessageOperations.swift:76",
     "the expiry countdownBeginTime + timeout (" + SC + "SyncCore_AutoremoveTimeoutMessageAttribute.swift:6-9) has "
     "the seconds clock CFAbsoluteTimeGetCurrent() + NSTimeIntervalSince1970 (:75) subtracted from it; also "
     "countdownBeginTime takes the begin-time slot the seconds clock fills "
     "(submodules/GalleryUI/Sources/SecretMediaPreviewController.swift:334, filled at :332)"),
    ("unit.forward_date", "seconds", "submodules/TelegramCore/Sources/State/AccountViewTracker.swift:565",
     "forwardInfo.date (:560) is subtracted from the seconds clock (:564)"),
    ("unit.secret_chat_date", "unestablished", "submodules/TelegramCore/Sources/UpdatePeers.swift:443",
     "the only consumer compares TelegramSecretChat.creationDate with message index timestamps "
     "(updatePeerChatInclusionWithMinTimestamp); no seconds clock or seconds formatter reads it"),
    ("unit.group_date", "unestablished", "submodules/TelegramCore/Sources/UpdatePeers.swift:396",
     "the only consumers compare TelegramGroup.creationDate with message index timestamps (:86, :396); no seconds "
     "clock or seconds formatter reads it"),
    ("unit.channel_date", "seconds",
     "submodules/TelegramUI/Components/Stars/StarsTransactionScreen/Sources/StarsTransactionScreen.swift:280",
     "TelegramChannel.creationDate goes to stringForMediumDate(timestamp:) (:1341), which reads it as a time_t "
     "(submodules/TelegramStringFormatting/Sources/DateFormat.swift:40)"),
    ("sealed.SecretChatState.1", "root", PB + "PreferencesEntry.swift:18",
     "CodableEntry(legacyValue:) roots the state; Postbox.swift:3162 stores it in t13 (setPeerChatState)"),
    ("sealed.SecretChatKeychain.1", "field-object", SC + "SyncCore_SecretChatState.swift:607",
     "SecretChatState key k"),
    ("sealed.SecretChatKey.1", "array-element", SC + "SyncCore_SecretChatKeychain.swift:105",
     "SecretChatKeychain key k (object array)"),
    ("sealed.SecretFileEncryptionKey.1", "field-object", SC + "SyncCore_CloudFileMediaResource.swift:845",
     "SecretFileMediaResource key k; the resource is a media's r, so it reaches t7 inside embedded media"),
    ("sealed.SecretFileEncryptionKey.2", "encode-codable", SC + "SyncCore_TelegramMediaFile.swift:890",
     "transitive: TelegramMediaFile.encode(to:) roots itself into a Data value of a Codable container, so a "
     "SecretFileMediaResource r carries the key into any Codable value or encodeCodable blob holding the file"),
    ("sealed.SecretFileEncryptionKey.3", "encode-codable", SC + "SyncCore_TelegramMediaImage.swift:370",
     "transitive: TelegramMediaImage.encode(to:) roots itself into a Data value; a representation's resource "
     "may be a SecretFileMediaResource"),
    ("sealed.SecretChatIncomingEncryptedOperation.1", "root", PB + "PeerOperationLogTable.swift:164",
     "operation log t31, add"),
    ("sealed.SecretChatIncomingEncryptedOperation.2", "root", PB + "PeerOperationLogTable.swift:359",
     "operation log t31, updated contents"),
    ("sealed.SecretChatIncomingEncryptedOperation.3", "root", PB + "PeerOperationLogTable.swift:361",
     "operation log t31, contents re-encoded on a merged-index change"),
    ("sealed.SecretChatIncomingDecryptedOperation.1", "root", PB + "PeerOperationLogTable.swift:164",
     "operation log t31, add"),
    ("sealed.SecretChatIncomingDecryptedOperation.2", "root", PB + "PeerOperationLogTable.swift:359",
     "operation log t31, updated contents"),
    ("sealed.SecretChatIncomingDecryptedOperation.3", "root", PB + "PeerOperationLogTable.swift:361",
     "operation log t31, contents re-encoded on a merged-index change"),
    ("sealed.SecretChatOutgoingOperation.1", "root", PB + "PeerOperationLogTable.swift:164",
     "operation log t31, add"),
    ("sealed.SecretChatOutgoingOperation.2", "root", PB + "PeerOperationLogTable.swift:359",
     "operation log t31, updated contents"),
    ("sealed.SecretChatOutgoingOperation.3", "root", PB + "PeerOperationLogTable.swift:361",
     "operation log t31, contents re-encoded on a merged-index change"),
    ("sealed.AuthorizedAccountState.1", "root", PB + "MetadataTable.swift:66",
     "t0 int64 key 2 (MetadataKey.State, :5) via setState"),
    ("sealed.UnauthorizedAccountState.1", "root", PB + "MetadataTable.swift:66",
     "t0 int64 key 2 (MetadataKey.State, :5) via setState"),
)
# The encoder call a sealed site's line must hold, by form (encode-codable: the root call inside encode(to:)).
SITE_CALLS = {"root": "encodeRootObject(", "field-object": "encodeObject(", "array-element": "encodeObjectArray(",
              "encode-codable": "encodeRootObject(self)", "dict-key": "encodeObjectDictionary(",
              "dict-value": "encodeObjectDictionary("}

ENTRY_MARKERS = (  # (variable read in readIntermediateEntry, EntryField name), in reader order
    ("type", "type"), ("stableId", "stable_id"), ("stableVersion", "stable_version"),
    ("dataFlagsValue", "data_flags"), ("globallyUniqueIdValue", "globally_unique_id"),
    ("globalTagsValue", "global_tags"), ("groupingKeyValue", "grouping_key"), ("stableIdValue", "group_stable_id"),
    ("localTagsValue", "local_tags"), ("threadIdValue", "thread_id"), ("flagsValue", "flags"), ("tagsValue", "tags"),
    ("forwardInfoFlags", "forward"), ("hasAuthor", "author"), ("textLength", "text"),
    ("attributeCount", "attributes"), ("embeddedMediaCount", "media"), ("referencedMediaIdsCount", "media_refs"),
    ("customTagCount", "custom_tags"),
)
TABLES = (("t0", "MetadataTable", 0), ("t2", "PeerTable", 2), ("t7", "MessageHistoryTable", 7),
          ("t16", "ContactTable", 16))


def murmur3_32(data, seed=SEED):
    """MurmurHash3 x86-32 (the published algorithm), little-endian blocks."""
    c1, c2, m = 0xCC9E2D51, 0x1B873593, 0xFFFFFFFF
    h = seed
    n = len(data) // 4
    for i in range(n):
        k = int.from_bytes(data[4 * i:4 * i + 4], "little")
        k = (k * c1) & m
        k = ((k << 15) | (k >> 17)) & m
        k = (k * c2) & m
        h ^= k
        h = ((h << 13) | (h >> 19)) & m
        h = (h * 5 + 0xE6546B64) & m
    tail = data[4 * n:]
    k = 0
    if len(tail) >= 3:
        k ^= tail[2] << 16
    if len(tail) >= 2:
        k ^= tail[1] << 8
    if len(tail) >= 1:
        k ^= tail[0]
        k = (k * c1) & m
        k = ((k << 15) | (k >> 17)) & m
        k = (k * c2) & m
        h ^= k
    h ^= len(data)
    h ^= h >> 16
    h = (h * 0x85EBCA6B) & m
    h ^= h >> 13
    h = (h * 0xC2B2AE35) & m
    h ^= h >> 16
    return h


def rendering(name):
    if "<" in name:
        return "generic-unverified"
    if "." in name:
        return "nested-unverified"
    return "top-level"


def hashed_string(name):
    """What "\\(type)" renders, by the Q6 assumption: the unqualified name of a nested type (from memory)."""
    return name.rsplit(".", 1)[-1] if "<" not in name else name


def type_hash(name):
    return "0x%08x" % murmur3_32(hashed_string(name).encode("utf-8"))


class Source:
    """The .swift files of one srcdir, read as text."""

    def __init__(self, srcdir):
        self.root = srcdir
        self.pin = os.path.basename(os.path.normpath(srcdir))
        self.files = {}
        for base, _dirs, names in os.walk(srcdir):
            for n in names:
                p = os.path.join(base, n)
                rel = os.path.relpath(p, srcdir).replace(os.sep, "/")
                if n.endswith(".swift"):
                    with open(p, encoding="utf-8", errors="replace") as f:
                        self.files[rel] = f.read().split("\n")

    def all_files(self):
        out = []
        for base, _dirs, names in os.walk(self.root):
            for n in names:
                p = os.path.join(base, n)
                out.append((os.path.relpath(p, self.root).replace(os.sep, "/"), p))
        return sorted(out)

    def line(self, path, n):
        lines = self.files.get(path)
        if lines is None or n < 1 or n > len(lines):
            return None
        return lines[n - 1]

    def declares(self):
        """{class: (path, line)} of every declare line, first one per class in path order."""
        out = {}
        for path in sorted(self.files):
            if any(d in "/" + path for d in SKIP_DIRS):
                continue
            for i, text in enumerate(self.files[path], 1):
                m = DECLARE_RE.match(text)
                if m:
                    out.setdefault(m.group(1).replace(" ", ""), (path, i))
        return out

    def find_decl(self, name):
        """(path, line) of `class|struct|enum <name>`, preferring the TelegramCore and Postbox modules."""
        pat = re.compile(r'^\s*(?:(?:public|private|fileprivate|internal|final|indirect|open)\s+)*'
                         r'(?:class|struct|enum)\s+' + re.escape(name) + r'\b')
        hits = []
        for path in sorted(self.files):
            for i, text in enumerate(self.files[path], 1):
                if pat.match(text):
                    hits.append((path, i))
        rank = (lambda h: (0 if "/TelegramCore/" in h[0] or "/SyncCore/" in h[0] or "/Postbox/" in h[0] else 1))
        hits.sort(key=rank)
        return hits[0] if hits else None


def body_span(lines, start):
    """(first, last) 1-based line numbers of the brace block opened at or after line start."""
    depth, opened = 0, False
    for i in range(start, len(lines) + 1):
        text = re.sub(r'"(?:\\.|[^"\\])*"', '""', lines[i - 1])
        text = text.split("//", 1)[0]
        for ch in text:
            if ch == "{":
                depth += 1
                opened = True
            elif ch == "}":
                depth -= 1
                if opened and depth == 0:
                    return start, i
    return start, len(lines)


def init_span(src, cls):
    """(path, first, last) of cls's own init(decoder: PostboxDecoder), at depth 1 of its body."""
    decl = src.find_decl(cls)
    if decl is None:
        return None
    path, line = decl
    lines = src.files[path]
    _f, last = body_span(lines, line)
    depth = 0
    for i in range(line, last + 1):
        text = re.sub(r'"(?:\\.|[^"\\])*"', '""', lines[i - 1]).split("//", 1)[0]
        if depth == 1 and re.search(r'\binit\(decoder: PostboxDecoder\)', text):
            f, l2 = body_span(lines, i)
            return path, f, l2
        depth += text.count("{") - text.count("}")
    return None


def case_span(lines, first, last, label):
    for i in range(first, last + 1):
        if lines[i - 1].strip() == label:
            indent = len(lines[i - 1]) - len(lines[i - 1].lstrip())
            for j in range(i + 1, last + 1):
                t = lines[j - 1]
                s = t.strip()
                ind = len(t) - len(t.lstrip())
                if ind <= indent and (s.startswith("case ") or s.startswith("default:") or s == "}"):
                    return i, j - 1
            return i, last
    return None


def decode_type(method):
    for suffix, typ in DECODE_TYPES:
        if method == suffix or (method.endswith(suffix) and suffix != "Codable"):
            return typ
    if method == "":
        return "object"  # decoder.decode(T.self, forKey:): a Codable read through the adapted decoder
    return None


def reads_in(lines, first, last):
    """[(key, type, line)] of every decode call in lines first..last, in order."""
    out = []
    for i in range(first, last + 1):
        for m in DECODE_RE.finditer(lines[i - 1]):
            out.append((m.group(2), decode_type(m.group(1)), i))
    return out


def read_key(src, cls, key, scope):
    """(type, path, line) of the first read of key, or None when the class or the key is absent."""
    reader, label = (cls, None) if scope is None else scope
    span = init_span(src, reader)
    if span is None:
        return None
    path, first, last = span
    lines = src.files[path]
    if label is not None:
        cs = case_span(lines, first, last, label)
        if cs is None:
            return None
        first, last = cs
    for k, typ, i in reads_in(lines, first, last):
        if k == key:
            return typ, path, i
    return None


def community_keys(src):
    span = init_span(src, COMMUNITY)
    if span is None:
        return []
    path, first, last = span
    seen, out = set(), []
    for k, typ, i in reads_in(src.files[path], first, last):
        if k not in seen:
            seen.add(k)
            out.append((k, typ, path, i))
    return out


def key_rows_spec(pin_src):
    rows = [(c, k, s, t) for c, k, s, t in SPEC_KEYS]
    for k, _typ, _p, _i in community_keys(pin_src):
        rows.append((COMMUNITY, k, None, None))
    return rows


# ---- facts -------------------------------------------------------------------------------------------------------

def compaction(src, cls, tid):
    decl = src.find_decl(cls)
    if decl is None:
        return None
    path, line = decl
    lines = src.files[path]
    _f, last = body_span(lines, line)
    for i in range(line, last + 1):
        m = re.search(r'ValueBoxTable\(id: id, keyType: \.(binary|int64), compactValuesOnCreation: (true|false)\)',
                      lines[i - 1])
        if m:
            keytype, compact = m.group(1), m.group(2) == "true"
            spec = None
            for p, ls in src.files.items():
                if p.endswith("/Postbox.swift"):
                    for j, t in enumerate(ls, 1):
                        if re.search(r'\b' + cls + r'\.tableSpec\(' + str(tid) + r'\)', t):
                            spec = (p, j)
                            break
                if spec:
                    break
            value = "without-rowid" if (keytype == "binary" and compact) else "rowid"
            note = "keyType .%s, compactValuesOnCreation %s" % (keytype, m.group(2))
            if spec:
                note += "; created as t%d at %s:%d" % (tid, spec[0], spec[1])
            else:
                note += "; NO tableSpec(%d) in Postbox.swift" % tid
            return value, path, i, note, spec is not None
    return None


def postbox_version(src):
    for p, ls in sorted(src.files.items()):
        if p.endswith("/Postbox.swift"):
            for i, t in enumerate(ls, 1):
                m = re.search(r'let currentUserVersion: Int32 = (\d+)', t)
                if m:
                    return m.group(1), p, i
    return None


def entry_layout(src):
    decl = None
    for p, ls in sorted(src.files.items()):
        if p.endswith("/MessageHistoryTable.swift"):
            for i, t in enumerate(ls, 1):
                if "func readIntermediateEntry(" in t:
                    decl = (p, i)
                    break
    if decl is None:
        return None
    p, i = decl
    lines = src.files[p]
    _f, last = body_span(lines, i)
    fields, bits = [], []
    for j in range(i, last + 1):
        t = lines[j - 1]
        for var, name in ENTRY_MARKERS:
            if re.search(r'value\.read\(&' + var + r'\b', t) and name not in fields:
                fields.append(name)
        m = re.search(r'forwardInfoFlags & \(1 << (\d)\)', t)
        if m:
            bits.append(m.group(1))
    return ",".join(fields), p, i, bits


def flag_rows(src):
    decl = src.find_decl("UserInfoFlags")
    if decl is None:
        return []
    p, line = decl
    lines = src.files[p]
    _f, last = body_span(lines, line)
    out = []
    for i in range(line, last + 1):
        m = re.search(r'static let (\w+) = UserInfoFlags\(rawValue: \(1 << (\d+)\)\)', lines[i - 1])
        if m:
            name = m.group(1)
            if name.startswith("is"):
                name = name[2:]
            label = re.sub(r'(?<!^)([A-Z])', r'_\1', name).lower()
            out.append((m.group(2), label, p, i))
    return out


def enum_cases(src, name):
    decl = src.find_decl(name)
    if decl is None:
        return []
    p, line = decl
    lines = src.files[p]
    _f, last = body_span(lines, line)
    out = []
    for i in range(line, last + 1):
        m = re.match(r'\s*case (\w+) = (\d+)\s*$', lines[i - 1])
        if m:
            out.append((m.group(2), m.group(1), p, i))
    return out


def kebab(name):
    return re.sub(r'(?<!^)([A-Z])', r'-\1', name).lower()


def namespace_rows(src):
    decl = src.find_decl("Namespaces")
    if decl is None:
        return []
    p, line = decl
    lines = src.files[p]
    out = []
    for struct, kind in (("Message", "message"), ("Peer", "peer")):
        start = None
        for i in range(line, len(lines) + 1):
            if re.match(r'\s*public struct ' + struct + r' \{', lines[i - 1]):
                start = i
                break
        if start is None:
            continue
        _f, last = body_span(lines, start)
        for i in range(start, last + 1):
            t = lines[i - 1]
            m = re.match(r'\s*public static let (\w+): Int32 = (\d+)\s*$', t) or \
                re.match(r'\s*public static let (\w+) = PeerId\.Namespace\._internalFromInt32Value\((\d+)\)', t)
            if m:
                label = kebab(m.group(1))
                label = {"welcome-message-cloud": "welcome-cloud", "welcome-message-local": "welcome-local"}.get(
                    label, label)
                out.append((kind, m.group(2), label, p, i, None))
            m = re.match(r'\s*public static let (\w+) = PeerId\.Namespace\.max', t)
            if m:
                mx = max_namespace(src)
                if mx:
                    out.append((kind, mx[0], kebab(m.group(1)), p, i, "Namespace.max is rawValue %s at %s:%d" %
                                (mx[0], mx[1], mx[2])))
    return out


def max_namespace(src):
    for p, ls in sorted(src.files.items()):
        if p.endswith("/Peer.swift"):
            for i, t in enumerate(ls, 1):
                if "public static var max: Namespace" in t:
                    for j in range(i, min(i + 4, len(ls)) + 1):
                        m = re.search(r'Namespace\(rawValue: 0x([0-9a-fA-F]+)\)', ls[j - 1])
                        if m:
                            return str(int(m.group(1), 16)), p, j
    return None


def action_raw(src, case_name, raw):
    """(path, encode line) of `case ... .<case_name>` followed by encodeInt32(<raw>, forKey: "_rawValue")."""
    decl = src.find_decl("TelegramMediaActionType")
    if decl is None:
        return None
    p, line = decl
    lines = src.files[p]
    for i in range(line, len(lines)):
        if re.search(r'case (let )?\.' + case_name + r'\b', lines[i - 1]):
            for j in range(i + 1, min(i + 3, len(lines)) + 1):
                if re.search(r'encodeInt32\(' + str(raw) + r', forKey: "_rawValue"\)', lines[j - 1]):
                    return p, j
    return None


def filename_kind(src):
    for p, ls in sorted(src.files.items()):
        if p.endswith("TelegramMediaFile.swift"):
            for i, t in enumerate(ls, 1):
                m = re.match(r'private let typeFileName: Int32 = (\d+)', t)
                if m:
                    return m.group(1), p, i
    return None


def ddl_rows(src):
    for p, ls in sorted(src.files.items()):
        if p.endswith("/SqliteValueBox.swift"):
            out = {}
            for i, t in enumerate(ls, 1):
                m = re.search(r'"(CREATE TABLE IF NOT EXISTS t\\\(table\.id\) \(key BLOB PRIMARY KEY, value BLOB\))"', t)
                if m:
                    out["ddl.binary"] = (m.group(1).replace("\\(table.id)", "<id>"), p, i)
                if '" WITHOUT ROWID"' in t and "ddl.binary" in out:
                    out["ddl.binary.compact"] = (out["ddl.binary"][0] + " WITHOUT ROWID", p, i)
                m = re.search(r'"(CREATE TABLE IF NOT EXISTS t\\\(table\.id\) \(key INTEGER PRIMARY KEY, value BLOB\))"',
                              t)
                if m:
                    out["ddl.int64"] = (m.group(1).replace("\\(table.id)", "<id>"), p, i)
                m = re.search(r'"(CREATE VIRTUAL TABLE IF NOT EXISTS ft\\\(table\.id\) USING fts5\([^)]*\))"', t)
                if m:
                    out["ddl.fts"] = (m.group(1).replace("\\(table.id)", "<id>"), p, i)
            return out
    return {}


def computed_facts(src):
    """{(key, pin): (value, source, note)} of every fact this pin's sources decide."""
    pin = src.pin
    out = {}
    for t, cls, tid in TABLES:
        r = compaction(src, cls, tid)
        if r:
            out[("table.compact." + t, pin)] = (r[0], "%s:%d" % (r[1], r[2]), r[3])
    v = postbox_version(src)
    if v:
        out[("postbox.version", pin)] = (v[0], "%s:%d" % (v[1], v[2]), "currentUserVersion")
    e = entry_layout(src)
    if e:
        fields = e[0].split(",")
        state = (lambda ok: "present" if ok else "absent")
        note = ("readIntermediateEntry; thread_id (data flag bit 5) %s; psa (forward bit 4) %s; forward flags "
                "(forward bit 5) %s; custom_tags (tail) %s" % (state("thread_id" in fields), state("4" in e[3]),
                                                               state("5" in e[3]), state("custom_tags" in fields)))
        out[("entry.layout", pin)] = (e[0], "%s:%d" % (e[1], e[2]), note)
    if pin != PIN:
        return out
    for k, (val, p, i) in ddl_rows(src).items():
        out[(k, pin)] = (val, "%s:%d" % (p, i), "as written at the pin (createTable, checkFullTextTable); "
                         "release-5.11 and release-7.3.1 write the same statements without IF NOT EXISTS")
    for bit, label, p, i in flag_rows(src):
        out[("user.flag." + bit, pin)] = (label, "%s:%d" % (p, i), "UserInfoFlags, TelegramUser fl")
    for n, name, p, i in enum_cases(src, "PhoneCallDiscardReason"):
        out[("call.reason." + n, pin)] = (name, "%s:%d" % (p, i), "PhoneCallDiscardReason, phone call dr")
    r = action_raw(src, "phoneCall", 14)
    if r:
        out[("action.raw.phone_call", pin)] = ("14", "%s:%d" % r, "TelegramMediaActionType .phoneCall")
    r = action_raw(src, "historyScreenshot", 11)
    if r:
        out[("action.raw.fixture_other", pin)] = ("11", "%s:%d" % r,
                                                  "TelegramMediaActionType .historyScreenshot (no keys)")
    for kind, n, label, p, i, note in namespace_rows(src):
        out[("namespace.%s.%s" % (kind, n), pin)] = (label, "%s:%d" % (p, i), note or "Namespaces." +
                                                     ("Message" if kind == "message" else "Peer"))
    ck = community_keys(src)
    if ck:
        out[("community.keys", pin)] = (",".join(k for k, _t, _p, _i in ck), "%s:%d" % (ck[0][2], ck[0][3]),
                                        "every key TelegramCommunity.init(decoder:) reads, in order")
    r = filename_kind(src)
    if r:
        out[("fileattr.kind.filename", pin)] = (r[0], "%s:%d" % (r[1], r[2]), "TelegramMediaFileAttribute t")
    return out


FACT_ORDER = ("table.compact.", "ddl.", "postbox.version", "entry.layout", "unit.", "sealed.", "user.flag.",
              "call.reason.", "action.raw.", "namespace.peer.", "namespace.message.", "community.keys", "fileattr.")


def fact_sort(row):
    key, pin = row[0], row[2]
    group = next((n for n, p in enumerate(FACT_ORDER) if key.startswith(p)), len(FACT_ORDER))
    natural = [(0, int(t), "") if t.isdigit() else (1, 0, t) for t in re.split(r'(\d+)', key) if t]
    return group, natural, ORDER.index(pin)


# ---- emit ----------------------------------------------------------------------------------------------------------

def emit_typehashes(srcs):
    pin_src = srcs[0]
    declared = {s.pin: s.declares() for s in srcs}
    names = set()
    for d in declared.values():
        names.update(d)
    names.update(SEALED)
    rows = []
    for name in names:
        pins = [p for p in ORDER if p in declared and name in declared[p]]
        if PIN in pins:
            path, line = declared[PIN][name]
            status, at = "declared", PIN
        elif pins:
            at = max(pins, key=TAGS.index)
            path, line = declared[at][name]
            status = "historical"
        else:
            d = pin_src.find_decl(name)
            path, line, at = d[0], d[1], PIN
            status = "declared"
        if name in SEALED:
            status = "sealed"
        rows.append([name, type_hash(name), rendering(name), status, ",".join(pins) or "-",
                     "%s:%d@%s" % (path, line, at)])
    by_hash = {}
    for r in rows:
        by_hash.setdefault(r[1], []).append(r)
    for rs in by_hash.values():
        if len({hashed_string(r[0]) for r in rs}) > 1:
            for r in rs:
                r[3] = "ambiguous"
    rows.sort(key=lambda r: r[0])
    return [TYPEHASHES_HEADER] + ["\t".join(r) for r in rows]


def key_cell(src, cls, key, scope):
    r = read_key(src, cls, key, scope)
    if r is None:
        return None, "absent"
    return r[0], "%s:%d" % (r[1], r[2])


def emit_keys(srcs):
    pin_src = srcs[0]
    by_pin = {s.pin: s for s in srcs}
    out = [KEYS_HEADER]
    for cls, key, scope, design in key_rows_spec(pin_src):
        r = read_key(pin_src, cls, key, scope)
        if r is None:
            raise SystemExit("key %s.%s is not read at the pin" % (cls, key))
        typ = r[0]
        if design is not None and typ != design:
            raise SystemExit("STOP: %s.%s reads %s, the design says %s" % (cls, key, typ, design))
        cells = []
        for tag in TAGS:
            s = by_pin.get(tag)
            if s is None:
                cells.append("absent")
                continue
            t2, cell = key_cell(s, cls, key, scope)
            if t2 is not None and t2 != typ:
                cell = "differs: %s at %s (pin %s)" % (t2, cell, typ)
            cells.append(cell)
        out.append("\t".join([cls, key, typ, "%s:%d@%s" % (r[1], r[2], PIN)] + cells))
    return out


def emit_facts(srcs):
    rows = []
    for s in srcs:
        for (key, pin), (val, source, note) in computed_facts(s).items():
            rows.append((key, val, pin, source, note))
    for key, val, source, note in HAND_FACTS:
        rows.append((key, val, PIN, source, note))
    rows.sort(key=fact_sort)
    return [FACTS_HEADER] + ["\t".join(r) for r in rows]


# ---- check ---------------------------------------------------------------------------------------------------------

def load_tsv(path, header):
    with open(path, encoding="utf-8") as f:
        lines = f.read().rstrip("\n").split("\n")
    if lines[0] != header:
        raise SystemExit("%s: header is not %r" % (path, header))
    return [ln.split("\t") for ln in lines[1:]]


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        h.update(f.read())
    return h.hexdigest()


def check(schemas, pin, srcdir):
    src = Source(srcdir)
    if src.pin != pin:
        raise SystemExit("the srcdir is named %s, not %s" % (src.pin, pin))
    th = load_tsv(os.path.join(schemas, "typehashes.tsv"), TYPEHASHES_HEADER)
    keys = load_tsv(os.path.join(schemas, "keys.tsv"), KEYS_HEADER)
    facts = load_tsv(os.path.join(schemas, "facts.tsv"), FACTS_HEADER)
    out, bad = [], 0
    out.append("## Pin %s" % pin)
    out.append("")
    if pin == PIN:
        out.append("Commit %s (`master` tip of 2026-11-27, the recon's pin)." % PINS[pin])
    else:
        out.append("Commit %s (tag `%s`, annotated tag object %s, peeled with `git ls-remote <repository> "
                   "refs/tags/%s refs/tags/%s^{}`)." % (PINS[pin], pin, TAG_OBJECTS[pin], pin, pin))
    out.append("")
    out.append("Fetched files (path at this pin, SHA-256):")
    out.append("")
    out.append("| file | path | sha256 |")
    out.append("|---|---|---|")
    for rel, full in src.all_files():
        out.append("| file | %s | %s |" % (rel, sha256(full)))
    out.append("")
    out.append("| check | row | verdict | evidence |")
    out.append("|---|---|---|---|")

    # typehashes: membership and the hash and source of the rows citing this pin
    declared = src.declares()
    rows = {r[0]: r for r in th}
    for name, (path, line) in sorted(declared.items()):
        r = rows.get(name)
        if r is None:
            out.append("| member | %s | MISMATCH: declared at %s:%d, no row |  |" % (name, path, line))
            bad += 1
        elif pin not in r[4].split(","):
            out.append("| member | %s | MISMATCH: declared at %s:%d, tags %s |  |" % (name, path, line, r[4]))
            bad += 1
        else:
            out.append("| member | %s | verified | %s:%d |" % (name, path, line))
    for r in th:
        name, h, rend, status, tags, source = r
        if pin in tags.split(",") and name not in declared:
            out.append("| member | %s | MISMATCH: tags name %s, not declared there |  |" % (name, pin))
            bad += 1
        if source.endswith("@" + pin):
            path, line = source[:-len("@" + pin)].rsplit(":", 1)
            text = src.line(path, int(line))
            why = []
            if type_hash(name) != h:
                why.append("hash %s, recomputed %s" % (h, type_hash(name)))
            if rendering(name) != rend:
                why.append("rendering %s" % rend)
            if text is None or hashed_string(name) not in text:
                why.append("the cited line does not name the class")
            if (status == "sealed") != (name in SEALED):
                why.append("status %s" % status)
            if why:
                out.append("| hash | %s | MISMATCH: %s | %s |" % (name, "; ".join(why), source))
                bad += 1
            else:
                out.append("| hash | %s | verified | %s %s |" % (name, h, source))

    # keys
    col = None if pin == PIN else 4 + TAGS.index(pin)
    for r in keys:
        cls, key, typ = r[0], r[1], r[2]
        scope = next((s for c, k, s, _d in SPEC_KEYS if c == cls and k == key), None)
        got_t, got_cell = key_cell(src, cls, key, scope)
        if col is None:
            want = r[3]
            cell = got_cell + "@" + PIN if got_t is not None else "absent"
            ok = got_t == typ and cell == want
        else:
            want = r[col]
            cell = got_cell
            if got_t is not None and got_t != typ:
                cell = "differs: %s at %s (pin %s)" % (got_t, got_cell, typ)
            ok = cell == want
        if ok:
            out.append("| key | %s %s | verified | %s %s |" % (cls, key, typ if got_t else "-", want))
        else:
            out.append("| key | %s %s | MISMATCH: row says %s, recomputed %s |  |" % (cls, key, want, cell))
            bad += 1

    # facts
    comp = computed_facts(src)
    hand = {k: (v, s, n) for k, v, s, n in HAND_FACTS}
    for r in facts:
        key, val, fpin, source, _note = r
        if fpin != pin:
            continue
        if (key, pin) in comp:
            cv, cs, _cn = comp[(key, pin)]
            if cv == val and cs == source and "NO tableSpec" not in _cn:
                out.append("| fact | %s | verified | %s at %s |" % (key, val, source))
            else:
                out.append("| fact | %s | MISMATCH: row %s at %s, recomputed %s at %s |  |" % (key, val, source, cv,
                                                                                                  cs))
                bad += 1
        elif key in hand and pin == PIN:
            hv, hs, _hn = hand[key]
            path, line = hs.rsplit(":", 1)
            text = src.line(path, int(line))
            why = None
            if (hv, hs) != (val, source):
                why = "row differs from the hand-read list"
            elif text is None:
                why = "the cited line does not exist"
            elif key.startswith("sealed.") and SITE_CALLS[val] not in text:
                why = "the cited line holds no %s" % SITE_CALLS[val]
            if why:
                out.append("| fact | %s | MISMATCH: %s |  |" % (key, why))
                bad += 1
            else:
                out.append("| fact | %s | MANUAL, read by hand at %s | %s |" % (key, source, val))
        else:
            out.append("| fact | %s | MISMATCH: not recomputable at this pin |  |" % key)
            bad += 1
    for (key, p), (cv, cs, _cn) in sorted(comp.items()):
        if not any(r[0] == key and r[2] == p for r in facts):
            out.append("| fact | %s | MISMATCH: no row (recomputed %s at %s) |  |" % (key, cv, cs))
            bad += 1
    out.append("")
    out.append("%s: %d failed checks." % (pin, bad))
    out.append("")
    return "\n".join(out), bad


PREAMBLE = """# Telegram iOS Postbox facts cross-check (plan 4I6)

The type-hash table `typehashes.tsv`, the key table `keys.tsv` and the pinned facts `facts.tsv` of this directory,
checked by `tools/fixtures/telegram_ios_facts.py` against the app source of the repository TelegramMessenger/Telegram-iOS
(GPL) at six commits: the pin `24638bc` and the tags `release-5.11`, `release-7.3.1`, `release-9.4.1`, `release-11.5` and
`release-12.6`, one `--check` run per commit. The sources were fetched on 2026-11-27 with a blobless `git` clone and a
generic user agent; each file was read with `git show <commit>:<path>` into scratch and is not in the repository. Every
file the script read is pinned below by its path at that commit and its SHA-256. Sources are untrusted text: the script
reads them with regular expressions and never runs them. Facts only (class names, hashes, key strings, value types,
layouts, `file:line`): no code is copied.

Type hashes: MurmurHash3 x86-32 of the UTF-8 type name, seed 0xF7CA7FD2, written from the published algorithm. A nested
class (`Outer.Inner`) is hashed by its unqualified name `Inner`, which is what the interpolation `"\\(type)"` is assumed to
render (from memory, design Q6): those rows are `nested-unverified` and are never mapped. Sealed rows are named by
design §12, not inferred; a sealed class no pin declares (`SecretChatKeychain`, `SecretChatKey`,
`SecretFileEncryptionKey`) is cited at its declaration. A class only a tag declares is `historical`, cited at the
newest tag declaring it. Classes declared only under test directories are not rows.

Verdicts: `verified` = recomputed from the sources and equal; `MANUAL, read by hand at <file>:<line>` = a hand-read
fact (the units of ruling Q15 and the sealed encode sites of ruling B11) whose cited line exists and, for a sealed
site, holds the encoder call of its form. Any other verdict is a failed check, on which the script exits 1; each report
ends with its count of failed checks, zero at every commit. Row kinds: `file` (a fetched file),
`member` (a class declared at that commit is a typehashes row naming it), `hash` (a row cited at that commit: hash,
rendering, status, line), `key` (a keys.tsv row's cell for that commit), `fact` (a facts.tsv row of that commit).
"""


def assemble(schemas, reports):
    parts = [PREAMBLE]
    for r in reports:
        with open(r, encoding="utf-8") as f:
            parts.append(f.read().rstrip("\n") + "\n")
    with open(os.path.join(schemas, "CROSSCHECK.md"), "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(parts))


# ---- go (plan 4I6 Task 6) ------------------------------------------------------------------------------------------

GO_HEADER = "// Code generated by tools/fixtures/telegram_ios_facts.py; DO NOT EDIT."
# The facts the parser follows (P12, ruling F4): key -> (Go name, kind). kind "int" is a decimal, "compact" a bool
# (true = WITHOUT ROWID), "string" the value as written.
GO_FACTS = (
    ("postbox.version", "postboxVersionRead", "int"),
    ("table.compact.t0", "compactT0", "compact"),
    ("table.compact.t2", "compactT2", "compact"),
    ("table.compact.t7", "compactT7", "compact"),
    ("table.compact.t16", "compactT16", "compact"),
    ("unit.key_timestamp", "unitKeyTimestamp", "string"),
    ("unit.edit_date", "unitEditDate", "string"),
    ("unit.call_duration", "unitCallDuration", "string"),
    ("unit.autoremove_timeout", "unitAutoremoveTimeout", "string"),
    ("unit.autoremove_countdown", "unitAutoremoveCountdown", "string"),
    ("unit.forward_date", "unitForwardDate", "string"),
    ("fileattr.kind.filename", "fileAttrKindFileName", "int"),
    ("action.raw.phone_call", "actionRawPhoneCall", "int"),
) + tuple(("call.reason.%d" % n, "callReason%d" % n, "string") for n in range(4)) + tuple(
    ("user.flag.%d" % n, "userFlag%d" % n, "string") for n in range(9)) + tuple(("namespace.message.%d" % n, "namespaceMessage%d" % n, "string") for n in range(11)) + tuple(
    ("namespace.peer.%d" % n, "namespacePeer%d" % n, "string") for n in (0, 1, 2, 3, 7))


def go_string(v):
    """A Go interpreted string literal of v (the TSVs hold printable ASCII; anything else is refused)."""
    if any(c in v for c in '"\\') or not all(" " <= c <= "~" for c in v):
        raise SystemExit("%r is not plain printable ASCII" % v)
    return '"' + v + '"'


def go_typehashes(rows):
    """The text of typehashes.go for the rows of a typehashes.tsv."""
    out = [GO_HEADER, "", "package iostelegram", "",
           "// typeRows are the rows of tools/fixtures/schemas/telegram-ios/typehashes.tsv, one literal per row, in its order",
           "// (plan 4I6-P4). A function, not a package variable: a parser holds no package-level mutable state.",
           "func typeRows() []typeRow {", "\treturn []typeRow{"]
    for r in rows:
        cls, h, rend, status, _tags, source = r
        if not re.match(r"^0x[0-9a-f]{8}$", h):
            raise SystemExit("%s: hash %r" % (cls, h))
        out.append("\t\t{Hash: %s, Row: classRow{Name: %s, Rendering: %s, Status: %s, Source: %s}}," % (
            h, go_string(cls), go_string(rend), go_string(status), go_string(source)))
    out += ["\t}", "}", ""]
    sealed = sorted({(r[1], r[0]) for r in rows if r[0] in SEALED})
    if {c for _h, c in sealed} != set(SEALED):
        raise SystemExit("typehashes.tsv lacks a sealed class: %s" % sorted(set(SEALED) - {c for _h, c in sealed}))
    out += ["// sealedHash is the decoder's Opts.Sealed (design 12, plan P5, ruling B11): a fixed set of constants, the hashes",
            "// of the classes design 12 seals, whatever status typehashes.tsv gives them. It is pure and never changes, as",
            "// Opts.Sealed must be.",
            "func sealedHash(h uint32) bool {", "\tswitch h {"]
    seen = set()
    for h, cls in sealed:
        if h in seen:
            out.append("\t// %s shares %s" % (cls, h))
            continue
        seen.add(h)
        out += ["\tcase %s: // %s" % (h, cls), "\t\treturn true"]
    out += ["\t}", "\treturn false", "}", ""]
    return "\n".join(out)


def go_facts(facts):
    """The text of facts.go for the rows of a facts.tsv."""
    by_key = {}
    for key, val, pin, source, _note in facts:
        by_key.setdefault(key, []).append((pin, val, source))
    out = [GO_HEADER, "", "package iostelegram", "",
           "// The constants below follow the facts of tools/fixtures/schemas/telegram-ios/facts.tsv that the parser reads",
           "// by (plan 4I6-P12, ruling F4): each equals its rows (TestTelegramIOSFactsMatchTheCode), a fact pinned at several",
           "// commits has one value at all of them, and a unit maps to a record time only while it is \"seconds\"."]
    for key, name, kind in GO_FACTS:
        rows = by_key.get(key)
        if not rows:
            raise SystemExit("facts.tsv has no row %s" % key)
        values = {v for _p, v, _s in rows}
        if len(values) != 1:
            raise SystemExit("facts.tsv %s differs between pins: %s" % (key, sorted(values)))
        v = values.pop()
        pins = ", ".join("%s (%s)" % (p, s) for p, _v, s in sorted(rows, key=lambda r: ORDER.index(r[0])))
        if kind == "int":
            if not re.match(r"^[0-9]+$", v):
                raise SystemExit("%s: %r is not a decimal" % (key, v))
            lit = v
        elif kind == "compact":
            if v not in ("rowid", "without-rowid"):
                raise SystemExit("%s: %r" % (key, v))
            lit = "true" if v == "without-rowid" else "false"
        else:
            lit = go_string(v)
        out += ["", "// %s is facts.tsv %s = %s at %s." % (name, key, v, pins), "const %s = %s" % (name, lit)]
    out.append("")
    return "\n".join(out)


def write_go(path, text):
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)


def main(argv):
    if not argv:
        raise SystemExit(__doc__)
    if argv[0] == "--emit":
        kind = "typehashes"
        rest = argv[1:]
        if rest[:1] == ["--kind"]:
            kind, rest = rest[1], rest[2:]
        srcs = [Source(d) for d in rest]
        if not srcs or srcs[0].pin != PIN or any(s.pin not in TAGS for s in srcs[1:]):
            raise SystemExit("--emit takes the pin's srcdir first, then tag srcdirs, each named after its pin")
        lines = {"typehashes": emit_typehashes, "keys": emit_keys, "facts": emit_facts}[kind](srcs)
        sys.stdout.buffer.write(("\n".join(lines) + "\n").encode("utf-8"))
        return 0
    if argv[0] == "--check":
        schemas, rest = argv[1], argv[2:]
        report = None
        if "--write-report" in rest:
            i = rest.index("--write-report")
            report = rest[i + 1]
            rest = rest[:i] + rest[i + 2:]
        if len(rest) != 3 or rest[0] != "--pin" or rest[1] not in PINS:
            raise SystemExit("--check <schemasdir> --pin <name> <srcdir> [--write-report FILE]")
        text, bad = check(schemas, rest[1], rest[2])
        if report:
            with open(report, "w", encoding="utf-8", newline="\n") as f:
                f.write(text)
        else:
            sys.stdout.buffer.write(text.encode("utf-8"))
        sys.stderr.write("%s: %d MISMATCH\n" % (rest[1], bad))
        return 1 if bad else 0
    if argv[0] == "--assemble":
        assemble(argv[1], argv[2:])
        return 0
    if argv[0] == "--go" and len(argv) == 3:
        out, schemas = argv[1], argv[2]
        th = load_tsv(os.path.join(schemas, "typehashes.tsv"), TYPEHASHES_HEADER)
        facts = load_tsv(os.path.join(schemas, "facts.tsv"), FACTS_HEADER)
        write_go(out, go_typehashes(th))
        write_go(os.path.join(os.path.dirname(out), "facts.go"), go_facts(facts))
        return 0
    raise SystemExit(__doc__)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
