package ask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/records"
)

// Note goes with every answer.
const Note = "This is a lead, not evidence. Minutiae checked that the cited records exist and were read, not that the text follows from them."

// ErrNotAudited is a question that the audit log did not take, or not its end. No other may follow it.
var ErrNotAudited = errors.New("the question is not in the audit log as it has to be")

// Exchange is a question with its answer as it is kept in the case and shown.
type Exchange struct {
	Format   int           `json:"format"`
	Note     string        `json:"note"`
	Question string        `json:"question"`
	File     string        `json:"file"` // where it stands in the case
	Model    llm.Identity  `json:"model"`
	Answer   Answer        `json:"answer"`
	Records  []CitedRecord `json:"records"`
}

// CitedRecord is what is told of a record that an answer cites.
type CitedRecord struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	State      string `json:"state"`
	Time       string `json:"time"`
	Summary    string `json:"summary"`
	ArtifactID string `json:"artifact_id"`
}

// Session asks one model about one case, one question at a time.
type Session struct {
	r     *records.Reader
	tools *Tools
	model Model
	id    llm.Identity
	log   *evidence.AskLog
}

// NewSession is for a model that id describes and whose start is in log.
func NewSession(r *records.Reader, m Model, id llm.Identity, log *evidence.AskLog) *Session {
	return &Session{r: r, tools: NewTools(r), model: m, id: id, log: log}
}

// Ask asks a question. An answer is handed over only once it is stored in the case, as encode writes it, and audited; the
// bytes are what was stored.
func (s *Session) Ask(ctx context.Context, question string, encode func(io.Writer, any) error) (Exchange, []byte, error) {
	question = strings.TrimSpace(question)
	if err := CheckQuestion(question); err != nil {
		return Exchange{}, nil, err
	}
	if err := s.log.Question(question); err != nil {
		return Exchange{}, nil, errors.Join(err, ErrNotAudited)
	}
	a, err := Ask(ctx, s.model, s.tools, question)
	res := Exchange{Format: 1, Note: Note, Question: question, File: s.log.File(), Model: s.id, Answer: a, Records: []CitedRecord{}}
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
		err = encode(&kept, res)
	}
	if err != nil {
		if e := s.log.Failed(err.Error()); e != nil {
			err = errors.Join(err, ErrNotAudited, e)
		}
		return Exchange{}, nil, err
	}
	if err := s.log.Answer(kept.Bytes(), a.Cited, a.Struck); err != nil {
		return Exchange{}, nil, errors.Join(err, ErrNotAudited)
	}
	return res, kept.Bytes(), nil
}

func citedOf(r records.Full) CitedRecord {
	c := CitedRecord{ID: r.ID, Type: r.Type, State: r.State(), Summary: r.Summary, ArtifactID: r.ArtifactID}
	if r.TS != nil {
		c.Time = r.TS.Display()
	}
	return c
}

// EndsOnlyTheQuestion tells whether another question can follow one that got no answer for this reason. Damage of the case
// and an audit log that takes no entry end the session, also when the question ran out of time.
func EndsOnlyTheQuestion(err error) bool {
	is := func(e error) bool { return errors.Is(err, e) }
	return !is(evidence.ErrIntegrity) && !is(ErrNotAudited) &&
		slices.ContainsFunc([]error{ErrQuestion, ErrTime, ErrNoAnswer, llm.ErrBadReply, llm.ErrContextFull}, is)
}

// Warnings are what a reader of the answer has to know.
func (a Answer) Warnings() []string {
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

// Part is a piece of an answer. One with a record is a citation of it that counts.
type Part struct {
	Text   string
	Record int64
}

// Parts is the text of the answer in pieces, so that its citations can lead to their records.
func (a Answer) Parts() []Part {
	quoted := quotation.FindAllStringIndex(a.Text, -1)
	var out []Part
	at := 0
	for _, m := range oneRecord.FindAllStringSubmatchIndex(a.Text, -1) {
		id, err := strconv.ParseInt(a.Text[m[2]:m[3]], 10, 64)
		if err != nil || !slices.Contains(a.Cited, id) || slices.ContainsFunc(quoted, func(q []int) bool { return q[0] < m[0] && m[1] < q[1] }) {
			continue
		}
		if at < m[0] {
			out = append(out, Part{Text: a.Text[at:m[0]]})
		}
		out = append(out, Part{Text: a.Text[m[0]:m[1]], Record: id})
		at = m[1]
	}
	if at < len(a.Text) {
		out = append(out, Part{Text: a.Text[at:]})
	}
	return out
}
