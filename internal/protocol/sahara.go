package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rbenzing/minutiae/internal/device"
)

// The packets that are sent or understood: a command, the length of the packet and up to ten more words, all
// little-endian. No packet that loads a program, reads memory or restarts the phone is among them.
const (
	saharaHello       = 0x1
	saharaHelloAnswer = 0x2
	saharaEnd         = 0x4 // End of image: here always an error
	saharaReady       = 0xB
	saharaSwitch      = 0xC
	saharaExecute     = 0xD
	saharaExecuted    = 0xE
	saharaGetData     = 0xF
)

const (
	saharaModeImage   = 0 // waits for a program: how a phone starts
	saharaModeCrash   = 2
	saharaModeCommand = 3
)

// The questions a phone in command mode is asked.
const (
	saharaSerial     = 0x1
	saharaHardwareID = 0x2 // before version 3
	saharaKeyHash    = 0x3
	saharaChipV3     = 0xA // from version 3
)

// How an answer ended.
const (
	SaharaOK          = "ok"
	SaharaRefused     = "refused"
	SaharaNoAnswer    = "no-answer"
	SaharaTooLong     = "too-long"
	SaharaOdd         = "unexpected" // not the answer to the question
	SaharaInterrupted = "interrupted"
)

const (
	saharaHelloLen = 48
	saharaMaxReply = 4096
	saharaMaxVer   = 0xFF // a version above it is not one
)

var (
	// ErrNoSahara says that no right Hello came. Nothing was sent.
	ErrNoSahara = fmt.Errorf("%w: no greeting of a Qualcomm phone in emergency mode", device.ErrUnsupported)
	// ErrSaharaUnfinished says that an answer was missing or not that to the question. Nothing was asked after it.
	ErrSaharaUnfinished = errors.New("the phone did not answer as the protocol says")
	// ErrSilent is part of an error when everything the phone said was read before the port was left.
	ErrSilent = errors.New("then the phone was silent")

	errSaharaNone    = errors.New("no whole answer in time")
	errSaharaOdd     = errors.New("unexpected data")
	errSaharaTooLong = errors.New("too much data")
)

// SaharaAnswer is the answer to one question. Data is what the phone sent, in hex, at most 4,096 bytes of it.
type SaharaAnswer struct {
	Command uint32 `json:"command"`
	Name    string `json:"name"`
	Data    string `json:"data"`
	Result  string `json:"result"`
	Detail  string `json:"detail,omitempty"`
}

// SaharaIdentity is what the boot program of a chip said. A value is set only if its answer has the known form; else a
// note says why. Returned says that the phone confirmed that it is back in the mode it was found in.
type SaharaIdentity struct {
	Version       uint32         `json:"version,omitempty"`
	LowestVersion uint32         `json:"lowest_version,omitempty"`
	Answers       []SaharaAnswer `json:"answers"`
	Serial        string         `json:"serial,omitempty"`
	HardwareID    string         `json:"hardware_id,omitempty"`
	Chip          string         `json:"chip,omitempty"`
	Maker         string         `json:"maker,omitempty"`
	Model         string         `json:"model,omitempty"`
	KeyHash       string         `json:"key_hash,omitempty"`
	Notes         []string       `json:"notes,omitempty"`
	Returned      bool           `json:"returned"`
}

// Sahara asks a Qualcomm phone in emergency mode (USB 05C6:9008) for the identity of its chip. Wait bounds one answer
// and one call of the driver, Settle the wait for the Hello and for a phone that talks on. Hush is how long a phone must
// be silent until what it said counts as whole.
type Sahara struct{ Wait, Settle, Hush time.Duration }

// DefaultSahara gives a phone 5 seconds for its Hello and for each answer.
func DefaultSahara() Sahara {
	return Sahara{Wait: 5 * time.Second, Settle: 5 * time.Second, Hush: 300 * time.Millisecond}
}

// Name is "sahara".
func (Sahara) Name() string { return "sahara" }

