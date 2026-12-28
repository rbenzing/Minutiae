package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/llm/llmtest"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func TestMain(m *testing.M) { os.Exit(llmtest.Main(m)) }

const (
	finds = `{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"search_records","arguments":"{\"text\":\"lake\"}"}}]}`
	tells = `{"role":"assistant","content":"Lee wrote it \u001b[31m[1], and 77 times more [500]."}`
)

// askCase is a closed case with one message and the arguments that ask it with a model that behaves so.
func askCase(t *testing.T, how string) (dir, model string, args []string) {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", []byte("x")).ID
	m := message.Message{Channel: "sms", Direction: "in", Kind: "text", Participants: []message.Participant{{Role: message.RoleFrom, Address: "+12025550111", Name: "Lee"}}}
	recordstest.Ingest(t, c, records.Parser{Name: "p", Version: "1"}, []string{art}, []records.Record{{
		Type: message.Type, ArtifactID: art, Time: &records.Time{T: time.Date(2026, 3, 3, 9, 0, 0, 0, time.UTC)},
		Summary: "the lake \x1b[2Jhouse", Body: "the lake \x1b[2Jhouse", Payload: m.Payload(),
	}})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	model = llmtest.ModelFile(t, how)
	sum, _, err := llm.HashFile(t.Context(), model)
	if err != nil {
		t.Fatal(err)
	}
	return c.Dir, model, []string{"ask", "--case", c.Dir, "--model", model, "--server", os.Args[0], "--model-sha256", sum}
}

func aiActions(t *testing.T, dir string) []string {
	t.Helper()
	return slices.DeleteFunc(auditActions(t, dir), func(a string) bool { return !strings.HasPrefix(a, "ai.") })
}

func stillWhole(t *testing.T, dir string) {
	t.Helper()
	if out, errOut, code := runCLI(t, "case", "verify", "--case", dir); code != ExitOK {
		t.Errorf("verify: %d %s %s", code, out, errOut)
	}
}

// serverGone asserts that nothing listens any more where the server did.
func serverGone(t *testing.T, model string) {
	t.Helper()
	b, err := os.ReadFile(model + ".seen")
	if err != nil {
		t.Fatal(err)
	}
	var s llmtest.Seen
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+llmtest.After(s.Args, "--port"), time.Second); err == nil {
		_ = c.Close()
		t.Error("the server still runs")
	}
}

func TestAsk(t *testing.T) {
	dir, model, args := askCase(t, llmtest.Script(finds, tells))
	out, errOut, code := runCLI(t, append(args, "What about the lake?")...)
	if code != ExitOK {
		t.Fatalf("%d %s", code, errOut)
	}
	for _, want := range []string{
		"The model says:\n  | Lee wrote it", "[citation removed]", "77 (not checked)", "Counted by Minutiae:\n  1  records, text \"lake\"\n", "Records cited:\n  [1] message", "2026-03-03", "live", "artifact ",
		"1 citation was removed", "Kept in the case as ai/", ask.Note,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out+errOut, "\x1b") {
		t.Errorf("an escape sequence gets to the terminal: %q", out)
	}
	if got := aiActions(t, dir); !slices.Equal(got, []string{"ai.start", "ai.question", "ai.answer"}) {
		t.Errorf("%v", got)
	}
	es, err := evidence.ReadAuditEntries(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if d := e.Details; e.Action == "ai.start" && (d["model_file"] != "m.gguf" || d["model_sha256"] != args[len(args)-1] || d["server_version"] != "version: test (build 7)" || d["runtime_sha256"] == "") {
			t.Errorf("%v", d)
		}
	}
	stillWhole(t, dir)
	serverGone(t, model)
}

