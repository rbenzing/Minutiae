"""Telegram iOS Postbox facts: emit and cross-check (plan 4I6, Task 1; design §4, §8, §12, §19.1; rulings Q6, Q15,
B1, B11).

    py -3 -I tools/fixtures/telegram_ios_facts.py --emit [--kind typehashes|keys|facts|sites] <pin srcdir> [<tag srcdir>...]
    py -3 -I tools/fixtures/telegram_ios_facts.py --check <schemasdir> --pin <name> <srcdir> [--write-report FILE]
    py -3 -I tools/fixtures/telegram_ios_facts.py --assemble <schemasdir> <report.md>...
    py -3 -I tools/fixtures/telegram_ios_facts.py --go <typehashes.go> <schemasdir>
    py -3 -I tools/fixtures/telegram_ios_facts.py --self-test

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
              rows of HAND_FACTS (units Q15, sealed encode sites B11), each with the line it was read at. Plan 4I6b
              Task 2 adds the Stage B table ids, compaction and key types and the secure flag of every remove site at
              every pin, and at the pin the t4 key and MediaId layouts, the MessageIndex order, the entity, poll and
              image labels, the keys a writer writes twice (dupkey, ruling A3) and its first hand read.
  sites       (plan 4I6b P3) sites.tsv: each SITES container key read through decodeObjectArrayWithDecoderForKey (form
              `array`) or, plan 4I6c Task 1, through decodeObjectForKey(<key>, decoder: { <T>(decoder: $0) }) (form
              `field`, design §4.5), the element type its site builds, the site line at the pin and at each tag, and the
              form in the last column.
--check recomputes every row of the four TSVs that names the pin (or its column) from that pin's sources and writes
a markdown report: the commit, every file of <srcdir> with its SHA-256, then one row per check, `verified`,
`MISMATCH: <why>`, `MANUAL, read by hand at <file>:<line>` (a HAND_FACTS row whose cited line exists) or
`absent-at-tag`. At a tag it also checks membership: every class declared there is a typehashes row naming that tag.
Exit status 1 on any MISMATCH. --self-test (plan 4I6c Task 2) runs the dupkey scan over the fictional encode bodies of
SELF_TEST_ENCODES and exits 1 on any case that does not give its rows. --assemble writes <schemasdir>/CROSSCHECK.md from the fixed text below and the reports.
--go (plan 4I6 Task 6, P4, ruling F4) writes the parser's two generated files from the TSVs alone (no source is read):
<typehashes.go> (one typeRow literal per typehashes.tsv registry row, status other than site; the fixed set of the
sealed classes' hashes that the parser hands the decoder as Opts.Sealed; and, plan 4I6b Task 7, newSiteTable: one
literal per sites.tsv row at the pin, of either form, with its element's typehashes.tsv hash and rendering and its
form) and facts.go beside it (one
constant per facts.tsv fact the parser follows: the Postbox version, the four tables' compaction, the units of ruling
Q15, the namespaces, the phone-call action, its discard reasons, the user flags and, plan 4I6b Task 7, the entity
types, the entity offset unit and the entity date and reaction time units; a fact whose value differs between two pins
is refused). Both are gofmt-stable.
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

# Plan 4I6b design §4.8 and §4.9 (Task 2): every key Stage B reads, never th (ruling A3) and never a key of the
# design's "Never read" list. A nested class is named Outer.Inner. The loaded keys of a webpage are read by
# TelegramMediaWebpageLoadedContent's init(decoder:) from the webpage's own decoder (one object).
WEBPAGE_LOADED = ("TelegramMediaWebpageLoadedContent", None)
RECENT = "ReactionsMessageAttribute.RecentPeer"
TOP = "ReactionsMessageAttribute.TopPeer"
PENDING = "PendingReactionsMessageAttribute.PendingReaction"
STAGE_B_KEYS = tuple(
    [("MessageTextEntity", k, None, t) for k, t in (
        ("start", "int32"), ("end", "int32"), ("_rawValue", "int32"), ("language", "string"), ("url", "string"),
        ("peerId", "int64"), ("cl", "bool"), ("s", "object"), ("f", "int64"), ("format", "int32"), ("date", "int32"),
        ("type", "int32"))]
    + [("MessageReaction", k, None, t) for k, t in (
        ("v", "string"), ("star", "int64"), ("cfid", "int64"), ("c", None), ("cord", None), ("s", None))]
    + [("ReactionsMessageAttribute", k, None, t) for k, t in (
        ("vl", "bool"), ("tg", "bool"), ("r", "objectarray"), ("rp", "objectarray"), ("tp", "objectarray"))]
    + [(RECENT, k, None, t) for k, t in (
        ("v", "string"), ("star", "int64"), ("cfid", "int64"), ("l", "int32"), ("u", "int32"), ("my", "int32"),
        ("p", "int64"), ("ts", "int32"))]
    + [(TOP, k, None, None) for k in ("p", "c", "t", "m", "anon")]
    + [("PendingReactionsMessageAttribute", "reac", None, "objectarray")]
    + [(PENDING, k, None, None) for k in ("val", "sa")]
    + [("TextEntitiesMessageAttribute", "entities", None, "objectarray")]
    + [("TelegramMediaImage", k, None, t) for k, t in (
        ("i", "bytes"), ("r", "objectarray"), ("fl", None), ("vid", None))]
    + [("TelegramMediaImageRepresentation", k, None, t) for k, t in (
        ("dx", "int32"), ("dy", "int32"), ("hv", "bool"), ("ip", "bool"))]
    + [("TelegramMediaMap", k, None, t) for k, t in (
        ("la", "double"), ("lo", "double"), ("hdg", None), ("acc", None), ("bt", None), ("pnr", None), ("ve", None),
        ("adr", None))]
    + [("MapVenue", k, None, None) for k in ("ti", "ad", "pr", "id", "ty")]
    + [("MapGeoAddress", k, None, None) for k in ("gp_co", "gp_sta", "gp_ci", "gp_str")]
    + [("TelegramMediaContact", k, None, t) for k, t in (
        ("n.f", None), ("n.l", None), ("pn", None), ("p", "int64"), ("vc", None))]
    + [("TelegramMediaDice", k, None, None) for k in ("e", "v", "ta")]
    + [("TelegramMediaStory", k, None, t) for k, t in (("pid", "int64"), ("sid", "int32"), ("mns", None))]
    + [("TelegramMediaWebpage", k, None, t) for k, t in (
        ("i", "bytes"), ("ct", None), ("pendingDate", None), ("pendingUrl", None))]
    + [("TelegramMediaWebpage", k, WEBPAGE_LOADED, None) for k in (
        "u", "d", "ty", "ws", "ti", "tx", "au", "du", "im", "fi", "stry", "attr")]
    + [("TelegramMediaPoll", k, None, None) for k in ("pb", "kn", "t", "te", "os", "rs", "ic", "dd")]
    + [("TelegramMediaPollKind", k, None, None) for k in ("_v", "m")]
    + [("TelegramMediaPollOption", k, None, None) for k in ("t", "et")]
    + [("TelegramMediaPollResults", k, None, None) for k in ("v", "t")]
    + [("TelegramMediaPollOptionVoters", "c", None, None)])
# Plan 4I6c design §4.4, §4.6, §6.6, §6.7 (Task 1): every further key Stage C reads, at six commits, never `ca`, `ph`, `sub`,
# `cnt`, `rd`, `sa`, `hr` (design §2) and of CachedUserData only `a`. design type: the value type design §4.4 and §4.6
# state; --emit stops on another type at the pin.
STAGE_C_KEYS = tuple(
    [("TelegramMediaPoll", k, None, t) for k, t in (
        ("i", "bytes"), ("dt", "int32"), ("oa", "int32"), ("cr", "int32"), ("am", "object"))]
    + [("TelegramMediaPollOption", k, None, t) for k, t in (
        ("i", "bytes"), ("md", "object"), ("d", "int32"), ("ab", "int64"))]
    + [("TelegramMediaPollResults", k, None, t) for k, t in (
        ("rv", "int64array"), ("sol", "string"), ("solent", "objectarray"), ("solmd", "object"), ("uns", "bool"),
        ("cvs", "bool"))]
    + [("TelegramMediaPollOptionVoters", k, None, t) for k, t in (
        ("s", "int32"), ("i", "bytes"), ("cr", "int32"), ("orv", "int64array"))]
    + [("CachedUserData", "a", None, "string")])
ALL_KEYS = SPEC_KEYS + STAGE_B_KEYS + STAGE_C_KEYS

# Plan 4I6b P3, design §4.7: the (container, key, form) of every decodeObjectArrayWithDecoderForKey site Stage B maps
# (form `array`; the element is computed from the sources: the call's `as [T]`, a typed binding or the assigned
# property's array type). Plan 4I6c Task 1 (design §4.5, §6.5, P5) adds the results' solution entities and the two
# field sites of the poll, read through decodeObjectForKey(<key>, decoder: { <T>(decoder: $0) }) (form `field`: the
# element is the closure's T).
SITES = (("TextEntitiesMessageAttribute", "entities", "array"), ("ReactionsMessageAttribute", "r", "array"),
         ("ReactionsMessageAttribute", "rp", "array"), ("ReactionsMessageAttribute", "tp", "array"),
         ("PendingReactionsMessageAttribute", "reac", "array"), ("TelegramMediaPoll", "te", "array"),
         ("TelegramMediaPoll", "os", "array"), ("TelegramMediaPollOption", "et", "array"),
         ("TelegramMediaPollResults", "v", "array"), ("TelegramMediaWebpage", "attr", "array"),
         ("TelegramMediaPollResults", "solent", "array"), ("TelegramMediaPoll", "kn", "field"),
         ("TelegramMediaPoll", "rs", "field"))
SITE_FORMS = ("array", "field")
SITES_HEADER = "container\tkey\telement\tsource\t" + "\t".join(TAGS) + "\tform"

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
SQ = "submodules/sqlcipher/Sources/sqlite3.c:"  # plan 4I6d Task 1: the pin's vendored SQLite amalgamation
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
) + (
    # Plan 4I6b Task 2 (design §4.2-§4.6, §7.1; rulings A1, A5, Q11, Q16): the first hand read. Layout values are
    # comma-separated name:type fields in byte order (le = native little-endian value integers, be = big-endian
    # ValueBoxKey integers), with the byte count after ";" where it is fixed.
    ("layout.t6.key", "namespace:int32be,id:int64be;12", PB + "MessageMediaTable.swift:28-32",
     "key(_ id: MediaId): a 12-byte ValueBoxKey, setInt32(0) then setInt64(4) (ValueBoxKey writes big-endian, "
     "ValueBoxKey.swift:55-71)"),
    ("layout.t6.direct", "type:int8=0,length:int32le,object:root[length],ref_count:int32le", PB +
     "MessageMediaTable.swift:152-164",
     "a Direct entry (MediaEntryType .Direct = 0, :3-6), written at :152-164, :109-121 and :245-256; the reader "
     "(:42-47) takes the length and decodes a root object of that length, the count (:77-87, :190-193) is read past "
     "the object only when the count changes"),
    ("layout.t6.reference", "type:int8=1,peer:int64le,namespace:int32le,id:int32le,timestamp:int32le;21", PB +
     "MessageMediaTable.swift:133-147",
     "a MessageReference entry (MediaEntryType .MessageReference = 1), the index of the one message whose entry "
     "embeds the medium; the reader (:48-58) builds MessageIndex(id: (peer, namespace, id), timestamp)"),
    ("layout.t14.entry.kind0", "namespace:int32le,kind:int8=0,max_incoming_read_id:int32le,max_outgoing_read_id:"
     "int32le,max_known_id:int32le,count:int32le,flags:int32le;25", PB + "MessageHistoryReadStateTable.swift:50-71",
     "the value is an int32le entry count (:46-47) then the entries; an id-based entry (written :529-540); flags bit "
     "0 is marked-unread (:69, :537-539)"),
    ("layout.t14.entry.kind1", "namespace:int32le,kind:int8=1,in_timestamp:int32le,in_peer:int64le,in_namespace:"
     "int32le,in_id:int32le,out_timestamp:int32le,out_peer:int64le,out_namespace:int32le,out_id:int32le,count:"
     "int32le,flags:int32le;53", PB + "MessageHistoryReadStateTable.swift:73-99",
     "an index-based entry (ruling A5: 53 bytes; namespace and kind read at :50-55; written :541-571); the reader "
     "takes every kind other than 0 as index-based (:56, :72), the writer writes only 0 and 1 (:529, :542); flags bit "
     "0 is marked-unread (:99)"),
    ("layout.t4.value", "flags:int8,timestamp:int32le,tail:bytes", PB + "MessageHistoryIndexTable.swift:20-27",
     "a reader fact from plan 4I6c (design 4.1; plan 4I6b pinned it for the generator only): readHistoryIndexEntry "
     "takes the flags byte (:21-22), then a native Int32 timestamp (:23-24), and the id from the key (:25); written "
     ":176-184 (flags then timestamp, 5 bytes); flags in layout.t4.flags; a timestamp update keeps the bytes past byte 5 "
     "(:29-35)"),
    ("lookup.typed", "key-and-type", PB + "Coding.swift:945-1050",
     "positionOnKey with a value type matches the key and the type (:976-979); a same-key field of another type is "
     "skipped and the scan goes on (:983-985); the scan starts at the decoder's current offset and wraps once to the "
     "start (:954, :1001-1004); positionOnStringKey (:1009-1053) follows the same rule"),
    ("lookup.nil", "absent", PB + "Coding.swift:979-981",
     "a same-key field of type Nil ends the typed lookup as absent (:980-981 return false): the re-pin of limitation "
     "item 11"),
    ("secure.pragma", "set-when-differs", PB + "SqliteValueBox.swift:2139-2147",
     "remove(_:key:secure:) runs PRAGMA secure_delete=<secure> when secure differs from the connection's last setting "
     "(secureDeleteEnabled, false at open, :352), then deletes; fullTextRemove likewise (:2236-2242)"),
    ("read.predicate.id", "max_read_id>=id", PB + "PeerReadState.swift:70-85",
     "id-based: an incoming message is read iff maxIncomingReadId >= its id (:72-73), an outgoing one iff "
     "maxOutgoingReadId >= its id (:81-82)"),
    ("read.predicate.index", "max_read_index>=index", PB + "PeerReadState.swift:70-85",
     "index-based: maxIncomingReadIndex >= the message index (:74-75), maxOutgoingReadIndex likewise (:83-84), in "
     "MessageIndex order (order.message_index)"),
    ("read.no_state", "unread", PB + "PeerReadState.swift:146-163",
     "CombinedPeerReadState: the state of the message's namespace decides; no state for the namespace returns false "
     "(:152, :161)"),
    ("webpage.content.0", "pending", SC + "SyncCore_TelegramMediaWebpage.swift:620-621",
     "ct 0 is a pending webpage (pendingDate, pendingUrl)"),
    ("webpage.content.1", "loaded", SC + "SyncCore_TelegramMediaWebpage.swift:642",
     "the writer writes ct 1 for a loaded webpage; the reader takes every ct other than 0 as loaded (:620-623)"),
    ("entity.offset_unit", "utf16", "submodules/TextFormat/Sources/StringWithAppliedEntities.swift:20",
     "an entity's start and end become an NSRange over the message text as an NSMutableAttributedString (:11-13), "
     "whose locations count UTF-16 code units (Foundation's NSString semantics, not stated in the app source)"),
    ("unit.map_live_period", "seconds",
     "submodules/TelegramUI/Components/Chat/ChatMessageMapBubbleContentNode/Sources/ChatMessageMapBubbleContentNode."
     "swift:89",
     "TelegramMediaMap.liveBroadcastingTimeout (bt) is added to the message timestamp and compared with the seconds "
     "clock CFAbsoluteTimeGetCurrent() + kCFAbsoluteTimeIntervalSince1970 (:88)"),
    ("unit.poll_deadline", "unestablished", SC + "SyncCore_TelegramMediaPoll.swift:321",
     "TelegramMediaPoll.deadlineDate (dd) is read here; the poll bubble times the deadline from deadlineTimeout (dt) "
     "(submodules/TelegramUI/Components/Chat/ChatMessagePollBubbleContentNode/Sources/"
     "ChatMessagePollBubbleContentNode.swift:3269-3298); no consumer of dd beside a seconds clock or formatter was "
     "found in the files read"),
    ("unit.webpage_duration", "unestablished", SC + "SyncCore_TelegramMediaWebpage.swift:358",
     "the loaded webpage's duration (du) is read here; no consumer was found in the files read (the webpage, attached "
     "content and interactive media bubble nodes)"),
    ("unit.webpage_pending_date", "unestablished", SC + "SyncCore_TelegramMediaWebpage.swift:621",
     "a pending webpage's pendingDate is read here; no consumer was found in the files read"),
    ("unit.reaction_time", "seconds",
     "submodules/Components/ReactionListContextMenuContent/Sources/ReactionListContextMenuContent.swift:697",
     "an item timestamp, filled from ReactionsMessageAttribute.RecentPeer.timestamp (ts) at "
     "submodules/TelegramCore/Sources/State/MessageReactions.swift:757, goes to humanReadableStringForTimestamp, "
     "which reads it as a time_t (submodules/TelegramStringFormatting/Sources/PresenceStrings.swift:284); the app "
     "stores the seconds clock as a pending reaction's ts (MessageReactions.swift:149)"),
    ("unit.entity_date", "seconds", "submodules/TextFormat/Sources/DateFormat.swift:10",
     "a FormattedDate entity's date reaches stringForEntityFormattedDate(timestamp:) "
     "(submodules/TextFormat/Sources/StringWithAppliedEntities.swift:239), which subtracts it from the seconds clock "
     "CFAbsoluteTimeGetCurrent() + NSTimeIntervalSince1970 (:9)"),
) + (
    # Plan 4I6c Task 1 (design §4.1-§4.7, §7.1; rulings Q7, Q18): the first hand read of Stage C and the facts for 4I6d.
    ("layout.t4.flags", "bit0:entry-type(0=message),bit1:incoming", PB + "MessageHistoryIndexTable.swift:16-18",
     "HistoryEntryTypeMask 1 with HistoryEntryTypeMessage 0 (:16-17), HistoryEntryMessageFlagIncoming 1 << 1 (:18); the "
     "writer sets bit 1 for an incoming message (:177-180); the reader reads the byte (:21-22) and keeps no flag"),
    ("lookup.closure", "site-typed", PB + "Coding.swift:1282-1298",
     "decodeObjectForKey(_:decoder:) positions on the key with type Object, reads the stored type hash and the length, "
     "and builds the value with the caller's closure: the hash is read and never compared (:1284-1294), so a field "
     "object read this way is typed by its call site"),
    ("cached_user.photo_key", "phv", SC + "SyncCore_CachedUserData.swift:1458",
     "for the generator only (design 6.7, 6.11: the parser reads only a): CachedUserData.photo, a "
     "CachedPeerProfilePhoto field object, read here and written at :1565, so a fixture can hold key material beside "
     "the about text"),
    ("unit.poll_deadline_timeout", "seconds",
     "submodules/TelegramUI/Components/Chat/ChatMessagePollBubbleContentNode/Sources/ChatMessagePollBubbleContentNode."
     "swift:3298",
     "TelegramMediaPoll.deadlineTimeout (dt, " + SC + "SyncCore_TelegramMediaPoll.swift:320) is added to the message "
     "timestamp (or the forward date) as the end date (:3289-3298), which the timer node compares with the seconds "
     "clock CFAbsoluteTimeGetCurrent() + kCFAbsoluteTimeIntervalSince1970 (:3392, :3968-3972)"),
    ("unit.poll_option_date", "unestablished", SC + "SyncCore_TelegramMediaPoll.swift:26",
     "TelegramMediaPollOption.date (d) is read here; no consumer was found in the files read (the poll bubble node and "
     "every TelegramCore source at the pin)"),
    ("ddl.fts5.data", "CREATE TABLE ft<id>_data(id INTEGER PRIMARY KEY, block BLOB)",
     "submodules/sqlcipher/Sources/sqlite3.c:263813-263815",
     "the FTS5 shadow table of the text index (ddl.fts), created by sqlite3Fts5CreateTable (:270710-270735: CREATE "
     "TABLE '<name>_<post>'(<defn>), WITHOUT ROWID when bWithout) with bWithout 0; SQLITE_VERSION 3.53.4 (:499)"),
    ("ddl.fts5.idx", "CREATE TABLE ft<id>_idx(segid, term, pgno, PRIMARY KEY(segid, term)) WITHOUT ROWID",
     "submodules/sqlcipher/Sources/sqlite3.c:263817-263820", "sqlite3Fts5CreateTable with bWithout 1"),
    ("ddl.fts5.content", "CREATE TABLE ft<id>_content(id INTEGER PRIMARY KEY, c0, c1, c2, c3)",
     "submodules/sqlcipher/Sources/sqlite3.c:270774-270790",
     "id then one c<i> per column of a normal-content table (ddl.fts: four columns), no l<i> columns (no locale)"),
    ("ddl.fts5.docsize", "CREATE TABLE ft<id>_docsize(id INTEGER PRIMARY KEY, sz BLOB)",
     "submodules/sqlcipher/Sources/sqlite3.c:270798-270802",
     "with columnsize on (the default); a contentless_delete table adds origin INTEGER (ddl.fts is not one)"),
    ("ddl.fts5.config", "CREATE TABLE ft<id>_config(k PRIMARY KEY, v) WITHOUT ROWID",
     "submodules/sqlcipher/Sources/sqlite3.c:270805-270810",
     "sqlite3Fts5CreateTable with bWithout 1, then the version row (fts5.version)"),
    ("fts5.version", "4", "submodules/sqlcipher/Sources/sqlite3.c:248463",
     "FTS5_CURRENT_VERSION, written as the config row version at creation (:270810); a removal that runs while the "
     "table's secure-delete option is set rewrites it to FTS5_CURRENT_VERSION_SECUREDELETE 5 (fts5FlushSecureDelete "
     ":262490-262503; fts5.version.securedelete), and setting the option alone leaves 4 (plan 4I6d probe P3; the "
     "comment at :248460-248462 words it as the option having been set; plan 4I6d design D1 corrected this note)"),
    ("fts.collectionid", "p<peer:uint64>", PB + "MessageHistoryTextIndexTable.swift:3-5",
     "collectionId(_:): p then the packed peer id as an unsigned 64-bit decimal"),
    ("fts.itemid", "p<peer:uint64>a<namespace:uint32>b<id:uint32>", PB + "MessageHistoryTextIndexTable.swift:7-9",
     "itemId(_:): p, the packed peer id, a, the message namespace, b, the message id, each an unsigned decimal"),
    ("fts.tags", "t<tag>,space-joined", PB + "MessageHistoryTextIndexTable.swift:11-20",
     "messageTags(_:): t then each tag's raw value, joined by single spaces"),
    ("secure.fts.remove", "follows-argument", PB + "SqliteValueBox.swift:2236-2252",
     "fullTextRemove sets PRAGMA secure_delete to its secure argument when it differs from the connection's last "
     "setting (:2238-2242), then runs DELETE FROM ft<id> WHERE itemId=? (:1602): the flag is the caller's; the text "
     "index removes with secure true (secure.ft41.1)"),
    ("fts.namespaces", "secret-chat", SC + "SyncCore_StandaloneAccountTransaction.swift:51",
     "telegramPostboxSeedConfiguration (:5) sets peerNamespacesRequiringMessageTextIndex to [Namespaces.Peer.SecretChat] "
     "(namespace.peer.3); the seed configuration is passed to the account's Postbox (submodules/TelegramCore/Sources/"
     "Account/Account.swift:308, :1814); a message is text-indexed only when its peer namespace is in the set "
     "(" + PB + "MessageHistoryTable.swift:1155, :1452, :1836; field " + PB + "SeedConfiguration.swift:67)"),
    ("am.atomic_state.keys", "records,currentRecordId,currentAuthRecord,accessChallengeData",
     "submodules/TelegramCore/Sources/AccountManager/AccountManagerAtomicState.swift:4-9",
     "the JSON keys of <root>/accounts-metadata/atomic-state (AccountManagerImpl.swift:99-103, :116), written at "
     ":48-56: records an array of AccountRecord, currentRecordId a decimal string"),
    ("am.record.keys", "id,attributes,temporarySessionId",
     "submodules/TelegramCore/Sources/AccountManager/AccountRecord.swift:35-39",
     "AccountRecord's JSON keys, written at :75-81: id and temporarySessionId as decimal strings"),
    ("am.db.encryption", "none", "submodules/TelegramCore/Sources/AccountManager/AccountManagerImpl.swift:122-132",
     "guard_db (:122) and db (:132) are SqliteValueBoxes opened with encryptionParameters: nil"),
    ("am.tables", "t0,t1,t2,t3", "submodules/TelegramCore/Sources/AccountManager/AccountManagerImpl.swift:149-152",
     "the account manager's db: legacy metadata t0, legacy records t1, shared data t2, notices t3"),
    ("am.backup.keys", "masterDatacenterId,peerId,masterDatacenterKey,masterDatacenterKeyId,notificationEncryptionKeyId,"
     "notificationEncryptionKey,additionalDatacenterKeys", SC + "SyncCore_AccountBackupDataAttribute.swift:5-13",
     "AccountBackupData's JSON keys; AccountBackupDataAttribute.data holds that JSON (:82-107): the account's own peer "
     "id sits in one object with its datacenter auth key (key material, never read)"),
) + (
    # Plan 4I6d Task 1 (design §4.1-§4.3, §7.1, §14 D1; rulings Q8, Q14, BC4; preflight F20): the FTS5 format at the
    # pin's sqlite3.c and the app's use of the text index ft41, each read by hand at the pin and citing one line range.
    ("fts5.rowid.averages", "1", SQ + "257193",
     "FTS5_AVERAGES_ROWID: the averages record, a varint row count then one varint token total per column "
     "(:257041-257046)"),
    ("fts5.rowid.structure", "10", SQ + "257194", "FTS5_STRUCTURE_ROWID: the structure record (fts5.structure.layout)"),
    ("fts5.rowid.leaf", "segid<<37|dlidx<<36|height<<31|pgno", SQ + "257207-257221",
     "fts5_dri: segid 16 bits (1..65535), the doclist-index flag 1 bit, the dlidx height 5 bits, pgno 31 bits; a "
     "segment leaf is fts5_dri(segid, 0, 0, pgno), leaves numbered from 1 (:257201-257205); a doclist-index page "
     "fts5_dri(segid, 1, height, pgno) (:257220)"),
    ("fts5.rowid.tombstone", "segid+65536", SQ + "257221",
     "FTS5_TOMBSTONE_ROWID: a tombstone hash page takes the leaf form with segid+(1<<16); such pages exist only in "
     "contentless_delete=1 tables (:257156-257158), which ddl.fts is not"),
    ("fts5.structure.layout",
     "cookie:u32be,[v2:FF000001],nLevel,nSegment,nWriteCounter,level*(nMerge,nSeg,segment*(segid,pgnoFirst,pgnoLast"
     "[,origin1,origin2,nPgTombstone]))", SQ + "257010-257039",
     "the structure record: a 4-byte configuration cookie, the V2 marker only in a V2 record, then varints; each level "
     "lists its segments oldest to newest (:257030); the origin and tombstone fields only in V2; decoded by "
     "fts5StructureDecode (:258042-258140)"),
    ("fts5.structure.max_segment", "2000", SQ + "248293",
     "FTS5_MAX_SEGMENT: fts5StructureDecode refuses nLevel or nSegment above it as corrupt (:258072-258075), and a "
     "level whose nMerge exceeds its nSeg (:258096)"),
    ("fts5.structure.v2", "FF000001", SQ + "256997",
     "FTS5_STRUCTURE_V2: the 4 bytes after the cookie of a V2 structure record, used by contentless_delete=1 tables "
     "(:256982-256993); a legacy record has the nLevel varint there"),
    ("fts5.leaf.header", "firstRowidOffset:u16be,footerOffset:u16be", SQ + "257093-257103",
     "each leaf starts with two big-endian u16: the offset of the first rowid when it precedes the first term (else "
     "0), then the offset of the page footer (the leaf size when the footer is empty)"),
    ("fts5.leaf.footer", "termOffset:varint,termOffsetDelta:varint*", SQ + "257105-257110",
     "the page footer: one varint per term starting on the page, the first the byte offset of the first term, each "
     "next one the delta from the previous"),
    ("fts5.term.layout", "firstTermSize:varint,firstTerm,doclist,(prefix:varint,nNew:varint,newBytes,doclist)*",
     SQ + "257050-257064",
     "each later term is stored as the number of bytes shared with the previous term, then its new bytes; the first "
     "term on each leaf is stored whole (:257121-257125)"),
    ("fts5.term.prefix", "0", SQ + "256973",
     "FTS5_MAIN_PREFIX: every term of the main index starts with the byte '0'; a prefix index i writes '0'+i+1 "
     "(sqlite3Fts5IndexWrite :263926-263938); ddl.fts has no prefix option"),
    ("fts5.term.max", "32768", SQ + "248281",
     "FTS5_MAX_TOKEN_SIZE: a longer token is cut to this many bytes before it is written (:270860, :271562)"),
    ("fts5.doclist.layout", "firstRowid:varint,poslist,(rowidDelta:varint,poslist)*", SQ + "257066-257073",
     "a doclist: the first rowid, its poslist, then per entry the rowid delta, always above 0, and its poslist"),
    ("fts5.doclist.continuation", "literal-rowid,first-term-whole", SQ + "257112-257125",
     "a doclist that does not fit one leaf continues on the next: a page whose first rowid precedes its first term "
     "stores that rowid as a literal varint (the header's first field points at it), and the first term on each page "
     "is stored whole"),
    ("fts5.poslist.layout", "size:varint(2n+del),collist0,(0x01,column:varint,collist)*;collist:offset+2,(delta+2)*",
     SQ + "257075-257091",
     "the size field is the poslist byte count times 2, plus 1 for the delete flag; decoded by fts5GetPoslistSize "
     "(:258786-258794)"),
    ("fts5.poslist.delete_flag", "size&1", SQ + "257077-257078",
     "a delete marker: the low bit of the size field; a delete writes each token with column -1, which sets the flag "
     "and adds no position (:256713-256716), so a marker's size field is 1"),
    ("fts5.poslist.split", "continues-on-next-leaf", SQ + "262687",
     "fts5FlushOneHash (:262535): a poslist that does not fit the current leaf is cut at a varint boundary "
     "(fts5PoslistPrefix :262019-262031) and continues on the next leaf (:262676-262697); a merge copies a poslist in "
     "the same way (fts5WriteAppendPoslistData :261511-261539)"),
    ("fts5.idx.interior", "%_idx", SQ + "259608",
     "segment interior nodes are rows (segid, term, pgno) of %_idx (ddl.fts5.idx), read here and written by "
     "fts5WriteFlushBtree (:261214); %_data holds leaves and doclist-index pages only (plan 4I6d design D5)"),
    ("fts5.dlidx.min", "4", SQ + "256971",
     "FTS5_MIN_DLIDX_SIZE: a doclist index is written for a doclist spanning at least this many termless pages; its "
     "pages hold page numbers and rowids only (:257127-257154)"),
    ("fts5.varint", "sqlite-varint,9-bytes-max", SQ + "274228-274232",
     "the core's big-endian 7-bit varint (sqlite3Fts5GetVarint32 a copy of the core routine); a varint is 1 to 9 "
     "bytes, the ninth carrying 8 bits (:274494-274502)"),
    ("fts5.default.pgsz", "4050", SQ + "251937", "FTS5_DEFAULT_PAGE_SIZE; at most FTS5_MAX_PAGE_SIZE 64 KiB (:251946)"),
    ("fts5.default.automerge", "4", SQ + "251938", "FTS5_DEFAULT_AUTOMERGE"),
    ("fts5.default.usermerge", "4", SQ + "251939", "FTS5_DEFAULT_USERMERGE"),
    ("fts5.default.crisismerge", "16", SQ + "251940", "FTS5_DEFAULT_CRISISMERGE"),
    ("fts5.default.hashsize", "1048576", SQ + "251941", "FTS5_DEFAULT_HASHSIZE (1024*1024)"),
    ("fts5.default.deletemerge", "10", SQ + "251943", "FTS5_DEFAULT_DELETE_AUTOMERGE, a percentage"),
    ("fts5.version.securedelete", "5", SQ + "248464",
     "FTS5_CURRENT_VERSION_SECUREDELETE: written by the first removal that runs while the secure-delete option is "
     "set (fts5FlushSecureDelete :262490-262503); a config version other than 4 or 5 is refused by the engine "
     "(:253006-253012)"),
    ("fts5.newest_wins", "newest-entry", SQ + "260912-260937",
     "fts5MultiIterNew orders the segment iterators newest first: the pending hash, then level 0 to the last level, "
     "each from its last-listed segment; for an equal term and rowid fts5MultiIterDoCompare returns the later, older "
     "iterator as the duplicate to skip (:259981-260021)"),
    ("fts5.annihilation", "oldest-level-only", SQ + "261785-261786",
     "fts5IndexMergeLevel drops an entry with no positions when the output is the only segment of the oldest level "
     "(bOldest, :261764), or when it carries no delete flag; otherwise a delete marker is copied (:261807-261809)"),
    ("fts5.segment.empty", "first=last=0", SQ + "261628-261633",
     "fts5TrimSegments (:261620): an input segment whose keys were all moved to an incremental merge's output stays "
     "listed with pgnoFirst and pgnoLast 0 and reads nothing; a partly merged one keeps its unread leaves from a new "
     "pgnoFirst (:261675)"),
    ("fts5.segment.age", "level0-newest,last-listed-newest", SQ + "260921-260922",
     "fts5MultiIterNew walks level 0 first and each level from its last-listed segment: level 0 is the newest, and "
     "within a level the last-listed segment is the newest (the structure lists oldest to newest, :257030); a merge's "
     "output joins the next level (:261744-261753)"),
    ("fts5.source_id", "fts5: 2026-07-24 19:02:57 bf7c7f30031888f4e796e429ab3978879485813aaca6f641c7b33e4e09459bcc",
     SQ + "270128",
     "fts5SourceIdFunc's string at the pin; the host's py -3 sqlite3 3.53.4 and modernc.org/sqlite v1.60.1 return "
     "the same string (plan 4I6d Task 1 probes)"),
    ("fts.tokenizer", "unicode61", SQ + "273395",
     "the first built-in tokenizer and the default (ddl.fts names none); its token characters are the categories "
     "L* N* Co and it removes diacritics (simple) by default (:272302-272306)"),
    ("fts.write.insert", "INSERT INTO ft<id> (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)",
     PB + "SqliteValueBox.swift:1561",
     "fullTextSet (:2223-2234) runs it with no rowid, so the engine assigns the next one (plan 4I6d probe P6: a "
     "removed largest rowid is reused)"),
    ("fts.write.remove", "DELETE FROM ft<id> WHERE itemId=?", PB + "SqliteValueBox.swift:1602",
     "fullTextRemove (:2236-2252) runs it after setting PRAGMA secure_delete to the caller's flag (secure.fts.remove)"),
    ("fts.remove.paths", "justRemove,justUpdate", PB + "MessageHistoryTable.swift:1452-1453",
     "justRemove removes the text index row of a message whose peer namespace is indexed (:1452-1453) before the "
     "secure t7 delete (:1459); justUpdate removes the previous itemId and adds the new one whenever the id, the "
     "text or the tags change (:1836-1848)"),
    ("fts.config_commands", "none", PB + "SqliteValueBox.swift:1561",
     "the one ft<id> insert names the four columns only; no FTS5 configuration command (an insert naming the table's "
     "own column: secure-delete, automerge, crisismerge, usermerge, deletemerge, pgsz, merge, optimize, rebuild) is "
     "issued in submodules/Postbox/Sources (224 .swift files at the pin, searched whole on 2026-12-07); the "
     "TelegramCore tree was not searched (it reaches the index only through the ValueBox protocol, " + PB +
     "ValueBox.swift:90-93)"),
    ("ddl.fts.stored", "CREATE VIRTUAL TABLE ft<id> USING fts5(collectionId, itemId, contents, tags)", SQ + "168402",
     "sqlite3VtabFinishParse stores CREATE VIRTUAL TABLE then the statement text from the table name on, so the "
     "written IF NOT EXISTS (ddl.fts) is not stored; probe: sqlite_master of an engine-built ft41 (py -3 sqlite3 "
     "3.53.4, modernc.org/sqlite v1.60.1)"),
    ("ddl.fts5.config.stored", "CREATE TABLE 'ft<id>_config'(k PRIMARY KEY, v) WITHOUT ROWID", SQ + "270720",
     "sqlite3Fts5CreateTable writes CREATE TABLE <schema>.'<name>_<post>'(<defn>); the engine stores it from the "
     "quoted table name on (ddl.fts5.config); probe: sqlite_master"),
    ("ddl.fts5.content.stored", "CREATE TABLE 'ft<id>_content'(id INTEGER PRIMARY KEY, c0, c1, c2, c3)",
     SQ + "270720",
     "sqlite3Fts5CreateTable writes CREATE TABLE <schema>.'<name>_<post>'(<defn>); the engine stores it from the "
     "quoted table name on (ddl.fts5.content); probe: sqlite_master"),
    ("ddl.fts5.data.stored", "CREATE TABLE 'ft<id>_data'(id INTEGER PRIMARY KEY, block BLOB)", SQ + "270720",
     "sqlite3Fts5CreateTable writes CREATE TABLE <schema>.'<name>_<post>'(<defn>); the engine stores it from the "
     "quoted table name on (ddl.fts5.data); probe: sqlite_master"),
)
# Plan 4I6b Task 2: the text a hand-read row's cited line range must hold (--check refuses a row whose range lacks it).
HAND_WANT = {
    "layout.t6.key": "ValueBoxKey(length: 4 + 8)", "layout.t6.direct": "MediaEntryType.Direct.rawValue",
    "layout.t6.reference": "MediaEntryType.MessageReference.rawValue", "layout.t14.entry.kind0": "maxKnownId",
    "layout.t14.entry.kind1": "maxOutgoingReadIdId", "layout.t4.value": "readHistoryIndexEntry",
    "lookup.typed": "readValueType == valueType.rawValue", "lookup.nil": "ValueType.Nil.rawValue",
    "secure.pragma": "secureDeleteEnabled", "read.predicate.id": "maxIncomingReadId >= index.id",
    "read.predicate.index": "maxIncomingReadIndex >= index", "read.no_state": "namespace == index.id.namespace",
    "webpage.content.0": "decodeInt32ForKey(\"ct\"", "webpage.content.1": "encodeInt32(1, forKey: \"ct\")",
    "entity.offset_unit": "NSRange(location: entity.range.lowerBound",
    "unit.map_live_period": "item.message.timestamp + liveBroadcastingTimeout", "unit.poll_deadline": "\"dd\"",
    "unit.webpage_duration": "\"du\"", "unit.webpage_pending_date": "\"pendingDate\"",
    "unit.reaction_time": "humanReadableStringForTimestamp", "unit.entity_date": "currentTimestamp - timestamp",
    # plan 4I6c Task 1
    "layout.t4.flags": "HistoryEntryMessageFlagIncoming: Int8 = 1 << 1", "lookup.closure": "return decoder(innerDecoder)",
    "cached_user.photo_key": "decodeObjectForKey(\"phv\"", "unit.poll_deadline_timeout": "startDate + deadlineTimeout",
    "unit.poll_option_date": "decodeOptionalInt32ForKey(\"d\")", "ddl.fts5.data": "\"id INTEGER PRIMARY KEY, block BLOB\"",
    "ddl.fts5.idx": "\"segid, term, pgno, PRIMARY KEY(segid, term)\"", "ddl.fts5.content": "\"content\", zDefn",
    "ddl.fts5.docsize": "\"id INTEGER PRIMARY KEY, sz BLOB\"", "ddl.fts5.config": "\"k PRIMARY KEY, v\", 1",
    "fts5.version": "#define FTS5_CURRENT_VERSION               4", "fts.collectionid": "return \"p\\(UInt64",
    "fts.itemid": ")a\\(UInt32(bitPattern: messageId.namespace))b\\(", "fts.tags": "result += \"t\\(tag.rawValue)\"",
    "secure.fts.remove": "PRAGMA secure_delete=\\(secure ? 1 : 0)",
    "fts.namespaces": "peerNamespacesRequiringMessageTextIndex: [Namespaces.Peer.SecretChat]",
    "am.atomic_state.keys": "case accessChallengeData", "am.record.keys": "case temporarySessionId",
    "am.db.encryption": "encryptionParameters: nil", "am.tables": "NoticeTable.tableSpec(3)",
    "am.backup.keys": "case additionalDatacenterKeys",
    # plan 4I6d Task 1
    "fts5.rowid.averages": "#define FTS5_AVERAGES_ROWID     1", "fts5.rowid.structure": "#define FTS5_STRUCTURE_ROWID   10",
    "fts5.rowid.leaf": "fts5_dri(segid, 0, 0, pgno)", "fts5.rowid.tombstone": "fts5_dri(segid+(1<<16), 0, 0, ipg)",
    "fts5.structure.layout": "+ value of write counter.", "fts5.structure.max_segment": "#define FTS5_MAX_SEGMENT 2000",
    "fts5.structure.v2": "#define FTS5_STRUCTURE_V2 \"\\xFF\\x00\\x00\\x01\"",
    "fts5.leaf.header": "Each leaf page begins with a 4-byte header",
    "fts5.leaf.footer": "The page footer consists of a single varint",
    "fts5.term.layout": "number of bytes in common with previous term", "fts5.term.prefix": "#define FTS5_MAIN_PREFIX '0'",
    "fts5.term.max": "#define FTS5_MAX_TOKEN_SIZE 32768", "fts5.doclist.layout": "rowid delta (always > 0)",
    "fts5.doclist.continuation": "is stored as a literal value", "fts5.poslist.layout": "collist for column 0",
    "fts5.poslist.delete_flag": "Plus 1 if this entry carries the \"delete\" flag",
    "fts5.poslist.split": "fts5PoslistPrefix(&pPoslist[iPos], nSpace)", "fts5.idx.interior": "_idx' WHERE ",
    "fts5.dlidx.min": "#define FTS5_MIN_DLIDX_SIZE 4",
    "fts5.varint": "This is a copy of the sqlite3GetVarint32() routine",
    "fts5.default.pgsz": "#define FTS5_DEFAULT_PAGE_SIZE   4050", "fts5.default.automerge": "#define FTS5_DEFAULT_AUTOMERGE      4",
    "fts5.default.usermerge": "#define FTS5_DEFAULT_USERMERGE      4",
    "fts5.default.crisismerge": "#define FTS5_DEFAULT_CRISISMERGE   16",
    "fts5.default.hashsize": "#define FTS5_DEFAULT_HASHSIZE    (1024*1024)",
    "fts5.default.deletemerge": "#define FTS5_DEFAULT_DELETE_AUTOMERGE 10",
    "fts5.version.securedelete": "#define FTS5_CURRENT_VERSION_SECUREDELETE  5",
    "fts5.newest_wins": "for(iSeg=pLvl->nSeg-1; iSeg>=0; iSeg--)",
    "fts5.annihilation": "(bOldest || pSegIter->bDel==0) ) continue;", "fts5.segment.empty": "pSeg->pSeg->pgnoFirst = 0;",
    "fts5.segment.age": "for(pLvl=&pStruct->aLevel[0]; pLvl<pEnd; pLvl++)",
    "fts5.source_id": "\"fts5: 2026-07-24 19:02:57 bf7c7f30031888f4e796e429ab3978879485813aaca6f641c7b33e4e09459bcc\"",
    "fts.tokenizer": "{ \"unicode61\", {fts5UnicodeCreate",
    "fts.write.insert": "\"INSERT INTO ft\\(table.id) (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)\"",
    "fts.write.remove": "\"DELETE FROM ft\\(table.id) WHERE itemId=?\"",
    "fts.remove.paths": "self.textIndexTable.remove(messageId: message.id)",
    "fts.config_commands": "\"INSERT INTO ft\\(table.id) (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)\"",
    "ddl.fts.stored": "sqlite3MPrintf(db, \"CREATE VIRTUAL TABLE %T\", &pParse->sNameToken)",
    "ddl.fts5.config.stored": "\"CREATE TABLE %Q.'%q_%q'(%s)%s\"", "ddl.fts5.content.stored": "\"CREATE TABLE %Q.'%q_%q'(%s)%s\"",
    "ddl.fts5.data.stored": "\"CREATE TABLE %Q.'%q_%q'(%s)%s\"",
}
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
        self.cfiles = {}  # plan 4I6c Task 1: C sources (sqlite3.c), read only for the lines a hand-read row cites
        for base, _dirs, names in os.walk(srcdir):
            for n in names:
                p = os.path.join(base, n)
                rel = os.path.relpath(p, srcdir).replace(os.sep, "/")
                if n.endswith(".swift") or n.endswith(".c"):
                    with open(p, encoding="utf-8", errors="replace") as f:
                        (self.files if n.endswith(".swift") else self.cfiles)[rel] = f.read().split("\n")

    def all_files(self):
        out = []
        for base, _dirs, names in os.walk(self.root):
            for n in names:
                p = os.path.join(base, n)
                out.append((os.path.relpath(p, self.root).replace(os.sep, "/"), p))
        return sorted(out)

    def line(self, path, n):
        lines = self.files.get(path, self.cfiles.get(path))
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
        """(path, line) of `class|struct|enum <name>`, preferring the TelegramCore and Postbox modules. A nested name
        `Outer.Inner` (plan 4I6b) is the declaration of Inner inside the body of Outer."""
        if "." in name and "<" not in name:
            outer, inner = name.rsplit(".", 1)
            o = self.find_decl(outer)
            if o is None:
                return None
            path, line = o
            lines = self.files[path]
            _f, last = body_span(lines, line)
            pat = re.compile(r'^\s*(?:(?:public|private|fileprivate|internal|final|indirect|open)\s+)*'
                             r'(?:class|struct|enum)\s+' + re.escape(inner) + r'\b')
            for i in range(line + 1, last + 1):
                if pat.match(lines[i - 1]):
                    return path, i
            return None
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


def reader_span(src, cls, scope):
    """(path, first, last) of the lines that read cls's keys under scope, or None."""
    reader, label = (cls, None) if scope is None else scope
    span = init_span(src, reader)
    if span is None:
        return None
    path, first, last = span
    if label is not None:
        cs = case_span(src.files[path], first, last, label)
        if cs is None:
            return None
        first, last = cs
    return path, first, last


