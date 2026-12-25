package androidgallery

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
)

// Identity of the parser.
const (
	Name    = "android.gallery"
	Version = "1.0.2"
)

const table = "files"

// Parser is the android.gallery parser. It holds no state.
type Parser struct{}

var _ parse.RowMapper = Parser{}

// ClaimableTables are the tables typed recovery can map: every recovered row of files gives a record, or a reason why it is no
// photo or video.
func ClaimableTables() []string { return []string{table} }

// Meta describes the parser. The globs end in .db, so a -wal or -journal file is never a primary.
func (Parser) Meta() parse.Meta {
	var globs []string
	for _, pkg := range packages() {
		globs = append(globs, "android:**/"+pkg+"/databases/external.db", "android:**/"+pkg+"/databases/external-*.db")
	}
	m := parse.Meta{
		Name: Name, Version: Version, Title: "Android photo gallery (media provider)",
		Platforms: []string{parse.PlatformAndroid},
		Emits:     []parse.Emit{{Type: media.Type, PayloadVersion: media.PayloadVersion}},
		Inputs: []parse.InputSpec{
			{Role: "db", Required: true, Globs: globs},
			{Role: "wal", Companions: []string{"-wal"}},
			{Role: "journal", Companions: []string{"-journal"}},
		},
	}
	for _, t := range ClaimableTables() {
		m.Claims = append(m.Claims, parse.TableClaim{Role: "db", Table: t})
	}
	return m
}

// Probe: the table files identifies the store. At the provider's own path a database without it is a store this parser cannot
// read, not another kind of file.
func (Parser) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	got, err := rowrun.Probe(ctx, in, []rowrun.Req{{Table: table, Need: []string{"_id", "_data", "media_type"}, Alias: "_id"}})
	if err == nil && got.Status == parse.NotApplicable && placeOf(in.Primary.Logical).pkg != "" {
		got.Status = parse.UnsupportedSchema
	}
	return got, err
}

// Mappings is the mapping of typed recovery: a recovered row is linked to no file, and one that is no photo or video is
// reported with its reason.
func (Parser) Mappings() []parse.TableMapping { return []parse.TableMapping{mapping(nil)} }

// Parse maps the rows of files and counts those that are no photo or video, and how the files were looked up.
func (Parser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	if in == nil || out == nil {
		return rowrun.ErrNilInput
	}
	e := newEnv(in)
	_, err := rowrun.Run(ctx, in, out, []rowrun.Step{{Mapping: mapping(e), Identifying: true}})
	for name, counts := range map[string]map[string]int64{"not_media": e.notMedia, "files": e.files} {
		if len(counts) > 0 {
			out.Note(name, countList(counts))
		}
	}
	if note := e.storeNote(); note != "" {
		out.Note("store", note)
	}
	if err == nil && e.elsewhere && !e.stale {
		return out.Warn(ctx, "sqlite:table="+table, "gallery-successor-elsewhere: the case holds the newer gallery store of this device and user from another acquisition, partition or snapshot; these rows may be old copies")
	}
	return err
}

func countList(counts map[string]int64) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, k+":"+strconv.FormatInt(counts[k], 10))
	}
	return strings.Join(parts, ",")
}
