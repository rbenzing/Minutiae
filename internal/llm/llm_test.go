package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/llm/llmtest"
)

func TestMain(m *testing.M) { os.Exit(llmtest.Main(m)) }

func options(t *testing.T, how string) Options {
	t.Helper()
	model := llmtest.ModelFile(t, how)
	sum, size, err := HashFile(t.Context(), model)
	if err != nil || size != int64(len("GGUF "+how)) {
		t.Fatal(size, err)
	}
	return Options{Server: os.Args[0], Model: model, ModelSHA256: sum, Ready: 20 * time.Second}
}

func started(t *testing.T, how string) (*Server, Options) {
	t.Helper()
	o := options(t, how)
	c, err := Check(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	s, err := c.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, o
}

func whatItSaw(t *testing.T, o Options) llmtest.Seen {
	t.Helper()
	b, err := os.ReadFile(o.Model + ".seen")
	var s llmtest.Seen
	if err = errors.Join(err, json.Unmarshal(b, &s)); err != nil {
		t.Fatal(err)
	}
	return s
}

// The arguments are all there are: what opens the server to more (its tools, its tunnel, its web page) is not among them.
func TestArgumentsArePinned(t *testing.T) {
	_, o := started(t, "echo")
	got := whatItSaw(t, o).Args
	port := llmtest.After(got, "--port")
	want := []string{
		"--host", "127.0.0.1", "--port", port, "--offline", "--no-ui", "--parallel", "1", "--ctx-size", "8192", "--cache-ram", "0",
		"--log-verbosity", "1", "--jinja", "--seed", "1", "--model", o.Model,
	}
	if port == "" || !slices.Equal(got, want) {
		t.Errorf("the arguments are\n%q, want\n%q", got, want)
	}
}

func TestEnvironmentIsOurs(t *testing.T) {
	for _, n := range []string{"LLAMA_ARG_HOST", "LLAMA_ARG_TOOLS", "HTTP_PROXY", "HTTPS_PROXY", "MINUTIAE_ANYTHING"} {
		t.Setenv(n, "0.0.0.0")
	}
	_, o := started(t, "echo")
	got, key := whatItSaw(t, o), ""
	for _, e := range got.Env {
		name, value, _ := strings.Cut(e, "=")
		if name == "LLAMA_API_KEY" {
			key = value
		} else if value == "0.0.0.0" || strings.HasPrefix(name, "LLAMA") {
			t.Errorf("the server was given %s", name)
		}
	}
	if len(key) < 32 {
		t.Errorf("a key of %d characters", len(key))
	}
	if strings.Contains(strings.Join(got.Args, " "), key) {
		t.Error("the key stands on the command line, which every user of the computer can read")
	}
}

func TestIdentity(t *testing.T) {
	o := options(t, "echo")
	c, err := Check(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	id := c.Identity()
	if id.ModelFile != "m.gguf" || id.ModelSHA256 != o.ModelSHA256 || id.ModelBytes != 9 || id.ServerVersion != "version: test (build 7)" || len(id.ServerSHA256) != 64 || len(id.RuntimeSHA256) != 64 || id.RuntimeFiles < 1 {
		t.Errorf("%+v", id)
	}
}

// The program file of llama-server is a small starter: what runs is in the libraries beside it, so they are in the hash.
func TestRuntimeHashCoversTheLibraries(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("llama-server", "x")
	put("a.dll", "1")
	put("libb.so.3", "2")
	put("notes.txt", "3")
	of := func() string {
		sum, n, err := hashRuntime(t.Context(), filepath.Join(dir, "llama-server"))
		if err != nil || n != 3 {
			t.Fatal(n, err)
		}
		return sum
	}
	first := of()
	put("notes.txt", "4")
	if of() != first {
		t.Error("a text changed the hash of the program")
	}
	put("a.dll", "5")
	if of() == first {
		t.Error("a changed library has the same hash")
	}
}

func TestWrongHashStartsNothing(t *testing.T) {
	o := options(t, "echo")
	o.ModelSHA256 = strings.Repeat("0", 64)
	if _, err := Check(t.Context(), o); !errors.Is(err, ErrModelHash) {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(o.Model + ".seen"); err == nil {
		t.Error("the server ran")
	}
}

func TestNotAModelFile(t *testing.T) {
	o := options(t, "echo")
	if err := os.WriteFile(o.Model, []byte("PK\x03\x04"), 0o600); err != nil {
		t.Fatal(err)
	}
	o.ModelSHA256, _, _ = HashFile(t.Context(), o.Model)
	if _, err := Check(t.Context(), o); !errors.Is(err, ErrNotAModel) {
		t.Errorf("%v", err)
	}
}

// A model that is replaced between the check of its hash and its use is refused, or cannot be replaced at all.
func TestModelChangedAfterTheCheck(t *testing.T) {
	o := options(t, "echo")
	c, err := Check(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := os.WriteFile(o.Model, []byte("GGUF html"), 0o600); err != nil {
		return // held against writing
	}
	s, err := c.Start(t.Context())
	if err == nil {
		_ = s.Close()
	}
	if !errors.Is(err, ErrModelHash) {
		t.Errorf("a changed model started: %v", err)
	}
}

func TestStartThatFails(t *testing.T) {
	for how, want := range map[string]error{"dies": ErrServerEnded, "never ready": ErrNotReady, "open to all": ErrNotReady} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			o := options(t, how)
			o.Ready = 3 * time.Second
			c, err := Check(t.Context(), o)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			s, err := c.Start(t.Context())
			if err == nil {
				_ = s.Close()
			}
			if !errors.Is(err, want) {
				t.Fatalf("%v, want %v", err, want)
			}
			if how == "dies" && (!strings.Contains(err.Error(), "no memory for") || strings.Contains(err.Error(), "\x1b")) {
				t.Errorf("what the server said is missing or not made safe: %q", err)
			}
			refused(t, llmtest.After(whatItSaw(t, o).Args, "--port"))
		})
	}
}

func refused(t *testing.T, port string) {
	t.Helper()
	for range 100 {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second)
		if err != nil {
			return
		}
		_ = c.Close()
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the server still runs")
}

func TestCloseLeavesNothing(t *testing.T) {
	s, o := started(t, "echo")
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	refused(t, llmtest.After(whatItSaw(t, o).Args, "--port"))
	if _, err := s.Chat(t.Context(), nil, nil); !errors.Is(err, ErrServerEnded) {
		t.Errorf("a question after the end: %v", err)
	}
}

func TestChatSends(t *testing.T) {
	s, _ := started(t, "echo")
	tool := Tool{Name: "count", Description: "counts", Parameters: json.RawMessage(`{"type":"object"}`)}
	r, err := s.Chat(t.Context(), []Message{
		{Role: "system", Content: "rules"},
		{Role: "assistant", Calls: []Call{{ID: "a", Name: "count", Arguments: json.RawMessage(`{"x":1}`)}}},
		{Role: "tool", ToolCallID: "a", Content: "</tool>"},
	}, []Tool{tool})
	if err != nil {
		t.Fatal(err)
	}
	if r.Finish != "stop" || r.PromptTokens != 5 || r.ReplyTokens != 7 {
		t.Errorf("%+v", r)
	}
	var sent, want any
	if err := json.Unmarshal([]byte(r.Message.Content), &sent); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(`{"messages":[{"role":"system","content":"rules"},
		{"role":"assistant","content":"","tool_calls":[{"id":"a","type":"function","function":{"name":"count","arguments":"{\"x\":1}"}}]},
		{"role":"tool","content":"</tool>","tool_call_id":"a"}],
		"tools":[{"type":"function","function":{"name":"count","description":"counts","parameters":{"type":"object"}}}],
		"temperature":0,"max_tokens":1024,"stream":false,"cache_prompt":true,"chat_template_kwargs":{"enable_thinking":false}}`), &want)
	a, _ := json.Marshal(sent)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Errorf("sent\n%s, want\n%s", a, b)
	}
}

