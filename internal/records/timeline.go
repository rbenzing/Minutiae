package records

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
)

// EventKind names a kind of event: the main event of a record ({false, ""}) or one of its named times.
type EventKind struct {
	Named bool
	Kind  string // the named time's kind; "" for the main event
}

// TimelineQuery selects the events of a timeline.
type TimelineQuery struct {
	Records  Filter      // selects records as for List; Text must be nil
	From, To *time.Time  // [From, To) on the event's instant; only for placed events
	Kinds    []EventKind // empty = every kind
	Unplaced bool        // list the events of unknown zone (basis local-unknown) instead of the placed ones
}

// Event is one time of one record.
type Event struct {
	Row   Row // the record, as List returns it
	Named bool
	Kind  string // the named time's kind; "" for the main event
	Time  Time
	End   *Time // the main event's end (the record's TSEnd); nil for a named event
}

// TimelineResult is one page of a timeline.
type TimelineResult struct {
	Events     []Event
	NextCursor string // "" = no further page
}

// ErrTooManyKinds: the case holds more kinds of named time than a timeline of every kind reads.
var ErrTooManyKinds = errors.New("records: more kinds of time than a timeline reads")

// maxKinds bounds the kinds a timeline of every kind discovers, and so the streams one page reads.
const maxKinds = 256

// The bases of placed and unplaced events.
const (
	placedBases   = " IN ('utc','local-offset')"
	unplacedBases = " = 'local-unknown'"
)

// eventRank orders the events of one record at one time: the main event first, then the named ones by kind.
type eventRank struct {
	named bool
	kind  string
}

func cmpRank(a, b eventRank) int {
	if a.named != b.named {
		if !a.named {
			return -1
		}
		return 1
	}
	return strings.Compare(a.kind, b.kind)
}

func (e Event) rank() eventRank { return eventRank{e.Named, e.Kind} }

// cmpEvent is the ascending timeline order: (ts, record id, rank).
func cmpEvent(a, b Event) int {
	if c := cmp.Compare(a.Time.T.UnixMicro(), b.Time.T.UnixMicro()); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Row.ID, b.Row.ID); c != 0 {
		return c
	}
	return cmpRank(a.rank(), b.rank())
}

// check validates what the query says without reading the case.
func (q TimelineQuery) check() error {
	if q.Records.Text != nil {
		return invalidFilter("a timeline takes no text query")
	}
	if q.Unplaced && (q.From != nil || q.To != nil) {
		return invalidFilter("a time of unknown zone cannot be compared with a time window")
	}
	for _, b := range []struct {
		name string
		t    *time.Time
	}{{"From", q.From}, {"To", q.To}} {
		if b.t != nil {
			if _, err := microsOf(b.name, *b.t); err != nil {
				return err
			}
		}
	}
	if len(q.Kinds) > maxInList {
		return invalidFilter("a timeline names at most %d kinds", maxInList)
	}
	for _, k := range q.Kinds {
		switch {
		case !k.Named && k.Kind != "":
			return invalidFilter("the main event has no kind")
		case k.Named && !kindRE.MatchString(k.Kind):
			return invalidFilter("%q is not a time kind ([a-z][a-z0-9_]{1,31})", clip(k.Kind))
		}
	}
	_, err := q.Records.compile(false)
	return err
}

// fingerprint identifies a timeline: its case, record filter, window, kinds, zone and direction.
func (q TimelineQuery) fingerprint(caseID string, desc bool) string {
	micros := func(t *time.Time) *int64 {
		if t == nil {
			return nil
		}
		us, _ := unixMicros(*t) // check has made sure it fits
		return &us
	}
	var kinds []string
	for _, k := range q.Kinds {
		if k.Named {
			kinds = append(kinds, "n:"+k.Kind)
		} else {
			kinds = append(kinds, "")
		}
	}
	canon := struct {
		Records  string
		From, To *int64
		Kinds    []string
		Unplaced bool
	}{q.Records.fingerprint(caseID, desc), micros(q.From), micros(q.To), uniqSorted(kinds), q.Unplaced}
	b, err := json.Marshal(canon)
	if err != nil { // cannot happen: strings, integers and booleans
		panic(fmt.Sprintf("records: fingerprint timeline: %v", err))
	}
	sum := sha256.Sum256(append([]byte("timeline\x00"), b...))
	return hex.EncodeToString(sum[:fingerprintLen/2])
}