def read_key(src, cls, key, scope):
    """(type, path, line) of the first read of key, or None when the class or the key is absent."""
    span = reader_span(src, cls, scope)
    if span is None:
        return None
    path, first, last = span
    for k, typ, i in reads_in(src.files[path], first, last):
        if k == key:
            return typ, path, i
    return None


def read_method(src, cls, key, scope):
    """The decode method name (DECODE_RE group 1) of the first read of key, or None."""
    span = reader_span(src, cls, scope)
    if span is None:
        return None
    path, first, last = span
    for i in range(first, last + 1):
        for m in DECODE_RE.finditer(src.files[path][i - 1]):
            if m.group(2) == key:
                return m.group(1)
    return None


SITE_RE = re.compile(r'decoder\.decode(?:Optional)?ObjectArrayWithDecoderForKey\(\s*"([^"]+)"\s*\)'
                     r'(?:\s*as\s*\[([A-Za-z_][A-Za-z0-9_.]*)\]\??)?')
# Plan 4I6c (design §4.5): a field site, decodeObjectForKey(<key>, decoder: { <T>(decoder: $0) }); the element is T.
FIELD_RE = re.compile(r'decoder\.decodeObjectForKey\(\s*"([^"]+)"\s*,\s*decoder:\s*\{\s*([A-Za-z_][A-Za-z0-9_.]*)'
                      r'\(decoder:\s*\$0\)\s*\}\s*\)')


