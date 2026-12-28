// Package llmtest lets a test binary play the server of a language model, so that no test needs a model.
package llmtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Main runs the tests, or the server when the binary was started with the arguments of one. How the server behaves stands in
// the model file, since its environment is chosen by the code under test.
func Main(m *testing.M) int {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version":
			fmt.Fprintln(os.Stderr, "version: test (build 7)\nbuilt for a test")
			return 0
		case "--host":
			fake(os.Args[1:])
			return 3
		}
	}
	return m.Run()
}

// Seen is what the server was started with. It is written beside the model file, with the ending ".seen".
type Seen struct{ Args, Env []string }

// After is the argument that follows name.
func After(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func fake(args []string) {
	model := After(args, "--model")
	b, err := os.ReadFile(model) //nolint:gosec // the file of the test
	if err != nil {
		return
	}
	how := strings.TrimPrefix(string(b), "GGUF ")
	said, _ := json.Marshal(Seen{args, os.Environ()})
	if os.WriteFile(model+".seen", said, 0o600) != nil { //nolint:gosec // the folder of the test
		return
	}
	if how == "dies" {
		fmt.Fprintln(os.Stderr, "no memory for \x1b[31mthis")
		return
	}
	key := os.Getenv("LLAMA_API_KEY")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if how == "never ready" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("GET /props", func(w http.ResponseWriter, r *http.Request) {
		if how != "open to all" && r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if key == "" || r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if turns, ok := strings.CutPrefix(how, "script "); ok {
			play(w, r, turns)
			return
		}
		switch how {
		case "echo":
			body, _ := io.ReadAll(r.Body)
			text, _ := json.Marshal(string(body))
			_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":%s}}],"usage":{"prompt_tokens":5,"completion_tokens":7}}`, text)
		case "calls":
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"a","type":"function","function":{"name":"count","arguments":"{\"x\":1}"}}]}}]}`)
		case "bad arguments":
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","function":{"name":"count","arguments":"{"}}]}}]}`)
		case "html":
			_, _ = io.WriteString(w, `<html>`)
		case "no choices":
			_, _ = io.WriteString(w, `{"choices":[]}`)
		case "redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		case "huge":
			for range 80 {
				_, _ = io.WriteString(w, strings.Repeat(" ", 1<<20))
			}
		case "full":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":400,"type":"exceed_context_size_error","message":"text of the case"}}`)
		case "error":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"text of the case"}}`)
		case "ends":
			os.Exit(1)
		case "hangs":
			time.Sleep(time.Minute)
		}
	})
	mux.HandleFunc("/elsewhere", func(http.ResponseWriter, *http.Request) {
		_ = os.WriteFile(model+".redirected", nil, 0o600) //nolint:gosec // the folder of the test
	})
	s := http.Server{Addr: After(args, "--host") + ":" + After(args, "--port"), Handler: mux, ReadHeaderTimeout: time.Second}
	_ = s.ListenAndServe()
}

// play says the message of a turn, which is known by what the model has said since the last question.
func play(w http.ResponseWriter, r *http.Request, turns string) {
	var q struct{ Messages []struct{ Role string } }
	var says []json.RawMessage
	if json.NewDecoder(r.Body).Decode(&q) != nil || json.Unmarshal([]byte(turns), &says) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	turn := 0
	for _, m := range q.Messages {
		if m.Role == "assistant" {
			turn++
		}
	}
	_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":%s}]}`, says[min(turn, len(says)-1)])
}

// Script is a behaviour: the server says these messages, JSON objects as the protocol has them, one for each turn.
func Script(messages ...string) string { return "script [" + strings.Join(messages, ",") + "]" }

// ModelFile writes a model that makes the fake server behave so.
func ModelFile(t *testing.T, how string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(p, []byte("GGUF "+how), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
