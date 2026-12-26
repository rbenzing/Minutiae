package parsers

import (
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/androidcalendar"
	"github.com/rbenzing/minutiae/internal/parsers/androidgallery"
	"github.com/rbenzing/minutiae/internal/parsers/androidgooglemessages"
	"github.com/rbenzing/minutiae/internal/parsers/androidsignal"
	"github.com/rbenzing/minutiae/internal/parsers/androidtelegram"
	"github.com/rbenzing/minutiae/internal/parsers/androidwacontacts"
	"github.com/rbenzing/minutiae/internal/parsers/androidwhatsapp"
	"github.com/rbenzing/minutiae/internal/parsers/chromium"
	"github.com/rbenzing/minutiae/internal/parsers/instagram"
	"github.com/rbenzing/minutiae/internal/parsers/iosaddressbook"
	"github.com/rbenzing/minutiae/internal/parsers/ioscalendar"
	"github.com/rbenzing/minutiae/internal/parsers/ioscalls"
	"github.com/rbenzing/minutiae/internal/parsers/iosphotos"
	"github.com/rbenzing/minutiae/internal/parsers/iossignal"
	"github.com/rbenzing/minutiae/internal/parsers/iossms"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/ioswacalls"
	"github.com/rbenzing/minutiae/internal/parsers/ioswacontacts"
	"github.com/rbenzing/minutiae/internal/parsers/ioswhatsapp"
	"github.com/rbenzing/minutiae/internal/parsers/messenger"
	"github.com/rbenzing/minutiae/internal/parsers/safari"
	"github.com/rbenzing/minutiae/internal/parsers/snapchat"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/recordtypes/web"
)

// claimsOf lists, for every registered parser, the tables it must claim (4G-R30): an explicit table, so a
// claim is never added or dropped by accident and a registered parser missing from the table fails. A parser
// without claims is a failure (4H-R7): every first-set parser claims its claimable tables.
var claimsOf = map[string][]string{
	"android.mmssms":            {"sms", "pdu"},
	"android.calllog":           {"calls"},
	"android.contacts":          {"raw_contacts", "deleted_contacts"},
	"chromium.history":          {"visits", "keyword_search_terms", "downloads"},
	"safari.history":            {"history_visits"},
	"android.whatsapp.msgstore": {"message", "messages", "call_log"},
	"android.whatsapp.contacts": {"wa_contacts"},
	"ios.calls":                 {"ZCALLRECORD", "call"},
	"ios.addressbook":           {"ABPerson"},
	"ios.sms":                   {"message"},
	"ios.whatsapp.chats":        {"ZWAMESSAGE"},
	"ios.whatsapp.calls":        {"ZWACDCALLEVENT"},
	"ios.whatsapp.contacts":     {"ZWAADDRESSBOOKCONTACT"},
	"android.calendar":          {"Events"},
	"ios.calendar":              {"CalendarItem"},
	"android.telegram":          {"messages", "messages_v2", "users"},
	"android.googlemessages":    {"messages", "parts"},
	"ios.telegram":              {"t7", "t4", "ft41_content"},
	"android.gallery":           {"files"},
	"ios.photos":                {"ZASSET", "ZGENERICASSET"},
	"android.signal":            {"message", "call", "recipient"},
	"ios.signal":                {"model_TSInteraction", "CallRecord", "model_SignalRecipient"},
	"android.instagram":         {"messages", "threads"},
	"ios.instagram":             {"messages", "threads"},
	"snapchat.messages":         {"conversation_message"},
	"android.snapchat":          {"Friend", "Message"},
	"ios.snapchat":              {"snapchatter"},
	"messenger.messages":        {"messages", "reactions", "contacts", "call_log", "client_messages", "client_reactions", "client_reactions_v2"},
	"android.messenger":         {"messages", "thread_users"},
}

