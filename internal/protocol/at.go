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
)

const (
	atMaxAnswer = 4096      // the standard allows 2048 characters of text
	atMaxTalk   = 64 * 1024 // what a port may say by itself before a question
)

var (
	// ErrNoModem says that the port did not answer AT with OK. Nothing else was sent to it.
	ErrNoModem = fmt.Errorf("%w: the port does not answer AT commands", device.ErrUnsupported)
	// ErrATUnfinished says that an answer had no end, so that no further question was sent.
	ErrATUnfinished = errors.New("an answer of the phone had no end")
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

// AT asks a phone on a serial port who it is. Wait bounds one answer, Settle the wait for a port that talks by itself.
type AT struct{ Wait, Settle time.Duration }

// DefaultAT gives a phone 5 seconds for an answer.
func DefaultAT() AT { return AT{Wait: 5 * time.Second, Settle: 3 * time.Second} }

// Name is "at".
func (AT) Name() string { return "at" }

// Identify sends the questions one after the other. Every one is audited by rec before it is sent, and everything
// received is recorded. The answers so far are returned with an error.
func (a AT) Identify(ctx context.Context, port io.ReadWriter, rec Recorder) (ATIdentity, error) {
	id := ATIdentity{Answers: []ATAnswer{}}
	switch rec.(type) {
	case nil, NopRecorder, *NopRecorder:
		return id, fmt.Errorf("%w: AT commands need an auditing recorder", device.ErrDeviceWriteNotAllowed)
	}
	// Called twice at most: the first AT may only wake the phone or set its speed.
	first, err := a.ask(ctx, port, rec, atCall)
	if err == nil && first.Result == ATNoAnswer {
		first, err = a.ask(ctx, port, rec, atCall)
	}
	if err != nil {
		return id, err
	}
	id.Answers = append(id.Answers, first)
	if first.Result != ATOK {
		return id, ErrNoModem
	}
	for _, q := range []string{atMaker, atModel, atRevision, atSerial} {
		ans, err := a.ask(ctx, port, rec, q)
		if err != nil {
			return id, err
		}
		id.Answers = append(id.Answers, ans)
		if ans.Result == ATNoAnswer || ans.Result == ATTooLong {
			return id, fmt.Errorf("%w: %s, %s; nothing was asked after it", ErrATUnfinished, q, ans.Result)
		}
		if q == atSerial && ans.Result == ATOK {
			id.IMEI, id.IMEINote = imeiOf(ans.Lines)
		}
	}
	return id, nil
}

// ask waits until the port is quiet, sends q and reads until the answer ends.
func (a AT) ask(ctx context.Context, port io.ReadWriter, rec Recorder, q string) (ATAnswer, error) {
	if err := a.quiet(ctx, port, rec); err != nil {
		return ATAnswer{}, err
	}
	if err := send(port, rec, []byte(q+"\r")); err != nil {
		return ATAnswer{}, err
	}
	var got []byte
	for end := time.Now().Add(a.Wait); time.Now().Before(end); {
		p, err := receive(ctx, port, rec)
		if err != nil {
			return ATAnswer{}, err
		}
		got = append(got, p...)
		if len(got) > atMaxAnswer {
			ans, _ := parseAnswer(q, got[:atMaxAnswer])
			ans.Result = ATTooLong
			return ans, nil
		}
		if ans, done := parseAnswer(q, got); done {
			return ans, nil
		}
	}
	ans, _ := parseAnswer(q, got)
	ans.Result = ATNoAnswer
	return ans, nil
}

// quiet reads what the port says by itself until a read brings nothing.
func (a AT) quiet(ctx context.Context, port io.Reader, rec Recorder) error {
	end, n := time.Now().Add(a.Settle), 0
	for {
		p, err := receive(ctx, port, rec)
		if err != nil {
			return err
		}
		if len(p) == 0 {
			return nil
		}
		if n += len(p); n > atMaxTalk || time.Now().After(end) {
			return fmt.Errorf("%w: it talks without a pause", ErrNoModem)
		}
	}
}

// receive reads once; nothing after the read timeout of the port.
func receive(ctx context.Context, port io.Reader, rec Recorder) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	buf := make([]byte, 1024)
	n, err := port.Read(buf)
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
