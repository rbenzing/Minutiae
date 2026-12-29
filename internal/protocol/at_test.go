package protocol

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/device"
)

// fakePhone answers each command line with what answers holds for it, one piece per read.
type fakePhone struct {
	answers map[string][]string
	pending []string
	asked   []string
	chatter string // given at every read that has nothing else
	err     error  // of a read once all pieces are read and errAfter questions were asked

	errAfter int
}

func (p *fakePhone) Read(b []byte) (int, error) {
	if len(p.pending) > 0 {
		n := copy(b, p.pending[0])
		if p.pending[0] = p.pending[0][n:]; p.pending[0] == "" {
			p.pending = p.pending[1:]
		}
		return n, nil
	}
	if p.err != nil && len(p.asked) >= max(1, p.errAfter) {
		return 0, p.err
	}
	if p.chatter != "" {
		return copy(b, p.chatter), nil
	}
	time.Sleep(time.Millisecond)
	return 0, nil
}

func (p *fakePhone) Write(b []byte) (int, error) {
	q := string(b)
	p.asked = append(p.asked, q)
	p.pending = append(p.pending, p.answers[q]...)
	return len(b), nil
}

// atRecorder is a real recorder for the tests: it keeps what it is told.
type atRecorder struct {
	rx, tx []string
	sent   []int
	txErr  error
}

func (r *atRecorder) RX(p []byte) error { r.rx = append(r.rx, string(p)); return nil }
func (r *atRecorder) TX(p []byte) error {
	if r.txErr != nil {
		return r.txErr
	}
	r.tx = append(r.tx, string(p))
	return nil
}
func (r *atRecorder) TXResult(n int, _ error) error { r.sent = append(r.sent, n); return nil }
func (r *atRecorder) Finish(error) error            { return nil }

var quickAT = AT{Wait: 60 * time.Millisecond, Settle: 30 * time.Millisecond, Hush: 5 * time.Millisecond}

func phone(over map[string][]string) *fakePhone {
	a := map[string][]string{
		"AT\r":      {"\r\nOK\r\n"},
		"AT+CGMI\r": {"\r\nExample Telecom\r\n\r\nOK\r\n"},
		"AT+CGMM\r": {"\r\nModel 1\r\n", "\r\nOK\r\n"},
		"AT+CGMR\r": {"\r\n1.00\r\n\r\nO", "K\r", "\n"},
		"AT+CGSN\r": {"\r\n490154203237518\r\n\r\nOK\r\n"}, // the example of the standard, clause 5.4
	}
	for k, v := range over {
		a[k] = v
	}
	return &fakePhone{answers: a}
}

var allQuestions = []string{"AT\r", "AT+CGMI\r", "AT+CGMM\r", "AT+CGMR\r", "AT+CGSN\r"}

func TestATIdentifyAsksFiveThingsAndNothingElse(t *testing.T) {
	p, rec := phone(nil), &atRecorder{}
	id, err := quickAT.Identify(t.Context(), p, rec)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.asked, allQuestions) || !reflect.DeepEqual(rec.tx, allQuestions) {
		t.Errorf("sent %q, recorded %q", p.asked, rec.tx)
	}
	want := []ATAnswer{
		{"AT", nil, ATOK, ""},
		{"AT+CGMI", []string{"Example Telecom"}, ATOK, ""},
		{"AT+CGMM", []string{"Model 1"}, ATOK, ""},
		{"AT+CGMR", []string{"1.00"}, ATOK, ""},
		{"AT+CGSN", []string{"490154203237518"}, ATOK, ""},
	}
	if !reflect.DeepEqual(id.Answers, want) || id.IMEI != "490154203237518" {
		t.Errorf("identity = %+v", id)
	}
	if got := strings.Join(rec.rx, ""); !strings.HasPrefix(got, "\r\nOK\r\n\r\nExample") || !strings.HasSuffix(got, "518\r\n\r\nOK\r\n") {
		t.Errorf("recorded %q", got)
	}
}

func TestATAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer []string
		want   ATAnswer
	}{
		{"echo", []string{"AT+CGMI\r\r\nMaker\r\n\r\nOK\r\n"}, ATAnswer{"AT+CGMI", []string{"Maker"}, ATOK, ""}},
		{"several lines", []string{"\r\nMaker\r\nBuilt for you\r\n\r\nOK\r\n"}, ATAnswer{"AT+CGMI", []string{"Maker", "Built for you"}, ATOK, ""}},
		{"nothing but OK", []string{"\r\nOK\r\n"}, ATAnswer{"AT+CGMI", nil, ATOK, ""}},
		{"ERROR", []string{"\r\nERROR\r\n"}, ATAnswer{"AT+CGMI", nil, ATRefused, "ERROR"}},
		{"CME", []string{"\r\n+CME ERROR: 100\r\n"}, ATAnswer{"AT+CGMI", nil, ATRefused, "+CME ERROR: 100"}},
		{"OK inside a line is text", []string{"\r\nOK Mobile\r\nNOT OK\r\n\r\nOK\r\n"}, ATAnswer{"AT+CGMI", []string{"OK Mobile", "NOT OK"}, ATOK, ""}},
		{"not text", []string{"\r\nM\xff\r\n\r\nOK\r\n"}, ATAnswer{"AT+CGMI", []string{"M\uFFFD"}, ATOK, ""}},
	} {
		p := phone(map[string][]string{"AT+CGMI\r": tc.answer})
		id, err := quickAT.Identify(t.Context(), p, &atRecorder{})
		if err != nil || len(id.Answers) != 5 || !reflect.DeepEqual(id.Answers[1], tc.want) {
			t.Errorf("%s: %+v %v", tc.name, id.Answers, err)
		}
	}
}