def scope_of(cls, key):
    return next((s for c, k, s, _d in ALL_KEYS if c == cls and k == key), None)


def site(src, container, key, form="array"):
    """(element, path, line) of the decodeObjectArrayWithDecoderForKey(key) site (form array) or the
    decodeObjectForKey(key, decoder: { T(decoder: $0) }) site (form field) in container's reader, or None. An array
    site's element is the call's `as [T]`, else a binding `let x: [T] =` on the line, else the array type of the property
    the line assigns (`self.p = ...`, declared in the reader's body); a field site's element is the closure's T; a name
    declared inside the reader is qualified."""
    scope = scope_of(container, key)
    reader = container if scope is None else scope[0]
    span = reader_span(src, container, scope)
    if span is None:
        return None
    path, first, last = span
    lines = src.files[path]
    if form == "field":
        for i in range(first, last + 1):
            for m in FIELD_RE.finditer(lines[i - 1]):
                if m.group(1) != key:
                    continue
                elem = m.group(2)
                if "." not in elem and src.find_decl(reader + "." + elem) is not None:
                    elem = reader + "." + elem
                return elem, path, i
        return None
    for i in range(first, last + 1):
        text = lines[i - 1]
        for m in SITE_RE.finditer(text):
            if m.group(1) != key:
                continue
            elem = m.group(2)
            if elem is None:
                b = re.search(r'\blet\s+\w+\s*:\s*\[([A-Za-z_][A-Za-z0-9_.]*)\]\s*=\s*decoder\.', text)
                elem = b.group(1) if b else None
            if elem is None:
                a = re.search(r'\bself\.(\w+)\s*=\s*decoder\.', text)
                decl = src.find_decl(reader)
                if a and decl:
                    dpath, dline = decl
                    dl = src.files[dpath]
                    _f, dlast = body_span(dl, dline)
                    for j in range(dline, dlast + 1):
                        p = re.search(r'\b(?:let|var)\s+' + re.escape(a.group(1)) +
                                      r'\s*:\s*\[([A-Za-z_][A-Za-z0-9_.]*)\]', dl[j - 1])
                        if p:
                            elem = p.group(1)
                            break
            if elem is None:
                return "undetermined", path, i
            if "." not in elem and src.find_decl(reader + "." + elem) is not None:
                elem = reader + "." + elem
            return elem, path, i
    return None


