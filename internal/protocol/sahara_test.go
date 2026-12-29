package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/device"
)

func words(w ...uint32) []byte {
	var b []byte
	for _, v := range w {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

func hello(version, mode uint32) []byte {
	return words(1, 48, version, 1, 1024, mode, 0, 0, 0, 0, 0, 0)
}

func refusal(status uint32) []byte { return words(4, 16, 0, status) }

// fakeChip is a Qualcomm phone in emergency mode. It says Hello once and answers what comes; step is how many bytes a
// read gives at most.
type fakeChip struct {
	hello   []byte
	ready   []byte            // the answer to that to Hello
	replies map[uint32][]byte // raw data for a client command; none: refused with status 0x1f
	over    map[string][]byte // another answer to exactly this packet (hex)
	again   []byte            // the answer to Switch mode
	step    int
	pending []byte
	sent    []string
	started bool
}

func (c *fakeChip) Read(b []byte) (int, error) {
	if !c.started {
		c.started, c.pending = true, append(bytes.Clone(c.hello), c.pending...)
	}
	if len(c.pending) == 0 {
		time.Sleep(time.Millisecond)
		return 0, nil
	}
	n := len(c.pending)
	if c.step > 0 {
		n = min(n, c.step)
	}
	n = copy(b, c.pending[:n])
	c.pending = c.pending[n:]
	return n, nil
}

func (c *fakeChip) Write(p []byte) (int, error) {
	key := hex.EncodeToString(p)
	c.sent = append(c.sent, key)
	if a, ok := c.over[key]; ok {
		c.pending = append(c.pending, a...)
		return len(p), nil
	}
	w := func(i int) uint32 { return binary.LittleEndian.Uint32(p[4*i:]) }
	switch w(0) {
	case 2:
		c.pending = append(c.pending, c.ready...)
	case 0xC:
		c.pending = append(c.pending, c.again...)
	case 0xD:
		if r, ok := c.replies[w(2)]; ok {
			c.pending = append(c.pending, words(0xE, 16, w(2), uint32(len(r)))...)
		} else {
			c.pending = append(c.pending, refusal(0x1f)...)
		}
	case 0xF:
		c.pending = append(c.pending, c.replies[w(2)]...)
	}
	return len(p), nil
}

var keyHash = bytes.Repeat([]byte{0xAB, 0xCD, 1, 2}, 8)

func chip(version uint32) *fakeChip {
	c := &fakeChip{hello: hello(version, 0), ready: words(0xB, 8), again: hello(version, 0), over: map[string][]byte{}}
	c.replies = map[uint32][]byte{
		1: words(0x12345678),
		2: binary.LittleEndian.AppendUint64(nil, 0x000460E100200031),
		3: bytes.Repeat(append(bytes.Clone(keyHash[:31]), 0xFF), 3),
	}
	if version >= 3 {
		delete(c.replies, 2)
		v3 := make([]byte, 48)
		binary.LittleEndian.PutUint32(v3[36:], 0x001CA0E1)
		binary.LittleEndian.PutUint16(v3[40:], 0x0051)
		binary.LittleEndian.PutUint16(v3[42:], 0x0777)
		c.replies[0xA] = v3
	}
	return c
}

func (c *fakeChip) withReply(cmd uint32, r []byte) *fakeChip { c.replies[cmd] = r; return c }
func (c *fakeChip) without(cmd uint32) *fakeChip             { delete(c.replies, cmd); return c }
func (c *fakeChip) answer(to, with []byte) *fakeChip {
	c.over[hex.EncodeToString(to)] = with
	return c
}

var quickSahara = Sahara{Wait: 60 * time.Millisecond, Settle: 60 * time.Millisecond, Hush: 8 * time.Millisecond}

func hexes(ps ...[]byte) []string {
	var s []string
	for _, p := range ps {
		s = append(s, hex.EncodeToString(p))
	}
	return s
}

func question(cmd uint32) [][]byte { return [][]byte{words(0xD, 12, cmd), words(0xF, 12, cmd)} }

func TestSaharaIdentify(t *testing.T) {
	key := hex.EncodeToString(append(bytes.Clone(keyHash[:31]), 0xFF))
	for _, step := range []int{0, 1, 7} {
		for _, tc := range []struct {
			version         uint32
			cmds            []uint32
			hwid            string
			msm, oem, model string
		}{
			{2, []uint32{1, 2, 3}, "0x000460e100200031", "0x000460e1", "0x0020", "0x0031"},
			{3, []uint32{1, 0xA, 3}, "", "0x001ca0e1", "0x0051", "0x0777"},
		} {
			c, rec := chip(tc.version), &atRecorder{}
			c.step = step
			id, err := quickSahara.Identify(t.Context(), c, rec)
			if err != nil {
				t.Fatalf("version %d step %d: %v", tc.version, step, err)
			}
			want := [][]byte{words(2, 48, tc.version, 1, 0, 3, 0, 0, 0, 0, 0, 0)}
			for _, cmd := range tc.cmds {
				want = append(want, question(cmd)...)
			}
			want = append(want, words(0xC, 12, 0))
			if !reflect.DeepEqual(c.sent, hexes(want...)) || len(rec.tx) != len(c.sent) {
				t.Errorf("version %d sent %q, audited %d", tc.version, c.sent, len(rec.tx))
			}
			if id.Version != tc.version || id.Serial != "0x12345678" || id.HardwareID != tc.hwid || id.Chip != tc.msm ||
				id.Maker != tc.oem || id.Model != tc.model || id.KeyHash != key || !id.Returned || len(id.Answers) != 3 || len(id.Notes) != 0 {
				t.Errorf("version %d step %d: %+v", tc.version, step, id)
			}
			if got := strings.Join(rec.rx, ""); !strings.HasPrefix(got, string(c.hello)) || !strings.HasSuffix(got, string(c.again)) {
				t.Errorf("not everything received was recorded: %x", got)
			}
		}
	}
}

// The phone says Hello once. Without a whole and right one nothing is sent, whatever is on the port.
func TestSaharaNothingIsSentWithoutHello(t *testing.T) {
	bad := func(i int, v uint32) []byte {
		h := hello(2, 0)
		binary.LittleEndian.PutUint32(h[4*i:], v)
		return h
	}
	for name, h := range map[string][]byte{
		"silent": nil, "text": []byte("\r\nlogin: "), "half": hello(2, 0)[:47], "one more byte": append(hello(2, 0), 0),
		"other command": bad(0, 4), "other length": bad(1, 47), "huge length": bad(1, 1<<31), "version 1": bad(2, 1),
		"version of nonsense": bad(2, 0x2000), "crash dump": bad(5, 2), "after an image": bad(5, 1), "mode 4": bad(5, 4),
		"two different": append(hello(2, 0), hello(3, 0)...), "endless": bytes.Repeat([]byte("log "), 50000),
	} {
		c := chip(2)
		c.hello = h
		id, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
		if !errors.Is(err, ErrNoSahara) || !errors.Is(err, device.ErrUnsupported) || len(c.sent) != 0 || len(id.Answers) != 0 {
			t.Errorf("%s: %v, sent %q", name, err, c.sent)
		}
	}
	c := chip(2)
	c.hello = bad(5, 2)
	if _, err := quickSahara.Identify(t.Context(), c, &atRecorder{}); !strings.Contains(err.Error(), "crash") {
		t.Errorf("a crash dump is not named: %v", err)
	}
}

func TestSaharaRepeatedHello(t *testing.T) {
	c := chip(2)
	c.hello = bytes.Repeat(hello(2, 0), 3)
	c.ready = append(hello(2, 0), c.ready...) // crossed our answer
	if id, err := quickSahara.Identify(t.Context(), c, &atRecorder{}); err != nil || id.Serial == "" {
		t.Errorf("%+v %v", id, err)
	}
	c = chip(2)
	c.ready = hello(3, 0) // another phone?
	if _, err := quickSahara.Identify(t.Context(), c, &atRecorder{}); !errors.Is(err, ErrSaharaUnfinished) || len(c.sent) != 1 {
		t.Errorf("%v %q", err, c.sent)
	}
}

// talker says the same again at every read from its nth packet on.
type talker struct {
	*fakeChip
	from int
	text []byte
}

func (c talker) Read(b []byte) (int, error) {
	if len(c.sent) >= c.from && len(c.pending) == 0 {
		time.Sleep(time.Millisecond)
		return copy(b, c.text), nil
	}
	return c.fakeChip.Read(b)
}

// A phone that is cut off while it talks did not fall silent: the record is not whole.
func TestSaharaTalker(t *testing.T) {
	for _, tc := range []struct {
		name string
		from int
		text []byte
	}{{"console", 0, []byte("log\r\n")}, {"Hello without end", 1, hello(2, 0)}, {"after the data", 3, []byte{1}}, {"after the last Hello", 8, []byte{1}}} {
		c := chip(2)
		if tc.from == 0 {
			c.hello = nil
		}
		if tc.from == 1 {
			c.ready = nil
		}
		id, err := quickSahara.Identify(t.Context(), talker{c, tc.from, tc.text}, &atRecorder{})
		if err == nil || errors.Is(err, ErrSilent) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.from == 8 && (id.KeyHash == "" || !id.Returned) {
			t.Errorf("%s: the identity is lost: %+v", tc.name, id)
		}
	}
}

// A phone that another program left in command mode goes back to that.
func TestSaharaFoundInCommandMode(t *testing.T) {
	c := chip(2)
	c.hello, c.again = hello(2, 3), hello(2, 3)
	id, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
	if err != nil || !id.Returned || c.sent[len(c.sent)-1] != hex.EncodeToString(words(0xC, 12, 3)) {
		t.Errorf("%+v %v %q", id, err, c.sent)
	}
}

func TestSaharaCommandModeRefused(t *testing.T) {
	c := chip(2)
	c.ready = refusal(0x18)
	_, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
	if !errors.Is(err, device.ErrUnsupported) || !strings.Contains(err.Error(), "0x18") || len(c.sent) != 1 {
		t.Errorf("%v, sent %q", err, c.sent)
	}
}

// A refusal does not name its question, so silence must follow it before the next one is asked.
func TestSaharaRefusedQuestions(t *testing.T) {
	c := chip(2).without(1).answer(words(0xF, 12, 2), refusal(0x20))
	id, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
	if err != nil || len(id.Answers) != 3 || !id.Returned || id.KeyHash == "" || id.Serial+id.HardwareID+id.Chip != "" {
		t.Fatalf("%+v %v", id, err)
	}
	if a := id.Answers; a[0].Result != SaharaRefused || a[0].Detail != "status 0x1f" || a[1].Result != SaharaRefused || a[1].Detail != "status 0x20" || a[2].Result != SaharaOK {
		t.Errorf("%+v", a)
	}
}

// After anything that is not the answer to the question nothing more is asked, and no value is named.
func TestSaharaUnfinished(t *testing.T) {
	ask, get := words(0xD, 12, 2), words(0xF, 12, 2)
	for _, tc := range []struct {
		name   string
		chip   *fakeChip
		result string
		sent   int
		silent bool
	}{
		{"no answer", chip(2).answer(ask, nil), SaharaNoAnswer, 4, true},
		{"half a packet", chip(2).answer(ask, words(0xE, 16, 2)), SaharaNoAnswer, 4, true},
		{"other question", chip(2).answer(ask, words(0xE, 16, 1, 8)), SaharaOdd, 4, true},
		{"other packet", chip(2).answer(ask, words(0xB, 8)), SaharaOdd, 4, true},
		{"wrong length", chip(2).answer(ask, words(0xE, 20, 2, 8, 0)), SaharaOdd, 4, true},
		{"refused without an error", chip(2).answer(ask, refusal(0)), SaharaOdd, 4, true},
		{"size of 4 GiB", chip(2).answer(ask, words(0xE, 16, 2, 0xFFFFFFFF)), SaharaTooLong, 4, true},
		{"size 4097", chip(2).answer(ask, words(0xE, 16, 2, 4097)), SaharaTooLong, 4, true},
		{"unknown packet", chip(2).answer(ask, append(words(0x55, 48), make([]byte, 40)...)), SaharaOdd, 4, true},
		{"two refusals", chip(2).answer(ask, append(refusal(0x1f), refusal(5)...)), SaharaOdd, 4, true},
		{"refusal and more", chip(2).answer(get, append(refusal(0x1f), 0)), SaharaOdd, 5, true},
		{"no data", chip(2).answer(get, nil), SaharaNoAnswer, 5, true},
		{"short data", chip(2).answer(get, make([]byte, 7)), SaharaNoAnswer, 5, true},
		{"more data than said", chip(2).answer(get, make([]byte, 9)), SaharaOdd, 5, true},
		{"data without end", chip(2).answer(get, make([]byte, 100000)), SaharaOdd, 5, false},
	} {
		rec := &atRecorder{}
		id, err := quickSahara.Identify(t.Context(), tc.chip, rec)
		if tc.silent && len(tc.chip.pending) != 0 {
			t.Errorf("%s: %d bytes were not read", tc.name, len(tc.chip.pending))
		}
		if !strings.Contains(strings.Join(id.Notes, "\n"), "restart it") {
			t.Errorf("%s: not said that the phone stays in command mode: %q", tc.name, id.Notes)
		}
		if !errors.Is(err, ErrSaharaUnfinished) || errors.Is(err, ErrSilent) != tc.silent || len(tc.chip.sent) != tc.sent {
			t.Errorf("%s: %v, %d packets sent", tc.name, err, len(tc.chip.sent))
		}
		if len(id.Answers) != 2 || id.Answers[1].Result != tc.result || id.Serial == "" || id.HardwareID+id.Chip != "" || id.Returned {
			t.Errorf("%s: %+v", tc.name, id)
		}
	}
}

// An error packet in place of data that was announced with 16 bytes or fewer is not data.
func TestSaharaRefusalIsNotData(t *testing.T) {
	for _, size := range []int{4, 8, 16, 32} {
		c := chip(2).withReply(1, make([]byte, size)).answer(words(0xF, 12, 1), refusal(0x20))
		id, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
		if err != nil || id.Serial != "" || id.Answers[0].Result != SaharaRefused {
			t.Errorf("size %d: %+v %v", size, id, err)
		}
	}
}

// The size is reached with a read, and more comes with the next.
func TestSaharaDataEndsWithSilence(t *testing.T) {
	c := chip(2).answer(words(0xF, 12, 1), refusal(0x20))
	c.step = 4 // as long as the serial number
	id, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
	if err != nil || id.Serial != "" || id.Answers[0].Result != SaharaRefused {
		t.Errorf("the start of an error packet is a serial number: %+v %v", id, err)
	}
	c = chip(2).answer(words(0xF, 12, 1), make([]byte, 5))
	c.step = 4
	if id, err := quickSahara.Identify(t.Context(), c, &atRecorder{}); !errors.Is(err, ErrSaharaUnfinished) || id.Serial != "" {
		t.Errorf("%+v %v", id, err)
	}
}

func TestSaharaValues(t *testing.T) {
	v3 := func(oem, model, alt uint16, n int) []byte {
		b := make([]byte, 48)
		binary.LittleEndian.PutUint32(b[36:], 0x111111)
		binary.LittleEndian.PutUint16(b[40:], oem)
		binary.LittleEndian.PutUint16(b[42:], model)
		binary.LittleEndian.PutUint16(b[44:], alt)
		return b[:n]
	}
	hash48 := append(bytes.Repeat([]byte{7}, 47), 8)
	for _, tc := range []struct {
		name    string
		version uint32
		cmd     uint32
		reply   []byte
		get     func(SaharaIdentity) string
		want    string
		note    string
	}{
		{"serial of 8 bytes", 2, 1, words(1, 2), func(i SaharaIdentity) string { return i.Serial }, "0x0000000200000001", ""},
		{"serial of 5 bytes", 2, 1, []byte{1, 2, 3, 4, 5}, func(i SaharaIdentity) string { return i.Serial }, "", "5 bytes are not a known form: 0102030405"},
		{"zero serial", 2, 1, make([]byte, 4), func(i SaharaIdentity) string { return i.Serial }, "", "only zeros"},
		{"zero v3", 3, 0xA, make([]byte, 48), func(i SaharaIdentity) string { return i.Chip + i.Maker }, "", "only zeros"},
		{"longer hardware ID", 2, 2, words(0x00200031, 0x000460E1, 9), func(i SaharaIdentity) string { return i.Chip }, "0x000460e1", "12 bytes"},
		{"empty serial", 2, 1, nil, func(i SaharaIdentity) string { return i.Serial }, "", "0 bytes"},
		{"hardware ID of 7 bytes", 2, 2, []byte("1234567"), func(i SaharaIdentity) string { return i.Chip }, "", "7 bytes"},
		{"top byte is not of the chip", 2, 2, words(0x00200031, 0xFF0460E1), func(i SaharaIdentity) string { return i.HardwareID + i.Chip }, "0xff0460e1002000310x000460e1", ""},
		{"hash 48", 2, 3, bytes.Repeat(hash48, 2), func(i SaharaIdentity) string { return i.KeyHash }, hex.EncodeToString(hash48), ""},
		{"one hash", 2, 3, hash48, func(i SaharaIdentity) string { return i.KeyHash }, hex.EncodeToString(hash48), ""},
		{"not a repetition", 2, 3, append(bytes.Repeat([]byte{7}, 63), 8), func(i SaharaIdentity) string { return i.KeyHash }, "", "64 bytes"},
		{"zero hash", 2, 3, make([]byte, 96), func(i SaharaIdentity) string { return i.KeyHash }, "", "only zeros"},
		{"v3 short", 3, 0xA, v3(1, 2, 3, 43), func(i SaharaIdentity) string { return i.Chip }, "", "43 bytes"},
		{"v3 of 44 bytes", 3, 0xA, v3(1, 2, 3, 44), func(i SaharaIdentity) string { return i.Maker + i.Model }, "0x00010x0002", ""},
		{"v3 other maker field", 3, 0xA, v3(0, 2, 3, 46), func(i SaharaIdentity) string { return i.Maker }, "0x0003", "second field"},
		{"v3 no maker", 3, 0xA, v3(0, 2, 0, 44), func(i SaharaIdentity) string { return i.Maker }, "0x0000", ""},
	} {
		id, err := quickSahara.Identify(t.Context(), chip(tc.version).withReply(tc.cmd, tc.reply), &atRecorder{})
		if err != nil || tc.get(id) != tc.want || !strings.Contains(strings.Join(id.Notes, "\n"), tc.note) || (tc.note == "") != (len(id.Notes) == 0) {
			t.Errorf("%s: %q, notes %q, %v", tc.name, tc.get(id), id.Notes, err)
		}
		raw := ""
		for _, a := range id.Answers {
			if a.Command == tc.cmd {
				raw = a.Data
			}
		}
		if raw != hex.EncodeToString(tc.reply) {
			t.Errorf("%s: raw %s", tc.name, raw)
		}
	}
}

// The identity stands when the phone does not go back to where it was.
func TestSaharaReturn(t *testing.T) {
	for name, again := range map[string][]byte{"silent": nil, "error": refusal(0x1c), "other version": hello(3, 0), "command mode": hello(2, 3)} {
		c := chip(2)
		c.again = again
		id, err := quickSahara.Identify(t.Context(), c, &atRecorder{})
		if err != nil || id.Returned || id.KeyHash == "" || len(id.Notes) != 1 {
			t.Errorf("%s: %+v %v", name, id, err)
		}
	}
}

func TestSaharaRecorderAndCancel(t *testing.T) {
	for _, rec := range []Recorder{nil, NopRecorder{}, &NopRecorder{}} {
		c := chip(2)
		if _, err := quickSahara.Identify(t.Context(), c, rec); !errors.Is(err, device.ErrDeviceWriteNotAllowed) || c.started {
			t.Errorf("%T: %v", rec, err)
		}
	}
	audit := errors.New("disk full")
	c := chip(2)
	if _, err := quickSahara.Identify(t.Context(), c, &atRecorder{txErr: audit}); !errors.Is(err, audit) || len(c.sent) != 0 {
		t.Errorf("sent %q without an audit entry: %v", c.sent, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	c = chip(2)
	stop := &stopAt{fakeChip: c, n: 4, stop: cancel}
	id, err := quickSahara.Identify(ctx, stop, &atRecorder{})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrSilent) || id.Serial == "" || len(id.Answers) != 2 || id.Answers[1].Result != SaharaInterrupted {
		t.Errorf("%+v %v", id, err)
	}
}

// stopAt is a phone during whose nth packet the examiner presses Ctrl-C.
type stopAt struct {
	*fakeChip
	n    int
	stop func()
}

func (s *stopAt) Write(p []byte) (int, error) {
	n, err := s.fakeChip.Write(p)
	if len(s.sent) == s.n {
		s.stop()
	}
	return n, err
}

type gonePort struct{ *fakeChip }

func (g gonePort) Read(b []byte) (int, error) {
	if len(g.sent) > 0 {
		return 0, io.EOF
	}
	return g.fakeChip.Read(b)
}

func TestSaharaPortGone(t *testing.T) {
	_, err := quickSahara.Identify(t.Context(), gonePort{chip(2)}, &atRecorder{})
	if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrSilent) || errors.Is(err, device.ErrUnsupported) {
		t.Errorf("%v", err)
	}
}

// Whatever a phone says: no panic, no unknown packet sent, no value without its answer.
func FuzzSahara(f *testing.F) {
	f.Add(uint32(2), words(0xB, 8), words(0xE, 16, 1, 4), words(5))
	f.Add(uint32(3), refusal(1), refusal(0x1f), refusal(0x20))
	f.Add(uint32(2), words(0xB, 8), words(0xE, 16, 1, 0xFFFFFFFF), []byte{})
	allowed := map[string]bool{hex.EncodeToString(words(0xC, 12, 0)): true}
	for _, cmd := range []uint32{1, 2, 3, 0xA} {
		for _, p := range hexes(question(cmd)...) {
			allowed[p] = true
		}
	}
	for v := range uint32(256) {
		allowed[hex.EncodeToString(words(2, 48, v, 1, 0, 3, 0, 0, 0, 0, 0, 0))] = true
	}
	f.Fuzz(func(t *testing.T, version uint32, ready, ask, data []byte) {
		c := chip(version)
		c.ready = ready
		c.answer(words(0xD, 12, 1), ask).answer(words(0xF, 12, 1), data)
		id, err := Sahara{Wait: 4 * time.Millisecond, Settle: 4 * time.Millisecond, Hush: time.Millisecond}.Identify(t.Context(), c, &atRecorder{})
		for _, p := range c.sent {
			if !allowed[p] {
				t.Fatalf("sent %s", p)
			}
		}
		if len(c.sent) > 8 || (err == nil && len(id.Answers) != 3) {
			t.Fatalf("%d packets, %+v %v", len(c.sent), id, err)
		}
		if id.Serial != "" && id.Answers[0].Result != SaharaOK {
			t.Fatalf("a serial number without an answer: %+v", id)
		}
	})
}
