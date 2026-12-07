package iostelegram_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// budgetRefusal says err is a refused budget the host names as one (plan 4I6c ruling T11c): it wraps parse.ErrBudget,
// which the host's failure reason and the hostile-input check (parsertest.HostileOK) both read, whichever reader
// refused (the postbox view, the job budget or the page reader).
func budgetRefusal(err error) bool {
	return errors.Is(err, parse.ErrBudget) && parsertest.HostileOK(err)
}

// budgetInput is an Input whose budget holds limit bytes.
func budgetInput(limit int64) *parse.Input {
	return &parse.Input{Budget: parse.NewBudget(limit).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}
}

// recordText is what a record states (its type, summary, body and payload; fmt prints maps in key order).
func recordText(r records.Record) string {
	return fmt.Sprint(r.Type, "|", r.Summary, "|", r.Body, "|", r.Payload)
}

// TestTelegramIOSFieldBudgetRefusalIsFatal (plan 4I6c ruling T11b, plan Global Constraint "a refused budget is fatal";
// withdraws 4I6b ruling T8b): a refused budget at any field read of ios.telegram is returned, wrapped with the read
// named, and the row gives no record: never undecided, never a note. Every byte limit from 0 up is tried for one row
// of each family of site (a message attribute read by find, a file's keys and its at list, media detail through the
// keyReader, entities, reactions, a poll's keys and its kn and rs field sites, the MediaId of an embedded medium, the
// about text and the t2 peer join): each run is the budget error with no record, or the record the open budget gives,
// or the one stated refusal, an entry the decoder stopped in (entry_state budget). Each named site must be the
// refused read at some limit. Then a join lookup the budget refuses (a t6, t7, t2, t14 or t18 lookup, the typed pass's
// live key lookup) is fatal too, never a lookup state or a note.
func TestTelegramIOSFieldBudgetRefusalIsFatal(t *testing.T) {
	version := []byte{0x19, 0, 0, 0}
	t7 := func(entry []byte) parse.Row { return fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), entry}} }
	message := func(entry []byte) func(in *parse.Input) ([]records.Record, error) {
		return func(in *parse.Input) ([]records.Record, error) {
			recs, errs := iostelegram.MapLiveRows(&fakeCtx{version: version, in: in}, []parse.Row{t7(entry)}, false)
			return recs[0], errs[0]
		}
	}
	attrs := func(a ...[]byte) []byte { return pbEntry(4, nil, "x", a, nil, nil) }
	media := func(m ...[]byte) []byte { return pbEntry(4, nil, "x", nil, m, nil) }
	mediaID := func(id int64) []byte { return pbBytes("i", cat(le32(0), le64(id))) }

	// the MediaId of an embedded medium: the ref (0, 700) is a t6 Reference to a t7 message embedding an image
	embedKey := msgKey(peerUser, 3)
	embedded := func(in *parse.Input) ([]records.Record, error) {
		m := &fakeCtx{version: version, in: in, match: func(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
			switch table {
			case "t6":
				return []parse.Row{fakeRow{table: "t6", cells: [][]byte{t6Key(700), t6Reference(peerUser, 3, 1700000003)}}}, nil
			case "t7":
				// media refs follow the media: a refusal there comes after the media were read whole
				entry := refEntry("", [][]byte{pbRoot(pbObj("TelegramMediaImage", mediaID(700)))}, [2]int64{0, 1}, [2]int64{0, 2})
				return []parse.Row{fakeRow{table: "t7", cells: [][]byte{embedKey, entry}}}, nil
			}
			return nil, errors.New("unexpected lookup")
		}}
		recs, errs := iostelegram.MapLiveRows(m, []parse.Row{fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), refEntry("x", nil, [2]int64{0, 700})}}}, false)
		return recs[0], errs[0]
	}
	// the about text: a TelegramUser t2 row whose t18 row holds a
	user := fakeRow{table: "t2", cells: [][]byte{{1}, pbRoot(pbObj("TelegramUser", pbI64("i", 1), pbStr("fn", "N")))}}
	about := func(in *parse.Input) ([]records.Record, error) {
		c := &aboutCtx{fakeCtx: &fakeCtx{version: version, in: in}, cached: func(int64) (parse.Row, bool, error) {
			return fakeRow{table: "t18", cells: [][]byte{{1}, pbRoot(pbObj("CachedUserData", pbStr("a", "about text")))}}, true, nil
		}}
		recs, errs := iostelegram.MapPeerRows(c, []parse.Row{user}, false)
		return recs[0], errs[0]
	}
	// the t2 peer join: a channel dialog whose t2 row is a TelegramChannel with a title
	channel := packed(2, 77)
	peerJoin := func(in *parse.Input) ([]records.Record, error) {
		c := &aboutCtx{fakeCtx: &fakeCtx{version: version, in: in, peers: func(int64) (parse.Row, bool, error) {
			return fakeRow{table: "t2", cells: [][]byte{{1}, pbRoot(pbObj("TelegramChannel", pbStr("t", "Fixture Channel")))}}, true, nil
		}}}
		row := fakeRow{table: "t7", cells: [][]byte{msgKey(channel, 7), pbEntry(0, nil, "x", nil, nil, nil)}}
		recs, errs := iostelegram.MapLiveRows(c, []parse.Row{row}, false)
		return recs[0], errs[0]
	}

	for _, c := range []struct {
		name  string
		run   func(in *parse.Input) ([]records.Record, error)
		sites []string // each must be named by the error at some limit
	}{
		{
			"message attribute (find)", message(attrs(pbRoot(pbObj("EditedMessageAttribute", pbI32("d", 1700000060), pbI32("h", 1))))),
			[]string{`EditedMessageAttribute`, `key "d"`, `key "h"`},
		},
		{
			"file keys and its at list (find, Elem)", message(media(fileWith(fileNameAttr(pbI32("t", 0), pbStr("fn", "a.txt"))))),
			[]string{`TelegramMediaFile detail`, `key "mt"`, `key "at"`, `element 0 of key "at"`, `key "fn"`},
		},
		{
			"media detail (keyReader)", message(media(pbRoot(pbObj("TelegramMediaImage", mediaID(5),
				pbArray("r", pbRep(10, 10, true)), pbI32("fl", 1))))),
			[]string{`TelegramMediaImage detail`, `key "i"`, `element 0 of key "r"`, `key "dx"`, `key "fl"`},
		},
		{
			"map venue (keyReader)", message(media(pbRoot(pbObj("TelegramMediaMap", pbDouble("la", 1.5), pbDouble("lo", 2.5),
				pbField("ve", postbox.TObject, pbObj("MapVenue", pbStr("ti", "Fixture Cafe"))))))),
			[]string{`TelegramMediaMap detail`, `key "ve"`, `key "ti"`},
		},
		{
			"entities", message(attrs(pbRoot(pbObj("TextEntitiesMessageAttribute", pbArray("entities",
				pbObj("MessageTextEntity", pbI32("start", 0), pbI32("end", 1), pbI32("_rawValue", 1))))))),
			[]string{`TextEntitiesMessageAttribute entities list`, `key "entities"`, `key "_rawValue"`, `key "end"`},
		},
		{
			"reactions", message(attrs(pbRoot(pbObj("ReactionsMessageAttribute", pbArray("r",
				pbObj("MessageReaction", pbI64("cfid", 7), pbI32("c", 1), pbI32("cord", 2))), pbField("vl", postbox.TBool, []byte{1}))))),
			[]string{`ReactionsMessageAttribute r list`, `key "cord"`, `key "cfid"`, `key "vl"`},
		},
		{
			"poll keys and field sites", message(media(pollRoot(900, pbI32("pb", 1), pollKind(0, 1), pbStr("t", "Q?"),
				pbArray("os", pollOption("Yes", []byte{1})), pollResults(pbI32("t", 3), pbArray("v", pollVoters([]byte{1}, pbI32("c", 3))))))),
			[]string{`TelegramMediaPoll detail`, `key "pb"`, `key "kn"`, `key "_v"`, `key "rs"`, `key "os"`, `key "v"`, `key "c"`},
		},
		// path "media_refs": the embedding entry refused after its media were read whole is fatal too (T11b fix round 1, M1);
		// a refusal of the row's own entry is its stated entry_state budget, never an error
		{"embedded MediaId", embedded, []string{`embedded medium`, `key "i"`, `embedding entry`, `(path "media_refs")`}},
		{"about", about, []string{`t18`, `about read`, `key "a"`}},
		{"t2 peer join", peerJoin, []string{`t2 row of peer`, `key "t"`}},
	} {
		open, err := c.run(budgetInput(1 << 24))
		if err != nil || len(open) != 1 {
			t.Fatalf("%s: open budget: %v, %d records", c.name, err, len(open))
		}
		want := recordText(open[0])
		named := map[string]bool{}
		const maxLimit = 1 << 14
		held := false
		for limit := int64(0); limit <= maxLimit && !held; limit++ {
			recs, err := c.run(budgetInput(limit))
			if err != nil {
				if !budgetRefusal(err) || len(recs) != 0 {
					t.Errorf("%s, limit %d: error %v, %d records; want a budget error and none", c.name, limit, err, len(recs))
				}
				for _, s := range c.sites {
					named[s] = named[s] || strings.Contains(err.Error(), s)
				}
				continue
			}
			if len(recs) != 1 {
				t.Errorf("%s, limit %d: %d records", c.name, limit, len(recs))
				continue
			}
			if rawOf(recs[0])["entry_state"] == "budget" {
				continue // the one stated refusal: the entry itself was not read whole (4I6b, out of plan 4I6c ruling T11b)
			}
			if got := recordText(recs[0]); got != want {
				t.Errorf("%s, limit %d: a refusal changed the record:\n got %s\nwant %s", c.name, limit, got, want)
			}
			if limit == maxLimit {
				break
			}
		}
		for _, s := range c.sites {
			if !named[s] {
				t.Errorf("%s: no limit refused the read naming %s: the check proves nothing for it", c.name, s)
			}
		}
	}

	// a join lookup the budget refuses is fatal: the error, no record, no lookup note
	refused := func(what string) error { return fmt.Errorf("%s: %w", what, parse.ErrBudget) }
	ref := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), refEntry("x", nil, [2]int64{0, 700})}}
	for _, c := range []struct {
		name, site string
		run        func() ([]records.Record, [][2]string, error)
	}{
		{"t6 lookup", "t6", func() ([]records.Record, [][2]string, error) {
			m := &fakeCtx{version: version, match: func(string, string, parse.JoinKey) ([]parse.Row, error) { return nil, refused("t6.key") }}
			recs, errs := iostelegram.MapLiveRows(m, []parse.Row{ref}, false)
			return recs[0], m.notes, errs[0]
		}},
		{"t7 embedding lookup", "t7", func() ([]records.Record, [][2]string, error) {
			m := &fakeCtx{version: version, match: func(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
				if table == "t6" {
					return []parse.Row{fakeRow{table: "t6", cells: [][]byte{t6Key(700), t6Reference(peerUser, 3, 1700000003)}}}, nil
				}
				return nil, fmt.Errorf("t7.key: %w", sqlitefile.ErrBudget)
			}}
			recs, errs := iostelegram.MapLiveRows(m, []parse.Row{ref}, false)
			return recs[0], m.notes, errs[0]
		}},
		{"t2 Get", "t2", func() ([]records.Record, [][2]string, error) {
			m := &aboutCtx{fakeCtx: &fakeCtx{
				version: version, peers: func(int64) (parse.Row, bool, error) { return nil, false, refused("t2") },
				reads: func(int64) (parse.Row, bool, error) { return nil, false, nil },
			}} // t14: no row
			recs, errs := iostelegram.MapLiveRows(m, []parse.Row{fakeRow{table: "t7", cells: [][]byte{msgKey(channel, 7), pbEntry(0, nil, "x", nil, nil, nil)}}}, false)
			return recs[0], m.notes, errs[0]
		}},
		{"t14 Get", "t14", func() ([]records.Record, [][2]string, error) {
			m := &fakeCtx{version: version, reads: func(int64) (parse.Row, bool, error) { return nil, false, refused("t14") }}
			recs, errs := iostelegram.MapLiveRows(m, []parse.Row{t7(pbEntry(0, nil, "x", nil, nil, nil))}, false)
			return recs[0], m.notes, errs[0]
		}},
		{"t18 Get", "t18", func() ([]records.Record, [][2]string, error) {
			m := &aboutCtx{fakeCtx: &fakeCtx{version: version}, cached: func(int64) (parse.Row, bool, error) { return nil, false, refused("t18") }}
			recs, errs := iostelegram.MapPeerRows(m, []parse.Row{user}, false)
			return recs[0], m.notes, errs[0]
		}},
		{"live key lookup (typed pass)", "live t7", func() ([]records.Record, [][2]string, error) {
			m := &fakeCtx{version: version, match: func(string, string, parse.JoinKey) ([]parse.Row, error) { return nil, refused("t7.key") }}
			recs, errs := iostelegram.MapRecoveredRows(m, []parse.Row{t7(pbEntry(0, nil, "x", nil, nil, nil))})
			return recs[0], m.notes, errs[0]
		}},
	} {
		recs, notes, err := c.run()
		if !budgetRefusal(err) || !strings.Contains(err.Error(), c.site) || len(recs) != 0 {
			t.Errorf("%s: error %v, %d records; want a budget error naming %s and none", c.name, err, len(recs), c.site)
		}
		for _, n := range notes {
			if strings.HasSuffix(n[0], "_undecided") || strings.HasPrefix(n[0], "live_key_undecided") {
				t.Errorf("%s: note %q; the refusal is fatal, not a note", c.name, n)
			}
		}
	}
}