// eventPosition returns the decoded cursor of the page, nil for the first page.
func (p Page) eventPosition(fp string) (*eventCursor, error) {
	if p.Cursor == "" {
		return nil, nil
	}
	c, err := decodeEventCursor(p.Cursor)
	if err != nil {
		return nil, err
	}
	if (c.D == 1) != p.Desc {
		return nil, fmt.Errorf("%w: the cursor belongs to the other direction", ErrBadCursor)
	}
	if c.F != fp {
		return nil, fmt.Errorf("%w: the cursor belongs to another timeline or case", ErrBadCursor)
	}
	return &c, nil
}

// Timeline returns one page of the events of the records q selects: every main time and every named time, in the
// order (ts, record id, main event first then named events by kind), or the exact reverse with Page.Desc. The placed
// events (a known instant) and the unplaced ones (local-unknown: a wall clock only) are never listed together. Pages
// are keyset pages: across the pages of an unchanged database every event appears exactly once, whatever the page
// size, with tied times. A cursor is bound to its case, query and direction; any other use is ErrBadCursor.
//
// A page reads one index-ordered stream of main times and one per named kind, each at most limit+1 rows after the
// cursor, and merges them: its cost never includes a sort of the case's events.
func (r *Reader) Timeline(ctx context.Context, q TimelineQuery, p Page) (TimelineResult, error) {
	if err := q.check(); err != nil {
		return TimelineResult{}, err
	}
	limit, err := p.limit()
	if err != nil {
		return TimelineResult{}, err
	}
	fp := q.fingerprint(r.caseIdentity(), p.Desc)
	cur, err := p.eventPosition(fp)
	if err != nil {
		return TimelineResult{}, err
	}
	var res TimelineResult
	err = r.readTx(ctx, false, func(h evidence.ReadHandle) error {
		have, err := hasSuperseded(ctx, h)
		if err != nil {
			return err
		}
		main, kinds, err := timelineKinds(ctx, h, q.Kinds)
		if err != nil {
			return err
		}
		qs, err := q.streams(main, kinds, have, p.Desc)
		if err != nil {
			return err
		}
		var all []Event
		for _, s := range qs { // one open Rows at a time
			if err := r.collectEvents(ctx, h, s, s.build(cur), limit+1, &all); err != nil {
				return err
			}
		}
		slices.SortFunc(all, func(a, b Event) int {
			if p.Desc {
				return cmpEvent(b, a)
			}
			return cmpEvent(a, b)
		})
		if len(all) > limit {
			all = all[:limit]
			c := cursorAt(all[limit-1], p.Desc, fp)
			res.NextCursor = c.encode()
		}
		res.Events = all
		return nil
	})
	if err != nil {
		return TimelineResult{}, err
	}
	return res, nil
}

// eachEventChunk is how many events EachEvent reads from one stream at a time.
var eachEventChunk = 256

// EachEvent calls fn for every event of the timeline of q, in order (newest first when desc), inside one read
// transaction, so the walk sees one state of the case. Each stream is read in chunks from its own position: every row
// is read once, and memory holds at most a chunk per stream. An error from fn stops the walk and is returned.
func (r *Reader) EachEvent(ctx context.Context, q TimelineQuery, desc bool, fn func(Event) error) error {
	if err := q.check(); err != nil {
		return err
	}
	return r.readTx(ctx, false, func(h evidence.ReadHandle) error {
		have, err := hasSuperseded(ctx, h)
		if err != nil {
			return err
		}
		main, kinds, err := timelineKinds(ctx, h, q.Kinds)
		if err != nil {
			return err
		}
		ss, err := q.streams(main, kinds, have, desc)
		if err != nil {
			return err
		}
		type source struct {
			s    eventStream
			buf  []Event
			at   int
			cur  *eventCursor // the last event read from s
			done bool         // s has no events after buf
		}
		srcs := make([]*source, len(ss))
		for i, s := range ss {
			srcs[i] = &source{s: s}
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			var next *source
			for _, src := range srcs {
				if src.at == len(src.buf) && !src.done {
					src.buf, src.at = src.buf[:0], 0
					if err := r.collectEvents(ctx, h, src.s, src.s.build(src.cur), eachEventChunk, &src.buf); err != nil {
						return err
					}
					src.done = len(src.buf) < eachEventChunk
					if len(src.buf) > 0 {
						c := cursorAt(src.buf[len(src.buf)-1], desc, "")
						src.cur = &c
					}
				}
				if src.at == len(src.buf) {
					continue
				}
				if next == nil {
					next = src
					continue
				}
				c := cmpEvent(src.buf[src.at], next.buf[next.at])
				if desc {
					c = -c
				}
				if c < 0 {
					next = src
				}
			}
			if next == nil {
				return nil
			}
			e := next.buf[next.at]
			next.at++
			if err := fn(e); err != nil {
				return err
			}
		}
	})
}