// Identify waits for the Hello of the phone, which comes once, changes to command mode, asks for serial number,
// hardware ID and key hash, and changes back. Every packet is audited by rec before it is sent, and everything received
// is recorded. A refused question is followed by the next once the phone is silent, because a refusal does not name its
// question; after anything else nothing more is sent. The answers so far are returned with an error.
func (s Sahara) Identify(ctx context.Context, port io.ReadWriter, rec Recorder) (SaharaIdentity, error) {
	id := SaharaIdentity{Answers: []SaharaAnswer{}}
	l, err := newLine(port, rec, s.Wait)
	if err != nil {
		return id, err
	}
	c := saharaChip{l, s}
	hello, err := c.hello(ctx)
	if err != nil {
		return id, err
	}
	id.Version, id.LowestVersion = word(hello, 2), word(hello, 3)
	if err := c.commandMode(ctx, hello); err != nil {
		return id, err
	}
	questions := []uint32{saharaSerial, saharaHardwareID, saharaKeyHash}
	if id.Version >= 3 {
		questions[1] = saharaChipV3
	}
	for _, q := range questions {
		data, ans, err := c.ask(ctx, q)
		id.Answers = append(id.Answers, ans)
		if err != nil {
			id.Notes = append(id.Notes, "the phone was left in command mode: restart it before another program asks it")
			return id, err
		}
		if ans.Result == SaharaOK {
			id.read(q, data)
		}
	}
	return id, c.leave(ctx, hello, &id)
}

// saharaChip is the line to a phone in emergency mode.
type saharaChip struct {
	line
	Sahara
}

// failed reads what the phone still says, so that the record is whole, and joins ErrSilent if it is.
func (c saharaChip) failed(ctx context.Context, err error) error {
	if _, rerr := c.rest(ctx, c.Hush, c.Settle); rerr != nil {
		return errors.Join(err, rerr)
	}
	return errors.Join(err, ErrSilent)
}

// hello reads until the phone is silent and returns its Hello, which it may have repeated.
func (c saharaChip) hello(ctx context.Context) ([]byte, error) {
	var got []byte
	for late := time.Now().Add(c.Settle); len(got) == 0 && time.Now().Before(late); {
		p, err := c.receive(ctx)
		if err != nil {
			return nil, err
		}
		got = p
	}
	more, err := c.rest(ctx, c.Hush, c.Settle)
	if errors.Is(err, ErrPortTalks) {
		return nil, fmt.Errorf("%w: something else talks on the port without a pause", ErrNoSahara)
	}
	if err != nil {
		return nil, err
	}
	no := func(format string, a ...any) error {
		return errors.Join(fmt.Errorf("%w"+format, append([]any{ErrNoSahara}, a...)...), ErrSilent)
	}
	switch got = append(got, more...); {
	case len(got) == 0:
		return nil, no(": the phone says it once, so start the mode again and ask before another program does")
	case len(got)%saharaHelloLen != 0 || !repeats(got, saharaHelloLen) || word(got, 0) != saharaHello || word(got, 1) != saharaHelloLen ||
		word(got, 2) == 0 || word(got, 2) > saharaMaxVer:
		return nil, no(": the port says something else")
	case word(got, 2) < 2:
		return nil, no(" that knows questions: version %d", word(got, 2))
	case word(got, 5) == saharaModeCrash:
		return nil, no(": the phone has crashed and offers its memory; it is left alone")
	case word(got, 5) != saharaModeImage && word(got, 5) != saharaModeCommand:
		return nil, no(": it is in mode %d", word(got, 5))
	}
	return got[:saharaHelloLen], nil
}

// commandMode answers the Hello and waits until the phone takes questions.
func (c saharaChip) commandMode(ctx context.Context, hello []byte) error {
	if err := c.send(ctx, packet(saharaHelloAnswer, word(hello, 2), 1, 0, saharaModeCommand, 0, 0, 0, 0, 0, 0)); err != nil {
		return err
	}
	for late := time.Now().Add(c.Wait); ; {
		p, err := c.packet(ctx, late)
		switch {
		case err != nil:
			return unfinished("after its greeting", err)
		case bytes.Equal(p, hello): // sent before our answer came
		case word(p, 0) == saharaReady:
			return nil
		case isRefusal(p):
			return c.failed(ctx, fmt.Errorf("%w: the phone refuses questions about its chip (status %#x)", device.ErrUnsupported, word(p, 3)))
		default:
			return unfinished("after its greeting", c.failed(ctx, errSaharaOdd))
		}
	}
}

