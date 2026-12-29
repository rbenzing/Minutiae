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
	saharaHelloLen  = 48
	saharaMaxReply  = 4096
	saharaMaxVer    = 0xFF // a version above it is not one
	saharaMaxPacket = saharaHelloLen
)

var (
	// ErrNoSahara says that no right Hello came. Nothing was sent.
	ErrNoSahara = fmt.Errorf("%w: no greeting of a Qualcomm phone in emergency mode", device.ErrUnsupported)
	// ErrSaharaUnfinished says that an answer was missing or not that to the question. Nothing was asked after it.
	ErrSaharaUnfinished = errors.New("the phone did not answer as the protocol says")
	// ErrSilent is part of an error when the phone fell silent: everything it said was read.
	ErrSilent = errors.New("the phone fell silent")

	errSaharaOdd     = errors.New("unexpected data")
	errSaharaTooLong = errors.New("too much data")
)

// SaharaAnswer is the answer to one question. Data is what the phone sent, in hex.
type SaharaAnswer struct {
	Command uint32 `json:"command"`
	Name    string `json:"name"`
	Data    string `json:"data"`
	Result  string `json:"result"`
	Detail  string `json:"detail,omitempty"`
}

// SaharaIdentity is what the boot program of a chip said. A value is set only if its answer has the known form; else a
// note says why. Returned says that the phone waits again as it was found.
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
// and one call of the driver, Settle the wait for the Hello.
type Sahara struct{ Wait, Settle time.Duration }

// DefaultSahara gives a phone 5 seconds for its Hello and for each answer.
func DefaultSahara() Sahara { return Sahara{Wait: 5 * time.Second, Settle: 5 * time.Second} }

// Name is "sahara".
func (Sahara) Name() string { return "sahara" }

// Identify waits for the Hello of the phone, which comes once, changes to command mode, asks for serial number,
// hardware ID and key hash, and changes back. Every packet is audited by rec before it is sent, and everything received
// is recorded. A refused question is followed by the next, because an answer names its question; after anything else
// nothing more is sent. The answers so far are returned with an error.
func (s Sahara) Identify(ctx context.Context, port io.ReadWriter, rec Recorder) (SaharaIdentity, error) {
	id := SaharaIdentity{Answers: []SaharaAnswer{}}
	l, err := newLine(port, rec, s.Wait)
	if err != nil {
		return id, err
	}
	hello, err := l.hello(ctx, s.Settle)
	if err != nil {
		return id, err
	}
	id.Version, id.LowestVersion = word(hello, 2), word(hello, 3)
	if err := l.commandMode(ctx, hello); err != nil {
		return id, err
	}
	questions := []uint32{saharaSerial, saharaHardwareID, saharaKeyHash}
	if id.Version >= 3 {
		questions[1] = saharaChipV3
	}
	for _, q := range questions {
		data, ans, err := l.askSahara(ctx, q)
		id.Answers = append(id.Answers, ans)
		if err != nil {
			return id, err
		}
		if ans.Result == SaharaOK {
			id.read(q, data)
		}
	}
	return id, l.leave(ctx, hello, &id)
}

// hello reads until the phone is silent and returns its Hello, which it may have repeated.
func (l line) hello(ctx context.Context, settle time.Duration) ([]byte, error) {
	var got []byte
	for late := time.Now().Add(settle); time.Now().Before(late); {
		p, err := l.receive(ctx)
		if err != nil {
			return nil, err
		}
		if got = append(got, p...); len(got) > saharaMaxReply {
			return nil, fmt.Errorf("%w: something else talks on the port", ErrNoSahara)
		}
		if len(p) == 0 && len(got) >= saharaHelloLen {
			break
		}
	}
	switch {
	case len(got) == 0:
		return nil, errors.Join(fmt.Errorf("%w: the phone says it once, so start the mode again and ask before another program does", ErrNoSahara), ErrSilent)
	case len(got)%saharaHelloLen != 0 || !repeats(got, saharaHelloLen) || word(got, 0) != saharaHello || word(got, 1) != saharaHelloLen ||
		word(got, 2) == 0 || word(got, 2) > saharaMaxVer:
		return nil, errors.Join(fmt.Errorf("%w: the port says something else", ErrNoSahara), ErrSilent)
	case word(got, 2) < 2:
		return nil, errors.Join(fmt.Errorf("%w that knows questions: version %d", ErrNoSahara, word(got, 2)), ErrSilent)
	case word(got, 5) == saharaModeCrash:
		return nil, errors.Join(fmt.Errorf("%w: the phone has crashed and offers its memory; it is left alone", ErrNoSahara), ErrSilent)
	case word(got, 5) != saharaModeImage && word(got, 5) != saharaModeCommand:
		return nil, errors.Join(fmt.Errorf("%w: it is in mode %d", ErrNoSahara, word(got, 5)), ErrSilent)
	}
	return got[:saharaHelloLen], nil
}