// 4A's registry tests ranged over an empty registry; with the Android telephony parsers in it they are real
// checks. This pins what 4D and 4G promise about every one of them: each is a valid RowMapper, and each
// declares exactly the claims listed above, all of them tables it maps. A parser of batches (plan 4K2) reads files, not
// tables: it can claim nothing, and must not be in the list.
func TestRegisteredParsersClaimExactly(t *testing.T) {
	if len(All()) == 0 {
		t.Fatal("the registry is empty, so this test would check nothing")
	}
	seen := map[string]bool{}
	for _, p := range All() {
		m := p.Meta()
		seen[m.Name] = true
		if err := parse.ValidateMeta(m); err != nil {
			t.Errorf("%s: %v", m.Name, err)
		}
		if m.Inputs[0].Batch > 0 {
			if _, listed := claimsOf[m.Name]; listed || len(m.Claims) > 0 {
				t.Errorf("%s reads files and claims tables", m.Name)
			}
			continue
		}
		rm, ok := p.(parse.RowMapper)
		if !ok {
			t.Errorf("%s is not a RowMapper: the typed recovery pass (4G) needs the mappings", m.Name)
			continue
		}
		want, listed := claimsOf[m.Name]
		if !listed {
			t.Errorf("%s is registered but missing from the claims table of this test: list it with its claims (every first-set parser claims at least one table; an empty list fails below)", m.Name)
			continue
		}
		if len(want) == 0 {
			t.Errorf("%s claims nothing: every first-set SQLite parser claims its claimable tables (plan 4H)", m.Name)
		}
		var got []string
		for _, c := range m.Claims {
			if c.Role != "db" {
				t.Errorf("%s: claim %+v is not on the db role", m.Name, c)
			}
			got = append(got, c.Table)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s declares claims %v, want exactly %v", m.Name, got, want)
		}
		if len(rm.Mappings()) == 0 {
			t.Errorf("%s has no mappings", m.Name)
		}
		if bad := parse.ClaimsOutsideMappings(m, rm.Mappings()); len(bad) != 0 {
			t.Errorf("%s: claims outside the mappings %v", m.Name, bad)
		}
	}
	for name := range claimsOf {
		if !seen[name] {
			t.Errorf("%s is in the claims table but not registered", name)
		}
	}
}

// TestEveryFirstSetParserClaimsItsClaimableTables (PASSES ON ARRIVAL; mutation-checked, 4H-R7): for the
// parsers that export ClaimableTables, Meta().Claims equals it in order, on the db role. The three Android
// parsers are held by claimsOf alone.
func TestEveryFirstSetParserClaimsItsClaimableTables(t *testing.T) {
	claimable := map[string]func() []string{
		"chromium.history":          chromium.ClaimableTables,
		"safari.history":            safari.ClaimableTables,
		"ios.calls":                 ioscalls.ClaimableTables,
		"ios.addressbook":           iosaddressbook.ClaimableTables,
		"ios.sms":                   iossms.ClaimableTables,
		"android.whatsapp.msgstore": androidwhatsapp.ClaimableTables,
		"android.whatsapp.contacts": androidwacontacts.ClaimableTables,
		"ios.whatsapp.chats":        ioswhatsapp.ClaimableTables,
		"ios.whatsapp.calls":        ioswacalls.ClaimableTables,
		"ios.whatsapp.contacts":     ioswacontacts.ClaimableTables,
		"android.calendar":          androidcalendar.ClaimableTables,
		"ios.calendar":              ioscalendar.ClaimableTables,
		"android.googlemessages":    androidgooglemessages.ClaimableTables,
		"ios.telegram":              iostelegram.ClaimableTables,
		"android.gallery":           androidgallery.ClaimableTables,
		"ios.photos":                iosphotos.ClaimableTables,
		"android.telegram":          androidtelegram.ClaimableTables,
		"android.signal":            androidsignal.ClaimableTables,
		"ios.signal":                iossignal.ClaimableTables,
		"android.instagram":         instagram.ClaimableTables,
		"ios.instagram":             instagram.ClaimableTables,
		"snapchat.messages":         snapchat.MessagesClaimableTables,
		"android.snapchat":          snapchat.AndroidClaimableTables,
		"ios.snapchat":              snapchat.IOSClaimableTables,
		"messenger.messages":        messenger.MessagesClaimableTables,
		"android.messenger":         messenger.AndroidClaimableTables,
	}
	for name, fn := range claimable {
		var found parse.Parser
		for _, p := range All() {
			if p.Meta().Name == name {
				found = p
			}
		}
		if found == nil {
			t.Errorf("%s is not registered", name)
			continue
		}
		want := fn()
		if len(want) == 0 {
			t.Errorf("%s: ClaimableTables is empty", name)
		}
		var got []string
		for _, c := range found.Meta().Claims {
			if c.Role != "db" {
				t.Errorf("%s: claim %+v is not on the db role", name, c)
			}
			got = append(got, c.Table)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s declares claims %v, want ClaimableTables %v", name, got, want)
		}
	}
}

