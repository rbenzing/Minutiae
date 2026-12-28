package evidence

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const said = `{"answer":"nothing"}`

// askedCase is a case with one question answered in its first session.
func askedCase(t *testing.T) (*Case, *AskLog, string) {
	t.Helper()
	c, _ := caseWithArtifact(t)
	l, err := c.StartAsk(map[string]any{"model_file": "m.gguf", "model_sha256": strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	answer(t, l, "who called?")
	files, err := filepath.Glob(filepath.Join(c.Dir, "ai", "*", "1.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	return c, l, files[0]
}

func answer(t *testing.T, l *AskLog, question string) {
	t.Helper()
	if err := l.Question(question); err != nil {
		t.Fatal(err)
	}
	if err := l.Answer([]byte(said), []int64{4, 7}, 1); err != nil {
		t.Fatal(err)
	}
}

// onlyProblem asserts that verify finds this and nothing else.
func onlyProblem(t *testing.T, c *Case, want string) {
	t.Helper()
	if r := mustVerify(t, c); len(r.Problems) != 1 || !strings.Contains(r.Problems[0], want) {
		t.Errorf("want only %q, got %q", want, r.Problems)
	}
}

func actionsOf(t *testing.T, c *Case) []AuditEntry {
	t.Helper()
	all, err := ReadAuditEntries(filepath.Join(c.Dir, auditFile))
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(e AuditEntry) bool { return !strings.HasPrefix(e.Action, "ai.") })
}

func TestAnswerIsAuditedAndVerified(t *testing.T) {
	c, l, file := askedCase(t)
	answer(t, l, "and then?")
	second, err := c.StartAsk(nil)
	if err != nil {
		t.Fatal(err)
	}
	answer(t, second, "again?")
	if b, err := os.ReadFile(file); err != nil || string(b) != said {
		t.Errorf("%q %v", b, err)
	}
	var names []string
	for _, e := range actionsOf(t, c) {
		names = append(names, e.Action)
	}
	if !slices.Equal(names, []string{"ai.start", "ai.question", "ai.answer", "ai.question", "ai.answer", "ai.start", "ai.question", "ai.answer"}) {
		t.Errorf("%v", names)
	}
	q := actionsOf(t, c)[1].Details
	if rel, _ := filepath.Rel(c.Dir, file); q["question"] != "who called?" || q["file"] != filepath.ToSlash(rel) {
		t.Errorf("%v", q)
	}
	if r := mustVerify(t, c); !r.OK() || len(r.Notices) != 0 {
		t.Errorf("%q %q", r.Problems, r.Notices)
	}
}

func TestChangedTranscriptFailsVerify(t *testing.T) {
	c, _, file := askedCase(t)
	if err := os.WriteFile(file, []byte(strings.Replace(said, "nothing", "a crime", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	onlyProblem(t, c, "1.json does not have the audited hash")
}

func TestMissingTranscriptFailsVerify(t *testing.T) {
	c, _, _ := askedCase(t)
	if err := os.RemoveAll(filepath.Join(c.Dir, "ai")); err != nil {
		t.Fatal(err)
	}
	onlyProblem(t, c, "1.json is missing")
}

func TestForeignFileInAiFailsVerify(t *testing.T) {
	c, _, file := askedCase(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "2.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	onlyProblem(t, c, "2.json, which no audit entry names")
	other, _ := caseWithArtifact(t)
	if err := os.WriteFile(filepath.Join(other.Dir, "ai"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	onlyProblem(t, other, "ai, which no audit entry names")
}

// A program that was ended leaves a question without an end. That is told, and is no damage.
func TestQuestionWithoutEndIsANotice(t *testing.T) {
	c, l, file := askedCase(t)
	if err := l.Question("and?"); err != nil {
		t.Fatal(err)
	}
	r := mustVerify(t, c)
	if !r.OK() || len(r.Notices) != 1 || !strings.Contains(r.Notices[0], "neither an answer nor a failure") {
		t.Errorf("%q %q", r.Problems, r.Notices)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "2.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r = mustVerify(t, c); !r.OK() || len(r.Notices) != 1 || !strings.Contains(r.Notices[0], "2.json is there without a hash") {
		t.Errorf("%q %q", r.Problems, r.Notices)
	}
	if err := l.Failed("the server ended"); err != nil {
		t.Fatal(err)
	}
	onlyProblem(t, c, "2.json, which no audit entry names")
}

func TestNoQuestionWithoutAudit(t *testing.T) {
	c, l, file := askedCase(t)
	if err := l.Question("open"); err != nil {
		t.Fatal(err)
	}
	if err := c.Audit.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Failed("x"); err == nil {
		t.Error("a failure that is not audited")
	}
	if err := l.Question("next?"); err == nil {
		t.Error("a question that is not audited")
	}
	if _, err := c.StartAsk(nil); err == nil {
		t.Error("a start that is not audited")
	}
	if all, _ := filepath.Glob(filepath.Join(filepath.Dir(file), "*")); len(all) != 1 {
		t.Errorf("%v", all)
	}
}

func TestAskOutOfOrder(t *testing.T) {
	_, l, _ := askedCase(t)
	if l.Answer([]byte(said), nil, 0) == nil || l.Failed("x") == nil {
		t.Error("an end without a question")
	}
	if err := l.Question("a"); err != nil {
		t.Fatal(err)
	}
	if l.Question("b") == nil {
		t.Error("a question within a question")
	}
}

func TestAnswerNeverOverwrites(t *testing.T) {
	_, l, file := askedCase(t)
	if err := l.Question("a"); err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(filepath.Dir(file), "2.json")
	if err := os.WriteFile(next, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l.Answer([]byte(said), nil, 0) == nil {
		t.Error("overwritten")
	}
	if b, _ := os.ReadFile(next); string(b) != "mine" {
		t.Errorf("%q", b)
	}
}

func TestAskChangesNoArtifact(t *testing.T) {
	c, rec := caseWithArtifact(t)
	paths := []string{"manifest.jsonl", "artifacts.db", filepath.FromSlash(rec.Path)}
	hashes := func() (out []string) {
		for _, p := range paths {
			d, err := HashFile(filepath.Join(c.Dir, p))
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, d.SHA256)
		}
		return out
	}
	before := hashes()
	l, err := c.StartAsk(nil)
	if err != nil {
		t.Fatal(err)
	}
	answer(t, l, "?")
	if !slices.Equal(before, hashes()) {
		t.Error("changed")
	}
}

func TestLinkInAiIsRefused(t *testing.T) {
	c, _ := caseWithArtifact(t)
	if err := os.Symlink(filepath.Join(c.Dir, artifactsDir), filepath.Join(c.Dir, "ai")); err != nil {
		t.Skipf("links cannot be made here: %v", err)
	}
	if _, err := c.StartAsk(nil); err == nil {
		t.Error("ai is a link")
	}
	onlyProblem(t, c, "ai, which no audit entry names")
}

// An entry of a hostile log names what it likes; only the place that follows from its numbers is looked at.
func TestOddAskEntries(t *testing.T) {
	c, _, _ := askedCase(t)
	run := actionsOf(t, c)[0].Seq
	for want, x := range map[string]struct {
		action  string
		details map[string]any
	}{
		"has no question":     {"ai.answer", map[string]any{"run": run, "n": 9, "sha256": "x"}},
		"is not readable":     {"ai.question", map[string]any{"run": "../..", "n": 1}},
		"is of no session":    {"ai.question", map[string]any{"run": run + 1, "n": 1}},
		"was asked before":    {"ai.question", map[string]any{"run": run, "n": 1}},
		"already has its end": {"ai.failed", map[string]any{"run": run, "n": 1}},
	} {
		c, _, _ := askedCase(t)
		if _, err := c.Audit.Append(x.action, "", x.details); err != nil {
			t.Fatal(err)
		}
		onlyProblem(t, c, want)
	}
}