// ask asks for the size of an answer and then for the answer.
func (c saharaChip) ask(ctx context.Context, q uint32) ([]byte, SaharaAnswer, error) {
	ans := SaharaAnswer{Command: q, Name: saharaNames[q]}
	end := func(data []byte, err error) ([]byte, SaharaAnswer, error) {
		ans.Data = hex.EncodeToString(data[:min(len(data), saharaMaxReply)])
		switch {
		case err == nil:
			ans.Result = SaharaOK
		case errors.Is(err, errSaharaNone):
			ans.Result = SaharaNoAnswer
		case errors.Is(err, errSaharaTooLong):
			ans.Result = SaharaTooLong
		case errors.Is(err, errSaharaOdd):
			ans.Result = SaharaOdd
		default:
			ans.Result = SaharaInterrupted
		}
		return data, ans, unfinished(ans.Name, err)
	}
	refused := func(p []byte) ([]byte, SaharaAnswer, error) {
		ans.Result, ans.Detail = SaharaRefused, fmt.Sprintf("status %#x", word(p, 3))
		return nil, ans, nil
	}
	if err := c.send(ctx, packet(saharaExecute, q)); err != nil {
		return end(nil, err)
	}
	p, err := c.packet(ctx, time.Now().Add(c.Wait))
	switch {
	case err != nil:
		return end(nil, err)
	case isRefusal(p):
		// What follows it could pass for the answer to the next question.
		switch more, err := c.rest(ctx, c.Hush, c.Settle); {
		case errors.Is(err, ErrPortTalks):
			return end(nil, errSaharaOdd)
		case err != nil:
			return end(nil, err)
		case len(more) > 0:
			return end(nil, errors.Join(errSaharaOdd, ErrSilent))
		}
		return refused(p)
	case word(p, 0) != saharaExecuted || word(p, 2) != q:
		return end(nil, c.failed(ctx, errSaharaOdd))
	case word(p, 3) > saharaMaxReply:
		return end(nil, c.failed(ctx, fmt.Errorf("%w: %d bytes announced", errSaharaTooLong, word(p, 3))))
	}
	if err := c.send(ctx, packet(saharaGetData, q)); err != nil {
		return end(nil, err)
	}
	data, err := c.data(ctx, int(word(p, 3)))
	if err == nil && isRefusal(data) {
		return refused(data)
	}
	return end(data, err)
}

// data reads the size announced and on until the phone is silent: what follows would belong to no question. Data has no
// header, so an error packet in its place is known by its form alone.
func (c saharaChip) data(ctx context.Context, size int) ([]byte, error) {
	var got []byte
	for late := time.Now().Add(c.Wait); len(got) < size && !isRefusal(got) && time.Now().Before(late); {
		p, err := c.receive(ctx)
		if err != nil {
			return got, err
		}
		got = append(got, p...)
	}
	more, err := c.rest(ctx, c.Hush, c.Settle)
	got = append(got, more...)
	switch {
	case errors.Is(err, ErrPortTalks):
		return got, fmt.Errorf("%w: %d bytes announced, more than %d came", errSaharaOdd, size, len(got))
	case err != nil:
		return got, err
	case len(got) == size || isRefusal(got):
		return got, nil
	case len(got) < size:
		return got, errors.Join(errSaharaNone, ErrSilent)
	}
	return got, errors.Join(fmt.Errorf("%w: %d bytes announced, %d came", errSaharaOdd, size, len(got)), ErrSilent)
}

// packet reads one packet that ends in time, and not a byte of what follows it. Its length must be the one its command
// always has.
func (c saharaChip) packet(ctx context.Context, late time.Time) ([]byte, error) {
	var got []byte
	for time.Now().Before(late) {
		p, err := c.receiveAtMost(ctx, packetRest(got))
		if err != nil {
			return nil, err
		}
		got = append(got, p...)
		if len(got) < 8 {
			continue
		}
		if n, ok := saharaLengths[word(got, 0)]; !ok || word(got, 1) != n {
			return nil, c.failed(ctx, errSaharaOdd)
		}
		if len(got) == int(word(got, 1)) {
			return got, nil
		}
	}
	return nil, c.failed(ctx, errSaharaNone)
}

// saharaLengths are the packets a phone may send here.
var saharaLengths = map[uint32]uint32{saharaHello: saharaHelloLen, saharaEnd: 16, saharaReady: 8, saharaExecuted: 16}

// packetRest is what is still missing of the packet that begins with got.
func packetRest(got []byte) int {
	if len(got) < 8 {
		return 8 - len(got)
	}
	return int(word(got, 1)) - len(got)
}

