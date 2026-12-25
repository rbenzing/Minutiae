package iosphotos

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/cellx"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	maxText     = 4 << 10 // bytes of each text; a longer one is cut and says so
	maxDuration = 1e12    // seconds: beyond it the milliseconds are no exact number
	maxOffset   = 24 * 60 * 60
	noPosition  = -180 // both coordinates: how the library writes "no position"
)

func columns() []parse.ColumnSpec {
	var specs []parse.ColumnSpec
	add := func(affinity string, names ...string) {
		for _, n := range names {
			specs = append(specs, parse.ColumnSpec{Name: n, Affinity: affinity, Required: n == "Z_PK" || n == "ZDIRECTORY" || n == "ZFILENAME"})
		}
	}
	add("integer", "Z_PK")
	add("text", "ZDIRECTORY", "ZFILENAME")
	add("integer", "ZKIND", "ZKINDSUBTYPE")
	add("real", "ZDATECREATED", "ZADDEDDATE", "ZMODIFICATIONDATE", "ZTRASHEDDATE")
	add("integer", "ZTRASHEDSTATE", "ZHIDDEN", "ZFAVORITE", "ZWIDTH", "ZHEIGHT")
	add("real", "ZDURATION", "ZLATITUDE", "ZLONGITUDE")
	add("text", "ZUNIFORMTYPEIDENTIFIER", "ZUUID", "ZAVALANCHEUUID")
	add("integer", rawCodes()...)
	add("real", "ZLASTSHAREDDATE")
	add("integer", "ZADDITIONALATTRIBUTES")
	return specs
}

// rawCodes are numbers kept as stored: their published meanings are single, doubtful or in conflict.
func rawCodes() []string {
	return []string{"ZORIENTATION", "ZSAVEDASSETTYPE", "ZCLOUDLOCALSTATE", "ZVISIBILITYSTATE", "ZTRASHEDREASON"}
}

func attributeColumns() []string {
	return []string{
		"ZASSET", "ZORIGINALFILENAME", "ZORIGINALFILESIZE", "ZIMPORTEDBYBUNDLEIDENTIFIER", "ZCREATORBUNDLEID", "ZTIMEZONEOFFSET",
		"ZIMPORTEDBY", "ZINFERREDTIMEZONEOFFSET", "ZIMPORTEDBYDISPLAYNAME", "ZTIMEZONENAME", "ZEXIFTIMESTAMPSTRING", "ZTITLE",
	}
}

// subtype is the ZKINDSUBTYPE the sources agree on; "" for any other, 100 included, which stays a number in raw.
func subtype(v int64) string {
	return map[int64]string{1: "panorama", 2: "live_photo", 10: "screenshot", 101: "slow_motion", 102: "time_lapse", 103: "screen_recording"}[v]
}

func mapping(e *env, table string) parse.TableMapping {
	return parse.TableMapping{Table: table, Columns: columns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		if e != nil && table == tableGeneric && m.Column(tableAsset, "Z_PK") >= 0 {
			e.skipped++
			return nil, nil
		}
		return mapRow(e, m, table, row)
	}}
}

// reader reads the cells of one row and collects what the record says of them.
type reader struct {
	row          parse.Row
	cols         rowrun.Cols
	raw, unknown map[string]any
	truncated    *[]string
}

func (r *reader) int(col string) (int64, bool) {
	c := r.cols.At(col)
	v, k := rowrun.IntCell(r.row, c)
	rowrun.Flag(r.unknown, r.row, col, c, k)
	return v, k == rowrun.CellValue
}

func (r *reader) number(col string) (cellx.Number, rowrun.CellKind) {
	c := r.cols.At(col)
	n, k := cellx.NumberCell(r.row, c)
	rowrun.Flag(r.unknown, r.row, col, c, k)
	return n, k
}

