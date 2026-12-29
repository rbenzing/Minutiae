package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

type chatFunc func() (llm.Reply, error)

func (f chatFunc) Chat(context.Context, []llm.Message, []llm.Tool) (llm.Reply, error) { return f() }

func sessionOf(t *testing.T, c *evidence.Case, m Model) *Session {
	t.Helper()
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	log, err := c.StartAsk(map[string]any{"model_file": "m"})
	if err != nil {
		t.Fatal(err)
	}
	return NewSession(r, m, llm.Identity{ModelFile: "m"}, log)
}

func plain(w io.Writer, v any) error { return json.NewEncoder(w).Encode(v) }

func ends(t *testing.T, c *evidence.Case) (out []string) {
	t.Helper()
	es, err := evidence.ReadAuditEntries(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Action == "ai.question" || e.Action == "ai.answer" || e.Action == "ai.failed" {
			out = append(out, e.Action)
		}
	}
	return out
}

func TestSessionStoresBeforeItHandsOver(t *testing.T) {
	c := recordstest.NewCase(t)
	s := sessionOf(t, c, chatFunc(func() (llm.Reply, error) {
		return llm.Reply{Finish: "stop", Message: llm.Message{Role: "assistant", Content: "Nothing."}}, nil
	}))
	res, kept, err := s.Ask(t.Context(), "  who? ", plain)
	if err != nil {
		t.Fatal(err)
	}
	onDisk, err := os.ReadFile(filepath.Join(c.Dir, filepath.FromSlash(res.File)))
	if err != nil || string(onDisk) != string(kept) {
		t.Errorf("%v\n%s\n%s", err, onDisk, kept)
	}
	if res.Question != "who?" || res.Note != Note || res.Model.ModelFile != "m" || res.Records == nil {
		t.Errorf("%+v", res)
	}
	if got := ends(t, c); !slices.Equal(got, []string{"ai.question", "ai.answer"}) {
		t.Errorf("%v", got)
	}
}

func TestSessionFailureIsAudited(t *testing.T) {
	c := recordstest.NewCase(t)
	broken := errors.New("broken")
	s := sessionOf(t, c, chatFunc(func() (llm.Reply, error) { return llm.Reply{}, broken }))
	if _, kept, err := s.Ask(t.Context(), "q?", plain); !errors.Is(err, broken) || kept != nil {
		t.Errorf("%v %s", err, kept)
	}
	if _, _, err := s.Ask(t.Context(), " ", plain); !errors.Is(err, ErrQuestion) {
		t.Errorf("%v", err)
	}
	if got := ends(t, c); !slices.Equal(got, []string{"ai.question", "ai.failed"}) {
		t.Errorf("%v", got)
	}
}

func TestQuestionThatCannotBeAudited(t *testing.T) {
	c := recordstest.NewCase(t)
	s := sessionOf(t, c, chatFunc(func() (llm.Reply, error) {
		t.Error("it was asked")
		return llm.Reply{}, nil
	}))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ask(t.Context(), "q?", plain); !errors.Is(err, ErrNotAudited) {
		t.Errorf("%v", err)
	}
}

func TestWhatEndsOnlyTheQuestion(t *testing.T) {
	for _, err := range []error{ErrQuestion, ErrTime, ErrNoAnswer, llm.ErrBadReply, llm.ErrContextFull} {
		if !EndsOnlyTheQuestion(fmt.Errorf("x: %w", err)) {
			t.Errorf("%v", err)
		}
		for _, worse := range []error{evidence.ErrIntegrity, ErrNotAudited} {
			if EndsOnlyTheQuestion(errors.Join(err, worse)) {
				t.Errorf("%v with %v", err, worse)
			}
		}
	}
	if EndsOnlyTheQuestion(errors.New("the server ended")) {
		t.Error("a server that ended")
	}
}