// TestTelegramIOSFieldRefusalIsABudgetFailure (plan 4I6c ruling T11c): the postbox view refuses with its own sentinel
// (postbox.ErrNoBudget), which does not wrap parse.ErrBudget; the fatal error of a refused field read wraps both, so
// the host gives the memory-budget reason (raise --mem-budget), never "parser failed", the hostile-input check accepts
// it, and the decoder's sentinel stays visible.
func TestTelegramIOSFieldRefusalIsABudgetFailure(t *testing.T) {
	entry := pbEntry(4, nil, "x", [][]byte{pbRoot(pbObj("EditedMessageAttribute", pbI32("d", 1700000060)))}, nil, nil)
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), entry}}
	for limit := int64(0); limit <= 1<<14; limit++ {
		recs, errs := iostelegram.MapLiveRows(&fakeCtx{version: []byte{0x19, 0, 0, 0}, in: budgetInput(limit)}, []parse.Row{row}, false)
		err := errs[0]
		if err == nil || !strings.Contains(err.Error(), `key "d"`) {
			continue
		}
		if !errors.Is(err, parse.ErrBudget) || !errors.Is(err, postbox.ErrNoBudget) || !parsertest.HostileOK(err) {
			t.Errorf("limit %d: %v: want parse.ErrBudget and postbox.ErrNoBudget, a hostile-input error", limit, err)
		}
		if len(recs[0]) != 0 {
			t.Errorf("limit %d: %d records beside the fatal error", limit, len(recs[0]))
		}
		return
	}
	t.Fatal("no limit refused the read of key d")
}
