package iostelegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// Identity of the parser (plan P1).
const (
	Name    = "ios.telegram"
	Version = "1.4.1"
)

// The Postbox tables the parser names (design 6, rulings B9, F12): rows are read from tableMeta (key 1 only),
// tablePeers, tableMedia (plan 4I6b Task 6: by key for a media ref, and stepped over for t6_unreferenced),
// tableMessages, tableReadState (plan 4I6b Task 10: by the packed peer, a message's read state), tableCachedPeer (plan
// 4I6c Task 11: by the packed user, its about text) and tableContacts; tableIndex is counted by Parse and read only as
// the recovered rows the typed pass hands its mapping (plan 4I6c); tableText is only looked for by Parse; the typed pass
// checks its definition and reads tableTextContent, its content table (plan 4I6d). The two tables that hold key material
// are never named here.
const (
	tableMeta       = "t0"
	tablePeers      = "t2"
	tableMessages   = "t7"
	tableContacts   = "t16"
	tableMedia      = "t6"
	tableIndex      = "t4"
	tableReadState  = "t14"
	tableCachedPeer = "t18"
	tableText       = "ft41"

	tableTextContent = tableText + "_content"
	tableTextData    = tableText + "_data"
	tableTextConfig  = tableText + "_config"
)

// The errors of Parse at the app path, wrapped with %w (plan "Parse errors").
var (
	ErrEncryptedStore     = errors.New("ios.telegram: the Postbox store is SQLCipher-encrypted (plaintext header): this program cannot decrypt it")
	ErrHeaderUndecided    = errors.New("ios.telegram: header undecided: the store header is neither plaintext SQLite nor the SQLCipher plaintext-header shape")
	ErrNotSQLite          = errors.New("ios.telegram: not a SQLite file at the Telegram path")
	ErrNoMessageTable     = errors.New("ios.telegram: no Postbox message table at the Telegram path")
	ErrSignatureMismatch  = errors.New("ios.telegram: a Postbox table differs from the pinned definition")
	ErrUnsupportedVersion = errors.New("ios.telegram: Postbox version other than 25")
	ErrVersionUndecided   = errors.New("ios.telegram: Postbox version undecided")
	// ErrSignatureUndecided says a table of the signature could not be read, or the message table was not found in a
	// schema read in part: whether the store is a Postbox store is unknown, never "absent".
	ErrSignatureUndecided = errors.New("ios.telegram: the Postbox signature is undecided")
)

// The reasons of Probe (byte-exact, plan "Probe reasons"). The Telegram wording is used only at the app path (B6).
const (
	reasonEncryptedHint    = "Telegram Postbox store looks encrypted (no SQLite header, high entropy): this program cannot decrypt it"
	reasonNotSQLite        = "not a SQLite file at the Telegram path"
	reasonCompanionOnly    = "the main file is not a database but a -wal or -journal companion exists"
	reasonHeaderDeferred   = "store header checked at parse time: the main file holds no page 1 and a -wal companion is present"
	reasonSchemaDeferred   = "schema checked at parse time: a -wal or -journal companion is present"
	reasonNoMessageTable   = "no Postbox message table at the Telegram path"
	reasonVersionUndecided = "Postbox version undecided"
	reasonNotSQLiteOther   = "not an SQLite database"
	reasonNotTelegram      = "not a Telegram Postbox store"
	reasonSchemaPart       = "the schema could not be read whole and the Postbox tables were not all found in what was read"
)

func reasonEncrypted(reserve int) string {
	return "Telegram Postbox store is SQLCipher-encrypted (plaintext header, reserve " + strconv.Itoa(reserve) + "): this program cannot decrypt it"
}

// undecidedDetail is the cause of an undecided gate result (plan 4I6b Task 1, G6): the failed rules when there are
// some, else the main/WAL disagreement for a result of both images, else the missing page-1 image.
func undecidedDetail(g gateResult) string {
	switch {
	case len(g.Failed) > 0:
		return "failed: " + strings.Join(g.Failed, ",")
	case g.Disagree || g.Source == sourceMainWAL:
		return "the main file's page 1 and the WAL's newest committed page 1 disagree"
	}
	return "no page-1 image"
}

func reasonUndecided(g gateResult) string {
	return "header undecided: the store header is neither plaintext SQLite nor the SQLCipher plaintext-header shape (" +
		undecidedDetail(g) + ")"
}

func reasonNotPlaintext(v verdict) string {
	return "not a plaintext SQLite database (header " + string(v) + ")"
}

