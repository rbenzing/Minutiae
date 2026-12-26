package snapchat

import (
	"context"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The identity of the parsers. A change of what they write bumps the version.
const (
	MessagesName    = "snapchat.messages"
	MessagesVersion = "1.0.0"
	AndroidName     = "android.snapchat"
	AndroidVersion  = "1.0.0"
	IOSName         = "ios.snapchat"
	IOSVersion      = "1.0.0"
)

// Messages is the snapchat.messages parser of both phones, Android the android.snapchat and IOS the ios.snapchat
// parser. They hold no state.
type (
	Messages struct{}
	Android  struct{}
	IOS      struct{}
)

var _, _, _ parse.RowMapper = Messages{}, Android{}, IOS{}

// MessagesClaimableTables are the tables of arroyo.db whose deleted rows the typed recovery maps.
func MessagesClaimableTables() []string { return []string{tblMessage} }

// AndroidClaimableTables are those of main.db.
func AndroidClaimableTables() []string { return []string{tblFriend, tblOld} }

// IOSClaimableTables are those of primary.docobjects.
func IOSClaimableTables() []string { return []string{tblSnapchatter} }

const (
	containers = "ios:HomeDomain/Containers/Data/Application/*/Documents/user_scoped/*/"
	appDomain  = "ios:AppDomain-com.toyopagroup.picaboo/Documents/user_scoped/*/"
)

func messagesStore() chat.Store {
	return chat.Store{
		Name: MessagesName, Version: MessagesVersion, Title: "Snapchat messages (arroyo.db)", Platforms: []string{parse.PlatformAndroid, parse.PlatformIOS},
		Globs: []string{"android:**/com.snapchat.android/databases/arroyo.db", containers + "arroyo/arroyo.db", appDomain + "arroyo/arroyo.db"},
		Emits: []string{message.Type}, Claims: MessagesClaimableTables(), Unmapped: []string{"local_message_content", "update_conversation_message"},
	}
}

func androidStore() chat.Store {
	return chat.Store{
		Name: AndroidName, Version: AndroidVersion, Title: "Android Snapchat accounts and older messages (main.db)", Platforms: []string{parse.PlatformAndroid},
		Globs: []string{"android:**/com.snapchat.android/databases/main.db"},
		Emits: []string{message.Type, contact.Type}, Claims: AndroidClaimableTables(), Unmapped: []string{"Snap", "StorySnap", "SuggestedFriend", "Contact"},
	}
}

func iosStore() chat.Store {
	return chat.Store{
		Name: IOSName, Version: IOSVersion, Title: "iOS Snapchat accounts (primary.docobjects)", Platforms: []string{parse.PlatformIOS},
		Globs: []string{containers + "DocObjects/primary.docobjects", appDomain + "DocObjects/primary.docobjects"},
		Emits: []string{contact.Type}, Claims: IOSClaimableTables(), Unmapped: []string{"snapchatters__contactnonsnapchatter"},
	}
}

// Meta describes the parser.
func (Messages) Meta() parse.Meta { return messagesStore().Meta() }

// Meta describes the parser.
func (Android) Meta() parse.Meta { return androidStore().Meta() }

// Meta describes the parser.
func (IOS) Meta() parse.Meta { return iosStore().Meta() }

// Mappings are the mappings of the claimed tables.
func (Messages) Mappings() []parse.TableMapping { return []parse.TableMapping{messageMapping()} }

// Mappings are the mappings of the claimed tables.
func (Android) Mappings() []parse.TableMapping {
	return []parse.TableMapping{friendMapping(), oldMapping()}
}

// Mappings are the mappings of the claimed tables.
func (IOS) Mappings() []parse.TableMapping { return []parse.TableMapping{snapchatterMapping()} }

func messagesSteps() []rowrun.Step { return []rowrun.Step{{Mapping: messageMapping()}} }

// Newer versions have no table of messages here: they keep them in arroyo.db.
func androidSteps() []rowrun.Step {
	return []rowrun.Step{{Mapping: friendMapping()}, {Mapping: oldMapping(), Optional: true}}
}

func iosSteps() []rowrun.Step { return []rowrun.Step{{Mapping: snapchatterMapping()}} }

func messagesJoins() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblMembers, Need: []string{"user_id", "client_conversation_id"}},
		{Table: tblValues, Need: []string{"key", "value"}, Optional: true},
		{Table: tblFeed, Need: []string{"client_conversation_id"}, Optional: true},
	}
}

func androidJoins() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblFriend, Need: []string{"_id"}, Alias: "_id"},
		{Table: tblOldThread, Need: []string{"_id", "key"}, Alias: "_id", Optional: true},
	}
}

func probe(ctx context.Context, in *parse.Input, steps []rowrun.Step, joins []rowrun.Req) (parse.Applicability, error) {
	return chat.Probe(ctx, in, append(chat.Reqs(steps), joins...))
}

// Probe decides from the main file only.
func (Messages) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return probe(ctx, in, messagesSteps(), messagesJoins())
}

// Probe decides from the main file only.
func (Android) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return probe(ctx, in, androidSteps(), androidJoins())
}

// Probe decides from the main file only.
func (IOS) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	return probe(ctx, in, iosSteps(), nil)
}

// Parse maps the messages.
func (Messages) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return messagesStore().Parse(ctx, in, out, messagesSteps(), messagesJoins(), func() {
		out.Note("coverage", "the app deletes most messages after they were read: an absent one proves nothing")
	})
}

// Parse maps the accounts, and the messages of older versions.
func (Android) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return androidStore().Parse(ctx, in, out, androidSteps(), androidJoins(), func() {
		out.Note("database_user", chat.DatabaseUser(in.Primary.Logical))
		out.Note("accounts", "every account the app knows: suggestions of the app are among them")
	})
}

// Parse maps the accounts.
func (IOS) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	return iosStore().Parse(ctx, in, out, iosSteps(), nil, func() {
		out.Note("accounts", "every account the app knows: suggestions of the app are among them")
	})
}