// timelineKinds resolves the kinds a timeline reads: whether it reads main events, and the named kinds in byte order.
// No kind named means every kind, found by index seeks; more than maxKinds is ErrTooManyKinds.
func timelineKinds(ctx context.Context, h evidence.ReadHandle, asked []EventKind) (main bool, kinds []string, err error) {
	if len(asked) > 0 {
		for _, k := range asked {
			if k.Named {
				kinds = append(kinds, k.Kind)
			} else {
				main = true
			}
		}
		return main, uniqSorted(kinds), nil
	}
	after := ""
	for {
		var k string
		err := h.QueryRowContext(ctx, `SELECT kind FROM record_times INDEXED BY record_times_kind WHERE kind > ? ORDER BY kind LIMIT 1`, after).Scan(&k)
		if errors.Is(err, sql.ErrNoRows) {
			return true, kinds, nil
		}
		if err != nil {
			return false, nil, fmt.Errorf("records: timeline kinds: %w", err)
		}
		if !kindRE.MatchString(k) { // every writer checks the pattern: only an altered database holds such a kind
			return false, nil, fmt.Errorf("%w: records: record_times holds the time kind %q, which no writer stores; run: minutiae case verify",
				evidence.ErrIntegrity, clip(k))
		}
		if len(kinds) == maxKinds {
			return false, nil, fmt.Errorf("%w: more than %d", ErrTooManyKinds, maxKinds)
		}
		kinds, after = append(kinds, k), k
	}
}

// eventStream is one ordered source of timeline events, all of one rank. build gives its query for the events after
// cur (nil: from the start); the query's last argument is its LIMIT, set by the caller.
type eventStream struct {
	rank  eventRank
	build func(cur *eventCursor) query
}

// cursorAt is the position of e in a walk in the direction desc.
func cursorAt(e Event, desc bool, fp string) eventCursor {
	c := eventCursor{TS: e.Time.T.UnixMicro(), ID: e.Row.ID, K: e.Kind, F: fp}
	if desc {
		c.D = 1
	}
	if e.Named {
		c.N = 1
	}
	return c
}

// keyset is the condition "after the cursor" on (ts, id) for a stream whose events all have rank rk.
func keyset(ts, id string, rk eventRank, desc bool, cur *eventCursor) (string, []any) {
	if cur == nil {
		return "", nil
	}
	c := cmpRank(rk, cur.rank())
	op := ">"
	switch {
	case !desc && c > 0:
		op = ">="
	case desc && c < 0:
		op = "<="
	case desc:
		op = "<"
	}
	return "(" + ts + ", " + id + ") " + op + " (?, ?)", []any{cur.TS, cur.ID}
}