// leave puts the phone back into the mode it was found in. That it does not is a note: the identity stands. Only a
// record that is not whole, because the phone talks on, is an error.
func (c saharaChip) leave(ctx context.Context, hello []byte, id *SaharaIdentity) error {
	if err := c.send(ctx, packet(saharaSwitch, word(hello, 5))); err != nil {
		return err
	}
	p, err := c.packet(ctx, time.Now().Add(c.Wait))
	if err == nil {
		id.Returned = word(p, 0) == saharaHello && word(p, 2) == word(hello, 2) && word(p, 5) == word(hello, 5)
		if err = c.quiet(ctx, c.Hush, c.Settle); err != nil {
			err = unfinished("at the end", errors.Join(errSaharaOdd, err))
		}
	} else if errors.Is(err, ErrSilent) {
		err = nil
	}
	if !id.Returned {
		id.Notes = append(id.Notes, "the phone did not confirm that it is back in the mode it was found in: restart it before another program asks it")
	}
	return err
}

var saharaNames = map[uint32]string{
	saharaSerial: "serial number", saharaHardwareID: "hardware ID", saharaKeyHash: "key hash", saharaChipV3: "chip identity",
}

// read names the values in the answer to q.
func (id *SaharaIdentity) read(q uint32, b []byte) {
	if len(b) > 0 && len(bytes.Trim(b, "\x00")) == 0 {
		id.Notes = append(id.Notes, saharaNames[q]+": only zeros")
		return
	}
	odd := func() {
		cut := ""
		if len(b) > 64 {
			cut = "..."
		}
		id.Notes = append(id.Notes, fmt.Sprintf("%s: %d bytes are not a known form: %x%s", saharaNames[q], len(b), b[:min(len(b), 64)], cut))
	}
	switch q {
	case saharaSerial:
		switch len(b) {
		case 4:
			id.Serial = fmt.Sprintf("0x%08x", word(b, 0))
		case 8:
			id.Serial = fmt.Sprintf("0x%016x", binary.LittleEndian.Uint64(b))
		default:
			odd()
		}
	case saharaHardwareID:
		if len(b) < 8 {
			odd()
			return
		}
		if len(b) > 8 {
			id.Notes = append(id.Notes, fmt.Sprintf("hardware ID: from the first 8 of %d bytes", len(b)))
		}
		v := binary.LittleEndian.Uint64(b)
		id.HardwareID = fmt.Sprintf("0x%016x", v)
		id.chip(uint32(v>>32)&0xFFFFFF, uint16(v>>16), uint16(v)) //nolint:gosec // the three fields of the ID
	case saharaChipV3:
		if len(b) < 44 {
			odd()
			return
		}
		maker := binary.LittleEndian.Uint16(b[40:])
		if maker == 0 && len(b) >= 46 {
			if maker = binary.LittleEndian.Uint16(b[44:]); maker != 0 {
				id.Notes = append(id.Notes, "maker: from the second field for it, the first is zero")
			}
		}
		id.chip(word(b, 9), maker, binary.LittleEndian.Uint16(b[42:]))
	case saharaKeyHash:
		switch {
		case len(b) > 0 && len(b)%32 == 0 && repeats(b, 32):
			id.KeyHash = hex.EncodeToString(b[:32])
		case len(b) > 0 && len(b)%48 == 0 && repeats(b, 48):
			id.KeyHash = hex.EncodeToString(b[:48])
		default:
			odd()
		}
	}
}

func (id *SaharaIdentity) chip(chip uint32, maker, model uint16) {
	id.Chip, id.Maker, id.Model = fmt.Sprintf("0x%08x", chip), fmt.Sprintf("0x%04x", maker), fmt.Sprintf("0x%04x", model)
}

// unfinished says at what the phone stopped to answer as it should; another error stays as it is.
func unfinished(at string, err error) error {
	if errors.Is(err, errSaharaNone) || errors.Is(err, errSaharaOdd) || errors.Is(err, errSaharaTooLong) {
		return fmt.Errorf("%w: %s: %w; nothing was sent after it", ErrSaharaUnfinished, at, err)
	}
	return err
}

func isRefusal(p []byte) bool {
	return len(p) == 16 && word(p, 0) == saharaEnd && word(p, 1) == 16 && word(p, 3) != 0
}

// repeats says whether b is its first n bytes again and again.
func repeats(b []byte, n int) bool { return len(b) >= n && bytes.Equal(b[n:], b[:len(b)-n]) }

func word(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[4*i:]) }

func packet(cmd uint32, rest ...uint32) []byte {
	b := binary.LittleEndian.AppendUint32(nil, cmd)
	b = binary.LittleEndian.AppendUint32(b, uint32(8+4*len(rest))) //nolint:gosec // at most 48
	for _, w := range rest {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return b
}
