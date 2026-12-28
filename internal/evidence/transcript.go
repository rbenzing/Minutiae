package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
)

// aiDir holds what was asked of a language model and what came back. It is no evidence and stands apart from the artifacts.
const aiDir = "ai"

// The audit actions of a session of questions. Every question is announced before it is asked, and has one end.
const (
	actionAskStart    = "ai.start"
	actionAskQuestion = "ai.question"
	actionAskAnswer   = "ai.answer"
	actionAskFailed   = "ai.failed"
)

// AskLog records one session of questions. It is not for use by several goroutines at once.
type AskLog struct {
	c    *Case
	run  int64 // the seq of its ai.start entry
	n    int   // of the last question
	open bool  // the last question has no end yet
}

// transcriptPath is where the transcript of a question stands, from the numbers of its audit entry alone.
func transcriptPath(run int64, n int) string {
	return path.Join(aiDir, strconv.FormatInt(run, 10), strconv.Itoa(n)+".json")
}

// StartAsk audits the start of a session with the model and server that identity describes.
func (c *Case) StartAsk(identity map[string]any) (*AskLog, error) {
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	if err := aiFolder(root); err != nil {
		return nil, err
	}
	e, err := c.Audit.Append(actionAskStart, "", identity)
	if err != nil {
		return nil, err
	}
	return &AskLog{c: c, run: e.Seq}, nil
}

// aiFolder refuses an ai that is no folder of its own, such as a link to another part of the case.
func aiFolder(root *os.Root) error {
	switch i, err := root.Lstat(aiDir); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !i.IsDir():
		return fmt.Errorf("%s in the case is not a folder", aiDir)
	}
	return nil
}

// File is where the transcript of the last question stands in the case.
func (l *AskLog) File() string { return transcriptPath(l.run, l.n) }

func (l *AskLog) entry(action string, more map[string]any) error {
	d := map[string]any{"run": l.run, "n": l.n}
	for k, v := range more {
		d[k] = v
	}
	_, err := l.c.Audit.Append(action, "", d)
	return err
}

// Question audits a question. It may be asked only when this gives no error.
func (l *AskLog) Question(text string) error {
	if l.open {
		return fmt.Errorf("question %d has no end yet", l.n)
	}
	l.n++
	if err := l.entry(actionAskQuestion, map[string]any{"question": text, "file": l.File()}); err != nil {
		return err
	}
	l.open = true
	return nil
}

// Answer stores the transcript of the open question and audits its hash.
func (l *AskLog) Answer(transcript []byte, cited []int64, struck int) error {
	if !l.open {
		return errors.New("no question is open")
	}
	name := l.File()
	if err := l.write(name, transcript); err != nil {
		return fmt.Errorf("transcript %s: %w", name, err)
	}
	h := sha256.Sum256(transcript)
	if cited == nil {
		cited = []int64{}
	}
	err := l.entry(actionAskAnswer, map[string]any{"file": name, "sha256": hex.EncodeToString(h[:]), "size": len(transcript), "cited": cited, "struck": struck})
	l.open = err != nil
	return err
}

// Failed audits that the open question got no answer.
func (l *AskLog) Failed(reason string) error {
	if !l.open {
		return errors.New("no question is open")
	}
	err := l.entry(actionAskFailed, map[string]any{"reason": reason})
	l.open = err != nil
	return err
}

func (l *AskLog) write(name string, b []byte) (err error) {
	root, err := os.OpenRoot(l.c.Dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if err := aiFolder(root); err != nil {
		return err
	}
	if err := root.MkdirAll(path.Dir(name), 0o750); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil { // half a transcript is of no use, and it is ours
		err = errors.Join(err, root.Remove(name))
	}
	return err
}