func TestEveryTelephonyParserReadsCompanionRolesAndEmitsOneType(t *testing.T) {
	want := map[string]string{"android.mmssms": "message", "android.calllog": "call", "android.contacts": "contact", "ios.calls": "call", "ios.addressbook": "contact", "ios.sms": "message"}
	for _, p := range All() {
		m := p.Meta()
		typ, ok := want[m.Name]
		if !ok {
			continue
		}
		roles := []string{}
		for _, in := range m.Inputs {
			roles = append(roles, in.Role)
		}
		wantRoles := []string{"db", "wal", "journal"}
		if m.Name == "ios.addressbook" {
			wantRoles = append(wantRoles, "images", "images_wal") // the photo-presence database and its WAL (4E-R25)
		}
		if !slices.Equal(roles, wantRoles) || len(m.Emits) != 1 || m.Emits[0].Type != typ {
			t.Errorf("%s: roles %v emits %v, want %v and %s", m.Name, roles, m.Emits, wantRoles, typ)
		}
		delete(want, m.Name)
	}
	if len(want) != 0 {
		t.Errorf("parsers missing from the registry: %v", want)
	}
}

// TestBrowserParsersReadCompanionRolesAndEmitTheirTypes pins what 4F promises about the two browser
// parsers: the roles they read, the exact types and payload versions they emit, and their place in the
// registry (4F-R19: after the Android telephony parsers, Chromium before Safari). Mutation-checked
// (4F-R33): it passes on arrival, and breaking an expected list below makes it fail.
func TestBrowserParsersReadCompanionRolesAndEmitTheirTypes(t *testing.T) {
	want := []struct {
		name  string
		types []string
	}{
		{"chromium.history", []string{"web_visit", "web_search", "download"}},
		{"safari.history", []string{"web_visit"}},
	}
	all := All()
	last := -1
	for _, w := range want {
		idx := slices.IndexFunc(all, func(p parse.Parser) bool { return p.Meta().Name == w.name })
		if idx < 0 {
			t.Errorf("%s is missing from the registry", w.name)
			continue
		}
		if idx < 3 {
			t.Errorf("%s is at %d, want it after the three Android telephony parsers", w.name, idx)
		}
		if idx <= last {
			t.Errorf("%s is at %d, want it after the previous browser parser (registry order)", w.name, idx)
		}
		if idx < 3 {
			t.Errorf("%s is at %d, want it after the three Android telephony parsers", w.name, idx)
		}
		last = idx
		m := all[idx].Meta()
		roles := []string{}
		for _, in := range m.Inputs {
			roles = append(roles, in.Role)
		}
		if !slices.Equal(roles, []string{"db", "wal", "journal"}) {
			t.Errorf("%s: roles %v, want db/wal/journal", w.name, roles)
		}
		types := []string{}
		for _, e := range m.Emits {
			types = append(types, e.Type)
			if e.PayloadVersion != web.PayloadVersion {
				t.Errorf("%s: emits %s at payload version %d, want %d", w.name, e.Type, e.PayloadVersion, web.PayloadVersion)
			}
		}
		if !slices.Equal(types, w.types) {
			t.Errorf("%s: emits %v, want exactly %v", w.name, types, w.types)
		}
	}
}

// iosWant is what 4E promises about each iOS parser: its roles, the one type it emits (with that type's payload
// version) and that it is registered in this order, after the Android telephony parsers and before the browser parsers (Android, then iOS, then browsers, 4E-R27).
var iosWant = []struct {
	name, typ string
	version   int
	roles     []string
}{
	{"ios.sms", message.Type, message.PayloadVersion, []string{"db", "wal", "journal"}},
	{"ios.calls", call.Type, call.PayloadVersion, []string{"db", "wal", "journal"}},
	{"ios.addressbook", contact.Type, contact.PayloadVersion, []string{"db", "wal", "journal", "images", "images_wal"}},
}

