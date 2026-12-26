package instagram

import (
	"context"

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

func store(name, version, title, platform string, globs ...string) chat.Store {
	return chat.Store{
		Name: name, Version: version, Title: title, Platforms: []string{platform}, Globs: globs,
		Emits: []string{message.Type, call.Type, contact.Type}, Claims: ClaimableTables(), Unmapped: []string{"mutations"},
	}
}

func androidStore() chat.Store {
	return store(AndroidName, AndroidVersion, "Android Instagram direct messages, calls and contacts (direct.db)", parse.PlatformAndroid,
		"android:**/com.instagram.android/databases/direct.db")
}

// The app has one database for each account, named after the number of the account.
func iosStore() chat.Store {
	const dir = "Library/Application Support/DirectSQLiteDatabase/*.db"
	return store(IOSName, IOSVersion, "iOS Instagram direct messages, calls and contacts (DirectSQLiteDatabase)", parse.PlatformIOS,
		"ios:HomeDomain/Containers/Data/Application/*/"+dir, "ios:AppDomain-com.burbn.instagram/"+dir)
}

// Meta describes the parser.
func (Android) Meta() parse.Meta { return androidStore().Meta() }

// Meta describes the parser.
func (IOS) Meta() parse.Meta { return iosStore().Meta() }

// Mappings are the mappings of the claimed tables.
func (Android) Mappings() []parse.TableMapping {
	return []parse.TableMapping{androidMessages(&memo{}), androidThreads()}
}

// Mappings are the mappings of the claimed tables.
func (IOS) Mappings() []parse.TableMapping {
	return []parse.TableMapping{iosMessages(&memo{}), iosThreads()}
}

// steps maps the people before the messages.
func steps(ms []parse.TableMapping) []rowrun.Step {
	return []rowrun.Step{{Mapping: ms[1]}, {Mapping: ms[0]}}
}

// Probe decides from the main file only.
func (p Android) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return chat.Probe(ctx, in, chat.Reqs(steps(p.Mappings())))
}

// Probe decides from the main file only.
func (p IOS) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return chat.Probe(ctx, in, chat.Reqs(steps(p.Mappings())))
}

const coverage = "the app keeps only the last messages of each conversation"

// Parse maps the people, messages and calls.
func (p Android) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return androidStore().Parse(ctx, in, out, steps(p.Mappings()), nil, func() {
		out.Note("database_user", chat.DatabaseUser(in.Primary.Logical))
		out.Note("coverage", coverage)
	})
}

// Parse maps the people, messages and calls.
func (p IOS) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return iosStore().Parse(ctx, in, out, steps(p.Mappings()), nil, func() {
		owner := fileOwner(in)
		if owner == "" {
			owner = "unknown: the database is not named after an account"
		}
		out.Note("account", owner)
		out.Note("coverage", coverage)
	})
}
