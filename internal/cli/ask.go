package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/safetext"
)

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
	o := modelFlags(cmd)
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
		if err := checkHash(cmd.Context(), o); err != nil {
			return err
		}
		return runAsk(cmd.Context(), d, opts.json, *path, *o, args)
	}
	return cmd
}

// modelFlags are the flags that name a language model and its server.
func modelFlags(cmd *cobra.Command) *llm.Options {
	var o llm.Options
	cmd.Flags().StringVar(&o.Model, "model", "", "model file (GGUF)")
	cmd.Flags().StringVar(&o.ModelSHA256, "model-sha256", "", "SHA-256 the model file must have, from its publisher")
	cmd.Flags().StringVar(&o.Server, "server", "", "the program llama-server of llama.cpp")
	cmd.Flags().StringVar(&o.Device, "device", "", "where to compute, as llama-server --list-devices names it (default: the choice of the server)")
	return &o
}

// checkHash refuses a model without a hash to compare it with, and tells the one it has.
func checkHash(ctx context.Context, o *llm.Options) error {
	if o.ModelSHA256 == "" {
		sum, _, err := llm.HashFile(ctx, o.Model)
		if err != nil {
			return err
		}
		return usageErrorf("the model file has the SHA-256 %s; compare it with what its publisher states, then give it with --model-sha256", sum)
	}
	if b, err := hex.DecodeString(o.ModelSHA256); err != nil || len(b) != 32 {
		return usageErrorf("--model-sha256 needs 64 hexadecimal digits")
	}
	return nil
}

// startModel checks the files of the model, audits its start in c and starts it. The function it returns ends it.
func startModel(ctx context.Context, progress io.Writer, c *evidence.Case, o llm.Options) (_ *ask.Session, _ func() error, err error) {
	r, err := records.NewReader(c)
	if err != nil {
		return nil, nil, err
	}
	fmt.Fprintln(progress, "checking the model file")
	model, err := llm.Check(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, model.Close())
		}
	}()
	id := model.Identity()
	log, err := c.StartAsk(map[string]any{
		"model_file": id.ModelFile, "model_sha256": id.ModelSHA256, "model_bytes": id.ModelBytes,
		"server_version": id.ServerVersion, "server_sha256": id.ServerSHA256, "runtime_sha256": id.RuntimeSHA256, "runtime_files": id.RuntimeFiles,
		"device": o.Device, "context_tokens": llm.ContextTokens,
	})
	if err != nil {
		return nil, nil, err
	}
	fmt.Fprintln(progress, "starting the model")
	server, err := model.Start(ctx)
	if err != nil {
		return nil, nil, err
	}
	return ask.NewSession(r, server, id, log), func() error { return errors.Join(server.Close(), model.Close()) }, nil
}

func runAsk(ctx context.Context, d Deps, asJSON bool, path string, o llm.Options, args []string) (err error) {
	c, err := openCase(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Close()) }()
	session, stop, err := startModel(ctx, d.Err, c, o)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	s := asking{d: d, session: session}
	if len(args) == 1 {
		return s.one(ctx, args[0], asJSON, writeJSON)
	}
	return s.lines(ctx, asJSON)
}

type asking struct {
	d       Deps
	session *ask.Session
}

// one asks a question and shows the answer.
func (s *asking) one(ctx context.Context, question string, asJSON bool, write func(io.Writer, any) error) error {
	res, kept, err := s.session.Ask(ctx, question, write)
	if err != nil {
		return err
	}
	if asJSON {
		_, err = s.d.Out.Write(kept)
		return err
	}
	printAnswer(s.d.Out, res)
	return nil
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
		case ask.EndsOnlyTheQuestion(err):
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

func printAnswer(w io.Writer, res ask.Exchange) {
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
	if warnings := a.Warnings(); len(warnings) > 0 {
		fmt.Fprintln(w, "\nTake care:")
		for _, x := range warnings {
			fmt.Fprintln(w, "  -", safetext.Line(x))
		}
	}
	fmt.Fprintf(w, "\nKept in the case as %s.\n%s\n", res.File, res.Note)
}