def site_cell(src, container, key, form="array"):
    r = site(src, container, key, form)
    if r is None:
        return None, "absent"
    return r[0], "%s:%d" % (r[1], r[2])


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
    return rows + list(STAGE_B_KEYS) + list(STAGE_C_KEYS)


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


# ---- Stage B facts (plan 4I6b Task 2; design §4.1-§4.9; rulings A3, F8) ----------------------------------------------

# Design §4.1: the Stage B tables (ft41 is the text index, a full-text table with no key type).
TABLES_B = (("t4", "MessageHistoryIndexTable", 4), ("t6", "MessageMediaTable", 6),
            ("t14", "MessageHistoryReadStateTable", 14), ("ft41", "MessageHistoryTextIndexTable", 41),
            ("t18", "CachedPeerDataTable", 18))  # t18: plan 4I6c Task 1 (design §4.6)
# Design §4.4: the remove call sites whose secure flag is pinned, by table.
SECURE_FILES = (("t4", "MessageHistoryIndexTable"), ("t6", "MessageMediaTable"), ("t7", "MessageHistoryTable"),
                ("t14", "MessageHistoryReadStateTable"), ("ft41", "MessageHistoryTextIndexTable"),
                ("t18", "CachedPeerDataTable"))  # t18 (plan 4I6c): no remove site at any of the six commits


def file_named(src, base):
    """The path of the Postbox file `<base>.swift`, or None."""
    for p in sorted(src.files):
        if p.endswith("/Postbox/Sources/" + base + ".swift") or p.endswith("/Postbox/Postbox/" + base + ".swift"):
            return p
    return None


def table_id(src, cls):
    for p, ls in sorted(src.files.items()):
        if p.endswith("/Postbox.swift"):
            for i, t in enumerate(ls, 1):
                m = re.search(r'\b' + cls + r'\.tableSpec\((\d+)\)', t)
                if m:
                    return m.group(1), p, i
    return None


def key_type(src, cls):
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
            return m.group(1), path, i
    return None


def enclosing_func(lines, n):
    for i in range(n, 0, -1):
        m = re.search(r'\bfunc (\w+)\(', lines[i - 1])
        if m:
            return m.group(1)
    return "?"


def secure_sites(src, base):
    """[(value, path, line, note)] of every remove call on the table of Postbox file base, in file order."""
    p = file_named(src, base)
    if p is None:
        return []
    out = []
    for i, t in enumerate(src.files[p], 1):
        if re.search(r'\bvalueBox\.remove\(self\.table\b', t):
            m = re.search(r'secure: (true|false)\)', t)
            out.append((m.group(1) if m else "?", p, i, "remove in %s" % enclosing_func(src.files[p], i)))
        elif re.search(r'\bvalueBox\.fullTextRemove\(self\.table\b', t):
            m = re.search(r'secure: (true|false)\)', t)
            if m:
                out.append((m.group(1), p, i, "fullTextRemove in %s" % enclosing_func(src.files[p], i)))
            else:
                out.append(("inherited", p, i, "fullTextRemove in %s takes no secure argument at this commit and sets "
                            "no pragma: the delete runs under the connection's last secure_delete setting" %
                            enclosing_func(src.files[p], i)))
    return out


def func_body(src, path, pattern):
    """(first, last) of the brace block of the first line of path matching pattern, or None."""
    lines = src.files.get(path)
    if lines is None:
        return None
    for i, t in enumerate(lines, 1):
        if re.search(pattern, t):
            return body_span(lines, i)
    return None


def t4_key(src):
    p = file_named(src, "MessageHistoryIndexTable")
    span = p and func_body(src, p, r'private func key\(_ id: MessageId\)')
    if not span:
        return None
    names = {"peerId.toInt64()": "peer", "namespace": "namespace", "id": "id"}
    fields = []
    for i in range(span[0], span[1] + 1):
        m = re.search(r'key\.setInt(64|32)\(([0-9 +]+), value: id\.([A-Za-z.()0-9]+)\)', src.files[p][i - 1])
        if m:
            fields.append("%s:int%sbe" % (names.get(m.group(3), m.group(3)), m.group(1)))
    return ",".join(fields), p, span[0]


def t4_paths(src):
    """{key: (value, path, span, note)} of the three t4 write paths of design §4.1 (plan 4I6c Task 1), each decided from
    MessageHistoryIndexTable's own lines: whether the key removed and the key written are the same MessageId."""
    p = file_named(src, "MessageHistoryIndexTable")
    if p is None:
        return {}
    lines = src.files[p]
    out = {}

    def body(pattern):
        span = func_body(src, p, pattern)
        return (span, "\n".join(lines[span[0] - 1:span[1]])) if span else (None, "")

    ins, ins_text = body(r'private func justInsertMessage\(')
    rem, rem_text = body(r'private func justRemove\(')
    keyed = ("let index = MessageIndex(id: message.id" in ins_text and
             "self.valueBox.set(self.table, key: self.key(index.id)" in ins_text and
             "self.valueBox.remove(self.table, key: self.key(index.id)" in rem_text)
    span, text = body(r'\bfunc addMessages\(')
    if span:
        first = next((i for i in range(span[0], span[1] + 1) if "self.getIndex(index.id)" in lines[i - 1]), None)
        last = next((i for i in range(span[0], span[1] + 1)
                     if "self.justInsertMessage(message" in lines[i - 1] and
                     "self.justRemove(currentIndex" in lines[i - 2]), None)
        same = keyed and "let index = MessageIndex(id: message.id" in text and first and last
        out["t4.rekey.reinsert"] = ("same-key" if same else "?", p, "%d-%d" % (first or span[0], last or span[1]),
                                    "addMessages: a message whose index exists with another timestamp is removed "
                                    "(justRemove of getIndex(message.id)) and inserted again (justInsertMessage) under "
                                    "the same key self.key(message.id)")
    span, text = body(r'\bfunc updateTimestamp\(')
    if span:
        same = ("self.valueBox.remove(self.table, key: self.key(id)" in text and
                "self.valueBox.set(self.table, key: self.key(id)" in text)
        out["t4.rekey.timestamp"] = ("same-key" if same else "?", p, "%d-%d" % span,
                                     "updateTimestamp: removes self.key(id) and sets self.key(id) again with the new "
                                     "timestamp (modifyHistoryIndexEntryTimestamp keeps the bytes past byte 5)")
    span, text = body(r'\bfunc updateMessage\(')
    if span:
        moved = "self.removeMessage(id, operations:" in text and "self.addMessages([message], operations:" in text
        out["t4.supersession"] = ("id-change-unjoinable" if moved else "?", p, "%d-%d" % span,
                                  "updateMessage: when the message's index differs it removes the key of id and adds "
                                  "the message under self.key(message.id), and message.id may differ from id; the old "
                                  "key carries nothing that names the new one")
    return out


def media_id_layout(src):
    p = file_named(src, "Media")
    span = p and func_body(src, p, r'public init\(_ buffer: ReadBuffer\)')
    if not span:
        return None
    fields = []
    for i in range(span[0], span[1] + 1):
        m = re.search(r'memcpy\(&(\w+), buffer\.memory \+ \(?buffer\.offset(?: \+ \d+)?\)?, (4|8)\)', src.files[p][i - 1])
        if m:
            fields.append("%s:int%dle" % (m.group(1), int(m.group(2)) * 8))
    return ",".join(fields), p, span[0]


def message_index_order(src):
    decl = src.find_decl("MessageIndex")
    if decl is None:
        return None
    p, line = decl
    lines = src.files[p]
    _f, last = body_span(lines, line)
    for i in range(line, last + 1):
        if re.search(r'static func <\(lhs: MessageIndex, rhs: MessageIndex\)', lines[i - 1]):
            first, end = body_span(lines, i)
            names = {"timestamp": "timestamp", "id.namespace": "namespace", "id.id": "id",
                     "id.peerId.toInt64()": "peer"}
            order = []
            for j in range(first, end + 1):
                m = re.search(r'lhs\.([A-Za-z.()0-9]+) (?:!=|<) rhs\.', lines[j - 1])
                if m and names.get(m.group(1)) and names[m.group(1)] not in order:
                    order.append(names[m.group(1)])
            return ",".join(order), p, i
    return None


def switch_labels(src, cls, case_re, then_re):
    """[(n, name, path, line)] of `case <n>:` lines of cls's init(decoder:) followed by a line matching then_re."""
    span = init_span(src, cls)
    if span is None:
        return []
    path, first, last = span
    lines = src.files[path]
    out = []
    for i in range(first, last):
        m = re.match(case_re, lines[i - 1])
        if not m:
            continue
        for j in range(i + 1, last + 1):  # the case block: up to the next case or default
            s = lines[j - 1].strip()
            if s.startswith("case ") or s.startswith("default:"):
                break
            t = re.search(then_re, lines[j - 1])
            if t:
                n = "2147483647" if m.group(1) == "Int32.max" else m.group(1)
                out.append((n, t.group(1), path, i))
                break
    return out


def option_bits(src, struct):
    decl = src.find_decl(struct)
    if decl is None:
        return []
    p, line = decl
    lines = src.files[p]
    _f, last = body_span(lines, line)
    out = []
    for i in range(line, last + 1):
        m = re.search(r'static let (\w+) = ' + struct + r'\(rawValue: 1 << (\d+)\)', lines[i - 1])
        if m:
            out.append((m.group(2), kebab(m.group(1)), p, i))
    return out


