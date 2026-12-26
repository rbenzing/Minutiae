package instagram

import (
	"context"
	"fmt"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The identity of the parsers. A change of what they write bumps the version.
const (
	AndroidName    = "android.instagram"
	AndroidVersion = "1.0.0"
	IOSName        = "ios.instagram"
	IOSVersion     = "1.0.0"
)

// Android is the android.instagram parser and IOS the ios.instagram parser. They hold no state.
type (
	Android struct{}
	IOS     struct{}
)

var _, _ parse.RowMapper = Android{}, IOS{}

// ClaimableTables are the tables whose deleted rows the typed recovery maps.
func ClaimableTables() []string { return []string{tblMessages, tblThreads} }

func meta(name, version, title, platform string, globs ...string) parse.Meta {
	m := parse.Meta{
		Name: name, Version: version, Title: title, Platforms: []string{platform},
		Emits: []parse.Emit{
			{Type: message.Type, PayloadVersion: message.PayloadVersion},
			{Type: call.Type, PayloadVersion: call.PayloadVersion},
			{Type: contact.Type, PayloadVersion: contact.PayloadVersion},
		},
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

// Meta describes the parser.
func (Android) Meta() parse.Meta {
	return meta(AndroidName, AndroidVersion, "Android Instagram direct messages, calls and contacts (direct.db)", parse.PlatformAndroid,
		"android:**/com.instagram.android/databases/direct.db")
}

// Meta describes the parser. The app has one database for each account, named after the number of the account.
func (IOS) Meta() parse.Meta {
	const dir = "Library/Application Support/DirectSQLiteDatabase/*.db"
	return meta(IOSName, IOSVersion, "iOS Instagram direct messages, calls and contacts (DirectSQLiteDatabase)", parse.PlatformIOS,
		"ios:HomeDomain/Containers/Data/Application/*/"+dir, "ios:AppDomain-com.burbn.instagram/"+dir)
}

// Mappings are the mappings of the claimed tables.
func (Android) Mappings() []parse.TableMapping {
	return []parse.TableMapping{androidMessages(&memo{}), androidThreads()}
}

// Mappings are the mappings of the claimed tables.
func (IOS) Mappings() []parse.TableMapping {
	return []parse.TableMapping{iosMessages(&memo{}), iosThreads()}
}

func required(specs []parse.ColumnSpec) (out []string) {
	for _, s := range specs {
		if s.Required {
			out = append(out, s.Name)
		}
	}
	return out
}

func reqs(ms []parse.TableMapping) []rowrun.Req {
	out := make([]rowrun.Req, len(ms))
	for i, m := range ms {
		out[i] = rowrun.Req{Table: m.Table, Need: required(m.Columns)}
	}
	return out
}

// Probe decides from the main file only.
func (p Android) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return chat.Probe(ctx, in, reqs(p.Mappings()))
}

// Probe decides from the main file only.
func (p IOS) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return chat.Probe(ctx, in, reqs(p.Mappings()))
}

// Parse maps the people, messages and calls.
func (p Android) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return run(ctx, in, out, AndroidName, p.Mappings(), func() { out.Note("database_user", chat.DatabaseUser(in.Primary.Logical)) })
}

// Parse maps the people, messages and calls.
func (p IOS) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return run(ctx, in, out, IOSName, p.Mappings(), func() {
		owner := fileOwner(in)
		if owner == "" {
			owner = "unknown: the database is not named after an account"
		}
		out.Note("account", owner)
	})
}

func run(ctx context.Context, in *parse.Input, out parse.Emitter, name string, ms []parse.TableMapping, note func()) error {
	if in == nil || out == nil || in.Primary.R == nil {
		return rowrun.ErrNilInput
	}
	if err := chat.CheckStore(ctx, in, out, reqs(ms), []string{"mutations"}); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	note()
	out.Note("coverage", "the app keeps only the last messages of each conversation")
	e := chat.NewEmitter(out)
	if _, err := rowrun.Run(ctx, in, e, []rowrun.Step{{Mapping: ms[1]}, {Mapping: ms[0]}}); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := e.Close(ctx); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
