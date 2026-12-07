package fts5

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Segment is one segment of the structure record: its id and its first and last leaf page.
type Segment struct{ ID, First, Last uint32 }

// Empty reports a segment listed with First == Last == 0: an input segment whose keys were all
// moved to an incremental merge's output (fts5TrimSegments, sqlite3.c:261628-261633). It reads
// nothing and its leaves are never looked up.
func (s Segment) Empty() bool { return s.First == 0 && s.Last == 0 }

// valid reports a segment ParseStructure can return: id 1..65535, pages below 2^31, empty or
// 1 <= First <= Last.
func (s Segment) valid() bool {
	return s.ID >= 1 && s.ID <= maxSegid && s.Last <= pgnoMask && (s.Empty() || s.First >= 1 && s.First <= s.Last)
}

// Level is one level of the structure: the number of its oldest segments an incremental merge
// is reading (Merge) and its segments as stored, oldest to newest (sqlite3.c:257030).
type Level struct {
	Merge    int
	Segments []Segment
}

// Structure is the structure record (rowid 10).
type Structure struct {
	Cookie       uint32
	WriteCounter uint64
	Levels       []Level
}

// v2Marker is FTS5_STRUCTURE_V2, the 4 bytes after the cookie of a V2 record
// (sqlite3.c:256997).
const v2Marker = "\xff\x00\x00\x01"

// ParseStructure decodes the structure record (sqlite3.c:257010-257039): a 4-byte big-endian
// configuration cookie, then varints nLevel, nSegment and the write counter, then per level
// nMerge, nSeg and nSeg times (segid, pgnoFirst, pgnoLast). It applies the engine's decode bounds
// (fts5StructureDecode, sqlite3.c:258042-258140) and those of the oracle: at most MaxLevels
// levels and MaxSegments segments (:258072-258075), nMerge <= nSeg (:258096), level totals that
// sum to nSegment and no merge in progress on the last level or above an empty level
// (:258127-258132), segment ids 1..65535 (:257207-257221) and each listed once, pgnoLast >=
// pgnoFirst, and pgnoFirst 0 only in the empty segment 0,0 that trim leaves (:261628-261633).
// A V2 marker is ErrStructureV2. Bytes after the last segment are not read, as by the engine.
// Every error is an *Error with Rowid RowidStructure and the offset where the failed item began.
func ParseStructure(b []byte) (st Structure, err error) {
	defer func() {
		if recover() != nil {
			st, err = Structure{}, fail(ErrInternal, RowidStructure, 0, "structure")
		}
	}()
	if len(b) > MaxBlob {
		return Structure{}, fail(ErrTooLarge, RowidStructure, 0, "structure")
	}
	if len(b) < 4 {
		return Structure{}, fail(ErrTruncated, RowidStructure, 0, "structure: the cookie")
	}
	st.Cookie = binary.BigEndian.Uint32(b)
	if len(b) >= 8 && string(b[4:8]) == v2Marker {
		return Structure{}, fail(ErrStructureV2, RowidStructure, 4, "structure")
	}
	r := reader{b: b, rowid: RowidStructure}
	i := 4
	nLevel, i, err := r.count(i, len(b), MaxLevels, "structure: the level count")
	if err != nil {
		return Structure{}, err
	}
	nSegment, i, err := r.count(i, len(b), MaxSegments, "structure: the segment count")
	if err != nil {
		return Structure{}, err
	}
	if st.WriteCounter, i, err = r.u64(i, len(b), "structure: the write counter"); err != nil {
		return Structure{}, err
	}
	var seen [maxSegid/64 + 1]uint64
	left := nSegment
	// each level takes at least 2 bytes and each segment 3: no slice is sized from a count alone
	st.Levels = make([]Level, 0, min(nLevel, (len(b)-i)/2))
	for lvl := range nLevel {
		at := i
		if i >= len(b) {
			return Structure{}, fail(ErrTruncated, RowidStructure, at, levelPath(lvl))
		}
		var merge, n int
		if merge, i, err = r.u32(i, len(b), ""); err != nil {
			return Structure{}, withPath(err, levelPath(lvl))
		}
		if n, i, err = r.u32(i, len(b), ""); err != nil {
			return Structure{}, withPath(err, levelPath(lvl))
		}
		if merge > n || n > left {
			return Structure{}, fail(ErrCount, RowidStructure, at, levelPath(lvl))
		}
		left -= n
		segs := make([]Segment, 0, min(n, (len(b)-i)/3))
		for k := range n {
			sat := i
			if i >= len(b) {
				return Structure{}, fail(ErrTruncated, RowidStructure, sat, segmentPath(lvl, k))
			}
			var id, first, last int
			if id, i, err = r.u32(i, len(b), ""); err != nil {
				return Structure{}, withPath(err, segmentPath(lvl, k))
			}
			if first, i, err = r.u32(i, len(b), ""); err != nil {
				return Structure{}, withPath(err, segmentPath(lvl, k))
			}
			if last, i, err = r.u32(i, len(b), ""); err != nil {
				return Structure{}, withPath(err, segmentPath(lvl, k))
			}
			switch {
			case id < 1 || id > maxSegid:
				return Structure{}, fail(ErrCount, RowidStructure, sat, segmentPath(lvl, k))
			case seen[id/64]&(1<<(id%64)) != 0:
				return Structure{}, fail(ErrOrder, RowidStructure, sat, segmentPath(lvl, k)+": listed twice")
			case last < first || first == 0 && last != 0:
				return Structure{}, fail(ErrOrder, RowidStructure, sat, segmentPath(lvl, k)+": page range")
			}
			seen[id/64] |= 1 << (id % 64)
			segs = append(segs, Segment{ID: uint32(id), First: uint32(first), Last: uint32(last)})
		}
		if lvl > 0 && st.Levels[lvl-1].Merge > 0 && n == 0 {
			return Structure{}, fail(ErrCount, RowidStructure, at, levelPath(lvl)+": empty below a merge in progress")
		}
		if lvl == nLevel-1 && merge > 0 {
			return Structure{}, fail(ErrCount, RowidStructure, at, levelPath(lvl)+": a merge in progress on the last level")
		}
		st.Levels = append(st.Levels, Level{Merge: merge, Segments: segs})
	}
	if left != 0 {
		return Structure{}, fail(ErrCount, RowidStructure, i, "structure: the level totals")
	}
	return st, nil
}

// levelPath and segmentPath name a level and a segment of the structure record in an error; they
// are built only on the failure path (Task 5 review M6).
func levelPath(lvl int) string { return fmt.Sprintf("structure: level %d", lvl) }

func segmentPath(lvl, k int) string { return fmt.Sprintf("structure: level %d segment %d", lvl, k) }

// withPath names the part being read in err, an *Error of reader.
func withPath(err error, path string) error {
	var fe *Error
	if errors.As(err, &fe) {
		fe.Path = path
	}
	return err
}
