package protocol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/device"
)

// The questions, in the order they are sent. They ask who the phone is and change no setting of it (3GPP TS 27.007
// V15.5.0, clauses 5.1 to 5.4). There is no way to send another one.
const (
	atCall     = "AT"
	atMaker    = "AT+CGMI"
	atModel    = "AT+CGMM"
	atRevision = "AT+CGMR"
	atSerial   = "AT+CGSN"
)

// How an answer ended.
const (
	ATOK       = "ok"
	ATRefused  = "refused"   // the phone said ERROR
	ATNoAnswer = "no-answer" // no end of an answer in time
	ATTooLong  = "too-long"
	// ATInterrupted: the port failed or the examiner stopped it before the end of the answer.
	ATInterrupted = "interrupted"
)

const (
	atMaxAnswer = 4096      // the standard allows 2048 characters of text
	atMaxTalk   = 64 * 1024 // what a port may say by itself before a question
)

var (
	// ErrNoModem says that the port did not answer AT with OK. Nothing else was sent to it.
	ErrNoModem = fmt.Errorf("%w: the port does not answer AT commands", device.ErrUnsupported)
	// ErrPortTalks says that the port never fell silent, so that no question could be asked.
	ErrPortTalks = fmt.Errorf("%w: it talks without a pause", ErrNoModem)
	// ErrATUnfinished says that an answer had no end, so that no further question was sent.
	ErrATUnfinished = errors.New("an answer of the phone had no end")
	// ErrPortStuck says that the driver of the port did not come back from a call. Closing the port releases it.
	ErrPortStuck = errors.New("the driver of the port does not come back")
)

// ATAnswer is the answer to one question: its lines as the phone gave them, without echo and result.
type ATAnswer struct {
	Question string   `json:"question"`
	Lines    []string `json:"lines"`
	Result   string   `json:"result"`
	Detail   string   `json:"detail,omitempty"`
}

// ATIdentity is what a phone said of itself. IMEI is set only when the answer is one, with a right check digit;
// IMEINote says why it is not.
type ATIdentity struct {
	Answers  []ATAnswer `json:"answers"`
	IMEI     string     `json:"imei,omitempty"`
	IMEINote string     `json:"imei_note,omitempty"`
}

// AT asks a phone on a serial port who it is. Wait bounds one answer and one call of the driver, Settle the wait for a
// port that talks by itself. Hush is how long the port must be silent before the first question: something may still
// come for whoever used the port before.
type AT struct{ Wait, Settle, Hush time.Duration }

// DefaultAT gives a phone 5 seconds for an answer.
func DefaultAT() AT { return AT{Wait: 5 * time.Second, Settle: 5 * time.Second, Hush: time.Second} }

// Name is "at".
func (AT) Name() string { return "at" }

// Identify sends the questions one after the other. Every one is audited by rec before it is sent, and everything
// received is recorded. No question is sent twice or after one without a whole answer: OK does not say what it answers,
// so a late one would pass for the answer to the next question, and every answer would be that of the one before.
// The answers so far are returned with an error. After ErrPortStuck a call of the driver may still be running: it ends
// when the port is closed and records nothing.
func (a AT) Identify(ctx context.Context, port io.ReadWriter, rec Recorder) (ATIdentity, error) {
	id := ATIdentity{Answers: []ATAnswer{}, IMEINote: "not asked"}
	switch rec.(type) {
	case nil, NopRecorder, *NopRecorder:
		return id, fmt.Errorf("%w: AT commands need an auditing recorder", device.ErrDeviceWriteNotAllowed)
	}
	if err := a.quiet(ctx, port, rec, a.Hush); err != nil {
		return id, err
	}
	for _, q := range []string{atCall, atMaker, atModel, atRevision, atSerial} {
		if err := a.quiet(ctx, port, rec, 0); err != nil {
			return id, err
		}
		ans, err := a.ask(ctx, port, rec, q)
		id.Answers = append(id.Answers, ans)
		if q == atSerial {
			id.IMEI, id.IMEINote = "", "the phone did not answer the question"
		}
		switch {
		case err != nil:
			return id, err
		case q == atCall && (ans.Result != ATOK || len(ans.Lines) != 0):
			return id, ErrNoModem
		case ans.Result == ATNoAnswer || ans.Result == ATTooLong:
			return id, fmt.Errorf("%w: %s, %s; nothing was asked after it", ErrATUnfinished, q, ans.Result)
		case q == atSerial && ans.Result == ATRefused:
			id.IMEINote = "the phone refused the question"
		case q == atSerial:
			id.IMEI, id.IMEINote = imeiOf(ans.Lines)
		}
	}
	return id, nil
}