// text is a stored text, cleaned and cut at maxText; raw states under key what was changed.
func (r *reader) text(key, col string) string {
	c := r.cols.At(col)
	b, k := rowrun.TextCell(r.row, c)
	rowrun.Flag(r.unknown, r.row, col, c, k)
	if k != rowrun.CellValue {
		return ""
	}
	t := common.CleanText(b, maxText)
	if len(t.Flags) > 0 {
		flags, _ := r.raw["text_flags"].([]any)
		flags = append(flags, key)
		slices.SortFunc(flags, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
		r.raw["text_flags"] = flags
	}
	if t.RawB64 != "" {
		r.raw[key+"_raw_b64"] = t.RawB64
	}
	if t.RawSHA256 != "" {
		r.raw[key+"_raw_sha256"], r.raw[key+"_raw_len"] = t.RawSHA256, int64(t.RawLen)
	}
	if t.Truncated {
		r.raw[key+"_total_bytes"] = int64(t.TotalBytes)
		*r.truncated = append(*r.truncated, key)
	}
	return t.Text
}

func (r *reader) rawText(key, col string) string {
	s := r.text(key, col)
	if s != "" {
		r.raw[key] = s
	}
	return s
}

func (r *reader) rawInt(col string) (int64, bool) {
	v, ok := r.int(col)
	if ok {
		r.raw[col] = v
	}
	return v, ok
}

// outside states a number that cannot be what its column says.
func (r *reader) outside(col, why string, v int64) { r.unknown[col], r.raw[col] = why, v }

// count is a size or a length; a negative one is none.
func (r *reader) count(col string) *int64 {
	v, ok := r.int(col)
	if ok && v < 0 {
		r.outside(col, "out-of-range", v)
	}
	if !ok || v < 0 {
		return nil
	}
	return &v
}

// flag is a stored 0 or 1; anything else is unknown, never false.
func (r *reader) flag(col string) *bool {
	v, ok := r.int(col)
	if ok && v != 0 && v != 1 {
		r.outside(col, "out-of-set", v)
	}
	if !ok || v != 0 && v != 1 {
		return nil
	}
	b := v == 1
	return &b
}

// time is a date of the library: seconds since 2001, stored as INTEGER in some rows and as REAL in others.
func (r *reader) time(col string) *records.Time {
	n, k := r.number(col)
	if k != rowrun.CellValue {
		return nil
	}
	i := cellx.CocoaSeconds(n)
	i.Record(r.raw, col)
	if !i.Valid() {
		return nil
	}
	return &records.Time{T: i.T}
}

// duration is ZDURATION in milliseconds. A photo stores 0, which is no length.
func (r *reader) duration(kind string) *int64 {
	n, k := r.number("ZDURATION")
	if k != rowrun.CellValue {
		return nil
	}
	r.raw["ZDURATION"] = n.Raw()
	s, ok := n.Float()
	if !ok || !(s >= 0 && s <= maxDuration) { // also not a number
		r.unknown["ZDURATION"] = "out-of-range"
		return nil
	}
	if s == 0 && kind == media.KindImage {
		return nil
	}
	ms := int64(math.Round(s * 1000))
	return &ms
}

// location is the position stored with the asset, or nil when the library records none, which raw says.
func (r *reader) location() *media.Location {
	read := func(col string) any {
		n, k := r.number(col)
		switch k {
		case rowrun.CellValue:
			r.raw[col] = n.Raw()
			return n.Raw()
		case rowrun.CellOther:
			return "no number"
		}
		return nil
	}
	lat, lon := read("ZLATITUDE"), read("ZLONGITUDE")
	if isNone(lat) && isNone(lon) {
		r.raw["location_state"] = "none-recorded"
		return nil
	}
	l := message.NewLocation(message.LocationPhoto, lat, lon)
	if l.State == message.CoordinatesMissing {
		r.raw["location_state"] = "not-stored"
		if r.unknown["ZLATITUDE"] != nil || r.unknown["ZLONGITUDE"] != nil {
			r.raw["location_state"] = "unreadable"
		}
		return nil
	}
	return &media.Location{Latitude: l.Latitude, Longitude: l.Longitude, State: l.State}
}

func isNone(v any) bool { return v == float64(noPosition) || v == int64(noPosition) }

// attributes is the row of ZADDITIONALASSETATTRIBUTES of the asset with the key pk, nil when there is none that is surely its own.
func (r *reader) attributes(e *env, m parse.MapContext, pk int64, pkOK bool) (*reader, error) {
	key, ok := r.rawInt("ZADDITIONALATTRIBUTES")
	state := joinUndecided
	var got *reader
	switch {
	case e == nil:
		state = notJoined
	case !ok && r.unknown["ZADDITIONALATTRIBUTES"] == nil:
		state = joinNoKey
	case ok && pkOK:
		row, found, err := m.Get(tableAttributes, key)
		if err != nil && !damaged(err) {
			return nil, err
		}
		if err != nil {
			break
		}
		if !found {
			state = joinNoRow
			break
		}
		a := &reader{row: row, cols: rowrun.Resolve(m, tableAttributes, attributeColumns()...), raw: r.raw, unknown: r.unknown, truncated: r.truncated}
		state = joinMismatch
		if back, ok := a.int("ZASSET"); ok && back == pk {
			state, got = joinDone, a
		}
	}
	r.raw["attributes_state"] = state
	if e != nil {
		e.attributes[state]++
	}
	return got, nil
}

func (r *reader) attributesInto(it *media.Item) {
	it.OriginalName, it.Size = r.text("original_name", "ZORIGINALFILENAME"), r.count("ZORIGINALFILESIZE")
	for _, col := range []string{"ZIMPORTEDBYBUNDLEIDENTIFIER", "ZCREATORBUNDLEID"} { // from iOS 15, and before
		if it.CreatorApp == "" {
			it.CreatorApp = r.text("creator_app", col)
		}
	}
	if v, ok := r.int("ZTIMEZONEOFFSET"); ok && v >= -maxOffset && v <= maxOffset {
		it.UTCOffsetS = &v
	} else if ok {
		r.outside("ZTIMEZONEOFFSET", "out-of-range", v)
	}
	r.rawInt("ZIMPORTEDBY")
	r.rawInt("ZINFERREDTIMEZONEOFFSET")
	r.rawText("imported_by_name", "ZIMPORTEDBYDISPLAYNAME")
	r.rawText("timezone_name", "ZTIMEZONENAME")
	r.rawText("exif_time", "ZEXIFTIMESTAMPSTRING")
	r.rawText("title", "ZTITLE")
}

func mapRow(e *env, m parse.MapContext, table string, row parse.Row) ([]records.Record, error) {
	at, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(columns()))
	for _, c := range columns() {
		names = append(names, c.Name)
	}
	r := &reader{row: row, cols: rowrun.Resolve(m, table, names...), raw: map[string]any{}, unknown: map[string]any{}, truncated: new([]string)}
	it := media.Item{Source: "ios_photos", Kind: media.KindUnknown}
	if v, ok := r.rawInt("ZKIND"); ok && v == 0 {
		it.Kind = media.KindImage
	} else if ok && v == 1 {
		it.Kind = media.KindVideo
	}
	if v, ok := r.rawInt("ZKINDSUBTYPE"); ok {
		it.Subtype = subtype(v)
	}
	folder := r.rawText("directory", "ZDIRECTORY")
	it.Name = r.text("name", "ZFILENAME")
	whole := len(*r.truncated) == 0
	if folder != "" && it.Name != "" && whole { // a path made of a cut folder is no stored path
		it.Path = folder + "/" + it.Name
	}
	it.UTI = r.text("uti", "ZUNIFORMTYPEIDENTIFIER")
	r.rawText("uuid", "ZUUID")
	r.rawText("burst_uuid", "ZAVALANCHEUUID")
	it.Width, it.Height = r.count("ZWIDTH"), r.count("ZHEIGHT")
	it.Favorite, it.Trashed, it.Hidden = r.flag("ZFAVORITE"), r.flag("ZTRASHEDSTATE"), r.flag("ZHIDDEN")
	for _, col := range rawCodes() {
		r.rawInt(col)
	}
	it.DurationMS, it.Location = r.duration(it.Kind), r.location()
	trashed := it.Trashed != nil && *it.Trashed
	if trashed {
		it.Deleted = map[string]any{"source": "ZTRASHEDSTATE"}
	}
	rec := records.Record{Type: media.Type, ArtifactID: at.ArtifactID, SourcePath: at.SourcePath, Locator: at.Locator, Range: &at.Range}
	rec.Time = r.time("ZDATECREATED")
	for _, t := range []struct{ kind, col string }{{media.Added, "ZADDEDDATE"}, {media.Modified, "ZMODIFICATIONDATE"}, {media.Trashed, "ZTRASHEDDATE"}} {
		if v := r.time(t.col); v != nil && (trashed || t.kind != media.Trashed) {
			rec.Times = append(rec.Times, records.NamedTime{Kind: t.kind, Time: *v})
		}
	}
	r.time("ZLASTSHAREDDATE") // raw only
	pk, pkOK := row.Rowid()
	if pkOK {
		it.SourceID = strconv.FormatInt(pk, 10)
	} else {
		r.unknown["Z_PK"] = "rowid-lost"
	}
	a, err := r.attributes(e, m, pk, pkOK)
	if err != nil {
		return nil, err
	}
	if a != nil {
		a.attributesInto(&it)
	}
	r.link(e, &it, folder, whole)
	finish(&rec, it, r)
	return []records.Record{rec}, nil
}

