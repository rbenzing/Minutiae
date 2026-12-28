package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	maxReplyBytes = 4 << 20

	// ReplyTokens is how long an answer of the model can get.
	ReplyTokens = 1024
)

// Message is one part of a conversation with the model.
type Message struct {
	Role       string // system, user, assistant or tool
	Content    string
	ToolCallID string // of a tool's message: the call it answers
	Calls      []Call // of an assistant's message: what it wants called
}

// Call is a tool the model wants called. Arguments are valid JSON and nothing more is known of them.
type Call struct {
	ID, Name  string
	Arguments json.RawMessage
}

// Tool describes a function to the model; Parameters is a JSON schema.
type Tool struct {
	Name, Description string
	Parameters        json.RawMessage
}

// Reply is an answer of the model.
type Reply struct {
	Message                   Message
	Finish                    string // stop, tool_calls or length (cut at its limit)
	PromptTokens, ReplyTokens int
}

type wireFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Arguments   *string         `json:"arguments,omitempty"`
}

type wireCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []wireCall `json:"tool_calls,omitempty"`
}

type wireRequest struct {
	Messages    []wireMessage   `json:"messages"`
	Tools       []wireCall      `json:"tools,omitempty"`
	Temperature float64         `json:"temperature"`
	MaxTokens   int             `json:"max_tokens"`
	Stream      bool            `json:"stream"`
	CachePrompt bool            `json:"cache_prompt"`
	Template    map[string]bool `json:"chat_template_kwargs"`
}

type wireReply struct {
	Choices []struct {
		Finish  string      `json:"finish_reason"`
		Message wireMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		Prompt int `json:"prompt_tokens"`
		Reply  int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Type string `json:"type"`
	} `json:"error"`
}

// Chat gives the model a conversation and the tools it may ask for, and returns its next message.
func (s *Server) Chat(ctx context.Context, msgs []Message, tools []Tool) (Reply, error) {
	q := wireRequest{Messages: []wireMessage{}, MaxTokens: ReplyTokens, CachePrompt: true, Template: map[string]bool{"enable_thinking": false}}
	for _, m := range msgs {
		w := wireMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID}
		for _, c := range m.Calls {
			args := string(c.Arguments)
			w.ToolCalls = append(w.ToolCalls, wireCall{c.ID, "function", wireFunction{Name: c.Name, Arguments: &args}})
		}
		q.Messages = append(q.Messages, w)
	}
	for _, t := range tools {
		q.Tools = append(q.Tools, wireCall{Type: "function", Function: wireFunction{Name: t.Name, Description: t.Description, Parameters: t.Parameters}})
	}
	body, err := json.Marshal(q)
	if err != nil {
		return Reply{}, fmt.Errorf("question for the model: %w", err)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case <-s.child.Done():
			cancel(ErrServerEnded)
		case <-ctx.Done():
		}
	}()
	w, code, err := s.post(ctx, body)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, ErrServerEnded) {
			return Reply{}, cause
		}
		if s.ended() {
			return Reply{}, fmt.Errorf("%w: %w%s", ErrServerEnded, s.why(), s.said)
		}
		return Reply{}, err
	}
	if w.Error != nil && w.Error.Type == "exceed_context_size_error" {
		return Reply{}, ErrContextFull
	}
	if code != http.StatusOK { // its words can hold text of the case
		return Reply{}, fmt.Errorf("%w: status %d", ErrBadReply, code)
	}
	return reply(w)
}

func reply(w wireReply) (Reply, error) {
	if len(w.Choices) != 1 {
		return Reply{}, fmt.Errorf("%w: %d answers", ErrBadReply, len(w.Choices))
	}
	c := w.Choices[0]
	r := Reply{Message: Message{Role: "assistant", Content: c.Message.Content}, Finish: c.Finish, PromptTokens: w.Usage.Prompt, ReplyTokens: w.Usage.Reply}
	for _, t := range c.Message.ToolCalls {
		if t.Function.Arguments == nil || !json.Valid([]byte(*t.Function.Arguments)) {
			return Reply{}, fmt.Errorf("%w: a call whose arguments are no JSON", ErrBadReply)
		}
		r.Message.Calls = append(r.Message.Calls, Call{t.ID, t.Function.Name, json.RawMessage(*t.Function.Arguments)})
	}
	return r, nil
}

func (s *Server) post(ctx context.Context, body []byte) (w wireReply, code int, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return w, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err := s.http.Do(req)
	if err != nil {
		return w, 0, fmt.Errorf("%w: %w", ErrBadReply, err)
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxReplyBytes+1))
	if err != nil {
		return w, 0, fmt.Errorf("%w: %w", ErrBadReply, err)
	}
	if len(b) > maxReplyBytes {
		return w, 0, fmt.Errorf("%w: it is longer than %d bytes", ErrBadReply, maxReplyBytes)
	}
	if err := json.Unmarshal(b, &w); err != nil && res.StatusCode == http.StatusOK {
		return w, 0, fmt.Errorf("%w: no JSON", ErrBadReply)
	}
	return w, res.StatusCode, nil
}

// ended reports whether the server is gone. A broken connection can come a moment before its end is seen.
func (s *Server) ended() bool {
	select {
	case <-s.child.Done():
		return true
	case <-time.After(time.Second):
		return false
	}
}