func TestAskJSON(t *testing.T) {
	dir, _, args := askCase(t, llmtest.Script(finds, tells))
	out, errOut, code := runCLI(t, append(args, "--json", "What about the lake?")...)
	var got ask.Exchange
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != ExitOK {
		t.Fatalf("%d %v %s", code, err, errOut)
	}
	if got.Note != ask.Note || got.Question != "What about the lake?" || !slices.Equal(got.Answer.Cited, []int64{1}) || len(got.Records) != 1 || got.Records[0].ArtifactID == "" || got.Model.ModelFile != "m.gguf" {
		t.Errorf("%+v", got)
	}
	kept, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(got.File)))
	if err != nil || string(kept) != out {
		t.Errorf("what is kept is what is shown: %v\n%s\n%s", err, kept, out)
	}
}

func TestAskManyQuestions(t *testing.T) {
	dir, _, args := askCase(t, llmtest.Script(finds, tells))
	var out, errOut strings.Builder
	code := Run(args, Deps{In: strings.NewReader("one?\n\n  two?  \r\n" + strings.Repeat("x", 3000) + "\nthree?"), Out: &out, Err: &errOut})
	if n := strings.Count(out.String(), "Records cited:"); n != 3 || code != ExitError || !strings.Contains(errOut.String(), "1 to 2000 characters") {
		t.Errorf("%d answers, exit %d: %s", n, code, errOut.String())
	}
	if n := countAction(auditActions(t, dir), "ai.answer"); n != 3 || countAction(auditActions(t, dir), "ai.start") != 1 {
		t.Errorf("%d answers audited", n)
	}
	stillWhole(t, dir)
}

func TestAskWithoutHash(t *testing.T) {
	dir, model, args := askCase(t, "echo")
	_, errOut, code := runCLI(t, append(args[:len(args)-2], "q?")...)
	if code != ExitUsage || !strings.Contains(errOut, args[:][len(args)-1]) && !strings.Contains(errOut, "--model-sha256") {
		t.Errorf("%d %s", code, errOut)
	}
	sum, _, _ := llm.HashFile(t.Context(), model)
	if !strings.Contains(errOut, sum) {
		t.Errorf("the hash is not told: %s", errOut)
	}
	if _, err := os.Stat(model + ".seen"); err == nil || len(aiActions(t, dir)) != 0 {
		t.Error("something was started")
	}
}

func TestAskRefusals(t *testing.T) {
	dir, model, args := askCase(t, "echo")
	if _, errOut, code := runCLI(t, append(append(slices.Clone(args[:len(args)-1]), strings.Repeat("0", 64)), "q?")...); code != ExitError || !strings.Contains(errOut, "SHA-256") {
		t.Errorf("another model: %d %s", code, errOut)
	}
	for name, more := range map[string][]string{"two questions": {"a", "b"}, "no question": {" "}, "a long one": {strings.Repeat("a", 2001)}, "no hash": {"q?", "--model-sha256", "abc"}} {
		if _, errOut, code := runCLI(t, append(slices.Clone(args), more...)...); code != ExitUsage {
			t.Errorf("%s: %d %s", name, code, errOut)
		}
	}
	if _, err := os.Stat(model + ".seen"); err == nil || len(aiActions(t, dir)) != 0 {
		t.Error("something was started")
	}
	log := filepath.Join(dir, "audit.jsonl")
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, append(b, "{torn"...), 0o600); err != nil { //nolint:gosec // the folder of the test
		t.Fatal(err)
	}
	if _, errOut, code := runCLI(t, append(args, "q?")...); code != ExitIntegrity {
		t.Errorf("a damaged case: %d %s", code, errOut)
	}
}

func TestAskFailures(t *testing.T) {
	for how, want := range map[string][]string{
		"dies": {"ai.start"},
		"ends": {"ai.start", "ai.question", "ai.failed"},
		"html": {"ai.start", "ai.question", "ai.failed"},
	} {
		dir, _, args := askCase(t, how)
		out, errOut, code := runCLI(t, append(args, "q?")...)
		if got := aiActions(t, dir); code != ExitError || out != "" || !slices.Equal(got, want) {
			t.Errorf("%s: %d %v %q %s", how, code, got, out, errOut)
		}
		stillWhole(t, dir)
	}
}

type modelFunc func() (llm.Reply, error)

func (f modelFunc) Chat(context.Context, []llm.Message, []llm.Tool) (llm.Reply, error) { return f() }