func (r *reader) link(e *env, it *media.Item, folder string, whole bool) {
	if e == nil {
		r.raw["file_state"] = notJoined
		return
	}
	state := fileNotSearchable
	var a *parse.Artifact
	switch {
	case folder == "" || it.Name == "":
		state = fileNoPath
	case whole:
		a, state = e.file(folder, it.Name)
	}
	r.raw["file_state"] = state
	e.files[state]++
	if a != nil {
		it.File = &media.File{ArtifactID: a.ID, SHA256: a.SHA256}
		if a.Incomplete {
			r.raw["file_incomplete"] = true
		}
	}
}

func finish(rec *records.Record, it media.Item, r *reader) {
	if len(r.unknown) > 0 {
		r.raw["unknown_columns"] = r.unknown
	}
	if f := rowrun.DamageFlags(r.row); f != nil {
		r.raw["row_flags"] = f
	}
	slices.Sort(*r.truncated)
	it.TruncatedFields, it.Raw = *r.truncated, r.raw
	rec.Deleted = it.Deleted != nil
	rec.Summary = media.Summary(it, rec.Time)
	where := it.Path
	if where == "" {
		where = it.Name
	}
	title, _ := r.raw["title"].(string)
	var body []string
	for _, s := range []string{where, it.OriginalName, title} {
		if s != "" {
			body = append(body, s)
		}
	}
	rec.Body = strings.Join(body, "\n")
	rec.Payload = it.Payload()
}