// commandMode answers the Hello and waits until the phone takes questions.
func (l line) commandMode(ctx context.Context, hello []byte) error {
	if err := l.send(ctx, packet(saharaHelloAnswer, word(hello, 2), 1, 0, saharaModeCommand, 0, 0, 0, 0, 0, 0)); err != nil {
		return err
	}
	for late := time.Now().Add(l.wait); ; {
		p, err := l.packet(ctx, late)
		switch {
		case err != nil:
			return unfinished("after its greeting", err)
		case bytes.Equal(p, hello): // sent before our answer came
		case word(p, 0) == saharaReady:
			return nil
		case word(p, 0) == saharaEnd:
			return fmt.Errorf("%w: the phone refuses questions about its chip (status %#x)", device.ErrUnsupported, word(p, 3))
		default:
			return unfinished("after its greeting", errSaharaOdd)
		}
	}
}

// askSahara asks for the size of an answer and then for the answer.
func (l line) askSahara(ctx context.Context, q uint32) ([]byte, SaharaAnswer, error) {
	ans := SaharaAnswer{Command: q, Name: saharaNames[q]}
	end := func(data []byte, err error) ([]byte, SaharaAnswer, error) {
		ans.Data = hex.EncodeToString(data)
		switch {
		case err == nil:
			ans.Result = SaharaOK
		case errors.Is(err, ErrSilent):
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
	if err := l.send(ctx, packet(saharaExecute, q)); err != nil {
		return end(nil, err)
	}
	p, err := l.packet(ctx, time.Now().Add(l.wait))
	switch {
	case err != nil:
		return end(nil, err)
	case isRefusal(p):
		return refused(p)
	case word(p, 0) != saharaExecuted || word(p, 2) != q:
		return end(nil, errSaharaOdd)
	case word(p, 3) > saharaMaxReply:
		return end(nil, fmt.Errorf("%w: %d bytes announced", errSaharaTooLong, word(p, 3)))
	}
	if err := l.send(ctx, packet(saharaGetData, q)); err != nil {
		return end(nil, err)
	}
	data, err := l.data(ctx, int(word(p, 3)))
	if err == nil && isRefusal(data) {
		return refused(data)
	}
	return end(data, err)
}

// data reads the size announced and once more: what follows would belong to no question. Data has no header, so an
// error packet in its place is known by its form alone, and by the silence after it.
func (l line) data(ctx context.Context, size int) ([]byte, error) {
	var got []byte
	for late := time.Now().Add(l.wait); time.Now().Before(late); {
		p, err := l.receive(ctx)
		if err != nil {
			return got, err
		}
		if len(p) == 0 && (len(got) == size || isRefusal(got)) {
			return got, nil
		}
		if got = append(got, p...); len(got) > max(size, saharaMaxPacket) {
			return got[:size], errSaharaOdd
		}
	}
	if len(got) > size {
		return got[:size], errSaharaOdd
	}
	return got, ErrSilent
}

// packet reads one packet that ends in time. Its length must be the one its command always has.
func (l line) packet(ctx context.Context, late time.Time) ([]byte, error) {
	var got []byte
	for time.Now().Before(late) {
		p, err := l.receiveAtMost(ctx, packetRest(got))
		if err != nil {
			return nil, err
		}
		got = append(got, p...)
		if len(got) < 8 {
			continue
		}
		if n, ok := saharaLengths[word(got, 0)]; !ok || word(got, 1) != n {
			return nil, errSaharaOdd
		}
		if len(got) == int(word(got, 1)) {
			return got, nil
		}
	}
	return nil, ErrSilent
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

// leave puts the phone back to waiting for a program, as it was found. That it does not is a note: the identity stands.
func (l line) leave(ctx context.Context, hello []byte, id *SaharaIdentity) error {
	if err := l.send(ctx, packet(saharaSwitch, saharaModeImage)); err != nil {
		return err
	}
	p, err := l.packet(ctx, time.Now().Add(l.wait))
	switch {
	case err == nil && word(p, 0) == saharaHello && word(p, 2) == word(hello, 2) && word(p, 5) == saharaModeImage:
		id.Returned = true
	case err == nil || errors.Is(err, ErrSilent) || errors.Is(err, errSaharaOdd):
		id.Notes = append(id.Notes, "the phone did not confirm that it waits again as it was found")
	default:
		return err
	}
	return nil
}

var saharaNames = map[uint32]string{
	saharaSerial: "serial number", saharaHardwareID: "hardware ID", saharaKeyHash: "key hash", saharaChipV3: "chip identity",
}

// read names the values in the answer to q.
func (id *SaharaIdentity) read(q uint32, b []byte) {
	odd := func() {
		id.Notes = append(id.Notes, fmt.Sprintf("%s: %d bytes are not a known form", saharaNames[q], len(b)))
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
		case len(b) > 0 && len(bytes.Trim(b, "\x00")) == 0:
			id.Notes = append(id.Notes, "key hash: only zeros")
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
	if errors.Is(err, ErrSilent) || errors.Is(err, errSaharaOdd) || errors.Is(err, errSaharaTooLong) {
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
