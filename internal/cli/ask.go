package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/safetext"
)

const askNote = "This is a lead, not evidence. Minutiae checked that the cited records exist and were read, not that the text follows from them."

// errNotAudited is a question whose end could not be written to the audit log. No other may follow it.
var errNotAudited = errors.New("the end of the question is not in the audit log")

// askResult is an answer as it is kept in the case and as --json shows it.
type askResult struct {
	Format   int           `json:"format"`
	Note     string        `json:"note"`
	Question string        `json:"question"`
	File     string        `json:"file"` // where it stands in the case
	Model    llm.Identity  `json:"model"`
	Answer   ask.Answer    `json:"answer"`
	Records  []citedRecord `json:"records"`
}

type citedRecord struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	State      string `json:"state"`
	Time       string `json:"time"`
	Summary    string `json:"summary"`
	ArtifactID string `json:"artifact_id"`
}

func newAskCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ask [question]",
		Short: "Ask a question about a case, answered by a language model on this computer",
		Long: "Lets a language model on this computer search the records of a case and answer a question in plain words. Minutiae\n" +
			"does the searching and the counting, takes out citations of records the model was not shown, and marks numbers and dates\n" +
			"whose origin it does not know. An answer is a lead, never evidence. Without a question it reads one from each line.\n\n" +
			"The model (a GGUF file) and the server that runs it (llama-server of llama.cpp) are yours to install; nothing is\n" +
			"downloaded. The server is open to this command alone and is told to use no network. The questions and answers are kept in\n" +
			"the folder ai of the case and in its audit log.",
	}
	path := caseFlag(cmd)
	var o llm.Options
	cmd.Flags().StringVar(&o.Model, "model", "", "model file (GGUF)")
	cmd.Flags().StringVar(&o.ModelSHA256, "model-sha256", "", "SHA-256 the model file must have, from its publisher")
	cmd.Flags().StringVar(&o.Server, "server", "", "the program llama-server of llama.cpp")
	cmd.Flags().StringVar(&o.Device, "device", "", "where to compute, as llama-server --list-devices names it (default: the choice of the server)")
	_ = cmd.MarkFlagRequired("model")
	_ = cmd.MarkFlagRequired("server")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 {
			return usageErrorf("ask takes one question; put it in quotation marks")
		}
		if len(args) == 1 {
			if err := ask.CheckQuestion(args[0]); err != nil {
				return usageError{err}
			}
		}
		if o.ModelSHA256 == "" {
			sum, _, err := llm.HashFile(cmd.Context(), o.Model)
			if err != nil {
				return err
			}
			return usageErrorf("the model file has the SHA-256 %s; compare it with what its publisher states, then give it with --model-sha256", sum)
		}
		if b, err := hex.DecodeString(o.ModelSHA256); err != nil || len(b) != 32 {
			return usageErrorf("--model-sha256 needs 64 hexadecimal digits")
		}
		return runAsk(cmd.Context(), d, opts.json, *path, o, args)
	}
	return cmd
}

func runAsk(ctx context.Context, d Deps, asJSON bool, path string, o llm.Options, args []string) (err error) {
	c, err := openCase(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Close()) }()
	r, err := records.NewReader(c)
	if err != nil {
		return err
	}
	fmt.Fprintln(d.Err, "checking the model file")
	model, err := llm.Check(ctx, o)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()
	id := model.Identity()
	log, err := c.StartAsk(map[string]any{
		"model_file": id.ModelFile, "model_sha256": id.ModelSHA256, "model_bytes": id.ModelBytes,
		"server_version": id.ServerVersion, "server_sha256": id.ServerSHA256, "runtime_sha256": id.RuntimeSHA256, "runtime_files": id.RuntimeFiles,
		"device": o.Device, "context_tokens": llm.ContextTokens,
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(d.Err, "starting the model")
	server, err := model.Start(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, server.Close()) }()
	s := asking{d: d, r: r, tools: ask.NewTools(r), model: server, id: id, log: log}
	if len(args) == 1 {
		return s.one(ctx, args[0], asJSON, writeJSON)
	}
	return s.lines(ctx, asJSON)
}

type asking struct {
	d     Deps
	r     *records.Reader
	tools *ask.Tools
	model ask.Model
	id    llm.Identity
	log   *evidence.AskLog
}