// TestIOSParsersClaimTheirTablesAndAreRowMappers (mutation-checked, 4E-R44): the three iOS parsers
// are valid RowMappers with mappings, declare exactly the claims of the claimsOf table and run on iOS only.
func TestIOSParsersClaimTheirTablesAndAreRowMappers(t *testing.T) {
	seen := 0
	for _, w := range iosWant {
		var p parse.Parser
		for _, q := range All() {
			if q.Meta().Name == w.name {
				p = q
			}
		}
		if p == nil {
			t.Errorf("%s is not registered", w.name)
			continue
		}
		seen++
		m := p.Meta()
		var got []string
		for _, c := range m.Claims {
			got = append(got, c.Table)
		}
		if !slices.Equal(got, claimsOf[w.name]) {
			t.Errorf("%s declares claims %v, want exactly %v (claimsOf)", w.name, got, claimsOf[w.name])
		}
		if !slices.Equal(m.Platforms, []string{parse.PlatformIOS}) {
			t.Errorf("%s: platforms %v, want ios only", w.name, m.Platforms)
		}
		rm, ok := p.(parse.RowMapper)
		if !ok || len(rm.Mappings()) == 0 {
			t.Errorf("%s is not a RowMapper with mappings", w.name)
		}
	}
	if seen != len(iosWant) {
		t.Errorf("found %d of %d iOS parsers", seen, len(iosWant))
	}
}

// TestEveryIOSParserReadsCompanionRolesAndEmitsOneType (PASSES ON ARRIVAL; mutation-checked, 4E-R44) is the
// registry-wide check of 4D for the three iOS parsers: exact roles (the write-ahead log and rollback journal
// companions are read), exactly one emitted type at the current payload version, and the registry order
// ios.sms, ios.calls, ios.addressbook after the Android telephony parsers.
func TestEveryIOSParserReadsCompanionRolesAndEmitsOneType(t *testing.T) {
	all := All()
	last := -1
	for _, w := range iosWant {
		idx := slices.IndexFunc(all, func(p parse.Parser) bool { return p.Meta().Name == w.name })
		if idx < 0 {
			t.Errorf("%s is missing from the registry", w.name)
			continue
		}
		if idx <= last {
			t.Errorf("%s is at %d, want it after the previous iOS parser (registry order)", w.name, idx)
		}
		last = idx
		m := all[idx].Meta()
		roles := []string{}
		for _, in := range m.Inputs {
			roles = append(roles, in.Role)
		}
		if !slices.Equal(roles, w.roles) {
			t.Errorf("%s: roles %v, want %v", w.name, roles, w.roles)
		}
		if len(m.Emits) != 1 || m.Emits[0].Type != w.typ || m.Emits[0].PayloadVersion != w.version {
			t.Errorf("%s emits %+v, want exactly %s at payload version %d", w.name, m.Emits, w.typ, w.version)
		}
	}
}

// TestWhatsAppParsersReadCompanionRolesAndEmitTheirTypes pins what plan 4I promises about the two WhatsApp parsers: the
// roles they read, the types they emit and their place in the registry (appended after the browser parsers, msgstore first).
func TestWhatsAppParsersReadCompanionRolesAndEmitTheirTypes(t *testing.T) {
	want := []struct {
		name  string
		types []string
	}{
		{"android.whatsapp.msgstore", []string{"message", "call"}},
		{"android.whatsapp.contacts", []string{"contact"}},
	}
	all := All()
	byName := func(name string) int {
		return slices.IndexFunc(all, func(p parse.Parser) bool { return p.Meta().Name == name })
	}
	first, second, iosFirst := byName(want[0].name), byName(want[1].name), byName("ios.whatsapp.chats")
	if first < 0 || second != first+1 || iosFirst != second+1 {
		t.Fatalf("the registry must hold %s then %s directly before the iOS WhatsApp parsers (at %d, %d, %d)", want[0].name, want[1].name, first, second, iosFirst)
	}
	for _, w := range want {
		idx := slices.IndexFunc(all, func(p parse.Parser) bool { return p.Meta().Name == w.name })
		if idx < 0 {
			t.Errorf("%s is missing from the registry", w.name)
			continue
		}
		m := all[idx].Meta()
		var roles, types []string
		for _, in := range m.Inputs {
			roles = append(roles, in.Role)
		}
		for _, e := range m.Emits {
			types = append(types, e.Type)
		}
		if !slices.Equal(roles, []string{"db", "wal", "journal"}) {
			t.Errorf("%s: roles %v, want db/wal/journal", w.name, roles)
		}
		if !slices.Equal(types, w.types) {
			t.Errorf("%s: emits %v, want exactly %v", w.name, types, w.types)
		}
	}
}

