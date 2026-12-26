package messenger

import (
	"context"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The identity of the parsers. A change of what they write bumps the version.
const (
	MessagesName    = "messenger.messages"
	MessagesVersion = "1.0.0"
	AndroidName     = "android.messenger"
	AndroidVersion  = "1.0.0"
)

// Messages is the messenger.messages parser of both phones, Android the android.messenger parser of the older store.
// They hold no state.
type (
	Messages struct{}
	Android  struct{}
)

var _, _ parse.RowMapper = Messages{}, Android{}

// MessagesClaimableTables are the tables of the newer store whose deleted rows the typed recovery maps.
func MessagesClaimableTables() []string {
	return []string{tblMessages, tblReactions, tblContacts, tblCalls, tblClient, tblClientReactions, tblClientReactions2}
}

// AndroidClaimableTables are those of threads_db2.
func AndroidClaimableTables() []string { return []string{tblMessages, tblUsers} }

const (
	dbPrefix = "msys_database_"
	dbSuffix = ".db"
	iosDir   = "/Library/Application Support/lightspeed-userDatabases/*" + dbSuffix
)

func messagesStore() chat.Store {
	return chat.Store{
		Name: MessagesName, Version: MessagesVersion, Title: "Facebook Messenger messages, calls and contacts", Platforms: []string{parse.PlatformAndroid, parse.PlatformIOS},
		Globs: []string{
			"android:**/com.facebook.orca/databases/" + dbPrefix + "*", "ios:HomeDomain/Containers/Shared/AppGroup/*" + iosDir,
			"ios:AppDomainGroup-group.com.facebook.*" + iosDir,
		},
		Emits: []string{message.Type, call.Type, contact.Type}, Claims: MessagesClaimableTables(), Unmapped: []string{"pending_tasks", "reactions_v2"},
	}
}

func androidStore() chat.Store {
	return chat.Store{
		Name: AndroidName, Version: AndroidVersion, Title: "Android Facebook Messenger, older versions (threads_db2)", Platforms: []string{parse.PlatformAndroid},
		Globs: []string{"android:**/com.facebook.orca/databases/threads_db2"},
		Emits: []string{message.Type, call.Type, contact.Type}, Claims: AndroidClaimableTables(), Unmapped: []string{"message_reactions"},
	}
}

// Meta describes the parser.
func (Messages) Meta() parse.Meta { return messagesStore().Meta() }

// Meta describes the parser.
func (Android) Meta() parse.Meta { return androidStore().Meta() }

// Mappings are the mappings of the claimed tables.
func (Messages) Mappings() []parse.TableMapping {
	return []parse.TableMapping{
		messageMapping(), reactionMapping(), contactMapping(), callMapping(), clientMapping(), clientReactionMapping(tblClientReactions), clientReactionMapping(tblClientReactions2),
	}
}

// Mappings are the mappings of the claimed tables.
func (Android) Mappings() []parse.TableMapping {
	return []parse.TableMapping{oldMapping(), userMapping()}
}

func messagesSteps() []rowrun.Step {
	var out []rowrun.Step
	for _, mp := range (Messages{}).Mappings() {
		out = append(out, rowrun.Step{Mapping: mp, Optional: mp.Table != tblMessages && mp.Table != tblContacts})
	}
	return out
}

func androidSteps() []rowrun.Step {
	return []rowrun.Step{{Mapping: oldMapping()}, {Mapping: userMapping()}}
}

func messagesJoins() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblUser, Need: []string{"id", "facebook_user_id"}, Alias: "id", Optional: true},
		{Table: tblThreads, Need: []string{"thread_key", "thread_type"}},
		{Table: tblMembers, Need: []string{"thread_key", "contact_id"}},
		{Table: tblAttachments, Need: []string{"message_id", "attachment_type"}},
		{Table: tblLinks, Need: []string{"message_id", "attachment_fbid", "native_url"}, Optional: true},
		{Table: tblClient, Need: []string{"pk"}, Alias: "pk", Optional: true},
		{Table: tblClientThreads, Need: []string{"pk", "persistent_id"}, Alias: "pk", Optional: true},
		{Table: tblClientMembers, Need: []string{"thread_pk", "contact_pk"}, Optional: true},
		{Table: tblClientAccounts, Need: []string{"client_contact_pk", "server_contact_id"}, Optional: true},
		{Table: tblClientAttachments, Need: []string{"pk", "message_pk", "attachment_type"}, Alias: "pk", Optional: true},
		{Table: tblClientCards, Need: []string{"attachment_pk", "target_type"}, Optional: true},
	}
}

func androidJoins() []rowrun.Req {
	return []rowrun.Req{{Table: tblThreads, Need: []string{"thread_key"}}, {Table: tblOldMembers, Need: []string{"thread_key", "user_key", "type"}}}
}

func probe(ctx context.Context, in *parse.Input, steps []rowrun.Step, joins []rowrun.Req) (parse.Applicability, error) {
	return chat.Probe(ctx, in, append(chat.Reqs(steps), joins...))
}

// ofAccount says that a file is the database the app names after an account. Its log, and databases with keys and
// settings, lie beside it under names that the paths of the parser match too.
func ofAccount(logical string) bool {
	name := logical[strings.LastIndexByte(logical, '/')+1:]
	if rest, ok := strings.CutPrefix(name, dbPrefix); ok {
		return chat.Digits(rest)
	}
	rest, ok := strings.CutSuffix(name, dbSuffix)
	return ok && chat.Digits(rest)
}

// Probe decides from the name and the main file only.
func (Messages) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	if in != nil && in.Primary.R != nil && !ofAccount(in.Primary.Logical) {
		return parse.Applicability{Status: parse.NotApplicable, Reason: "not the database of an account"}, nil
	}
	return probe(ctx, in, messagesSteps(), messagesJoins())
}

// Probe decides from the main file only.
func (Android) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return probe(ctx, in, androidSteps(), androidJoins())
}

const timeOfCalls = "the time of a call with a duration is its end"

// Parse maps the messages, reactions, contacts and calls.
func (Messages) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return messagesStore().Parse(ctx, in, out, messagesSteps(), messagesJoins(), func() { out.Note("calls", timeOfCalls) })
}

// Parse maps the messages, the calls among them and the contacts.
func (Android) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return androidStore().Parse(ctx, in, out, androidSteps(), androidJoins(), func() {
		out.Note("calls", timeOfCalls)
		out.Note("database_user", chat.DatabaseUser(in.Primary.Logical))
	})
}
