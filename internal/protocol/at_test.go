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
	err     error  // of a read once all pieces are read and something was asked
}

func (p *fakePhone) Read(b []byte) (int, error) {
	if len(p.pending) > 0 {
		n := copy(b, p.pending[0])
		if p.pending[0] = p.pending[0][n:]; p.pending[0] == "" {
			p.pending = p.pending[1:]
		}
		return n, nil
	}
	if p.err != nil && len(p.asked) > 0 {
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
func (r *atRecorder) TXResult(int, error) error { return nil }
func (r *atRecorder) Finish(error) error        { return nil }

var quickAT = AT{Wait: 60 * time.Millisecond, Settle: 30 * time.Millisecond}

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

// A port that does not answer OK may be a console: it is sent AT, twice at most, and nothing more.
func TestATNoModemIsSentNothingMore(t *testing.T) {
	for name, a := range map[string][]string{"silent": nil, "console": {"AT\r\nUnknown command 'AT'\r\n=> "}, "error": {"\r\nERROR\r\n"}, "numeric": {"0\r"}} {
		p := phone(map[string][]string{"AT\r": a})
		_, err := quickAT.Identify(t.Context(), p, &atRecorder{})
		if !errors.Is(err, ErrNoModem) || !errors.Is(err, device.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
		for _, q := range p.asked {
			if q != "AT\r" || len(p.asked) > 2 {
				t.Errorf("%s: sent %q", name, p.asked)
			}
		}
	}
}

func TestATSecondCallIsEnough(t *testing.T) {
	p := &wakingPhone{fakePhone: phone(nil)}
	if id, err := quickAT.Identify(t.Context(), p, &atRecorder{}); err != nil || id.IMEI == "" || p.calls != 2 {
		t.Errorf("%+v %v after %d calls", id, err, p.calls)
	}
}

// wakingPhone does not hear the first AT.
type wakingPhone struct {
	*fakePhone
	calls int
}

func (p *wakingPhone) Write(b []byte) (int, error) {
	if string(b) == "AT\r" {
		if p.calls++; p.calls == 1 {
			return len(b), nil
		}
	}
	return p.fakePhone.Write(b)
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