// ask sends q and reads until the answer ends.
func (a AT) ask(ctx context.Context, port io.ReadWriter, rec Recorder, q string) (ATAnswer, error) {
	var got []byte
	end := func(result string) ATAnswer {
		ans, _ := parseAnswer(q, got)
		ans.Result = result
		return ans
	}
	if err := a.sendOne(ctx, port, rec, []byte(q+"\r")); err != nil {
		return end(ATInterrupted), err
	}
	for late := time.Now().Add(a.Wait); time.Now().Before(late); {
		p, err := a.receive(ctx, port, rec)
		if err != nil {
			return end(ATInterrupted), err
		}
		if got = append(got, p...); len(got) > atMaxAnswer {
			got = got[:atMaxAnswer]
			return end(ATTooLong), nil
		}
		if ans, done := parseAnswer(q, got); done {
			return ans, nil
		}
	}
	return end(ATNoAnswer), nil
}

// quiet reads what the port says by itself until it is silent for the time of hush, and for one read at least.
func (a AT) quiet(ctx context.Context, port io.Reader, rec Recorder, hush time.Duration) error {
	silent := time.Now()
	for late, n := silent.Add(a.Settle+hush), 0; ; {
		p, err := a.receive(ctx, port, rec)
		if err != nil {
			return err
		}
		if len(p) == 0 && time.Since(silent) >= hush {
			return nil
		}
		if len(p) > 0 {
			silent = time.Now()
		}
		if n += len(p); n > atMaxTalk || time.Now().After(late) {
			return ErrPortTalks
		}
	}
}

// sendOne audits p, writes it and records the outcome.
func (a AT) sendOne(ctx context.Context, port io.Writer, rec Recorder, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := rec.TX(p); err != nil {
		return err
	}
	n, err := a.within(ctx, func() (int, error) { return port.Write(p) })
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, rec.TXResult(n, err))
}

// receive reads once; nothing after the read timeout of the port.
func (a AT) receive(ctx context.Context, port io.Reader, rec Recorder) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	buf := make([]byte, 1024)
	n, err := a.within(ctx, func() (int, error) { return port.Read(buf) })
	if n > 0 {
		if rerr := rec.RX(buf[:n]); rerr != nil {
			return nil, rerr
		}
		return buf[:n], nil // an error comes again with the next read
	}
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the port was closed: %w", io.ErrUnexpectedEOF)
	}
	return nil, err
}

// atGrace is what a call of the driver still gets after its time is over or the examiner stopped it: a healthy one is
// back within the read timeout, and what it brings is recorded.
const atGrace = time.Second

// within runs one call of the driver, which knows no time limit of its own for a write.
func (a AT) within(ctx context.Context, call func() (int, error)) (int, error) {
	type result struct {
		n   int
		err error
	}
	back := make(chan result, 1)
	go func() {
		n, err := call()
		back <- result{n, err}
	}()
	late := time.NewTimer(a.Wait)
	defer late.Stop()
	select {
	case r := <-back:
		return r.n, r.err
	case <-ctx.Done():
	case <-late.C:
	}
	grace := time.NewTimer(atGrace)
	defer grace.Stop()
	select {
	case r := <-back:
		return r.n, r.err
	case <-grace.C:
		return SentUnknown, errors.Join(ErrPortStuck, ctx.Err())
	}
}

// parseAnswer splits what came after question q into lines. It is done at a result line that has its line end.
func parseAnswer(q string, b []byte) (a ATAnswer, done bool) {
	a.Question = q
	rest := string(b)
	for first := true; rest != ""; {
		i := strings.IndexAny(rest, "\r\n")
		line, ended := rest, i >= 0
		if ended {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = ""
		}
		if line == "" {
			continue
		}
		if first && line == q {
			first = false
			continue // the echo
		}
		first = false
		if ended {
			switch {
			case line == "OK":
				a.Result = ATOK
				return a, true
			case line == "ERROR", strings.HasPrefix(line, "+CME ERROR:"), strings.HasPrefix(line, "+CMS ERROR:"):
				a.Result, a.Detail = ATRefused, strings.ToValidUTF8(line, "\uFFFD")
				return a, true
			}
		}
		a.Lines = append(a.Lines, strings.ToValidUTF8(line, "\uFFFD"))
	}
	return a, false
}

// imeiOf names the IMEI in the answer to AT+CGSN, or says why there is none. Some phones repeat the name of the command.
func imeiOf(lines []string) (imei, note string) {
	if len(lines) != 1 {
		return "", fmt.Sprintf("the answer has %d lines, so which is the IMEI is not known", len(lines))
	}
	s := strings.Trim(strings.TrimSpace(strings.TrimPrefix(lines[0], "+CGSN:")), `"`)
	if strings.Trim(s, "0123456789") != "" || (len(s) != 15 && len(s) != 16) {
		return "", "the answer is not an IMEI of 15 digits"
	}
	if len(s) == 16 {
		return "", "16 digits: this may be an IMEI with a software version, which has no check digit"
	}
	if strings.Trim(s, s[:1]) == "" {
		return "", "one digit repeated: a placeholder, not an IMEI"
	}
	sum := 0
	for i, c := range []byte(s) {
		d := int(c - '0')
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	if sum%10 != 0 {
		return "", "15 digits whose check digit is wrong"
	}
	return s, ""
}
