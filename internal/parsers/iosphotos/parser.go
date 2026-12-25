package iosphotos

import (
	"context"
	"fmt"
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
	Name    = "ios.photos"
	Version = "1.0.1"
)

const (
	tableAsset      = "ZASSET"        // from iOS 14
	tableGeneric    = "ZGENERICASSET" // up to iOS 13
	tableAttributes = "ZADDITIONALASSETATTRIBUTES"

	storePath = "/PhotoData/Photos.sqlite" // below the Media folder of the device
)

// Parser is the ios.photos parser. It holds no state.
type Parser struct{}

var _ parse.RowMapper = Parser{}

// ClaimableTables are the tables typed recovery can map: every row of an asset table gives one record.
func ClaimableTables() []string { return []string{tableAsset, tableGeneric} }

// globs are the Media folder of a backup, of files pulled from the device and of a filesystem image.
func globs() []string {
	return []string{"ios:CameraRollDomain/Media" + storePath, "ios:MediaDomain" + storePath, "ios:HomeDomain/Media" + storePath}
}

// Meta describes the parser.
func (Parser) Meta() parse.Meta {
	m := parse.Meta{
		Name: Name, Version: Version, Title: "iOS photo library",
		Platforms: []string{parse.PlatformIOS},
		Emits:     []parse.Emit{{Type: media.Type, PayloadVersion: media.PayloadVersion}},
		Inputs: []parse.InputSpec{
			{Role: "db", Required: true, Globs: globs()},
			{Role: "wal", Companions: []string{"-wal"}},
			{Role: "journal", Companions: []string{"-journal"}},
		},
	}
	for _, t := range ClaimableTables() {
		m.Claims = append(m.Claims, parse.TableClaim{Role: "db", Table: t})
	}
	return m
}

// Probe: either asset table identifies the library. At the library's own path a database without one is a store this parser
// cannot read, not another kind of file.
func (Parser) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	var got parse.Applicability
	for _, t := range ClaimableTables() {
		a, err := rowrun.Probe(ctx, in, []rowrun.Req{{Table: t, Need: []string{"Z_PK", "ZDIRECTORY", "ZFILENAME"}, Alias: "Z_PK"}})
		if err != nil {
			return parse.Applicability{}, err
		}
		got = a
		if a.Status != parse.NotApplicable {
			break // ZASSET decides when both exist
		}
	}
	if got.Status == parse.NotApplicable && slices.Contains(globs(), in.Primary.Logical) {
		got.Status = parse.UnsupportedSchema
	}
	return got, nil
}

// Mappings are the mappings of typed recovery: a recovered row joins no other row and no file.
func (Parser) Mappings() []parse.TableMapping {
	return []parse.TableMapping{mapping(nil, tableAsset), mapping(nil, tableGeneric)}
}

// Parse maps the rows of the asset table and counts how their attributes and files were found.
func (Parser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	if in == nil || out == nil {
		return rowrun.ErrNilInput
	}
	e := &env{in: in, attributes: map[string]int64{}, files: map[string]int64{}}
	e.root, _ = strings.CutSuffix(in.Primary.Logical, storePath)
	rep, err := rowrun.Run(ctx, in, out, []rowrun.Step{
		{Mapping: mapping(e, tableAsset), Optional: true}, {Mapping: mapping(e, tableGeneric), Optional: true},
	})
	for name, counts := range map[string]map[string]int64{"attributes": e.attributes, "files": e.files} {
		if len(counts) > 0 {
			out.Note(name, countList(counts))
		}
	}
	if err != nil {
		return err
	}
	if len(rep.Tables) == 2 && rep.Tables[0].Absent && rep.Tables[1].Absent {
		why := "neither table " + tableAsset + " nor table " + tableGeneric + " exists"
		out.Note("not_applicable", why)
		return out.Warn(ctx, "sqlite:schema", "not applicable at parse time: "+why)
	}
	if n := e.attributes[joinMismatch] + e.attributes[joinNoRow] + e.attributes[joinUndecided]; n > 0 {
		if err := out.Warn(ctx, "sqlite:table="+tableAttributes, fmt.Sprintf("photos-attributes-not-joined: %d assets have attributes that cannot be told to be theirs", n)); err != nil {
			return err
		}
	}
	if e.skipped > 0 {
		return out.Warn(ctx, "sqlite:table="+tableGeneric, fmt.Sprintf("photos-second-asset-table: %s exists, so %d rows of %s were not read as photos", tableAsset, e.skipped, tableGeneric))
	}
	return nil
}

func countList(counts map[string]int64) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, k+":"+strconv.FormatInt(counts[k], 10))
	}
	return strings.Join(parts, ",")
}
