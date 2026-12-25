package androidgallery

import (
	"bytes"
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

const maxText = 4 << 10 // bytes of each text; a longer one is cut and says so

func columns() []parse.ColumnSpec {
	specs := []parse.ColumnSpec{{Name: "_data", Required: true, Affinity: "text"}}
	add := func(affinity string, names ...string) {
		for _, n := range names {
			specs = append(specs, parse.ColumnSpec{Name: n, Affinity: affinity, Required: n == "media_type"})
		}
	}
	add("text", "_display_name")
	add("integer", "_size")
	add("text", "mime_type")
	add("integer", "media_type", "date_added", "date_modified", "datetaken", "duration", "width", "height")
	add("real", "latitude", "longitude")
	add("text", "bucket_display_name", "owner_package_name")
	add("integer", "is_favorite", "is_trashed", "is_pending", "date_expires", "orientation")
	add("text", "volume_name", "relative_path", "download_uri", "referer_uri")
	add("integer", "generation_added", "generation_modified", "_user_id", "format")
	return specs
}

// mapping maps the rows of files; e is nil for recovered rows.
func mapping(e *env) parse.TableMapping {
	return parse.TableMapping{Table: table, Columns: columns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapRow(e, m, row)
	}}
}

// folder is the format of a folder (MtpConstants.FORMAT_ASSOCIATION). The provider gives a folder it adds itself no media_type.
const folder = 0x3001

// notMediaTypes are the media_type values that are no photo or video, by the names of MediaStore.
func notMediaTypes(v int64) (string, bool) {
	name, ok := map[int64]string{0: "none", 2: "audio", 4: "playlist", 5: "subtitle", 6: "document"}[v]
	return name, ok
}

// reader reads the cells of one row and collects what the record says of them.
type reader struct {
	row          parse.Row
	cols         rowrun.Cols
	raw, unknown map[string]any
	truncated    []string
}

func (r *reader) int(col string) (int64, bool) {
	c := r.cols.At(col)
	v, k := rowrun.IntCell(r.row, c)
	rowrun.Flag(r.unknown, r.row, col, c, k)
	return v, k == rowrun.CellValue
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
		r.truncated = append(r.truncated, key)
	}
	return t.Text
}

// count is a size, a length or a duration; a negative one is none.
func (r *reader) count(col string) *int64 {
	v, ok := r.int(col)
	if ok && v < 0 {
		r.unknown[col], r.raw[col] = "out-of-range", v
		return nil
	}
	if !ok {
		return nil
	}
	return &v
}

// flag is a stored 0 or 1; anything else is unknown, never false.
func (r *reader) flag(col string) *bool {
	v, ok := r.int(col)
	if ok && v != 0 && v != 1 {
		r.unknown[col], r.raw[col] = "out-of-set", v
		return nil
	}
	if !ok {
		return nil
	}
	b := v == 1
	return &b
}

func (r *reader) time(col string, read func(int64) rowrun.Instant) *records.Time {
	v, ok := r.int(col)
	if !ok {
		return nil
	}
	i := read(v)
	i.Record(r.raw, col)
	if !i.Valid() {
		return nil
	}
	return &records.Time{T: i.T}
}

// location is the stored position, or nil when the row holds none, which says nothing about the photo.
func (r *reader) location() *media.Location {
	read := func(col string) any {
		c := r.cols.At(col)
		n, k := cellx.NumberCell(r.row, c)
		rowrun.Flag(r.unknown, r.row, col, c, k)
		switch k {
		case rowrun.CellValue:
			r.raw[col] = n.Raw()
			return n.Raw()
		case rowrun.CellOther:
			return "no number"
		}
		return nil
	}
	l := message.NewLocation(message.LocationPhoto, read("latitude"), read("longitude"))
	if l.State == message.CoordinatesMissing {
		r.raw["location_state"] = "not-indexed"
		if r.unknown["latitude"] != nil || r.unknown["longitude"] != nil {
			r.raw["location_state"] = "unreadable"
		}
		return nil
	}
	return &media.Location{Latitude: l.Latitude, Longitude: l.Longitude, State: l.State}
}

// kind says what a row is: a photo or video (and whether the provider hides it, nil when that cannot be read), or in other
// the name of what else it is. Neither: undecidable.
func (r *reader) kind() (kind string, hidden *bool, other string) {
	mt, k := rowrun.IntCell(r.row, r.cols.At("media_type"))
	typed := k == rowrun.CellValue
	no, yes := false, true
	if typed && mt == 1 {
		return media.KindImage, &no, ""
	}
	if typed && mt == 3 {
		return media.KindVideo, &no, ""
	}
	mime, mk := rowrun.TextCell(r.row, r.cols.At("mime_type"))
	low := bytes.ToLower(mime)
	switch {
	case bytes.HasPrefix(low, []byte("image/")):
		kind = media.KindImage
	case bytes.HasPrefix(low, []byte("video/")):
		kind = media.KindVideo
	}
	name, known := "", false
	if typed {
		name, known = notMediaTypes(mt)
	}
	switch {
	case kind != "" && typed && mt == 0:
		return kind, &yes, ""
	case kind != "":
		return kind, nil, "" // also when media_type says audio or document: the MIME type is not dropped, raw keeps both
	case known:
		return "", nil, name
	case mk == rowrun.CellValue:
		return "", nil, "other"
	case k == rowrun.CellNull && mk == rowrun.CellNull:
		if f, fk := rowrun.IntCell(r.row, r.cols.At("format")); fk == rowrun.CellValue && f == folder {
			return "", nil, "folder"
		}
	}
	return "", nil, ""
}