// streams builds the queries of one page: the main times (one stream per type when the filter names 2..maxMerge
// types, so each is read in the order of records_type_ts) and one stream per named kind. Each query's last argument
// is its LIMIT, set by the caller.
func (q TimelineQuery) streams(main bool, kinds []string, have, desc bool) ([]eventStream, error) {
	bases := placedBases
	if q.Unplaced {
		bases = unplacedBases
	}
	window := func(w *where, col string) {
		if q.From != nil {
			us, _ := unixMicros(*q.From)
			w.add(col+" >= ?", us)
		}
		if q.To != nil {
			us, _ := unixMicros(*q.To)
			w.add(col+" < ?", us)
		}
	}
	var out []eventStream
	if main {
		filters := []Filter{q.Records}
		if types := uniqSorted(q.Records.Types); len(types) >= 2 && len(types) <= maxMerge {
			filters = filters[:0]
			for _, t := range types {
				f := q.Records
				f.Types = []string{t}
				filters = append(filters, f)
			}
		}
		for _, f := range filters {
			w, err := f.compile(have)
			if err != nil {
				return nil, err
			}
			hint := " INDEXED BY records_ts"
			if len(uniqSorted(f.Types)) == 1 {
				hint = " INDEXED BY records_type_ts"
			}
			w.add("(r.ts IS NULL) = 0")
			w.add("r.ts_basis" + bases)
			window(&w, "r.ts")
			sel := "SELECT " + rowColumns + ", " + supersededColumn(have) + fromRecords + hint + joinParsers + joinBatches
			out = append(out, w.stream(sel, "r.ts", "r.id", eventRank{}, desc))
		}
	}
	for _, k := range kinds {
		base, err := q.Records.compile(have)
		if err != nil {
			return nil, err
		}
		var w where
		w.add("t.kind = ?", k)
		w.conds, w.args = append(w.conds, base.conds...), append(w.args, base.args...)
		w.add("t.ts_basis" + bases)
		window(&w, "t.ts")
		sel := "SELECT " + rowColumns + ", " + supersededColumn(have) + ", t.ts, t.ts_basis, t.tz_offset_min" +
			" FROM record_times t INDEXED BY record_times_kind CROSS JOIN records r ON r.id = t.record_id" + joinParsers + joinBatches
		out = append(out, w.stream(sel, "t.ts", "t.record_id", eventRank{named: true, kind: k}, desc))
	}
	return out, nil
}

// stream is the stream of the events w selects, ordered on (ts, id) in the direction desc, all of rank rk.
func (w where) stream(sel, ts, id string, rk eventRank, desc bool) eventStream {
	dir := ""
	if desc {
		dir = " DESC"
	}
	return eventStream{rank: rk, build: func(cur *eventCursor) query {
		k := w
		k.conds, k.args = slices.Clone(w.conds), slices.Clone(w.args)
		if cond, args := keyset(ts, id, rk, desc, cur); cond != "" {
			k.add(cond, args...)
		}
		return query{sel + k.whereSQL() + " ORDER BY " + ts + dir + ", " + id + dir + " LIMIT ?", append(k.args, 0)}
	}}
}

// collectEvents appends to dst the events of stream s that its query qr reads, at most limit of them.
func (r *Reader) collectEvents(ctx context.Context, h evidence.ReadHandle, s eventStream, qr query, limit int, dst *[]Event) error {
	qr.args[len(qr.args)-1] = limit
	if r.timelineLog != nil {
		r.timelineLog(qr.sql, slices.Clone(qr.args))
	}
	rows, err := h.QueryContext(ctx, qr.sql, qr.args...)
	if err != nil {
		return fmt.Errorf("records: timeline: %w", err)
	}
	defer func() { _ = rows.Close() }()
	r.started()
	for rows.Next() {
		var (
			row   Row
			err   error
			ts    sql.NullInt64
			basis sql.NullString
			tz    sql.NullInt64
		)
		if s.rank.named {
			row, err = scanRow(rows, &ts, &basis, &tz)
		} else {
			row, err = scanRow(rows)
		}
		if err != nil {
			return fmt.Errorf("records: timeline: %w", err)
		}
		r.rowsRead.Add(1)
		e := Event{Row: row, Named: s.rank.named, Kind: s.rank.kind}
		switch {
		case s.rank.named && ts.Valid:
			e.Time = *storedTime(ts.Int64, basis, tz)
		case s.rank.named:
			return fmt.Errorf("records: timeline: time %q of record %d has no ts", s.rank.kind, row.ID)
		case row.TS == nil:
			return fmt.Errorf("records: timeline: record %d has no ts", row.ID)
		default:
			e.Time, e.End = *row.TS, row.TSEnd
		}
		*dst = append(*dst, e)
	}
	return rows.Err()
}

// TimelineCounts says what a timeline does not show.
type TimelineCounts struct {
	Untimed        int64 // selected records with no time at all: no ts and no named time
	UntimedCapped  bool  // there are more than Untimed
	Unplaced       int64 // events of unknown zone (main and named) of the selected records and kinds
	UnplacedCapped bool  // there are more than Unplaced
}

