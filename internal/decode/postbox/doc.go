// Package postbox reads the PostboxEncoder values the iOS Telegram app stores in its Postbox
// database.
//
// It imports no Minutiae package, never writes anywhere and is never driven by a declared size:
// a length or count read from a value is checked against the bytes that remain (and against a
// package cap) before it is used, and Bytes are sub-slices of the input, never a copy, so
// nothing is ever allocated from a stored length. It holds the Postbox wire facts only; it
// knows no Telegram class (the parser owns the type-hash table).
//
// Wire facts (plan 4I6 design sections 4.5 and 4.6; the app source TelegramMessenger/Telegram-iOS
// at the pin 24638bc, short paths PB = submodules/Postbox/Sources, MM = the MurmurHash3 C
// source the app bundles):
//
//   - A value is a sequence of fields. A field is a key length (one byte, read by the app as an
//     Int8), the UTF-8 key, a value type (one byte) and the value (PB/Coding.swift:359-366). A key
//     length of 0x80 or more is negative to the app, which asserts on it (PB/Coding.swift:957):
//     ErrBadKeyLength. The key is not validated as UTF-8 here.
//   - The 14 value types, in order: 0 Int32, 1 Int64, 2 Bool, 3 Double, 4 String, 5 Object,
//     6 Int32Array, 7 Int64Array, 8 ObjectArray, 9 ObjectDictionary, 10 Bytes, 11 Nil,
//     12 StringArray, 13 BytesArray (PB/Coding.swift:264-279). Any other type byte traps the app
//     (PB/Coding.swift:967): ErrBadType.
//   - Numbers are the app's native little-endian. Int32 takes 4 bytes, Int64 and Double 8 (the
//     IEEE-754 bits), Bool 1 byte, written 0 or 1 (another byte is kept and stated with
//     FlagBoolNonBinary). String and Bytes are an int32 length and the bytes. Object is an int32
//     type hash, an int32 body length and the body, itself a sequence of fields. Int32Array and
//     Int64Array are an int32 count and 4n or 8n bytes; ObjectArray a count and n x (hash,
//     length, body); ObjectDictionary a count and n x (key hash, key length, key body, value
//     hash, value length, value body); StringArray and BytesArray a count and n x (int32 length,
//     bytes); Nil has no value (PB/Coding.swift:368-695).
//   - The root object of a stored value is the field "_" of type Object (PB/Coding.swift:420-421,
//     1217-1218); anything else is ErrRoot. Bytes after the root field are stated with
//     FlagTrailingBytes on the root.
//   - The app reads a field by key, scanning from its cursor and wrapping once
//     (PB/Coding.swift:945-1020), so field order carries no meaning and a duplicated key is read
//     order-dependently: Find reports duplicates (Agree when every copy is byte-equal, Conflict
//     otherwise), never one copy silently. The app refuses negative lengths and overruns
//     (PB/Coding.swift:759-937): ErrNegativeLength and ErrTruncated.
//   - The type hash of a class is MurmurHash3 x86-32 of its UTF-8 name with the seed -137723950
//     (0xF7CA7FD2), blocks read little-endian (PB/Coding.swift:26-30,32-39,436; MM:31-82,96-102).
//     TypeHash is written from the published algorithm.
//
// The app's typed read (PB/Coding.swift:945-1050, facts.tsv lookup.typed and lookup.nil) matches
// a key and its type, skips a same-key copy of another type and ends as absent on a same-key Nil
// copy. Object.FindTyped follows it (typed.go): another type's copy is ignored and stated with
// FlagMixedTypeKey, a Nil copy alone is NilFirst, and a Nil copy beside a typed copy is Conflict
// with FlagNilAndValue, since which one the app reads depends on its cursor (plan 4I6b ruling A3).
//
// Binary records (plan 4I6b design sections 4.2 and 4.3; facts.tsv at tools/fixtures/schemas/
// telegram-ios, pin 24638bc). They are not PostboxEncoder values and are read by fixed layouts:
//
//   - A t6 value (PB/MessageMediaTable.swift) is a type byte, then for a Direct entry (0) an int32
//     length, the medium's stored value of that length and an int32 reference count (:152-164,
//     read :42-47; the app reads the count only when it changes it, :77-87, :190-193), or for a
//     Reference entry (1) the index of the one message that embeds the medium: peer int64,
//     namespace, id and timestamp int32, 21 bytes with the type byte (:133-147, read :48-58).
//     ReadMediaEntry (media.go); another type byte is ErrKind.
//   - A t6 key is a MediaId as 12 bytes, namespace int32 then id int64, big-endian
//     (PB/MessageMediaTable.swift:28-32): MediaKey. A MediaId inside a value is the same two
//     fields little-endian (PB/Media.swift:21): ParseMediaID.
//   - A t14 value (PB/MessageHistoryReadStateTable.swift) is an int32 entry count (:46-47), then
//     per namespace an int32 namespace, a kind byte and, for kind 0, max incoming read id, max
//     outgoing read id, max known id, count and flags as int32 (25 bytes, :50-71) or, for kind 1,
//     the max incoming and max outgoing read indexes (timestamp int32, peer int64, namespace and
//     id int32 each), count and flags (53 bytes, :73-99, ruling A5). Flags bit 0 is marked-unread.
//     The app reads any kind other than 0 as index-based but writes only 0 and 1 (:56, :72, :529,
//     :542): ReadPeerReadStates (readstate.go) refuses another kind with ErrKind.
//   - A t7 key is MessageKey.Bytes: peer int64, namespace, timestamp and id int32, big-endian.
//   - A t4 key is an IndexKey: peer int64, namespace and id int32, big-endian, 16 bytes
//     (PB/MessageHistoryIndexTable.swift:16-27): ParseIndexKey; the key has no timestamp. A t4
//     value is a flags byte (bit 0 the entry type, bit 1 incoming) and the timestamp as a
//     little-endian int32, then any further bytes (:59-65): ReadIndexEntry reads the fixed 5
//     bytes and states the tail length; fewer is ErrTruncated. IndexKey.MessageKey joins the key
//     and the timestamp into the t7 key.
//
// ReadRoot checks a whole value once (value.go): every length and count against the bytes of
// the enclosing object, every type byte, the nesting against MaxDepth, the fields of an object
// against MaxFields, the elements of an array against MaxElements and the work against
// MaxSteps. The check materialises nothing and keeps no per-object memory. Fields are produced
// only on request: Object.Find rescans the object's field headers (each field takes at least two
// bytes, so the rescan is bounded by the checked object) and Field.Elem reads one array
// element; each returned Field charges FieldOverhead plus its path's length to the caller's
// Budget, which Value.Release frees. After a check error the view covers only the fields that lie
// wholly before the stop: a key not among them is Undecided, never Absent, and a key among them
// is UniquenessUndecided, never Unique, since a differing copy may lie past the stop. Elem's
// element skips count against MaxSteps for the Value, so out-of-order reads stay bounded.
//
// A sealed object (Opts.Sealed(hash) true) is checked only for its declared length; its body is
// never walked and the returned Object holds no reference to it. The seal applies to the root,
// to field objects, array elements, dictionary keys and dictionary values alike (design section
// 12, ruling B11).
//
// Bounds (limits.go) are package constants a caller cannot widen. Every bound is a typed error:
// an *Error wrapping one sentinel of errors.go, carrying the offset where the failed read began
// and the path of the object or field being read (_.a[3].k). A recovered panic is ErrInternal.
package postbox