func reasonDiffers(table, why string) string {
	return "Postbox table " + table + " differs from the pinned definition: " + why
}

func reasonUnreadable(table string) string { return "Postbox table " + table + " could not be read" }

func reasonVersion(v int32) string {
	return "Postbox version " + strconv.FormatInt(int64(v), 10) + "; only " + strconv.Itoa(postboxVersionRead) + " is read"
}

// Parser is the ios.telegram parser. It holds no state.
type Parser struct{}

// Meta describes the parser (design 9.1, ruling B3): the two primary globs end in db_sqlite, so a -wal, -journal or
// -shm file is never a primary; -shm has no role (never read) and the container metadata no role either (Parse finds
// it with one Lookup at the exact path).
func (Parser) Meta() parse.Meta {
	return parse.Meta{
		Name: Name, Version: Version, Title: "iOS Telegram messages, calls and contacts (Postbox db_sqlite)",
		Platforms: []string{parse.PlatformIOS},
		Emits: []parse.Emit{
			{Type: message.Type, PayloadVersion: message.PayloadVersion},
			{Type: call.Type, PayloadVersion: call.PayloadVersion},
			{Type: contact.Type, PayloadVersion: contact.PayloadVersion},
		},
		Claims: claimsOf(ClaimableTables()),
		Inputs: []parse.InputSpec{
			{Role: "db", Required: true, Globs: []string{
				appGroupRoot + "*/" + dataDir + accountPrefix + "*" + storeTail,
				"ios:" + domainTelegram + "/" + dataDir + accountPrefix + "*" + storeTail,
			}},
			{Role: "wal", Companions: []string{"-wal"}},
			{Role: "journal", Companions: []string{"-journal"}},
		},
	}
}

// Mappings are the typed pass's mappings (plan P7, P8, P10, ruling B4; plan 4I6c design 6.3.2): the t7 mapping with
// no env (a recovered row joins nothing), the t4 mapping (message-index traces) and the ft41_content mapping (plan 4I6d
// design 6.5: named unmapped rows), sharing one store check, which on the first row of any gates the live view, checks
// the table signature, the version and the definitions of t4 and the text index on a second view of it (plan 4I6b Task 1)
// and reads the version.
func (Parser) Mappings() []parse.TableMapping {
	sc := newStoreCheck(nil)
	return []parse.TableMapping{messageMapping(nil, newTypeTable(), newSiteTable(), sc), indexMapping(sc), contentMapping(sc)}
}

// refusal is a Probe answer that refuses: loud at the app path (the given status), not-applicable elsewhere.
func refusal(app bool, status, reason string) parse.Applicability {
	if !app {
		status = parse.NotApplicable
	}
	return parse.Applicability{Status: status, Reason: reason}
}

// gateReason is the Probe answer of a verdict that is not plaintext (design 5, 9.2, rulings B6, Q4): at the app path
// encrypted for encrypted and encrypted-hint, unsupported-schema for undecided and not-sqlite; elsewhere
// not-applicable with a reason that names no app.
func gateReason(app, companion bool, g gateResult) parse.Applicability {
	if !app {
		if g.Verdict == vNotSQLite {
			return refusal(false, "", reasonNotSQLiteOther)
		}
		return refusal(false, "", reasonNotPlaintext(g.Verdict))
	}
	switch g.Verdict {
	case vEncrypted:
		return parse.Applicability{Status: parse.Encrypted, Reason: reasonEncrypted(g.Reserved)}
	case vEncryptedHint:
		return parse.Applicability{Status: parse.Encrypted, Reason: reasonEncryptedHint}
	case vUndecided:
		return parse.Applicability{Status: parse.UnsupportedSchema, Reason: reasonUndecided(g)}
	}
	if companion {
		return parse.Applicability{Status: parse.UnsupportedSchema, Reason: reasonCompanionOnly}
	}
	return parse.Applicability{Status: parse.UnsupportedSchema, Reason: reasonNotSQLite}
}