def poll_publicity(src):
    """{case name: (raw value, file, line)} of TelegramMediaPollPublicity (implicit raw values from 0, in case order)
    and the case list "0 anonymous, 1 public"; None when the enum is not found."""
    decl = src.find_decl("TelegramMediaPollPublicity")
    if decl is None:
        return None
    p, line = decl
    lines = src.files[p]
    _f, last = body_span(lines, line)
    cases = []
    for i in range(line, last + 1):
        m = re.match(r'\s*case `?(\w+)`?\s*$', lines[i - 1])
        if m:
            cases.append((m.group(1), i))
    if not cases:
        return None
    return {name: (str(n), p, i) for n, (name, i) in enumerate(cases)}, ", ".join("%d %s" % (k, c) for k, (c, _i) in enumerate(cases))


# PostboxEncoder methods -> the P3 type names (ruling A3's write types).
ENCODE_TYPES = {"Int32": "int32", "Int64": "int64", "Bool": "bool", "Double": "double", "String": "string",
                "Bytes": "bytes", "Data": "bytes", "Nil": "nil", "Object": "object", "ObjectWithEncoder": "object",
                "ObjectArray": "objectarray", "Int32Array": "int32array", "Int64Array": "int64array",
                "StringArray": "stringarray", "DataArray": "bytesarray", "BytesArray": "bytesarray",
                "ObjectDictionary": "objectdict", "Codable": "bytes", "": "object"}
ENCODE_RE = re.compile(r'\bencoder\.encode([A-Za-z0-9]*)\(.*?forKey:\s*"([^"]+)"')


def encode_writes(src, cls):
    """[(key, type, line, depth)] of cls's encode(_ encoder: PostboxEncoder) body, with each line's brace depth at its
    start, and (path, depths, first, last) for the alternatives test; None when cls has no such body."""
    decl = src.find_decl(cls)
    if decl is None:
        return None
    path, line = decl
    lines = src.files[path]
    _f, last = body_span(lines, line)
    depth = 0
    for i in range(line, last + 1):
        text = re.sub(r'"(?:\\.|[^"\\])*"', '""', lines[i - 1]).split("//", 1)[0]
        if depth == 1 and re.search(r'\bfunc encode\(_ encoder: PostboxEncoder\)', text):
            first, end = body_span(lines, i)
            depths, d = {}, 0
            writes = []
            for j in range(first, end + 1):
                depths[j] = d
                for m in ENCODE_RE.finditer(lines[j - 1]):
                    writes.append((m.group(2), ENCODE_TYPES.get(m.group(1), "?" + m.group(1)), j, d))
                stripped = re.sub(r'"(?:\\.|[^"\\])*"', '""', lines[j - 1]).split("//", 1)[0]
                d += stripped.count("{") - stripped.count("}")
            return writes, path, depths, lines
        depth += text.count("{") - text.count("}")
    return None


def alternatives(lines, depths, a, b):
    """Whether the writes at lines a < b sit in two branches of one if/else or switch: some line after a, up to b's own
    line, opens an else or a case at a depth t no deeper than either write, and no line between is shallower than t
    (plan 4I6c Task 1: b's own line counts, for a one-line `else { <write> }` branch). A bare `else` (its if closed on
    an earlier line) counts only when the if it belongs to holds write a (plan 4I6c Task 2, ruling T1b M3). A `} else`
    line needs no such check (plan 4I6c Task 5, ruling T5c): it sits inside the brace its if opened, so a write before
    that if is shallower than the else line and the depth test already rejects the pair."""
    for j in range(a + 1, b + 1):
        s = lines[j - 1].strip()
        if not (s.startswith("} else") or s.startswith("else") or s.startswith("case ") or s.startswith("default:")):
            continue
        t = depths[j]
        if not (depths[a] >= t and depths[b] >= t and all(depths[k] >= t for k in range(a + 1, b))):
            continue
        if s.startswith("else") and not if_holds(lines, depths, a, j, t):
            continue
        return True
    return False


def if_holds(lines, depths, a, j, t):
    """Whether the if a bare `else` at line j (depth t) belongs to holds the write at line a: that if opens at the last
    line before j at depth t (a one-line if is that line itself), which must be line a or precede it and start with
    `if `. A `} else if` line starts deeper than t, so an else-if chain resolves to its first if."""
    k = j - 1
    while k > a and depths[k] > t:
        k -= 1
    if k > a:
        return False  # the if opens after write a
    while depths[k] > t and k - 1 in depths:
        k -= 1
    return depths[k] == t and lines[k - 1].strip().startswith("if ")


# Plan 4I6c Task 2 (ruling T1b M3): fictional encode bodies (not app source) and the dupkey rows double_writes must give
# for them. Accepted: two writes of one key in the branches of one if/else (each branch one line, several lines, or an
# else-if chain closed by a bare else); rejected: an unconditional write, then an if whose bare else writes the key
# again (the if does not hold the first). Plan 4I6c Task 5 (rulings T2b M1, T5c): the same for `} else` and
# `} else if` lines (the depth test rejects the pair), and an if whose condition runs over several lines, continued
# after a comma or an `&&`.
SELF_TEST_ENCODES = [
    ("one-line if, one-line else", [
        "if let v = self.v { encoder.encodeInt32(v, forKey: \"k\") }",
        "else { encoder.encodeNil(forKey: \"k\") }"], {}),
    ("multi-line if/else", [
        "if let v = self.v {",
        "    encoder.encodeInt32(v, forKey: \"k\")",
        "} else {",
        "    encoder.encodeNil(forKey: \"k\")",
        "}"], {}),
    ("multi-line if, bare else", [
        "if let v = self.v {",
        "    encoder.encodeInt32(v, forKey: \"k\")",
        "}",
        "else { encoder.encodeNil(forKey: \"k\") }"], {}),
    ("else-if chain, bare else", [
        "if let v = self.v {",
        "    encoder.encodeInt32(v, forKey: \"k\")",
        "} else if let w = self.w {",
        "    encoder.encodeInt64(w, forKey: \"x\")",
        "}",
        "else { encoder.encodeNil(forKey: \"k\") }"], {}),
    ("unconditional write, then if/else", [
        "encoder.encodeInt32(1, forKey: \"k\")",
        "if self.c {",
        "    encoder.encodeInt32(2, forKey: \"x\")",
        "}",
        "else { encoder.encodeNil(forKey: \"k\") }"], {"k": "int32,nil"}),
    ("unconditional write, then one-line if, bare else", [
        "encoder.encodeInt32(1, forKey: \"k\")",
        "if self.c { encoder.encodeInt32(2, forKey: \"x\") }",
        "else { encoder.encodeNil(forKey: \"k\") }"], {"k": "int32,nil"}),
    # plan 4I6c Task 5 (ruling T2b M1): a `} else` line's if must hold the first write too
    ("unconditional write, then if/else-if/else", [
        "encoder.encodeInt32(1, forKey: \"k\")",
        "if self.c {",
        "    encoder.encodeInt32(2, forKey: \"x\")",
        "} else if self.d {",
        "    encoder.encodeInt32(3, forKey: \"x\")",
        "} else {",
        "    encoder.encodeNil(forKey: \"k\")",
        "}"], {"k": "int32,nil"}),
    ("unconditional write, then if/else-if writing the key", [
        "encoder.encodeInt32(1, forKey: \"k\")",
        "if self.c {",
        "    encoder.encodeInt32(2, forKey: \"x\")",
        "} else if self.d {",
        "    encoder.encodeNil(forKey: \"k\")",
        "}"], {"k": "int32,nil"}),
    ("multi-line condition, if/else", [
        "if let v = self.v,",
        "   let w = self.w {",
        "    encoder.encodeInt32(v + w, forKey: \"k\")",
        "} else {",
        "    encoder.encodeNil(forKey: \"k\")",
        "}"], {}),
    ("multi-line condition continued after &&, if/else", [
        "if self.a &&",
        "   self.b {",
        "    encoder.encodeInt32(1, forKey: \"k\")",
        "} else {",
        "    encoder.encodeNil(forKey: \"k\")",
        "}"], {}),
    ("if/else-if/else, each branch writing the key", [
        "if let v = self.v {",
        "    encoder.encodeInt32(v, forKey: \"k\")",
        "} else if let w = self.w {",
        "    encoder.encodeInt64(w, forKey: \"k\")",
        "} else {",
        "    encoder.encodeNil(forKey: \"k\")",
        "}"], {}),
]


def self_test():
    """Runs double_writes over SELF_TEST_ENCODES; returns the failures (empty when every case gives its rows)."""
    bad = []
    for name, body, want in SELF_TEST_ENCODES:
        src = Source.__new__(Source)
        src.root, src.pin, src.cfiles = "", PIN, {}
        src.files = {"submodules/Postbox/Sources/SelfTest.swift": [
            "final class SelfTest: PostboxCoding {", "    func encode(_ encoder: PostboxEncoder) {"] +
            ["        " + b for b in body] + ["    }", "}"]}
        got = {k: v[0] for k, v in double_writes(src, "SelfTest", ["SelfTest"]).items()}
        if got != want:
            bad.append("%s: dupkey rows %s, want %s" % (name, got, want))
    return bad


def double_writes(src, cls, writers):
    """{key: (value, path, first line, lines)} of every key the writers' encode bodies (in order, one object) write in
    two or more sequential groups; a group joins the types of the branches of one if/else or switch with |."""
    groups = {}  # key -> [[types], ...], plus lines
    where = {}
    for w in writers:
        r = encode_writes(src, w)
        if r is None:
            continue
        writes, path, depths, lines = r
        last = {}
        for key, typ, j, d in writes:
            g = groups.setdefault(key, [])
            prev = last.get(key)
            if prev and prev[0] == w and alternatives(lines, depths, prev[1], j):
                if typ not in g[-1]:
                    g[-1].append(typ)
            else:
                g.append([typ])
            last[key] = (w, j, d)
            where.setdefault(key, []).append((path, j))
    out = {}
    for key, g in groups.items():
        if len(g) >= 2:
            ws = where[key]
            out[key] = (",".join("|".join(t) for t in g), ws[0][0], ws[0][1],
                        ", ".join("%s:%d" % (os.path.basename(p), j) for p, j in ws))
    return out


def dup_scan_classes():
    """{keys class: [writer classes]}: the class itself, then each scope reader of its keys (one object)."""
    out = {COMMUNITY: [COMMUNITY]}
    for c, _k, s, _d in ALL_KEYS:
        ws = out.setdefault(c, [c])
        if s is not None and s[0] not in ws:
            ws.append(s[0])
    return out


def stage_b_facts(src):
    """{(key, pin): (value, source, note)} of the Stage B facts this pin's sources decide."""
    pin = src.pin
    out = {}
    for t, cls, tid in TABLES_B:
        r = table_id(src, cls)
        if r:
            out[("table.id." + t, pin)] = (r[0], "%s:%d" % (r[1], r[2]), "%s.tableSpec(%s)" % (cls, r[0]))
        if t == "ft41":
            continue
        r = compaction(src, cls, tid)
        if r:
            out[("table.compact." + t, pin)] = (r[0], "%s:%d" % (r[1], r[2]), r[3])
        k = key_type(src, cls)
        if k:
            out[("table.keytype." + t, pin)] = (k[0], "%s:%d" % (k[1], k[2]), "%s.tableSpec keyType .%s" % (cls, k[0]))
    for t, base in SECURE_FILES:
        for n, (val, p, i, note) in enumerate(secure_sites(src, base), 1):
            out[("secure.%s.%d" % (t, n), pin)] = (val, "%s:%d" % (p, i), note)
    for key, (val, p, span, note) in t4_paths(src).items():  # plan 4I6c Task 1: at all six commits
        out[(key, pin)] = (val, "%s:%s" % (p, span), note)
    if pin != PIN:
        return out
    r = t4_key(src)
    if r:
        out[("layout.t4.key", pin)] = (r[0], "%s:%d" % (r[1], r[2]), "MessageHistoryIndexTable.key(_:), a 16-byte "
                                       "ValueBoxKey (big-endian setInt64/setInt32)")
    r = media_id_layout(src)
    if r:
        out[("layout.media_id", pin)] = (r[0], "%s:%d" % (r[1], r[2]), "MediaId.init(_ buffer:): two native memcpy "
                                         "reads, 12 bytes")
    r = message_index_order(src)
    if r:
        out[("order.message_index", pin)] = (r[0], "%s:%d" % (r[1], r[2]), "MessageIndex <: timestamp, then "
                                             "namespace, then id, then the packed peer id")
    for n, name, p, i in switch_labels(src, "MessageTextEntity", r'\s*case (\d+|Int32\.max):\s*$',
                                       r'self\.type = \.(\w+)'):
        out[("entity.type." + n, pin)] = (kebab(name), "%s:%d" % (p, i), "MessageTextEntity _rawValue %s, .%s" %
                                          (n, name))
    for n, name, p, i in switch_labels(src, "TelegramMediaPollKind", r'\s*case (\d+):\s*$', r'self = \.(\w+)\('):
        out[("poll.kind." + n, pin)] = (name.lower(), "%s:%d" % (p, i), "TelegramMediaPollKind _v %s, .%s" % (n, name))
    r = poll_publicity(src)
    if r:
        for name in ("public", "anonymous"):  # plan 4I6c ruling T6a: pb is mapped against both cases
            if name in r[0]:
                v, p, i = r[0][name]
                out[("poll." + name, pin)] = (v, "%s:%d" % (p, i), "TelegramMediaPollPublicity (implicit raw values "
                                              "from 0: %s); TelegramMediaPoll pb is its rawValue" % r[1])
    for bit, label, p, i in option_bits(src, "TelegramMediaImageFlags"):
        out[("image.flag." + bit, pin)] = (label, "%s:%d" % (p, i), "TelegramMediaImageFlags, TelegramMediaImage fl")
    for cls, writers in sorted(dup_scan_classes().items()):
        for key, (val, p, i, ws) in sorted(double_writes(src, cls, writers).items()):
            out[("dupkey.%s.%s" % (cls, key), pin)] = (val, "%s:%d" % (p, i), "written by %s at %s" %
                                                        ("+".join(writers), ws))
    return out


def computed_facts(src):
    """{(key, pin): (value, source, note)} of every fact this pin's sources decide."""
    pin = src.pin
    out = stage_b_facts(src)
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
              "call.reason.", "action.raw.", "namespace.peer.", "namespace.message.", "community.keys", "fileattr.",
              "table.id.", "table.keytype.", "layout.", "order.", "secure.", "read.", "lookup.", "dupkey.", "entity.",
              "poll.", "image.", "webpage.", "t4.", "cached_user.", "fts5.", "fts.", "am.")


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
    # plan 4I6b P3, ruling F22: an element class of a pinned site that no declare line registers is a site row, cited
    # at its first site at the pin (a registered element keeps its registry row)
    for cont, key, form in SITES:
        r = site(pin_src, cont, key, form)
        if r is None:
            raise SystemExit("site %s %s is not read at the pin" % (cont, key))
        elem = r[0]
        if elem == "undetermined":
            raise SystemExit("site %s %s: the element type is undetermined at the pin" % (cont, key))
        if elem not in names:
            names.add(elem)
            rows.append([elem, type_hash(elem), rendering(elem), "site", "-", "%s:%d@%s" % (r[1], r[2], PIN)])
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


