package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
)

type askedQuestion struct {
	seq    int64
	file   string
	sha256 string
	ended  bool
}

// verifyTranscripts holds the folder ai against the audit log: every answer has its file with the audited hash, and no
// file is there that the log does not name. A question without an end is what a program that was ended leaves: a notice.
func (c *Case) verifyTranscripts(ctx context.Context, rep *VerifyReport, entries []AuditEntry) {
	order, byFile := askedQuestions(rep, entries)
	found := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(c.Dir, aiDir), func(p string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(c.Dir, p)
		if relErr != nil {
			rel = p
		}
		rel = filepath.ToSlash(rel)
		switch {
		case err != nil && rel == aiDir && errors.Is(err, fs.ErrNotExist):
			return nil // nothing was asked, or it is missed below
		case err != nil:
			rep.problemf("transcripts unreadable at %s: %v", rel, err)
		case d.IsDir():
		case byFile[rel] == nil || !d.Type().IsRegular() || byFile[rel].ended && byFile[rel].sha256 == "":
			rep.problemf("there is %s, which no audit entry names", rel)
		default:
			found[rel] = true
		}
		return nil
	})
	for _, q := range order {
		switch {
		case !q.ended && found[q.file]:
			rep.noticef("audit seq %d: a question has neither an answer nor a failure; %s is there without a hash to check it", q.seq, q.file)
		case !q.ended:
			rep.noticef("audit seq %d: a question has neither an answer nor a failure (the program was ended)", q.seq)
		case q.sha256 == "": // it failed
		case !found[q.file]:
			rep.problemf("transcript %s is missing", q.file)
		default:
			d, err := hashFileContext(ctx, filepath.Join(c.Dir, filepath.FromSlash(q.file)), func(int64) {})
			switch {
			case ctxCaused(ctx, err):
				rep.cancelCut = true
				return
			case err != nil:
				rep.problemf("transcript %s is unreadable: %v", q.file, err)
			case d.SHA256 != q.sha256:
				rep.problemf("transcript %s does not have the audited hash", q.file)
			}
		}
	}
}

// askedQuestions reads the ai entries. Where a transcript stands follows from the numbers and never from the path they name.
func askedQuestions(rep *VerifyReport, entries []AuditEntry) ([]*askedQuestion, map[string]*askedQuestion) {
	var order []*askedQuestion
	byFile := map[string]*askedQuestion{}
	var starts []int64
	for _, e := range entries {
		if e.Action == actionAskStart {
			starts = append(starts, e.Seq)
		}
		if e.Action != actionAskQuestion && e.Action != actionAskAnswer && e.Action != actionAskFailed {
			continue
		}
		var d struct {
			Run    int64  `json:"run"`
			N      int    `json:"n"`
			SHA256 string `json:"sha256"`
		}
		b, err := json.Marshal(e.Details)
		if err == nil {
			err = json.Unmarshal(b, &d)
		}
		if err != nil {
			rep.problemf("audit seq %d: %s is not readable: %v", e.Seq, e.Action, err)
			continue
		}
		file := transcriptPath(d.Run, d.N)
		q := byFile[file]
		switch {
		case e.Action == actionAskQuestion && !slices.Contains(starts, d.Run):
			rep.problemf("audit seq %d: the question is of no session", e.Seq)
		case e.Action == actionAskQuestion && q != nil:
			rep.problemf("audit seq %d: question %d of session %d was asked before", e.Seq, d.N, d.Run)
		case e.Action == actionAskQuestion:
			q = &askedQuestion{seq: e.Seq, file: file}
			order, byFile[file] = append(order, q), q
		case q == nil:
			rep.problemf("audit seq %d: %s has no question", e.Seq, e.Action)
		case q.ended:
			rep.problemf("audit seq %d: question %d of session %d already has its end", e.Seq, d.N, d.Run)
		case e.Action == actionAskAnswer && d.SHA256 == "":
			rep.problemf("audit seq %d: the answer has no hash", e.Seq)
		default:
			q.ended = true
			if e.Action == actionAskAnswer {
				q.sha256 = d.SHA256
			}
		}
	}
	return order, byFile
}