// one asks a question. What is shown was stored and audited before.
func (s *asking) one(ctx context.Context, question string, asJSON bool, write func(io.Writer, any) error) error {
	question = strings.TrimSpace(question)
	if err := ask.CheckQuestion(question); err != nil {
		return err
	}
	if err := s.log.Question(question); err != nil {
		return err
	}
	a, err := ask.Ask(ctx, s.model, s.tools, question)
	res := askResult{Format: 1, Note: askNote, Question: question, File: s.log.File(), Model: s.id, Answer: a, Records: []citedRecord{}}
	for _, id := range a.Cited {
		if err != nil {
			break
		}
		var r records.Full
		if r, err = s.r.Get(ctx, id); err == nil {
			res.Records = append(res.Records, citedOf(r))
		}
	}
	var kept bytes.Buffer
	if err == nil {
		err = write(&kept, res)
	}
	if err != nil {
		if e := s.log.Failed(err.Error()); e != nil {
			return errors.Join(err, errNotAudited, e)
		}
		return err
	}
	if err := s.log.Answer(kept.Bytes(), a.Cited, a.Struck); err != nil {
		return err
	}
	if asJSON {
		_, err = s.d.Out.Write(kept.Bytes())
		return err
	}
	printAnswer(s.d.Out, res)
	return nil
}

func citedOf(r records.Full) citedRecord {
	c := citedRecord{ID: r.ID, Type: r.Type, State: r.State(), Summary: r.Summary, ArtifactID: r.ArtifactID}
	if r.TS != nil {
		c.Time = r.TS.Display()
	}
	return c
}

// lines asks a question for each line. A question without an answer does not end it, a server or case that fails does.
func (s *asking) lines(ctx context.Context, asJSON bool) error {
	fmt.Fprintln(s.d.Err, "ready: one question on each line")
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	failed := 0
	lines, readErr := readLines(ctx, s.d.In)
	for {
		var q string
		var more bool
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case q, more = <-lines:
		}
		if !more {
			break
		}
		if strings.TrimSpace(q) == "" {
			continue
		}
		err := s.one(ctx, q, asJSON, writeNDJSON)
		switch {
		case err == nil:
		case errors.Is(err, evidence.ErrIntegrity), errors.Is(err, errNotAudited): // also when the question ran out of time
			return err
		case slices.ContainsFunc([]error{ask.ErrQuestion, ask.ErrTime, ask.ErrNoAnswer, llm.ErrBadReply, llm.ErrContextFull}, func(e error) bool { return errors.Is(err, e) }):
			failed++
			fmt.Fprintln(s.d.Err, "no answer:", escapeMultiline(err.Error()))
		default:
			return err
		}
	}
	if *readErr != nil {
		return fmt.Errorf("reading the questions: %w", *readErr)
	}
	if failed > 0 {
		return fmt.Errorf("questions without an answer: %d", failed)
	}
	return nil
}

// readLines sends the lines of in until its end or that of ctx. A read of a terminal cannot be broken off, so it is not waited
// for. The error is set once lines is closed.
func readLines(ctx context.Context, in io.Reader) (<-chan string, *error) {
	lines, failed := make(chan string), new(error)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
		*failed = sc.Err()
	}()
	return lines, failed
}

func printAnswer(w io.Writer, res askResult) {
	a := res.Answer
	// a record can make the model write what looks like our own lines, so each of its lines is marked
	fmt.Fprintln(w, "The model says:")
	for line := range strings.Lines(escapeMultiline(strings.TrimSpace(a.Text))) {
		fmt.Fprintf(w, "  | %s\n", strings.TrimSuffix(line, "\n"))
	}
	if len(a.Counts) > 0 {
		fmt.Fprintln(w, "\nCounted by Minutiae:")
		for _, n := range a.Counts {
			fmt.Fprintf(w, "  %d  %s\n", n.N, safetext.Line(n.What))
		}
	}
	if len(res.Records) > 0 {
		fmt.Fprintln(w, "\nRecords cited:")
		for _, r := range res.Records {
			at := r.Time
			if at == "" {
				at = "no time"
			}
			fmt.Fprintf(w, "  [%d] %s  %s  %s  %s  artifact %s\n", r.ID, printable(r.Type), at, r.State, safetext.Line(r.Summary), printable(r.ArtifactID))
		}
	}
	if warnings := warningsOf(a); len(warnings) > 0 {
		fmt.Fprintln(w, "\nTake care:")
		for _, x := range warnings {
			fmt.Fprintln(w, "  -", safetext.Line(x))
		}
	}
	fmt.Fprintf(w, "\nKept in the case as %s.\n%s\n", res.File, res.Note)
}

func warningsOf(a ask.Answer) []string {
	var out []string
	if !a.Supported {
		out = append(out, "no record and no count stands behind this answer")
	}
	switch {
	case a.Struck == 1:
		out = append(out, "1 citation was removed: the model was not shown such a record")
	case a.Struck > 1:
		out = append(out, fmt.Sprintf("%d citations were removed: the model was not shown such records", a.Struck))
	}
	if len(a.Unchecked) > 0 {
		out = append(out, "neither counted by Minutiae nor in a cited record: "+strings.Join(a.Unchecked, ", "))
	}
	if a.Incomplete {
		out = append(out, "the case could not be searched completely, so records can be missing")
	}
	return append(out, a.Limits...)
}