// Probe decides from the main file only (design 9.2, P6, rulings B6-B8, PL1). The gate runs first, before any open:
// a main file without page 1 beside a -wal defers the header to Parse (B8); a verdict that is not plaintext refuses by
// place. With a -wal or -journal companion the main file's schema and version prove nothing, so they are deferred to
// Parse. Otherwise the main file is opened and the signature, then the version are checked (I1). The container label
// is never read here (Q10).
func (Parser) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	if in == nil || in.Primary.R == nil {
		return parse.Applicability{}, rowrun.ErrNilInput
	}
	if err := ctx.Err(); err != nil {
		return parse.Applicability{}, err
	}
	app := classifyPlace(in.Primary.Logical).app()
	_, wal := in.Artifacts["wal"]
	_, journal := in.Artifacts["journal"]
	g, page1, err := gateMain(in.Primary.R, in.Primary.Size)
	if err != nil {
		return parse.Applicability{}, err
	}
	if !page1 && wal {
		return parse.Applicability{Status: parse.Applicable, Reason: reasonHeaderDeferred}, nil
	}
	if g.Verdict != vPlaintext {
		return gateReason(app, wal || journal, g), nil
	}
	if wal || journal {
		return parse.Applicability{Status: parse.Applicable, Reason: reasonSchemaDeferred}, nil
	}
	main := sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size}
	db, err := sqlitedb.Open(ctx, main, in.Budget)
	if err != nil {
		return parse.Applicability{}, err
	}
	defer db.Release()
	sv, err := checkStore(ctx, db, censusPartial(ctx, main, in.Budget))
	if err != nil {
		return parse.Applicability{}, err
	}
	if sv.Reason != "" {
		return refusal(app, parse.UnsupportedSchema, sv.reason(app)), nil
	}
	return parse.Applicability{Status: parse.Applicable}, nil
}

// notApplicable states, away from the app path, that the live view is not applicable in rowrun's form (note
// not_applicable, warning sqlite:schema) and maps nothing.
func notApplicable(ctx context.Context, out parse.Emitter, reason string) error {
	out.Note("not_applicable", reason)
	return out.Warn(ctx, "sqlite:schema", "not applicable at parse time: "+reason)
}

// gateError is the Parse error of a verdict that is not plaintext at the app path.
func gateError(g gateResult) error {
	switch g.Verdict {
	case vEncrypted:
		return fmt.Errorf("%w (reserve %d)", ErrEncryptedStore, g.Reserved)
	case vEncryptedHint:
		return fmt.Errorf("%w (no SQLite header, high entropy)", ErrEncryptedStore)
	case vUndecided:
		return fmt.Errorf("%w (%s)", ErrHeaderUndecided, undecidedDetail(g))
	}
	return ErrNotSQLite
}

// Parse gates the live view before anything opens it (P6, B7, B8, PL4) and states the verdict; a verdict that is not
// plaintext is the matching error at the app path and rowrun's not-applicable form elsewhere. Then it opens the live
// view, checks the signature and the version (the app path's errors, elsewhere not-applicable), labels the store
// (P11), scans the t16 keys once (ruling B2), states the store in notes (place, account, version, label, census, the
// contacts state) and runs the t7 mapping, then the t2 mapping, then (plan 4I6b Task 6, B2) one step over t6 that
// emits no record, through the counting emitter (P13), whose counts it states last with t6_unreferenced.
func (Parser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	_, err := parseStore(ctx, in, out)
	return err
}

// parseStore is Parse, returning the env of the run (nil when no mapping ran) for the work counters.
func parseStore(ctx context.Context, in *parse.Input, out parse.Emitter) (*env, error) {
	return parseStoreWith(ctx, in, out, parseOpts{mediaCap: defaultMediaCap})
}

// parseOpts are the knobs of one Parse: the entry cap of the media and embedding caches and, for the tests only, the
// budget of the set of named media keys (nil: the job's).
type parseOpts struct {
	mediaCap  int
	refBudget postbox.Budget
}