// A port that does not answer OK may be a console: it is sent AT once, and nothing more.
func TestATNoModemIsSentNothingMore(t *testing.T) {
	for name, a := range map[string][]string{"silent": nil, "console": {"AT\r\nUnknown command 'AT'\r\n=> "}, "error": {"\r\nERROR\r\n"}, "numeric": {"0\r"}} {
		p := phone(map[string][]string{"AT\r": a})
		_, err := quickAT.Identify(t.Context(), p, &atRecorder{})
		if !errors.Is(err, ErrNoModem) || !errors.Is(err, device.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(p.asked, []string{"AT\r"}) {
			t.Errorf("%s: sent %q", name, p.asked)
		}
	}
}

// slowPhone gives the answer to a command only after a while, as a phone that wakes up does.
type slowPhone struct {
	*fakePhone
	delay map[string]time.Duration
	due   []struct {
		at   time.Time
		text string
	}
}

func (p *slowPhone) Write(b []byte) (int, error) {
	q := string(b)
	p.asked = append(p.asked, q)
	p.due = append(p.due, struct {
		at   time.Time
		text string
	}{time.Now().Add(p.delay[q]), strings.Join(p.answers[q], "")})
	return len(b), nil
}

func (p *slowPhone) Read(b []byte) (int, error) {
	if len(p.due) > 0 && time.Now().After(p.due[0].at) {
		p.pending = append(p.pending, p.due[0].text)
		p.due = p.due[1:]
	}
	return p.fakePhone.Read(b)
}

// Whichever answer is late, no answer is ever given to another question than its own.
func TestATLateAnswerIsNeverThatOfAnotherQuestion(t *testing.T) {
	right := map[string]string{"AT+CGMI": "Example Telecom", "AT+CGMM": "Model 1", "AT+CGMR": "1.00", "AT+CGSN": "490154203237518"}
	for _, late := range allQuestions {
		for _, by := range []time.Duration{quickAT.Wait / 2, quickAT.Wait + 5*time.Millisecond, 2 * quickAT.Wait} {
			p := &slowPhone{fakePhone: phone(nil), delay: map[string]time.Duration{late: by}}
			id, err := quickAT.Identify(t.Context(), p, &atRecorder{})
			for _, a := range id.Answers[min(1, len(id.Answers)):] {
				if a.Result == ATOK && !reflect.DeepEqual(a.Lines, []string{right[a.Question]}) {
					t.Errorf("%q late by %v: %+v", late, by, a)
				}
			}
			if by > quickAT.Wait && err == nil {
				t.Errorf("%q late by %v: no error", late, by)
			}
			if n := strings.Count(strings.Join(p.asked, ""), "AT\r"); n != 1 {
				t.Errorf("AT was sent %d times", n)
			}
		}
	}
}

// An OK for whoever used the port before comes a while after the port was opened: it answers nothing of ours.
func TestATWaitsForSilenceBeforeTheFirstQuestion(t *testing.T) {
	p := &slowPhone{fakePhone: phone(map[string][]string{"AT\r": nil})}
	p.answers["before"] = []string{"\r\nOK\r\n"}
	p.delay = map[string]time.Duration{"before": 50 * time.Millisecond}
	if _, err := p.Write([]byte("before")); err != nil {
		t.Fatal(err)
	}
	a := quickAT
	a.Hush, a.Settle = 200*time.Millisecond, 10*time.Second
	if id, err := a.Identify(t.Context(), p, &atRecorder{}); !errors.Is(err, ErrNoModem) || len(id.Answers) != 1 || id.Answers[0].Result != ATNoAnswer {
		t.Errorf("%+v %v", id, err)
	}
}

// What a console prints after AT is not the answer of a phone, even if an OK comes with it.
func TestATFirstAnswerIsNothingButOK(t *testing.T) {
	p := phone(map[string][]string{"AT\r": {"AT\r\nlogin:\r\nOK\r\n"}})
	if _, err := quickAT.Identify(t.Context(), p, &atRecorder{}); !errors.Is(err, ErrNoModem) || len(p.asked) != 1 {
		t.Errorf("%v, sent %q", err, p.asked)
	}
}

// stuckPort is a driver that no longer comes back from a call.
type stuckPort struct {
	*fakePhone
	read, write bool
	release     chan struct{}
}

func (p *stuckPort) Read(b []byte) (int, error) {
	if p.read && len(p.asked) > 0 {
		<-p.release
		return 0, io.EOF
	}
	return p.fakePhone.Read(b)
}

func (p *stuckPort) Write(b []byte) (int, error) {
	if p.write {
		<-p.release
		return 0, io.ErrClosedPipe
	}
	return p.fakePhone.Write(b)
}

func TestATStuckDriverIsLeft(t *testing.T) {
	for _, write := range []bool{false, true} {
		for _, cancelled := range []bool{false, true} {
			p := &stuckPort{fakePhone: phone(nil), read: !write, write: write, release: make(chan struct{})}
			a, rec := quickAT, &atRecorder{}
			ctx, cancel := context.WithCancel(t.Context())
			if cancelled {
				a.Wait = time.Hour
				time.AfterFunc(20*time.Millisecond, cancel)
			}
			start := time.Now()
			id, err := a.Identify(ctx, p, rec)
			if !errors.Is(err, ErrPortStuck) || time.Since(start) > 10*time.Second {
				t.Errorf("write %v cancelled %v: %v after %v", write, cancelled, err, time.Since(start))
			}
			if cancelled != errors.Is(err, context.Canceled) {
				t.Errorf("write %v cancelled %v: %v", write, cancelled, err)
			}
			if len(id.Answers) != 1 || id.Answers[0].Result != ATInterrupted {
				t.Errorf("answers = %+v", id.Answers)
			}
			if write && (len(rec.sent) != 1 || rec.sent[0] != SentUnknown) {
				t.Errorf("a write without an end is recorded as %v", rec.sent)
			}
			cancel()
			close(p.release)
		}
	}
}

func TestATAnswerCutByAnErrorIsKept(t *testing.T) {
	p := phone(map[string][]string{"AT+CGMM\r": {"\r\nModel 1\r\nMo"}})
	boom := errors.New("boom")
	p.err, p.errAfter = boom, 3
	id, err := quickAT.Identify(t.Context(), p, &atRecorder{})
	want := ATAnswer{"AT+CGMM", []string{"Model 1", "Mo"}, ATInterrupted, ""}
	if !errors.Is(err, boom) || len(id.Answers) != 3 || !reflect.DeepEqual(id.Answers[2], want) || id.IMEINote == "" {
		t.Errorf("%+v %v", id, err)
	}
}

func TestATNoIMEIAlwaysHasAReason(t *testing.T) {
	p := phone(map[string][]string{"AT+CGSN\r": {"\r\nERROR\r\n"}})
	if id, err := quickAT.Identify(t.Context(), p, &atRecorder{}); err != nil || id.IMEI != "" || !strings.Contains(id.IMEINote, "refused") {
		t.Errorf("%+v %v", id, err)
	}
	p = phone(map[string][]string{"AT\r": nil})
	if id, _ := quickAT.Identify(t.Context(), p, &atRecorder{}); !strings.Contains(id.IMEINote, "not asked") {
		t.Errorf("%+v", id)
	}
}

// Without an end the answer is cut, said to be so, and nothing is asked after it: a late answer has no wrong question.
func TestATUnfinishedAnswerEndsTheSession(t *testing.T) {
	for name, tc := range map[string]struct {
		answer []string
		result string
		lines  []string
	}{
		"silent":     {nil, ATNoAnswer, nil},
		"cut":        {[]string{"\r\nMod"}, ATNoAnswer, []string{"Mod"}},
		"no newline": {[]string{"\r\nModel\r\n\r\nOK"}, ATNoAnswer, []string{"Model", "OK"}},
		"too long":   {[]string{strings.Repeat("x", 3000), strings.Repeat("y", 3000)}, ATTooLong, nil},
	} {
		p := phone(map[string][]string{"AT+CGMM\r": tc.answer})
		id, err := quickAT.Identify(t.Context(), p, &atRecorder{})
		if !errors.Is(err, ErrATUnfinished) || len(p.asked) != 3 || len(id.Answers) != 3 {
			t.Errorf("%s: %v, sent %q", name, err, p.asked)
			continue
		}
		got := id.Answers[2]
		if got.Result != tc.result || (tc.lines != nil && !reflect.DeepEqual(got.Lines, tc.lines)) || len(strings.Join(got.Lines, "")) > atMaxAnswer {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestATLineMustBeQuietBeforeAQuestion(t *testing.T) {
	p, rec := phone(nil), &atRecorder{}
	p.pending = []string{"\r\nOK\r\n", "\r\nRING\r\n"} // left over from before
	if id, err := quickAT.Identify(t.Context(), p, rec); err != nil || id.Answers[1].Lines[0] != "Example Telecom" || !strings.HasPrefix(strings.Join(rec.rx, ""), "\r\nOK\r\n\r\nRING") {
		t.Errorf("%+v %v", id, err)
	}
	p = phone(nil)
	p.chatter = strings.Repeat("log ", 100)
	if _, err := quickAT.Identify(t.Context(), p, &atRecorder{}); !errors.Is(err, ErrNoModem) || len(p.asked) != 0 {
		t.Errorf("a port that talks without end: %v, sent %q", err, p.asked)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if _, err := (AT{Wait: time.Second, Settle: time.Hour}).Identify(ctx, p, &atRecorder{}); !errors.Is(err, ErrNoModem) {
		t.Errorf("the bytes of a port that talks without end are not bounded: %v", err)
	}
}

func TestATStops(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		port error
		want error
	}{"port gone": {io.EOF, io.ErrUnexpectedEOF}, "port error": {boom, boom}} {
		p := phone(nil)
		p.err = tc.port
		if id, err := quickAT.Identify(t.Context(), p, &atRecorder{}); !errors.Is(err, tc.want) || len(id.Answers) != 1 {
			t.Errorf("%s: %+v %v", name, id, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := phone(nil)
	if _, err := quickAT.Identify(ctx, p, &atRecorder{}); !errors.Is(err, context.Canceled) || len(p.asked) != 0 {
		t.Errorf("cancelled: %v, sent %q", err, p.asked)
	}
	p = phone(nil)
	if _, err := quickAT.Identify(t.Context(), p, &atRecorder{txErr: boom}); !errors.Is(err, boom) || len(p.asked) != 0 {
		t.Errorf("an audit that fails: %v, sent %q", err, p.asked)
	}
	for _, rec := range []Recorder{nil, NopRecorder{}, &NopRecorder{}} {
		if _, err := quickAT.Identify(t.Context(), p, rec); !errors.Is(err, device.ErrDeviceWriteNotAllowed) || len(p.asked) != 0 {
			t.Errorf("recorder %T: %v, sent %q", rec, err, p.asked)
		}
	}
}

func TestIMEIOf(t *testing.T) {
	for _, tc := range []struct {
		lines []string
		imei  string
		note  string
	}{
		{[]string{"490154203237518"}, "490154203237518", ""},
		{[]string{`+CGSN: "490154203237518"`}, "490154203237518", ""},
		{[]string{"+CGSN: 490154203237518"}, "490154203237518", ""},
		{[]string{"490154203237519"}, "", "check digit"},
		{[]string{"000000000000000"}, "", "one digit"},
		{[]string{"4901542032375187"}, "", "16 digits"},
		{[]string{"49015420323751"}, "", "not an IMEI"},
		{[]string{"R58M123ABC"}, "", "not an IMEI"},
		{[]string{"490154203237518", "RING"}, "", "lines"},
		{[]string{"٤٩٠١٥٤٢٠٣٢٣٧٥١٨"}, "", "not an IMEI"},
		{nil, "", "lines"},
	} {
		imei, note := imeiOf(tc.lines)
		if imei != tc.imei || (tc.note == "") != (note == "") || !strings.Contains(note, tc.note) {
			t.Errorf("imeiOf(%q) = %q %q, want %q %q", tc.lines, imei, note, tc.imei, tc.note)
		}
	}
}

func FuzzATAnswer(f *testing.F) {
	f.Add([]byte("AT+CGMI\r\r\nMaker\r\n\r\nOK\r\n"))
	f.Add([]byte("\r\n+CME ERROR: 3\r\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		a, done := parseAnswer("AT+CGMI", b)
		if done == (a.Result == "") || len(a.Lines) > len(b) {
			t.Errorf("%q: %+v %v", b, a, done)
		}
	})
}

// The Hello of a phone in emergency mode comes once, and one in crash mode holds evidence: neither is sent AT.
func TestATIsNotSentAfterAHello(t *testing.T) {
	for _, mode := range []uint32{0, 2} {
		p := phone(nil)
		p.pending = []string{string(hello(2, mode))}
		_, err := quickAT.Identify(t.Context(), p, &atRecorder{})
		if !errors.Is(err, ErrEmergencyMode) || !errors.Is(err, device.ErrUnsupported) || len(p.asked) != 0 {
			t.Errorf("mode %d: %v, sent %q", mode, err, p.asked)
		}
	}
}