// limitBudget is what is left of a count capped at limit after used rows: the LIMIT of the next query (-1: no limit,
// for a limit of 0).
func limitBudget(limit int, used int64) int64 {
	if limit == 0 {
		return -1
	}
	return int64(limit) + 1 - used
}

// clampCount caps n at limit (0: no cap) and says whether it was capped.
func clampCount(n int64, limit int) (int64, bool) {
	if limit > 0 && n > int64(limit) {
		return int64(limit), true
	}
	return n, false
}

// countRows counts the rows of sqlText, a query whose last argument is its LIMIT, reading at most want of them (want
// < 0: all).
func countRows(ctx context.Context, h evidence.ReadHandle, sqlText string, args []any, want int64) (int64, error) {
	args = slices.Clone(args)
	args[len(args)-1] = want
	var n int64
	if err := h.QueryRowContext(ctx, `SELECT count(*) FROM (`+sqlText+`)`, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("records: timeline counts: %w", err)
	}
	return n, nil
}

// countEvents counts, inside an open read transaction, the events Timeline would list for q: the rows of the same
// stream queries, so the two cannot disagree. It reads at most limit+1 rows (limit 0: all).
func countEvents(ctx context.Context, h evidence.ReadHandle, q TimelineQuery, have bool, limit int) (int64, bool, error) {
	main, kinds, err := timelineKinds(ctx, h, q.Kinds)
	if err != nil {
		return 0, false, err
	}
	qs, err := q.streams(main, kinds, have, false)
	if err != nil {
		return 0, false, err
	}
	var total int64
	for _, s := range qs {
		want := limitBudget(limit, total)
		if want == 0 {
			break
		}
		qr := s.build(nil)
		n, err := countRows(ctx, h, qr.sql, qr.args, want)
		if err != nil {
			return 0, false, err
		}
		total += n
	}
	n, capped := clampCount(total, limit)
	return n, capped, nil
}

// CountEvents counts the events the timeline of q lists (all its pages), reading at most limit+1 rows: n is exact up to
// limit, and capped is true when there are more. A limit of 0 counts everything.
func (r *Reader) CountEvents(ctx context.Context, q TimelineQuery, limit int) (n int64, capped bool, err error) {
	if limit < 0 {
		return 0, false, fmt.Errorf("%w: count limit %d is negative", ErrInvalidPage, limit)
	}
	if err := q.check(); err != nil {
		return 0, false, err
	}
	err = r.readTx(ctx, false, func(h evidence.ReadHandle) error {
		have, err := hasSuperseded(ctx, h)
		if err != nil {
			return err
		}
		n, capped, err = countEvents(ctx, h, q, have, limit)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return n, capped, nil
}

// TimelineCounts counts what the placed timeline of q leaves out: the selected records with no time at all, and the
// events of unknown zone of the selected records and kinds. The event window does not apply: an untimed record has no
// event, and a time of unknown zone cannot be compared with a window. Each count reads at most limit+1 rows: it is
// exact up to limit and flagged capped beyond it. A limit of 0 counts everything.
func (r *Reader) TimelineCounts(ctx context.Context, q TimelineQuery, limit int) (TimelineCounts, error) {
	if limit < 0 {
		return TimelineCounts{}, fmt.Errorf("%w: count limit %d is negative", ErrInvalidPage, limit)
	}
	if err := q.check(); err != nil {
		return TimelineCounts{}, err
	}
	var out TimelineCounts
	err := r.readTx(ctx, false, func(h evidence.ReadHandle) error {
		have, err := hasSuperseded(ctx, h)
		if err != nil {
			return err
		}
		w, err := q.Records.compile(have)
		if err != nil {
			return err
		}
		w.add("r.ts IS NULL")
		w.add("NOT EXISTS (SELECT 1 FROM record_times t WHERE t.record_id = r.id)")
		n, err := countRows(ctx, h, "SELECT 1"+w.fromSQL(false, false)+w.whereSQL()+" LIMIT ?", append(w.args, 0), limitBudget(limit, 0))
		if err != nil {
			return err
		}
		out.Untimed, out.UntimedCapped = clampCount(n, limit)
		uq := q
		uq.Unplaced, uq.From, uq.To = true, nil, nil
		out.Unplaced, out.UnplacedCapped, err = countEvents(ctx, h, uq, have, limit)
		return err
	})
	if err != nil {
		return TimelineCounts{}, err
	}
	return out, nil
}