// parseStoreWith is parseStore with the given options.
func parseStoreWith(ctx context.Context, in *parse.Input, out parse.Emitter, opts parseOpts) (*env, error) {
	if in == nil || out == nil || in.Primary.R == nil {
		return nil, rowrun.ErrNilInput
	}
	files, err := filesOf(in)
	if err != nil {
		return nil, err
	}
	p := classifyPlace(in.Primary.Logical)
	g, err := gateLive(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Name, err)
	}
	writeGateNotes(out, g)
	if g.Verdict != vPlaintext {
		if p.app() {
			return nil, gateError(g)
		}
		return nil, notApplicable(ctx, out, gateReason(false, false, g).Reason)
	}
	out.Note("place", p.note())
	out.Note("account", p.accountNote())
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Name, err)
	}
	rep, err := census.Take(ctx, files, in.Budget, countSpecs())
	if err != nil {
		db.Release()
		return nil, fmt.Errorf("%s: %w", Name, err)
	}
	sv, err := checkStore(ctx, db, func() (bool, error) { return rep.SchemaSkipped > 0, nil })
	switch {
	case err != nil:
		db.Release()
		return nil, fmt.Errorf("%s: %w", Name, err)
	case sv.Reason != "" && p.app():
		db.Release()
		return nil, sv.Err
	case sv.Reason != "":
		db.Release()
		return nil, notApplicable(ctx, out, sv.reason(false))
	}
	var bud postbox.Budget
	if in.Budget != nil {
		bud = in.Budget
	}
	// the t16 keys, scanned once before the mappings run (ruling B2)
	keys, cstate, err := scanContacts(ctx, db, bud)
	var media, reads, readsWhy, about, aboutWhy string
	if err == nil {
		// whether t6 can be stepped over (B2): present, absent, or neither decided; and whether t14 has the pinned
		// definition, so that a Get by rowid reads it (ruling F8)
		if media, err = mediaTableState(ctx, db, rep); err == nil {
			reads, readsWhy, err = readTableState(ctx, db, rep)
		}
		if err == nil {
			// and whether t18 has it, for the about text of each contact (design 6.7)
			about, aboutWhy, err = intTableState(ctx, db, rep, aboutTablePinned())
		}
		if err != nil {
			keys.release()
		}
	}
	db.Release()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Name, err)
	}
	defer keys.release() // the key set's charges are freed after the run
	cstate = contactsStateOf(cstate, rep)
	out.Note("postbox_version", strconv.FormatInt(int64(sv.Version), 10))
	l, err := labelOf(in, p)
	if err != nil {
		return nil, err
	}
	l.note(out)
	writeCensusNotes(out, rep)
	e := newEnv(p.accountNote(), bud, opts.mediaCap)
	defer e.release() // the caches' charges are freed after the run
	e.schemaPartial = rep.SchemaSkipped > 0
	e.readsState = reads
	if readsWhy != "" {
		e.readNoted = true
		out.Note(noteReadLookupUndecided, readsWhy)
	}
	if about == noTable {
		about = aboutNoTable
	}
	e.aboutState = about
	if aboutWhy != "" {
		e.aboutNoted = true
		out.Note(noteAboutLookupUndecided, aboutWhy)
	}
	if opts.refBudget != nil {
		e.refKeys = newRefSet(opts.refBudget)
	}
	e.contacts, e.contactsState = keys, cstate
	if keys != nil {
		e.stats.contactKeyBad = keys.malformed
	}
	if cstate != "" {
		out.Note("contacts", cstate)
	}
	if cstate == contactsUndecided {
		reason := "telegram-ios-contacts-undecided: " + tableContacts + ": the contact key scan may have missed keys, so contact_row is undecided for every contact"
		if err := out.Warn(ctx, "sqlite:table="+tableContacts, reason); err != nil {
			return nil, err
		}
	}
	ce := newCountingEmitter(out, &e.stats)
	tab, sc := newTypeTable(), newStoreCheck(in)
	steps := []rowrun.Step{{Mapping: messageMapping(e, tab, newSiteTable(), sc)}, {Mapping: peerMapping(e, tab, sc)}}
	if media == mediaPresent {
		// after the message step, which collected the named t6 keys (B2); it emits no record
		steps = append(steps, rowrun.Step{Mapping: mediaTableMapping(e, sc), Optional: true})
	}
	if _, err := rowrun.Run(ctx, in, ce, steps); err != nil {
		return e, fmt.Errorf("%s: %w", Name, err)
	}
	switch media {
	case mediaPresent:
		e.unreferencedNotes(out, rep)
	case mediaUndecided:
		out.Note(noteT6Unreferenced, noteUndecided)
	}
	return e, ce.finish(ctx)
}

// contactsStateOf is the state of the t16 lookup (ruling B2): the scan's, made undecided when the census's own walk of
// t16 lost pages or cells (a reader that capped its warnings could hide a loss from the scan), or when the scan found
// no t16 but the census saw one or read the schema in part (the table may be among the lost entries: unknown is
// never absent).
func contactsStateOf(scan string, rep census.Report) string {
	for _, c := range rep.Counts {
		if c.Table != tableContacts {
			continue
		}
		switch {
		case scan == "" && c.Unreadable != "":
			return contactsUndecided
		case scan == contactsAbsent && (c.Present || c.Unreadable != ""):
			return contactsUndecided
		}
	}
	if scan == contactsAbsent && rep.SchemaSkipped > 0 {
		return contactsUndecided
	}
	return scan
}
