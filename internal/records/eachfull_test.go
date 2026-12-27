package records_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// Every record of a walk equals what Get returns for it, in the order of List, whatever its run, artifact or range.
func TestEachFullEqualsGet(t *testing.T) {
	c, art := setup(t)
	parser := func(v string) records.Parser { return records.Parser{Name: "sms", Version: v} }
	recordstest.Ingest(t, c, parser("1"), []string{art.ID}, recordstest.Records(art.ID, 40, 7))
	w := startWriter(t, c, parser("2"), records.WriterOptions{BatchRows: 7}, art.ID)
	add(t, w, recordstest.Records(art.ID, 20, 8))
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Abort(ctx, errors.New("crashed")); err != nil {
		t.Fatal(err)
	}
	recordstest.Ingest(t, c, parser("3"), []string{art.ID}, recordstest.Records(art.ID, 30, 9)) // supersedes both
	partial := recordstest.AddIncompleteArtifact(t, c, "partial.db", []byte("cut short"))
	recordstest.Ingest(t, c, testParser, []string{partial.ID}, []records.Record{{Type: "note", ArtifactID: partial.ID, Summary: "partial", Payload: map[string]any{}}})
	found := recordstest.AddRecovered(t, c, art, "found.db", []byte("recovered bytes"), ptr(60))
	recordstest.Ingest(t, c, testParser, []string{found.ID}, []records.Record{{
		Type: "note", ArtifactID: found.ID, Summary: "found", Deleted: true, Recovery: "carve", Confidence: ptr(50),
		Range: &records.Range{Offset: 2, Length: 3}, Payload: map[string]any{},
	}})
	r := newReader(t, c)
	for name, f := range map[string]records.Filter{
		"default":    {},
		"superseded": {IncludeSuperseded: true},
		"one type":   {Types: []string{"note"}},
		"none":       {Types: []string{"no such type"}},
	} {
		t.Run(name, func(t *testing.T) {
			list, err := r.List(ctx, f, records.Page{Limit: records.MaxLimit})
			if err != nil {
				t.Fatal(err)
			}
			if (len(list.Rows) == 0) != (name == "none") {
				t.Fatalf("%d records listed", len(list.Rows))
			}
			var got []int64
			err = r.EachFull(ctx, f, func(full records.Full) error {
				want, err := r.Get(ctx, full.ID) // also shows that fn may read
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(full, want) {
					t.Errorf("record %d:\nwalk %+v\nget  %+v", full.ID, full, want)
				}
				got = append(got, full.ID)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, ids(list.Rows)) {
				t.Errorf("walk gave %v\nlist %v", got, ids(list.Rows))
			}
		})
	}
}

// The walk crosses pages without loss and reads the audit log once: damage made after the first record is not seen by
// it, and is by the next walk.
func TestEachFullReadsTheLogOnce(t *testing.T) {
	c, r := bigDataset(t, 1201)
	n := 0
	walk := func() error {
		n = 0
		return r.EachFull(ctx, records.Filter{}, func(records.Full) error {
			if n++; n == 1 {
				appendTo(t, filepath.Join(c.Dir, "audit.jsonl"), "this is not json\n")
			}
			return nil
		})
	}
	if err := walk(); err != nil || n != 1201 {
		t.Fatalf("%d records, %v; want 1201 and no error", n, err)
	}
	if err := walk(); !errors.Is(err, evidence.ErrIntegrity) || n != 0 {
		t.Fatalf("damaged log: %d records, %v; want none and ErrIntegrity", n, err)
	}
}

func TestEachFullStops(t *testing.T) {
	c, r := bigDataset(t, 10)
	stop := errors.New("stop")
	n := 0
	if err := r.EachFull(ctx, records.Filter{}, func(records.Full) error { n++; return stop }); !errors.Is(err, stop) || n != 1 {
		t.Errorf("fn error: %d calls, %v", n, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.EachFull(cancelled, records.Filter{}, func(records.Full) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	man, err := c.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	startWriter(t, c, records.Parser{Name: "other", Version: "1"}, records.WriterOptions{}, man[0].ID)
	if err := r.EachFull(ctx, records.Filter{}, func(records.Full) error { return nil }); !errors.Is(err, evidence.ErrIngestActive) {
		t.Errorf("during an ingest: %v", err)
	}
}

// The records of one page equal what Get returns, in the order of the rows given, however often a row is given; damage to
// the log is an error and never a page without records.
func TestEachOfEqualsGet(t *testing.T) {
	c, r := bigDataset(t, 40)
	list, err := r.List(ctx, records.Filter{}, records.Page{Limit: 7, Desc: true})
	if err != nil {
		t.Fatal(err)
	}
	rows := append(slices.Clone(list.Rows), list.Rows[0])
	var got []int64
	err = r.EachOf(ctx, rows, func(full records.Full) error {
		want, err := r.Get(ctx, full.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(full, want) {
			t.Errorf("record %d:\npage %+v\nget  %+v", full.ID, full, want)
		}
		got = append(got, full.ID)
		return nil
	})
	if err != nil || !slices.Equal(got, ids(rows)) {
		t.Fatalf("got %v, want %v; %v", got, ids(rows), err)
	}
	stop := errors.New("stop")
	if err := r.EachOf(ctx, rows, func(records.Full) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("the error of fn: %v", err)
	}
	if err := r.EachOf(ctx, []records.Row{{ID: 1 << 40}}, func(records.Full) error { return nil }); !errors.Is(err, records.ErrNotFound) {
		t.Errorf("a record that is not there: %v", err)
	}
	appendTo(t, filepath.Join(c.Dir, "audit.jsonl"), "this is not json\n")
	if err := r.EachOf(ctx, rows, func(records.Full) error { return nil }); !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("a damaged log: %v", err)
	}
}
