package keywords_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/keywords"
	"github.com/rbenzing/minutiae/internal/records"
)

func TestRunWalksOnceAndOnlyWhenHitsAreListed(t *testing.T) {
	c, _ := textCase(t, "red apple", "red car")
	walks := 0
	keywords.SetEachFull(t, func(walk keywords.EachFull) keywords.EachFull {
		return func(r *records.Reader, ctx context.Context, f records.Filter, fn func(records.Full) error) error {
			walks++
			return walk(r, ctx, f, fn)
		}
	})
	l := list(t, "red\napple\ncar", false)
	mustRun(t, c, records.Filter{}, l, 0)
	if walks != 0 {
		t.Fatalf("a count-only run walked the records %d times", walks)
	}
	mustRun(t, c, records.Filter{}, l, 10)
	if walks != 1 {
		t.Fatalf("%d walks for three terms, want 1", walks)
	}
}

func TestRunListedRecordNotReadIsIntegrity(t *testing.T) {
	c, _ := textCase(t, "red apple")
	keywords.SetEachFull(t, func(keywords.EachFull) keywords.EachFull {
		return func(*records.Reader, context.Context, records.Filter, func(records.Full) error) error { return nil }
	})
	if _, err := run(t, c, records.Filter{}, list(t, "red", false), 10); !errors.Is(err, evidence.ErrIntegrity) {
		t.Fatalf("err %v", err)
	}
}

func TestRunDeadlineInTheWalkIsATimeout(t *testing.T) {
	c, _ := textCase(t, "red apple")
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	var fail error
	keywords.SetEachFull(t, func(keywords.EachFull) keywords.EachFull {
		return func(_ *records.Reader, ctx context.Context, _ records.Filter, _ func(records.Full) error) error {
			<-ctx.Done()
			return fail
		}
	})
	for _, tc := range []struct {
		fail    error
		timeout bool
	}{
		{context.DeadlineExceeded, true},
		{errors.New("interrupted"), true}, // what the driver reports for a statement the deadline ended
		{evidence.ErrIntegrity, false},    // never masked by the deadline
	} {
		fail = tc.fail
		short, cancel := context.WithTimeout(ctx, time.Second)
		_, err := keywords.Run(short, r, records.Filter{}, list(t, "red", false), 10)
		cancel()
		if errors.Is(err, records.ErrSearchTimeout) != tc.timeout || !errors.Is(err, tc.fail) {
			t.Errorf("walk error %v gave %v", tc.fail, err)
		}
	}
}

// What the report, the help and docs/limitations/records.md say a word search ignores and misses.
func TestRunWordModeIgnoresAndMissesWhatIsDocumented(t *testing.T) {
	c, _ := textCase(t, "C major", "caf\u00e9", "\u0e01\u0e23\u0e38\u0e07\u0e40\u0e17\u0e1e\u0e21\u0e2b\u0e32\u0e19\u0e04\u0e23")
	res := mustRun(t, c, records.Filter{}, list(t, "C++\nCAFE\n\u0e01\u0e23\u0e38\u0e07\u0e40\u0e17\u0e1e\n", false), 0)
	for i, want := range []int64{1, 1, 0} {
		if res.Terms[i].Count != want {
			t.Errorf("word %q: %d hits, want %d", res.Terms[i].Text, res.Terms[i].Count, want)
		}
	}
	res = mustRun(t, c, records.Filter{}, list(t, "CAFE\n\u0e01\u0e23\u0e38\u0e07\u0e40\u0e17\u0e1e\n", true), 0)
	for i, want := range []int64{1, 1} {
		if res.Terms[i].Count != want {
			t.Errorf("substring %q: %d hits, want %d", res.Terms[i].Text, res.Terms[i].Count, want)
		}
	}
}