func mapRow(e *env, m parse.MapContext, row parse.Row) ([]records.Record, error) {
	names := make([]string, 0, len(columns()))
	for _, c := range columns() {
		names = append(names, c.Name)
	}
	r := &reader{row: row, cols: rowrun.Resolve(m, table, names...), raw: map[string]any{}, unknown: map[string]any{}}
	kind, hidden, other := r.kind()
	switch {
	case kind == "" && other == "":
		return nil, rowrun.Unmappable("neither media_type nor mime_type says what the file is")
	case kind == "" && e == nil:
		return nil, rowrun.Unmappable("the row is no photo or video: %s", other)
	case kind == "":
		e.notMedia[other]++
		return nil, nil
	}
	at, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	it := media.Item{
		Source: "android_gallery", Kind: kind, Hidden: hidden,
		Path: r.text("path", "_data"), Name: r.text("name", "_display_name"), Mime: r.text("mime", "mime_type"),
		Album: r.text("album", "bucket_display_name"), CreatorApp: r.text("creator_app", "owner_package_name"),
		Size: r.count("_size"), Width: r.count("width"), Height: r.count("height"), DurationMS: r.count("duration"),
		Favorite: r.flag("is_favorite"), Trashed: r.flag("is_trashed"), Pending: r.flag("is_pending"),
		Location: r.location(),
	}
	if id, ok := row.Rowid(); ok {
		it.SourceID = strconv.FormatInt(id, 10)
	} else {
		r.unknown["_id"] = "rowid-lost"
	}
	for _, col := range []string{"media_type", "date_expires", "orientation", "generation_added", "generation_modified", "_user_id"} {
		if v, ok := r.int(col); ok {
			r.raw[col] = v
		}
	}
	for _, col := range []string{"volume_name", "relative_path", "download_uri", "referer_uri"} {
		if s := r.text(col, col); s != "" {
			r.raw[col] = s
		}
	}
	rec := records.Record{Type: media.Type, ArtifactID: at.ArtifactID, SourcePath: at.SourcePath, Locator: at.Locator, Range: &at.Range}
	rec.Time = r.time("datetaken", rowrun.MillisFrom1973) // an app that wrote seconds would give a day in 1970
	for _, t := range []struct{ kind, col string }{{media.Added, "date_added"}, {media.Modified, "date_modified"}} {
		if v := r.time(t.col, rowrun.Seconds); v != nil {
			rec.Times = append(rec.Times, records.NamedTime{Kind: t.kind, Time: *v})
		}
	}
	if it.Trashed != nil && *it.Trashed {
		it.Deleted = map[string]any{"source": "files.is_trashed"}
	}
	r.link(e, &it)
	finish(&rec, it, r)
	return []records.Record{rec}, nil
}

// link states the file of the item, and what the store itself is.
func (r *reader) link(e *env, it *media.Item) {
	if e == nil {
		r.raw["file_state"] = fileRecovered
		return
	}
	path := it.Path
	if slices.Contains(r.truncated, "path") {
		path = "*" // the stored path is longer than what is kept: it cannot be searched
	}
	a, state := e.file(path)
	r.raw["file_state"] = state
	e.files[state]++
	if a != nil {
		it.File = &media.File{ArtifactID: a.ID, SHA256: a.SHA256}
		if a.Incomplete {
			r.raw["file_incomplete"] = true
		}
	}
	if e.place.pkg == pkgLegacy {
		r.raw["store"] = "legacy"
	}
	if e.elsewhere && !e.stale {
		r.raw["store_state"] = successorElsewhere
	}
	if e.stale {
		it.Deleted = map[string]any{"source": "store", "relation": "pre-upgrade-copy"}
	}
}

func finish(rec *records.Record, it media.Item, r *reader) {
	if len(r.unknown) > 0 {
		r.raw["unknown_columns"] = r.unknown
	}
	if f := rowrun.DamageFlags(r.row); f != nil {
		r.raw["row_flags"] = f
	}
	slices.Sort(r.truncated)
	it.TruncatedFields, it.Raw = r.truncated, r.raw
	rec.Deleted = it.Deleted != nil
	rec.Summary = media.Summary(it, rec.Time)
	var body []string
	for _, s := range []string{it.Path, it.Name, it.Album} {
		if s != "" {
			body = append(body, s)
		}
	}
	rec.Body = strings.Join(body, "\n")
	rec.Payload = it.Payload()
}
