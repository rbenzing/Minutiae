package fts5

// Kind is what a %_data rowid names (sqlite3.c:257000-257190, rowids :257193-257221).
type Kind uint8

// The kinds of %_data row.
const (
	// KindOther is any rowid none of the others names.
	KindOther Kind = iota
	// KindAverages is the averages record, rowid 1 (FTS5_AVERAGES_ROWID, sqlite3.c:257193).
	KindAverages
	// KindStructure is the structure record, rowid 10 (FTS5_STRUCTURE_ROWID, sqlite3.c:257194).
	KindStructure
	// KindLeaf is a segment leaf: segid 1..65535, no doclist-index flag, height 0, pgno from 1
	// (sqlite3.c:257201-257205).
	KindLeaf
	// KindDlidx is a doclist-index page: the flag bit 36 set (sqlite3.c:257220). It holds page
	// numbers and rowids only (:257127-257154) and is never decoded here.
	KindDlidx
	// KindTombstone is a tombstone hash page, segid+65536 (sqlite3.c:257221), written only by
	// contentless_delete tables (:257156-257158).
	KindTombstone
)

// The rowid layout segid<<37 | dlidx<<36 | height<<31 | pgno (fts5_dri, sqlite3.c:257207-257221).
const (
	// RowidAverages is the rowid of the averages record (sqlite3.c:257193).
	RowidAverages = 1
	// RowidStructure is the rowid of the structure record (sqlite3.c:257194).
	RowidStructure = 10

	segidShift    = 37
	dlidxShift    = 36
	heightShift   = 31
	heightMask    = 0x1f
	pgnoMask      = 1<<31 - 1
	maxSegid      = 65535
	tombstoneBase = 1 << 16
)

// LeafRowid is the %_data rowid of leaf pgno of segment segid (FTS5_SEGMENT_ROWID,
// sqlite3.c:257212-257219), for segid at most 65535 and pgno below 2^31 (what ParseStructure
// admits).
func LeafRowid(segid, pgno uint32) int64 {
	return int64(segid)<<segidShift | int64(pgno)
}

// ClassifyRowid names the kind of a %_data rowid and, for a leaf, a doclist-index page or a
// tombstone page, its segment id (for a tombstone page the segment it belongs to, without the
// 65536), height and page number; every other kind returns zeros.
func ClassifyRowid(id int64) (k Kind, segid, height, pgno uint32) {
	switch id {
	case RowidAverages:
		return KindAverages, 0, 0, 0
	case RowidStructure:
		return KindStructure, 0, 0, 0
	}
	if id <= 0 {
		return KindOther, 0, 0, 0
	}
	u := uint64(id)
	seg := u >> segidShift
	dl := u >> dlidxShift & 1
	h := uint32(u >> heightShift & heightMask)
	pg := uint32(u & pgnoMask)
	switch {
	case seg >= 1 && seg <= maxSegid && dl == 1:
		return KindDlidx, uint32(seg), h, pg
	case seg >= 1 && seg <= maxSegid && h == 0 && pg >= 1:
		return KindLeaf, uint32(seg), 0, pg
	case seg > tombstoneBase && seg <= tombstoneBase+maxSegid && dl == 0 && h == 0:
		return KindTombstone, uint32(seg - tombstoneBase), 0, pg
	}
	return KindOther, 0, 0, 0
}