// TestIOSWhatsAppParsersReadCompanionRolesAndEmitTheirTypes pins what plan 4I2 promises about the three iOS WhatsApp
// parsers: the roles they read (the database, its WAL and journal, and the optional container metadata plist), the one
// type each emits and their place as one consecutive block (chats, calls, contacts: ruling 4I2-R1).
func TestIOSWhatsAppParsersReadCompanionRolesAndEmitTheirTypes(t *testing.T) {
	want := []struct{ name, typ string }{
		{"ios.whatsapp.chats", "message"},
		{"ios.whatsapp.calls", "call"},
		{"ios.whatsapp.contacts", "contact"},
	}
	all := All()
	if len(all) < len(want) {
		t.Fatalf("the registry holds %d parsers", len(all))
	}
	start := slices.IndexFunc(all, func(p parse.Parser) bool { return p.Meta().Name == want[0].name })
	if start < 0 || start+len(want) > len(all) {
		t.Fatalf("%s is not in the registry with room for the iOS WhatsApp block (index %d of %d)", want[0].name, start, len(all))
	}
	block := all[start : start+len(want)]
	for i, w := range want {
		m := block[i].Meta()
		if m.Name != w.name {
			t.Fatalf("registry position %d of the iOS WhatsApp block is %s, want %s", i, m.Name, w.name)
		}
		var roles, types []string
		required := map[string]bool{}
		for _, in := range m.Inputs {
			roles = append(roles, in.Role)
			required[in.Role] = in.Required
		}
		for _, e := range m.Emits {
			types = append(types, e.Type)
		}
		if !slices.Equal(roles, []string{"db", "wal", "journal", "container_meta"}) {
			t.Errorf("%s: roles %v, want db/wal/journal/container_meta", w.name, roles)
		}
		if !required["db"] || required["wal"] || required["journal"] || required["container_meta"] {
			t.Errorf("%s: only db is required, got %v", w.name, required)
		}
		if !slices.Equal(types, []string{w.typ}) {
			t.Errorf("%s: emits %v, want exactly [%s]", w.name, types, w.typ)
		}
	}
}

// TestCalendarParsersReadCompanionRolesAndEmitTheirType pins what plan 4I3 promises about the two calendar parsers
// (4I3-P1): each emits calendar_event at payload version 1 only, reads the database with its WAL and journal
// companions, and they stand next to each other in the order Android, iOS (a consecutive block found by name; later
// plans append after them).
func TestCalendarParsersReadCompanionRolesAndEmitTheirType(t *testing.T) {
	want := []string{"android.calendar", "ios.calendar"}
	all := All()
	at := -1
	for i, p := range all {
		if p.Meta().Name == want[0] {
			at = i
		}
	}
	if at < 0 || at+len(want) > len(all) {
		t.Fatalf("%s is not registered with %d parsers after it", want[0], len(want)-1)
	}
	block := all[at : at+len(want)]
	for i, name := range want {
		m := block[i].Meta()
		if m.Name != name {
			t.Fatalf("registry position %d after %s is %s, want %s", i, want[0], m.Name, name)
		}
		var roles []string
		for _, in := range m.Inputs {
			roles = append(roles, in.Role)
		}
		if !slices.Equal(roles, []string{"db", "wal", "journal"}) {
			t.Errorf("%s: roles %v, want db/wal/journal", name, roles)
		}
		if len(m.Emits) != 1 || m.Emits[0].Type != calendar.Type || m.Emits[0].PayloadVersion != 1 || calendar.PayloadVersion != 1 {
			t.Errorf("%s emits %+v, want exactly %s at payload version 1", name, m.Emits, calendar.Type)
		}
	}
}

// TestTelegramParserReadsCompanionRolesAndEmitsItsTypes pins what plan 4I4 promises about android.telegram (4I4-P1):
// it emits exactly message, call and contact at payload version 1 and reads cache4.db with its WAL and journal
// companions through two primary globs. It finds the parser by name: later parsers follow it in the registry.
func TestTelegramParserReadsCompanionRolesAndEmitsItsTypes(t *testing.T) {
	var m parse.Meta
	found := false
	for _, p := range All() {
		if p.Meta().Name == "android.telegram" {
			m, found = p.Meta(), true
		}
	}
	if !found {
		t.Fatal("android.telegram is not registered")
	}
	var roles []string
	for _, in := range m.Inputs {
		roles = append(roles, in.Role)
	}
	if !slices.Equal(roles, []string{"db", "wal", "journal"}) {
		t.Errorf("roles %v, want db/wal/journal", roles)
	}
	if len(m.Inputs) > 0 && len(m.Inputs[0].Globs) != 2 {
		t.Errorf("the db role has %d globs, want 2 (the primary account and the numbered accounts)", len(m.Inputs[0].Globs))
	}
	var types []string
	for _, e := range m.Emits {
		if e.PayloadVersion != 1 {
			t.Errorf("%s emits at payload version %d, want 1", e.Type, e.PayloadVersion)
		}
		types = append(types, e.Type)
	}
	slices.Sort(types)
	if want := []string{call.Type, contact.Type, message.Type}; !slices.Equal(types, want) {
		t.Errorf("emits %v, want exactly %v", types, want)
	}
}