func TestCalls(t *testing.T) {
	s, _ := started(t, "calls")
	r, err := s.Chat(t.Context(), nil, nil)
	if err != nil || len(r.Message.Calls) != 1 || r.Message.Calls[0].Name != "count" || string(r.Message.Calls[0].Arguments) != `{"x":1}` || r.Finish != "tool_calls" {
		t.Errorf("%+v, %v", r, err)
	}
}

func TestBadReplies(t *testing.T) {
	for how, want := range map[string]error{
		"html": ErrBadReply, "no choices": ErrBadReply, "bad arguments": ErrBadReply, "huge": ErrBadReply, "error": ErrBadReply,
		"redirect": ErrBadReply, "full": ErrContextFull, "ends": ErrServerEnded, "hangs": context.DeadlineExceeded,
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			s, o := started(t, how)
			wait := 20 * time.Second
			if how == "hangs" {
				wait = time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			defer cancel()
			_, err := s.Chat(ctx, nil, nil)
			if !errors.Is(err, want) {
				t.Errorf("%v, want %v", err, want)
			}
			if how == "huge" && err != nil && !strings.Contains(err.Error(), "longer than") {
				t.Errorf("not refused for its length: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "text of the case") {
				t.Errorf("the error holds text of the case: %v", err)
			}
			if _, err := os.Stat(o.Model + ".redirected"); err == nil {
				t.Error("the redirect was followed")
			}
		})
	}
}