def emit_sites(srcs):
    """sites.tsv (plan 4I6b P3): each site's element and line at the pin, and its line at each tag (`absent`, or
    `differs: ...` where the element type changed)."""
    pin_src = srcs[0]
    by_pin = {s.pin: s for s in srcs}
    out = [SITES_HEADER]
    for cont, key, form in SITES:
        r = site(pin_src, cont, key, form)
        if r is None or r[0] == "undetermined":
            raise SystemExit("site %s %s is not read at the pin (%r)" % (cont, key, r))
        elem = r[0]
        cells = []
        for tag in TAGS:
            s = by_pin.get(tag)
            if s is None:
                cells.append("absent")
                continue
            e2, cell = site_cell(s, cont, key, form)
            if e2 is not None and e2 != elem:
                cell = "differs: %s at %s (pin %s)" % (e2, cell, elem)
            cells.append(cell)
        out.append("\t".join([cont, key, elem, "%s:%d@%s" % (r[1], r[2], PIN)] + cells + [form]))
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
    sites = load_tsv(os.path.join(schemas, "sites.tsv"), SITES_HEADER)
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
        if status == "site":
            # plan 4I6b P3, ruling F1: an element class typed by its container's site, never a registry row
            why = []
            if name in declared:
                why.append("declared at %s:%d, so a registry row" % declared[name])
            if tags != "-":
                why.append("tags %s" % tags)
            if source.endswith("@" + pin):
                if type_hash(name) != h:
                    why.append("hash %s, recomputed %s" % (h, type_hash(name)))
                if rendering(name) != rend:
                    why.append("rendering %s" % rend)
                if not any(s[2] == name and s[3] == source for s in sites):
                    why.append("no sites.tsv row of element %s cites %s" % (name, source))
            if why:
                out.append("| hash | %s | MISMATCH: %s | %s |" % (name, "; ".join(why), source))
                bad += 1
            elif source.endswith("@" + pin):
                out.append("| hash | %s | verified | %s site %s |" % (name, h, source))
            continue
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
        scope = scope_of(cls, key)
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

    # sites (plan 4I6b P3, design §4.7): each row's site at this commit, and every keys.tsv key read here through
    # decodeObjectArrayWithDecoderForKey is a sites.tsv row
    rows_by_site = {(s[0], s[1]): s for s in sites}
    for s in sites:
        cont, key, elem, form = s[0], s[1], s[2], s[-1]
        if form not in SITE_FORMS:
            out.append("| site | %s %s | MISMATCH: form %r is none of %s |  |" % (cont, key, form, ", ".join(SITE_FORMS)))
            bad += 1
            continue
        got_e, got_cell = site_cell(src, cont, key, form)
        if col is None:
            want = s[3]
            ok = got_e == elem and got_cell + "@" + PIN == want
            cell = "%s at %s" % (got_e, got_cell)
        else:
            want = s[col]
            cell = got_cell
            if got_e is not None and got_e != elem:
                cell = "differs: %s at %s (pin %s)" % (got_e, got_cell, elem)
            ok = cell == want
        if ok:
            out.append("| site | %s %s | verified | %s %s |" % (cont, key, elem if got_e else "-", want))
        else:
            out.append("| site | %s %s | MISMATCH: row says %s, recomputed %s |  |" % (cont, key, want, cell))
            bad += 1
    for r in keys:
        cls, key = r[0], r[1]
        if read_method(src, cls, key, scope_of(cls, key)) != "ObjectArrayWithDecoderForKey":
            continue
        if (cls, key) in rows_by_site:
            out.append("| site-member | %s %s | verified | a sites.tsv row |" % (cls, key))
        else:
            out.append("| site-member | %s %s | MISMATCH: read through decodeObjectArrayWithDecoderForKey, no "
                       "sites.tsv row |  |" % (cls, key))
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
            path, span = hs.rsplit(":", 1)
            lo, _sep, hi = span.partition("-")
            texts = [src.line(path, n) for n in range(int(lo), int(hi or lo) + 1)]
            text = texts[0]
            why = None
            if (hv, hs) != (val, source):
                why = "row differs from the hand-read list"
            elif text is None or None in texts:
                why = "the cited line does not exist"
            elif key.startswith("sealed.") and SITE_CALLS[val] not in text:
                why = "the cited line holds no %s" % SITE_CALLS[val]
            elif key in HAND_WANT and not any(HAND_WANT[key] in t for t in texts):
                why = "the cited lines hold no %s" % HAND_WANT[key]
            if why:
                out.append("| fact | %s | MISMATCH: %s |  |" % (key, why))
                bad += 1
            else:
                out.append("| fact | %s | MANUAL, read by hand at %s | %s |" % (key, source, val.replace("|", "\\|")))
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