// TestGoogleMessagesParserReadsCompanionRolesAndEmitsOneType pins what plan 4I5 promises about android.googlemessages
// (4I5-P1): it emits exactly message at payload version 1, reads bugle_db with its WAL and journal companions through
// two primary globs, claims messages and parts. It finds the parser by name: later parsers follow it in the registry.
func TestGoogleMessagesParserReadsCompanionRolesAndEmitsOneType(t *testing.T) {
	var m parse.Meta
	found := false
	for _, p := range All() {
		if p.Meta().Name == "android.googlemessages" {
			m, found = p.Meta(), true
		}
	}
	if !found {
		t.Fatal("android.googlemessages is not registered")
	}
	var roles []string
	for _, in := range m.Inputs {
		roles = append(roles, in.Role)
	}
	if !slices.Equal(roles, []string{"db", "wal", "journal"}) {
		t.Errorf("roles %v, want db/wal/journal", roles)
	}
	if len(m.Inputs) > 0 && len(m.Inputs[0].Globs) != 2 {
		t.Errorf("the db role has %d globs, want 2 (the Messages and the AOSP package)", len(m.Inputs[0].Globs))
	}
	if len(m.Emits) != 1 || m.Emits[0].Type != message.Type || m.Emits[0].PayloadVersion != 1 {
		t.Errorf("emits %+v, want exactly %s at payload version 1", m.Emits, message.Type)
	}
	var claims []string
	for _, c := range m.Claims {
		claims = append(claims, c.Table)
	}
	slices.Sort(claims)
	if want := []string{"messages", "parts"}; !slices.Equal(claims, want) {
		t.Errorf("claims %v, want %v", claims, want)
	}
}

// TestTelegramIOSParserReadsCompanionRolesAndEmitsItsTypes pins what plan 4I6 promises about ios.telegram (4I6-P1): it
// emits exactly message, call and contact at payload version 1, reads db_sqlite with its WAL and journal companions
// (roles db, wal, journal only) and claims t7 and (plan 4I6c, the message-index traces) t4 on the db role.
func TestTelegramIOSParserReadsCompanionRolesAndEmitsItsTypes(t *testing.T) {
	var m parse.Meta
	found := false
	for _, p := range All() {
		if p.Meta().Name == "ios.telegram" {
			m, found = p.Meta(), true
		}
	}
	if !found {
		t.Fatal("ios.telegram is not registered")
	}
	var roles []string
	for _, in := range m.Inputs {
		roles = append(roles, in.Role)
	}
	if !slices.Equal(roles, []string{"db", "wal", "journal"}) {
		t.Errorf("roles %v, want db/wal/journal only", roles)
	}
	var types []string
	for _, e := range m.Emits {
		if e.PayloadVersion != 1 {
			t.Errorf("%s emits at payload version %d, want 1", e.Type, e.PayloadVersion)
		}
		types = append(types, e.Type)
	}
	slices.Sort(types)
	if want := []string{call.Type, contact.Type, message.Type}; !slices.Equal(types, want) {
		t.Errorf("emits %v, want exactly %v", types, want)
	}
	var claims []string
	for _, c := range m.Claims {
		if c.Role != "db" {
			t.Errorf("claim %+v is not on the db role", c)
		}
		claims = append(claims, c.Table)
	}
	if want := []string{"t7", "t4", "ft41_content"}; !slices.Equal(claims, want) {
		t.Errorf("claims %v, want %v", claims, want)
	}
}

// TestOnlyTelegramIOSReadsResidue (plan 4I6d Task 11): ios.telegram alone declares residue mappings, one, of its text
// index, by the host's method.
func TestOnlyTelegramIOSReadsResidue(t *testing.T) {
	var got []string
	for _, p := range All() {
		if rm, ok := p.(parse.ResidueMapper); ok {
			for _, m := range rm.Residues() {
				got = append(got, p.Meta().Name+" "+m.Name+" "+m.Method)
			}
		}
	}
	if want := []string{"ios.telegram ft41 fts5-segment-residue"}; !slices.Equal(got, want) {
		t.Errorf("residue mappings %q, want %q", got, want)
	}
}