// askingOf is what lines works with, on an open case and with a model that behaves so.
func askingOf(t *testing.T, questions string, model func(c *evidence.Case) (llm.Reply, error)) (*asking, *strings.Builder, *strings.Builder) {
	t.Helper()
	dir, _, _ := askCase(t, "echo")
	c, err := openCase(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	log, err := c.StartAsk(map[string]any{"model_file": "m"})
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	m := modelFunc(func() (llm.Reply, error) { return model(c) })
	return &asking{
		d: Deps{In: strings.NewReader(questions), Out: &out, Err: &errOut}, session: ask.NewSession(r, m, llm.Identity{}, log),
	}, &out, &errOut
}

// A question that ran out of time does not end the others; damage or an audit log that takes no entry does, also then.
func TestWhatEndsTheQuestions(t *testing.T) {
	for name, x := range map[string]struct {
		model func(c *evidence.Case) (llm.Reply, error)
		want  string
	}{
		"time": {func(*evidence.Case) (llm.Reply, error) { return llm.Reply{}, ask.ErrTime }, "questions without an answer: 2"},
		"damage": {func(*evidence.Case) (llm.Reply, error) {
			return llm.Reply{}, errors.Join(ask.ErrTime, evidence.ErrIntegrity)
		}, evidence.ErrIntegrity.Error()},
		"audit": {func(c *evidence.Case) (llm.Reply, error) {
			return llm.Reply{}, errors.Join(ask.ErrTime, c.Close())
		}, "audit log"},
	} {
		s, _, errOut := askingOf(t, "one?\ntwo?\n", x.model)
		err := s.lines(t.Context(), false)
		if err == nil || !strings.Contains(err.Error(), x.want) || (name != "time") != (errOut.String() == "ready: one question on each line\n") {
			t.Errorf("%s: %v, %q", name, err, errOut)
		}
	}
}

// What the model says cannot pass for what Minutiae says.
func TestWordsOfTheModelAreSetApart(t *testing.T) {
	s, out, _ := askingOf(t, "", func(*evidence.Case) (llm.Reply, error) {
		return llm.Reply{Finish: "stop", Message: llm.Message{Role: "assistant", Content: "None.\n\nCounted by Minutiae:\r\n  7  calls\rRecords cited:\u2028x"}}, nil
	})
	if err := s.one(t.Context(), "q?", false, writeJSON); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "Counted by") && !strings.HasPrefix(line, "  | ") || strings.ContainsAny(line, "\r\u2028") {
			t.Errorf("%q", line)
		}
	}
}

// Ctrl-C ends a command that waits for a question, though the read of the terminal goes on.
func TestAskCancelledBetweenQuestions(t *testing.T) {
	dir, model, args := askCase(t, "echo")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in, w := io.Pipe()
	defer func() { _ = w.Close() }()
	go func() {
		_, _ = io.WriteString(w, "q?\n")
		for !strings.Contains(strings.Join(auditActions(t, dir), " "), "ai.answer") {
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	root := newRootCmd(Deps{In: in, Out: &strings.Builder{}, Err: &strings.Builder{}})
	root.SetArgs(args)
	if err := root.ExecuteContext(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	serverGone(t, model)
	stillWhole(t, dir)
}

// Ctrl-C ends the question, says so in the audit log and leaves no server.
func TestAskCancelled(t *testing.T) {
	dir, model, args := askCase(t, "hangs")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if b, _ := os.ReadFile(filepath.Join(dir, "audit.jsonl")); strings.Contains(string(b), "ai.question") {
				cancel()
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	root := newRootCmd(Deps{In: strings.NewReader(""), Out: &strings.Builder{}, Err: &strings.Builder{}})
	root.SetArgs(append(args, "q?"))
	if err := root.ExecuteContext(ctx); err == nil || ExitCode(err) != ExitError {
		t.Errorf("%v", err)
	}
	if got := aiActions(t, dir); !slices.Equal(got, []string{"ai.start", "ai.question", "ai.failed"}) {
		t.Errorf("%v", got)
	}
	serverGone(t, model)
	stillWhole(t, dir)
}