PREAMBLE = """# Telegram iOS Postbox facts cross-check (plans 4I6, 4I6b, 4I6c and 4I6d)

The type-hash table `typehashes.tsv`, the key table `keys.tsv`, the element sites `sites.tsv` and the pinned facts
`facts.tsv` of this directory, checked by `tools/fixtures/telegram_ios_facts.py` against the app source of the repository
TelegramMessenger/Telegram-iOS (GPL) at six commits: the pin `24638bc` and the tags `release-5.11`, `release-7.3.1`,
`release-9.4.1`, `release-11.5` and `release-12.6`, one `--check` run per commit. The sources were fetched on 2026-11-27
(plan 4I6) with a blobless `git` clone and again on 2026-11-28 (plan 4I6b Task 2) with a shallow blobless fetch of the
six commits, each with a generic user agent, and on 2026-12-06 (plan 4I6c Task 1) once more the same way, adding the
Stage C files (`CachedPeerDataTable`, `SeedConfiguration`, the cached user data, the account manager and account backup
files, `Account.swift`, the file defining the seed configuration and `submodules/sqlcipher/Sources/sqlite3.c`) at every
commit that holds them, and on 2026-12-07 (plan 4I6d Task 1) the pin alone the same way, with no file added (the
Stage D rows cite files already listed); each file was read with `git show <commit>:<path>` into scratch and is not
in the repository.
Every file the script read is pinned below by its path at that commit and its SHA-256. Sources are untrusted text: the
script reads them with regular expressions and never runs them. Facts only (class names, hashes, key strings, value
types, layouts, `file:line`): no code is copied.

Type hashes: MurmurHash3 x86-32 of the UTF-8 type name, seed 0xF7CA7FD2, written from the published algorithm. A nested
class (`Outer.Inner`) is hashed by its unqualified name `Inner`, which is what the interpolation `"\\(type)"` is assumed to
render (from memory, design Q6): those rows are `nested-unverified` and are never mapped. Sealed rows are named by
design §12, not inferred; a sealed class no pin declares (`SecretChatKeychain`, `SecretChatKey`,
`SecretFileEncryptionKey`) is cited at its declaration. A class only a tag declares is `historical`, cited at the
newest tag declaring it. Classes declared only under test directories are not rows.

Verdicts: `verified` = recomputed from the sources and equal; `MANUAL, read by hand at <file>:<line>` = a hand-read
fact (the units of rulings Q15 and Q16, the sealed encode sites of ruling B11, and the plan 4I6b rows of the first hand
read below) whose cited lines exist and, for a sealed site, hold the encoder call of its form, and for a plan 4I6b row,
hold its check text (a plan 4I6c or 4I6d row may cite `sqlite3.c`, whose lines the script reads only for that). Any other
verdict is a failed check, on which the script exits 1; each report ends with its count of failed checks, zero at every
commit. Row kinds: `file` (a fetched file), `member` (a class declared at that commit is a typehashes row naming it),
`hash` (a row cited at that commit: hash, rendering, status, line; a `site` row: hash,
rendering and the sites.tsv row citing it, and never a class declared at that commit), `key` (a keys.tsv row's cell for
that commit; plan 4I6c: its form, `array` for a decodeObjectArrayWithDecoderForKey site or `field` for a
decodeObjectForKey(<key>, decoder: { <T>(decoder: $0) }) site, decides which call is recomputed), `site-member` (a
keys.tsv key read at that commit through decodeObjectArrayWithDecoderForKey is a sites.tsv row), `fact` (a facts.tsv
row of that commit).

## First hand read (plan 4I6b Task 2)

Reader 1 of 2 (design §7.1, the 4I4b B11 precedent; the oracle task reads the same rows again): the rows a regular
expression cannot read, read by hand at the pin `24638bc` on 2026-11-28. Each is a `facts.tsv` row whose verdict below
is `MANUAL, read by hand at <file>:<lines>`; `--check` confirms its lines exist and hold the row's check text.

- `layout.t6.key` (`MessageMediaTable.swift:28-32`): 12 bytes, namespace then id, big-endian (ValueBoxKey setInt32 and
  setInt64). Agrees with design §4.2.
- `layout.t6.direct` (`MessageMediaTable.swift:152-164`; also written at :109-121 and :245-256, read at :42-47): entry
  type 0, an int32 length, a root object of that length, an int32 message reference count. The reader resolves the
  medium from the length and the object alone; the count is read past the object only when it changes (:77-87,
  :190-193). Agrees with design §4.2 and P9.
- `layout.t6.reference` (`MessageMediaTable.swift:133-147`, read at :48-58): entry type 1, then peer int64, namespace
  int32, id int32, timestamp int32: 21 bytes, the index of the one message that embeds the medium. Agrees with design
  §4.2.
- `layout.t14.entry.kind0` (`MessageHistoryReadStateTable.swift:50-71`, written :529-540): after the value's int32 count
  (:46-47), namespace int32, kind int8 0, then maxIncomingReadId, maxOutgoingReadId, maxKnownId, count and flags, int32
  each: 25 bytes; flags bit 0 is marked-unread. Agrees with design §4.3.
- `layout.t14.entry.kind1` (`MessageHistoryReadStateTable.swift:73-99`, written :541-571): namespace int32, kind int8 1,
  then the max incoming read index (timestamp int32, peer int64, namespace int32, id int32), the same for outgoing,
  count int32 and flags int32: 53 bytes (ruling A5). The reader takes every kind other than 0 as index-based (:56); the
  writer writes only 0 and 1. Agrees with design §4.3 as amended by A5.
- `layout.t4.value` (`MessageHistoryIndexTable.swift:20-27`, written :176-184): flags int8 (bit 0 entry type mask, 0 a
  message; bit 1 incoming), timestamp int32, any further bytes kept by a timestamp update (:29-35). For the generator
  only: no `t4` reader (ruling A1). Agrees with design §4.5.
- `lookup.typed` (`Coding.swift:945-1050`): a typed lookup matches the key and the value type (:976-979); a same-key
  field of another type is skipped and the scan goes on (:983-985). The scan starts at the decoder's current offset and
  wraps once to the start of the object (:954, :1001-1004), so which of two same-key copies a read meets first depends
  on the reads before it; no cursor model is built (ruling A3). `lookup.nil` (`Coding.swift:979-981`): a same-key field
  of type Nil ends the lookup as absent (:980-981), the re-pin of limitation item 11. Agrees with design §4.6.

Keys written twice (rulings A3, Q18): the script scans the `encode(_ encoder: PostboxEncoder)` body of every class of
`keys.tsv` (with the readers its keys name, as one object) and groups the writes of each key, joining the branches of
one if/else or switch with `|`; a key with two or more sequential groups is a `dupkey.<class>.<key>` row of
`facts.tsv`, and `--check` recomputes the list at the pin, so a missing row fails. At the pin the one such key is
`TelegramMediaImageRepresentation.th` (`bytes|nil,int32`); no Stage A key is written twice. The same scan at the tags
finds `th` at `release-11.5` and `release-12.6` and nothing at `release-5.11`, `release-7.3.1` and `release-9.4.1`.

Element sites (design §4.7, P3): `TelegramMediaWebpageAttribute`, the element of `TelegramMediaWebpage.attr`, is
registered by a declare line, so its `typehashes.tsv` row stays `declared` and no `site` row is added for it; every other
element is a `site` row. `PendingReactionsMessageAttribute.reac` holds `PendingReactionsMessageAttribute.PendingReaction`
(nested, `nested-unverified`). `TelegramMediaPollOption.et` and `TelegramMediaPollResults.v` are sites of mapped
containers too and are rows.

Key drift (ruling Q15), from the `keys.tsv` cells: of the 16 webpage rows 2 drift (`stry`, `attr`: absent at older tags);
of the 15 poll rows (`TelegramMediaPoll`, `TelegramMediaPollKind`, `TelegramMediaPollOption`,
`TelegramMediaPollResults`, `TelegramMediaPollOptionVoters`) 7 drift (`pb`, `kn`, `te`, `dd`, `_v`, `m`, `et`: absent at
older tags); together 9 of 31. No Stage B row differs in type at any tag; every drift is a key absent at older tags.

## Second hand read (plan 4I6b Task 5)

Reader 2 of 2 (design §7.1, ruling B3): the oracle task re-read the four hand-laid rows from the source at the pin
`24638bc` on 2026-11-28, independently of the first read and of the decoder task. The files were fetched one by one
from the repository host's raw-file service over TLS with a generic user agent into scratch (not in the repository);
each one's SHA-256 equals its `file` row in the pin section below (`MessageMediaTable.swift`, `ValueBoxKey.swift`,
`MessageHistoryReadStateTable.swift`, `PeerReadState.swift`, `Message.swift`, `MessageHistoryIndexTable.swift`,
`Coding.swift`). Facts only; no code is copied. Each row is compared with its `facts.tsv` value.

- The `t6` writer, `layout.t6.key`, `layout.t6.direct`, `layout.t6.reference` (`MessageMediaTable.swift`): the key is a
  12-byte ValueBoxKey, setInt32 at 0 (the namespace) and setInt64 at 4 (the id) (:28-32), and ValueBoxKey stores both
  big-endian (`ValueBoxKey.swift:55-71`). The entry type is the first byte (:41, the enum at :3-6: Direct 0,
  MessageReference 1). A Direct entry is written (:152-164, also :109-121) as the type byte, an Int32 length, the
  encodeRootObject bytes and an Int32 reference count, native order; the reader (:42-47) takes the length and decodes a
  root object of that length from the next byte, without the count. A MessageReference entry is written (:133-147) as
  the type byte, peer Int64, namespace Int32, id Int32, timestamp Int32 (21 bytes) and read in that order (:48-58).
  Verdict `agrees`.
- The `t14` writer, `layout.t14.entry.kind0`, `layout.t14.entry.kind1` (`MessageHistoryReadStateTable.swift`): the
  table is `.int64`-keyed by the packed peer (:20, :30-33). The value is an Int32 count (:46-47), then per entry a
  namespace Int32 (:50-51) and a kind Int8 (:54-55). Kind 0 (:56-71): maxIncomingReadId, maxOutgoingReadId, maxKnownId,
  count and flags, Int32 each, flags bit 0 marked-unread (:69): 25 bytes. Any other kind is read as index-based
  (:72-101): the incoming index (timestamp Int32, peer Int64, namespace Int32, id Int32), the outgoing index likewise,
  count Int32 and flags Int32 (bit 0, :99): 53 bytes. The writer (beforeCommit, :515-576) writes kind 0 (:529-540) and
  kind 1 (:541-571) only, in the same order; a namespace read twice replaces the earlier state (:103). The read
  predicate (`PeerReadState.swift:70-85`, `:146-163`) and the index order (`Message.swift:236-250`) agree with
  `read.predicate.id`, `read.predicate.index`, `read.no_state` and `order.message_index`. Verdict `agrees`.
- The `t4` value, `layout.t4.value` (`MessageHistoryIndexTable.swift`): flags Int8 then timestamp Int32, native
  (readHistoryIndexEntry, :20-27); the flag masks are entry type 1 with message 0, and incoming 1 << 1 (:16-18); the
  writer (:176-184) writes the flags then the timestamp, 5 bytes; a timestamp update keeps every byte past the fifth
  (:29-36). Verdict `agrees`.
- The typed lookup, `lookup.typed` (`Coding.swift:945-1050`): positionOnKey compares the key length and bytes; a field
  of the requested type ends the scan found (:977-979); one of type Nil ends it absent (:980-981, `lookup.nil`); one of
  another type is skipped and the scan goes on (:983-985); a scan that started past offset 0 and found nothing restarts
  at 0 up to where it began (:1001-1004). positionOnStringKey (:1009-1052) follows the same rule. Verdict `agrees`.

## First hand read (plan 4I6c Task 1)

Reader 1 of 2 for Stage C (design §4, §7.1; the oracle task reads the hand-laid rows again): read at the pin `24638bc`
on 2026-12-06. Each hand-read row's verdict below is `MANUAL, read by hand at <file>:<lines>`; `--check` confirms its
lines exist and hold the row's check text.

- `layout.t4.value` (`MessageHistoryIndexTable.swift:20-27`): now a reader fact (plan 4I6b pinned it for the generator
  only). readHistoryIndexEntry reads the flags byte (:21-22), then a native Int32 timestamp (:23-24), and takes the id
  from the key (:25); the writer (:176-184) writes the flags then the timestamp, 5 bytes; a timestamp update keeps every
  byte past the fifth (:29-35). Agrees with design §4.1.
- `layout.t4.flags` (`MessageHistoryIndexTable.swift:16-18`): bit 0 is the entry type mask with 0 a message, bit 1
  incoming; the writer sets bit 1 for an incoming message (:177-180); the reader keeps no flag. Agrees with design §4.1.
- `lookup.closure` (`Coding.swift:1282-1298`): decodeObjectForKey(_:decoder:) positions on the key with type Object,
  reads the stored type hash and the length, and returns the caller's closure applied to the inner decoder; the hash is
  never compared, so `TelegramMediaPoll.kn` and `.rs` are typed by their sites. Agrees with design §4.5.
- The `t4` write paths, recomputed at all six commits by the script from `MessageHistoryIndexTable.swift` (the same
  lines at every commit): a re-insert with another timestamp removes and inserts the same key (`t4.rekey.reinsert`
  `same-key`, :99-104), a timestamp update removes and sets the same key (`t4.rekey.timestamp` `same-key`, :163-171),
  and an index change removes the old key and adds the message under its own, possibly new, id
  (`t4.supersession` `id-change-unjoinable`, :136-161). Agrees with design §4.1.
- `t18` (`CachedPeerDataTable.swift`, created as `tableSpec(18)` in `Postbox.swift`): an int64-keyed rowid table at all
  six commits; the file has no remove call at any of them, so there is no `secure.t18` row (the script scans the file for
  remove calls at every commit, so a remove site that appears fails `--check`). Agrees with design §4.6.
- Poll units: `unit.poll_deadline_timeout` is `seconds` (the poll bubble adds `dt` to the message timestamp and its
  timer subtracts the seconds clock from the sum); `unit.poll_option_date` is `unestablished` (no consumer of an option's
  `d` in the files read). `cached_user.photo_key` is `phv` (generator only).
- Q18, `fts.namespaces` (`SyncCore_StandaloneAccountTransaction.swift:51`): the seed configuration's
  peerNamespacesRequiringMessageTextIndex is `[Namespaces.Peer.SecretChat]` at the pin: only secret-chat messages are
  text-indexed. It agrees with the from-memory statement of design §4.7, now pinned.
- The facts for 4I6d (`ddl.fts5.*`, `fts5.version`, `fts.collectionid`, `fts.itemid`, `fts.tags`, `secure.fts.remove`,
  `am.*`) are hand-read at the pin; nothing in plan 4I6c reads them.

Element sites (design §4.5, P5): `sites.tsv` gains the form column. `TelegramMediaPoll.kn` (`TelegramMediaPollKind`)
and `TelegramMediaPoll.rs` (`TelegramMediaPollResults`) are `field` rows, absent at `release-5.11` for `kn`; both
elements are `site` rows of `typehashes.tsv`. `TelegramMediaPollResults.solent` (`MessageTextEntity`) is an `array`
row, absent at `release-5.11`. `TelegramMediaMap.adr` and `PendingReactionsMessageAttribute.PendingReaction.val` are
the same field form and are not rows (not read).

Keys written twice: the scan now covers `CachedUserData`, and a write whose `else { ... }` branch opens its own line is
read as one alternative of the write before it; `walletCard` and `shareTheme` are written that way and are not
`dupkey` rows. At the pin the one such key is still `TelegramMediaImageRepresentation.th`.

Key drift (plan 4I6c): of the 20 Stage C `keys.tsv` rows, 15 are absent at one or more older tags (`TelegramMediaPoll`
`dt`, `oa`, `cr`, `am`; `TelegramMediaPollOption` `md`, `d`, `ab`; `TelegramMediaPollResults` `rv`, `sol`, `solent`,
`solmd`, `uns`, `cvs`, which only the pin reads; `TelegramMediaPollOptionVoters` `cr`, `orv`). None differs in type at
any tag.

## Second hand read (plan 4I6c Task 6)

Reader 2 of 2 for Stage C (design §7.4, the ruling B3 precedent): the oracle task re-read the three hand-laid rows at
the pin `24638bc` on 2026-12-06, independently of the first read and of the decoder task. The two files were fetched
one by one from the repository host's raw-file service over TLS with a generic user agent into scratch (not in the
repository) and deleted after the read; each one's SHA-256 equals its `file` row in the pin section below
(`MessageHistoryIndexTable.swift` `8b467f6ad4ffcd8fb1ed323676f7d07ca89c2b625991c9cfd7bed34dfa21c677`, `Coding.swift`
`33a43a51e3cea199af4fead0a64d85e711490360683e90313e8c7eb2bac41131`). Facts only; no code is copied. Each row is
compared with its `facts.tsv` value and with what the oracle's independent `t4` reader does.

- `layout.t4.value` (`MessageHistoryIndexTable.swift`): readHistoryIndexEntry (:20-27) reads the flags as one byte
  (:21-22), then a timestamp Int32 in native (little-endian) order (:23-24), and takes the id from the key (:25); the
  flags it reads are not used. The writer, justInsertMessage (:173-191), writes the flags byte then the timestamp
  (:182-183), 5 bytes, and sets the row under the message's key (:184). A timestamp update,
  modifyHistoryIndexEntryTimestamp (:29-35), rewrites the timestamp and keeps every byte past the fifth (:34). The key
  (:59-65) is a 16-byte ValueBoxKey: the peer Int64 at 0, the namespace Int32 at 8, the id Int32 at 12, big-endian
  (`ValueBoxKey` order). A removal, justRemove (:193-200), deletes the key with secure false. Verdict `agrees`.
- `layout.t4.flags` (`MessageHistoryIndexTable.swift:16-18`): the entry type mask is bit 0 with 0 a message entry, the
  incoming mask bit 1; justInsertMessage starts from the message entry type and adds bit 1 for an incoming message
  (:177-180); no reader keeps a flag. Verdict `agrees`.
- `lookup.closure` (`Coding.swift:1282-1298`): decodeObjectForKey(_:decoder:) positions on the key with the type
  Object (:1283), reads the stored type hash (:1284-1286) and never compares it, reads the length (:1288-1289), builds
  the inner decoder over those bytes (:1291) and returns the caller's closure applied to it (:1294); a key not found
  gives nil (:1295-1297). decodeOptionalObjectArrayWithDecoderForKey (:1452) types its elements by the caller in the
  same way (the `array` site form). So `TelegramMediaPoll.kn` and `.rs` are typed by their `field` sites, as the oracle
  reads them. Verdict `agrees`.

## First hand read (plan 4I6d Task 1)

Reader 1 of 2 for Stage D (design §4.1-§4.3, §7.1, §14; rulings Q8, Q14, BC4; the oracle task reads the format a
second time): read at the pin `24638bc` on 2026-12-07 from `submodules/sqlcipher/Sources/sqlite3.c` (SQLite 3.53.4, the
public-domain amalgamation the app vendors) and the Postbox sources `SqliteValueBox.swift`, `MessageHistoryTable.swift`,
`MessageHistoryTextIndexTable.swift` and `ValueBox.swift`, each fetched with a shallow blobless fetch of the pin with a
generic user agent; each file's SHA-256 equals its `file` row in the pin section below (`sqlite3.c`
`8640c653acadf665cce6331646f60b5b74a4690746f2c4a2d8f688a0570a0c0c`). Facts only (layouts, constants, `file:line`); no
code is copied. Every Stage D row (`fts5.*`, `fts.tokenizer`, `fts.write.*`, `fts.remove.paths`, `fts.config_commands`,
`ddl.fts.stored`, `ddl.fts5.*.stored`) is `MANUAL, read by hand at <file>:<lines>` below, one line range per row; a
second line or a search scope is in the row's note. `--check` confirms each range exists and holds the row's check
text.

- The format comment (`sqlite3.c:257000-257234`): it announces six record kinds of `%_data` in sections numbered 1,
  2, 3, 5 and 6 (it skips a 4; doclist-index leaves and nodes share section 5): the structure record
  (:257010-257039), the averages record (:257041-257046), segment leaves with the term/doclist, poslist, collist and
  page formats (:257048-257125), doclist indexes (:257127-257154) and tombstone hash pages, only in
  `contentless_delete=1` tables (:257156-257187). Rowids: averages 1 and structure 10 (:257193-257194);
  a leaf `fts5_dri(segid, dlidx, height, pgno)` with 16, 1, 5 and 31 bits (:257207-257221); a tombstone page at
  segid+65536 (:257221). Blobs are read padded with 8 zero bytes (:257228-257234). Agrees with design §4.1; the
  V2 marker `FF 00 00 01` (:256997) is written only for `contentless_delete=1` (:256982-256993), which `ft41` is not.
- The merge loop (`fts5IndexMergeLevel`, `sqlite3.c:261698-261810`): with a merge in progress it appends to the last
  segment of the next level (:261723-261731), else it allocates a new segment there (:261733-261753); `bOldest` is set
  when that output is the only segment of the last level (:261764). It iterates one level through `fts5MultiIterNew`
  (:261767); per term and rowid only the first, newest iterator's entry is written; an entry with no positions is
  dropped when `bOldest` or when it has no delete flag (:261785-261786), else its size field and poslist are copied
  (:261807-261809). Agrees with design §4.2 (`fts5.annihilation`).
- Segment order (`fts5MultiIterNew`, `sqlite3.c:260872`): the iterators are set up newest first, the pending hash, then
  level 0 to the last level, each level from its last-listed segment down to its first (:260912-260937); for an equal
  term and rowid `fts5MultiIterDoCompare` returns the later, older iterator as the duplicate (:259981-260021). So level 0
  is the newest and within a level the last listed is the newest (`fts5.newest_wins`, `fts5.segment.age`).
- An input segment whose keys an incremental merge has all moved is left listed with `pgnoFirst` and `pgnoLast` 0
  (`fts5TrimSegments`, :261628-261633), so a structure may hold an empty segment mid-merge (`fts5.segment.empty`).
- A poslist that does not fit the current leaf is cut at a varint boundary (`fts5PoslistPrefix`, :262019-262031,
  called at :262687 in `fts5FlushOneHash`) and continues on the next leaf; a merge does the same
  (`fts5WriteAppendPoslistData`, :261511-261539) (`fts5.poslist.split`).
- Design §14 D1 (ruling Q14): the comment at :248460-248462 words version 5 as the option having been set, but the
  code writes `('version', 5)` only in `fts5FlushSecureDelete` (:262490-262503), at the first removal flushed while the
  `secure-delete` option is set. The `fts5.version` note is corrected; its value 4 is unchanged.
- Stored forms (ruling BC4): `sqlite3VtabFinishParse` stores `CREATE VIRTUAL TABLE` then the statement text from the
  table name on (:168402), so the written `IF NOT EXISTS` of `ddl.fts` is not stored; `sqlite3Fts5CreateTable` writes
  `CREATE TABLE <schema>.'<name>_<post>'(<defn>)` (:270720), stored from the quoted name on. The probe below confirms
  each (`ddl.fts.stored`, `ddl.fts5.content.stored`, `ddl.fts5.config.stored`, `ddl.fts5.data.stored`).
- The app's use (Postbox): the insert `SqliteValueBox.swift:1561` and the remove `:1602` (`fts.write.*`); `justRemove`
  removes the index row (`MessageHistoryTable.swift:1452-1453`) and `justUpdate` removes and re-adds it
  (:1836-1848) (`fts.remove.paths`). `fts.config_commands` `none`: `git grep` over the whole of
  `submodules/Postbox/Sources` at the pin (224 `.swift` files) finds no `secure-delete`, `automerge`, `crisismerge`,
  `usermerge`, `deletemerge`, `optimize` FTS5 command, and the only statements naming `ft<id>` are the create
  (:918), the insert (:1561), the remove (:1602) and the three searches (:1626, :1653, :1682); the TelegramCore tree
  was not searched (it reaches the index through the `ValueBox` protocol, `ValueBox.swift:90-93`).

Probes (design §4.4, re-run on 2026-12-07 with `py -3 -I`, Python 3.15.2, `sqlite3` 3.53.4, `fts5_source_id()` equal to
the pin's `fts5.source_id`; stores in scratch only, WAL mode, the app's `ft41` statements):
- P1: a new `ft41` has `ft41_config` = `('version', 4)`.
- P2: two rows inserted (one per transaction), one removed with `PRAGMA secure_delete=1`: segment 1 (`ft41_data` rowid
  `1<<37|1`) still holds the removed row's terms with positions; the `ft41_content` row is gone; `ft41_data` holds
  rowids 1, 10 and three segment leaves (the third the delete markers).
- P3: `INSERT INTO ft41(ft41, rank) VALUES('secure-delete', 1)` adds the row and `version` stays 4; after one insert and
  one removal `version` is 5 (D1).
- P4: five inserts, one removal, then N inserts, one row per transaction: the removed row's unique word is in some
  `ft41_data` blob for N = 0, 5, 9 and in none for N = 10, 11, 20, 60, 200.
- P5: the same with `PRAGMA secure_delete=1` throughout: still present at N = 0.
- P6: removing the row of the largest rowid and inserting another reuses that rowid in `ft41_content`.
- Stored SQL: `sqlite_master` holds `CREATE VIRTUAL TABLE ft41 USING fts5(collectionId, itemId, contents, tags)` and
  `CREATE TABLE 'ft41_<post>'(...)` for `config`, `content`, `data`, `docsize` and `idx`, as the `.stored` rows give.
- Go (`TestFTS5StoreReachesTheTypedPass`, `internal/parsers/iostelegram`, `modernc.org/sqlite` v1.60.1, the same
  `fts5_source_id`): the typed recovery pass hands a mapping claiming `ft41_content` the content row removed in WAL
  frames as a `sqlitedb.Row` labelled `absent-from-live`; `sqlitedb.Context.Get` reads every `ft41_data` row byte-equal
  to the engine's block, overflowing leaves included (page size 2048); `Context.Match` on `t4.key` fails with
  `ErrWithoutRowid`; `Table.GetByKey` on `t4` finds a live key and misses an absent one; a scan of `ft41_config` gives
  `('version', 4)`; the census gives `ft41` the SQL of `ddl.fts.stored` at id 41.
- Probe (g) (preflight F2), by reading the host code: a mapping cannot hold a per-job `sqlitedb` view released at the
  end of the job without a host change. `Mappings()` is called once per typed job (`internal/artparse/recover.go:173`),
  so a closure could open a view on its first row, but nothing tells it the job ended: `parse.TableMapping` has only
  `Map` (`internal/parse/rowmapper.go:96-100`), `recrun.Run` releases only its own context and view
  (`internal/decode/sqlitedb/recrun/run.go:137`, `:194`), and `runTyped` returns after the run
  (`internal/artparse/recover.go:168-176`). The runner's `sqlitedb.Context` exposes no table or view
  (`internal/decode/sqlitedb/context.go`: `Input`, `Note`, `Column`, `Err`, `Get`, `Match`, `Joins`, `Close`,
  `UndecidedHits`). Answer: no.

## Second hand read (plan 4I6d Task 4)

Reader 2 of 2 for Stage D (design §7.3, ruling Q8, the ruling B3 precedent): the oracle task re-read the FTS5 format
at the pin `24638bc` on 2026-12-07, independently of the first read and before any Go reader of it existed.
`submodules/sqlcipher/Sources/sqlite3.c` was fetched again with a shallow blobless fetch of the pin with a generic user
agent into scratch (not in the repository) and deleted after the read; its SHA-256 equals its `file` row in the pin
section below (`8640c653acadf665cce6331646f60b5b74a4690746f2c4a2d8f688a0570a0c0c`). Facts only (layouts, constants,
`file:line`); no code is copied. `tools/fixtures/fts5_oracle.py` is written from this read and the plan, and each item
is compared with its `facts.tsv` rows.

- The format comment (`sqlite3.c:257000-257187`): the structure record is a 4-byte cookie, then (V2 only, the marker
  `FF 00 00 01` of :256997) the varints nLevel, nSegment and the write counter, then per level nMerge, nSeg and per
  segment, oldest to newest, segid, first and last leaf page (:257010-257039); a leaf starts with two big-endian u16,
  the offset of a first rowid that comes before the first term (else 0) and the footer offset, and its footer is one
  delta-coded varint per term start (:257093-257110); a term is its size and bytes when it is the first of a page,
  else the shared-prefix length, the new-byte count and the bytes (:257050-257064); a doclist is a literal first
  rowid, its poslist, then (rowid delta > 0, poslist) (:257066-257073); a poslist is its size times 2 plus the delete
  flag, the column-0 collist, then (`0x01`, column, collist), and a collist is offset + 2 then delta + 2
  (:257075-257091); a doclist that leaves a page goes on at the next page's literal first rowid, and every page's
  first term is stored whole (:257112-257125). Rowids: averages 1 and structure 10 (:257193-257194); leaves
  `fts5_dri(segid, 0, 0, pgno)` with segid 16 bits and pgno 31 bits (:257207-257219). Verdict `agrees` with
  `fts5.rowid.*`, `fts5.structure.*`, `fts5.leaf.*`, `fts5.term.layout`, `fts5.doclist.*` and `fts5.poslist.*`.
- The structure decoder (`fts5StructureDecode`, :258042-258140): the cookie (:258059), the V2 marker (:258063); more
  than 2000 levels or segments (:258072-258075), nSeg below nMerge (:258096), a last page before the first (:258123),
  an empty level below a merging one (:258128), a merge in the last level (:258129) and level totals that do not sum
  to nSegment (:258132) are corrupt. It does not refuse segment id 0, a segment listed twice or a first page 0 with a
  last page above it; the oracle refuses those too (a segment read twice would make its own entries superseded).
  Agrees with `fts5.structure.max_segment` and design §6.7.
- The writers: the first term on a page is written whole (`fts5WriteAppendTerm`, :261428); the first rowid of a page
  sets the header offset and is written literally (`fts5WriteAppendRowid`, :261492-261497), after a full page is
  flushed (:261484-261486), so in a merge a term may end its page and its doclist start at the next page's first
  rowid; a flush copies the poslist size with its poslist and cuts a poslist that does not fit at a varint boundary
  (:262663, `fts5PoslistPrefix` :262687), and a merge copies whole varints up to the page size
  (`fts5WriteAppendPoslistData`, :261527), so the rowid and the poslist size of an entry are on one page and only the
  poslist body continues on the next. Agrees with `fts5.poslist.split` and `fts5.doclist.continuation`.
- The poslist reader (`sqlite3Fts5PoslistNext64`, :251673-251705): a value of 1 starts a column (column, then its first
  offset + 2) (:251689), a value below 2 there is corrupt (:251698), offsets are 31 bits. Agrees with
  `fts5.poslist.layout`.
- Segment order (`fts5MultiIterNew`, :260872-260937): with all levels it sets up the pending hash first (:260919),
  then level 0 to the last level (:260921), each level from its last-listed segment down (:260922); a merge reads the
  first nMerge segments of one level the same way (:260934). For an equal term and rowid `fts5MultiIterDoCompare`
  (:259988) returns the later, older iterator as the duplicate (:260020-260021). Level 0 is the newest and the last
  listed segment of a level its newest. Agrees with `fts5.newest_wins` and `fts5.segment.age`.
- The merge loop (`fts5IndexMergeLevel`, :261698-261840): `bOldest` holds when the output is the only segment of the
  last level (:261764); an incremental merge stops only at a new term once enough leaves are written (:261778); an
  entry without positions is dropped when `bOldest` or when it has no delete flag (:261786), else its rowid and size
  are written (:261796, :261807); a finished merge removes its inputs (:261826) and clears nMerge (:261836). Agrees with
  `fts5.annihilation`.
- An unfinished merge leaves an exhausted input listed with pages 0 and 0 (`fts5TrimSegments`, :261632), else rewrites
  the input's first remaining leaf with its term whole at offset 4 (:261636-261675); a segment iterator reads nothing
  for first page 0 (`fts5SegIterInit`, :258944) and skips leading 4-byte leaves (:258961). Agrees with
  `fts5.segment.empty`.
- Ruling T1b M1: the `version` row is stored as `FTS5_CURRENT_VERSION` at :270810, not at :270809 (the guard line
  before the call). `ddl.fts5.config` now cites :270805-270810 and the `fts5.version` note :270810.

The oracle's self-test builds stores by plain statements on this host's engine (`fts5_source_id()` equal to
`fts5.source_id`) and checks its current entries against the rows' own tokens: residue present before an annihilating
merge and absent after it, an edit, a poslist split over termless leaves, a doclist index, a merge stopped part-way
that leaves an empty segment listed, and a superseded group of delete markers only.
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
    ("namespace.peer.%d" % n, "namespacePeer%d" % n, "string") for n in (0, 1, 2, 3, 7)) + (
    # plan 4I6b Task 7 (ruling F2): the entity and reaction facts (design 4.8, 6.6, 6.7)
    ("unit.entity_date", "unitEntityDate", "string"),
    ("unit.reaction_time", "unitReactionTime", "string"),
    ("entity.offset_unit", "entityOffsetUnit", "string"),
) + tuple(("entity.type.%d" % n, "entityType%d" % n, "string") for n in tuple(range(1, 21)) + (2147483647,)) + (
    # plan 4I6b Task 8 (ruling F2): the map live period unit and the image flag labels (design 4.9, 6.5)
    ("unit.map_live_period", "unitMapLivePeriod", "string"),
) + tuple(("image.flag.%d" % n, "imageFlag%d" % n, "string") for n in range(2)) + (
    # plan 4I6b Task 9 (ruling F2): the webpage units (Q16) and content forms (design 4.9, 6.5)
    ("unit.webpage_duration", "unitWebpageDuration", "string"),
    ("unit.webpage_pending_date", "unitWebpagePendingDate", "string"),
    ("webpage.content.0", "webpageContent0", "string"),
    ("webpage.content.1", "webpageContent1", "string"),
    # plan 4I6b Task 10 (ruling F8): t14's definition, checked before it is read by rowid
    ("table.compact.t14", "compactT14", "compact"),
    ("table.keytype.t14", "keyTypeT14", "string"),
    # plan 4I6c Task 8 (design 4.1, 6.3.2): t4's compaction (its store check) and a trace's supersession basis
    ("table.compact.t4", "compactT4", "compact"),
    ("t4.supersession", "t4Supersession", "string"),
    # plan 4I6d Task 10 (design 6.4.1, P15): the text index's definition as the engine stores it
    ("ddl.fts.stored", "ftsModule", "module"),
    # plan 4I6d Task 11 (design 6.4.1, 6.4.3): the index's two format versions and the peer namespace the app indexes
    ("fts5.version", "ftsVersion", "int"),
    ("fts5.version.securedelete", "ftsVersionSecureDelete", "int"),
    ("fts.namespaces", "ftsNamespaces", "string"),
    # plan 4I6c Task 11 (design 4.6, 6.7): t18 is a rowid table (the about lookup's pinned definition)
    ("table.compact.t18", "compactT18", "compact"),
    ("table.keytype.t18", "keyTypeT18", "string"),
    # plan 4I6c Task 10 (design 6.6, ruling T6a): the poll kind labels, the two publicity values and the poll units
    ("poll.kind.0", "pollKind0", "string"),
    ("poll.kind.1", "pollKind1", "string"),
    ("poll.public", "pollPublic", "int"),
    ("poll.anonymous", "pollAnonymous", "int"),
    ("unit.poll_deadline", "unitPollDeadline", "string"),
    ("unit.poll_deadline_timeout", "unitPollDeadlineTimeout", "string"),
    ("unit.poll_option_date", "unitPollOptionDate", "string"),
)


def go_string(v):
    """A Go interpreted string literal of v (the TSVs hold printable ASCII; anything else is refused)."""
    if any(c in v for c in '"\\') or not all(" " <= c <= "~" for c in v):
        raise SystemExit("%r is not plain printable ASCII" % v)
    return '"' + v + '"'


def go_typehashes(rows, sites):
    """The text of typehashes.go for the rows of a typehashes.tsv and of a sites.tsv."""
    out = [GO_HEADER, "", "package iostelegram", "",
           "// typeRows are the rows of tools/fixtures/schemas/telegram-ios/typehashes.tsv, one literal per registry row (status",
           "// other than site), in its order (plan 4I6-P4, plan 4I6b ruling F1). A function, not a package variable: a parser",
           "// holds no package-level mutable state.",
           "func typeRows() []typeRow {", "\treturn []typeRow{"]
    for r in rows:
        cls, h, rend, status, _tags, source = r
        if status == "site":
            continue  # plan 4I6b ruling F1: a site row never enters the registry table (newSiteTable, Task 7)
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
    out += go_sites(rows, sites)
    return "\n".join(out)


def go_sites(rows, sites):
    """The lines of newSiteTable (plan 4I6b P3, design 6.3, rulings Q4, F3, T2c; plan 4I6c Task 9): one literal per
    sites.tsv row of either form present at the pin, in its order, with the element's hash and rendering from its
    typehashes.tsv row (a site row, or the declared row of a registered element such as TelegramMediaWebpageAttribute),
    the site's own source and its form."""
    by_class = {}
    for cls, h, rend, _status, _tags, _source in rows:
        if not re.match(r"^0x[0-9a-f]{8}$", h):
            raise SystemExit("%s: hash %r" % (cls, h))
        if cls in by_class:
            raise SystemExit("typehashes.tsv names %s twice" % cls)
        by_class[cls] = (h, rend)
    out = ["// newSiteTable is the site table of tools/fixtures/schemas/telegram-ios/sites.tsv (plan 4I6b P3, design 6.3, ruling",
           "// T2c, plan 4I6c Task 9): one literal per row of either form present at the pin, in its order, keyed by its",
           "// container and key, with the element's hash and rendering from its typehashes.tsv row and the site's form. A",
           "// function, not a package variable: each caller builds its own.",
           "func newSiteTable() siteTable {", "\treturn buildSiteTable([]siteEntry{"]
    for row in sites:
        cont, key, elem, source, form = row[0], row[1], row[2], row[3], row[-1]
        if not source.endswith("@" + PIN):
            continue
        if elem not in by_class:
            raise SystemExit("site %s %s: element %s has no typehashes.tsv row" % (cont, key, elem))
        h, rend = by_class[elem]
        out.append("\t\t{Site: siteKey{Container: %s, Key: %s}, Row: siteRow{Element: %s, Hash: %s, Rendering: %s, Source: %s, Form: %s}}," % (
            go_string(cont), go_string(key), go_string(elem), h, go_string(rend), go_string(source), go_string(form)))
    out += ["\t})", "}", ""]
    return out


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
        elif kind == "module":  # a parser holds no SQL statement (archtest P6): the virtual table's module call only
            head, module = v.split(" USING ")
            if head != "CREATE VIRTUAL TABLE ft<id>":
                raise SystemExit("%s: %r" % (key, v))
            lit = go_string(module)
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
        lines = {"typehashes": emit_typehashes, "keys": emit_keys, "facts": emit_facts, "sites": emit_sites}[kind](srcs)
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
    if argv[0] == "--self-test" and len(argv) == 1:
        bad = self_test()
        for b in bad:
            sys.stderr.write("self-test: %s\n" % b)
        sys.stderr.write("self-test: %d of %d cases failed\n" % (len(bad), len(SELF_TEST_ENCODES)))
        return 1 if bad else 0
    if argv[0] == "--assemble":
        assemble(argv[1], argv[2:])
        return 0
    if argv[0] == "--go" and len(argv) == 3:
        out, schemas = argv[1], argv[2]
        th = load_tsv(os.path.join(schemas, "typehashes.tsv"), TYPEHASHES_HEADER)
        facts = load_tsv(os.path.join(schemas, "facts.tsv"), FACTS_HEADER)
        sites = load_tsv(os.path.join(schemas, "sites.tsv"), SITES_HEADER)
        write_go(out, go_typehashes(th, sites))
        write_go(os.path.join(os.path.dirname(out), "facts.go"), go_facts(facts))
        return 0
    raise SystemExit(__doc__)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
