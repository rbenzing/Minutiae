package keywords

import (
	"context"
	"errors"
	"fmt"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
)

// MaxListed is the most hits listed per term; the count is exact past it.
const MaxListed = 1000

// Hit is one listed record of a term.
type Hit struct {
	ID      int64
	Type    string
	Time    *records.Time // the main time; nil when untimed
	State   string        // records.Full.State(): "live" or what makes the record not live
	Summary string
}

// TermResult is the answer for one term of the list.
type TermResult struct {
	Entry
	Count         int64 // every hit of the filter, exact
	Listed        int64 // hits listed, the lowest record ids first
	NotLiveListed int64 // listed hits that are not live; meaningful only when Listed > 0
	More          int64 // Count - Listed
	Hits          []Hit // nil when none is listed
}

// Result is the answer for a whole list.
type Result struct {
	List     List
	Terms    []TermResult // in list order
	WithHits int          // terms with at least one hit
}

// errAllRead ends the walk once every listed record is read.
var errAllRead = errors.New("keywords: every listed record is read")

// eachFull is the walk that reads the listed hits (a variable so a test can make it fail).
var eachFull = (*records.Reader).EachFull

// walkError makes the deadline of ctx a timeout of the search, as TermHits does. The walk is a plain record read, which
// reports a passed deadline as the context's or the driver's own error; an integrity failure or a cancel stays what it is.
func walkError(ctx context.Context, err error) error {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, evidence.ErrIntegrity) || errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("%w: %w", records.ErrSearchTimeout, err)
}

// Run searches the records the filter selects for every term of l in one snapshot (records.Reader.TermHits) and
// lists at most perTerm (0..MaxListed) hits of each, read in one walk of the same filter with their state. The
// records table is append-only, so a listed id the walk does not meet is an integrity failure.
func Run(ctx context.Context, r *records.Reader, f records.Filter, l List, perTerm int) (Result, error) {
	if perTerm < 0 || perTerm > MaxListed {
		return Result{}, fmt.Errorf("%w: keywords: %d hits per term is outside 0..%d", records.ErrInvalidPage, perTerm, MaxListed)
	}
	th, err := r.TermHits(ctx, f, l.Records(), perTerm)
	if err != nil {
		return Result{}, err
	}
	want := map[int64]*Hit{}
	for _, h := range th {
		for _, id := range h.RecordIDs {
			want[id] = nil
		}
	}
	if len(want) > 0 {
		left := len(want)
		err := eachFull(r, ctx, f, func(full records.Full) error {
			if h, ok := want[full.ID]; !ok || h != nil {
				return nil
			}
			want[full.ID] = &Hit{ID: full.ID, Type: full.Type, Time: full.TS, State: full.State(), Summary: full.Summary}
			if left--; left == 0 {
				return errAllRead
			}
			return nil
		})
		if err != nil && !errors.Is(err, errAllRead) {
			return Result{}, walkError(ctx, err)
		}
	}
	res := Result{List: l, Terms: make([]TermResult, len(th))}
	for i, h := range th {
		tr := TermResult{Entry: l.Terms[i], Count: h.Count, Listed: int64(len(h.RecordIDs))}
		tr.More = tr.Count - tr.Listed
		for _, id := range h.RecordIDs {
			hit := want[id]
			if hit == nil {
				return Result{}, fmt.Errorf("%w: keywords: record %d hit by the term on line %d was not read", evidence.ErrIntegrity, id, tr.Line)
			}
			tr.Hits = append(tr.Hits, *hit)
			if hit.State != "live" {
				tr.NotLiveListed++
			}
		}
		if tr.Count > 0 {
			res.WithHits++
		}
		res.Terms[i] = tr
	}
	return res, nil
}
