package protocol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rbenzing/minutiae/internal/device"
)

// maxTalk is what a port may say by itself before a question.
const maxTalk = 64 * 1024

// ErrPortStuck says that the driver of the port did not come back from a call. Closing the port releases it.
var ErrPortStuck = errors.New("the driver of the port does not come back")

// line is a port that is asked questions: every byte sent is audited before, every byte received is recorded, and no
// call of the driver lasts longer than wait and callGrace.
type line struct {
	port io.ReadWriter
	rec  Recorder
	wait time.Duration
}

// newLine refuses a recorder that keeps nothing: a question is sent to a device.
func newLine(port io.ReadWriter, rec Recorder, wait time.Duration) (line, error) {
	switch rec.(type) {
	case nil, NopRecorder, *NopRecorder:
		return line{}, fmt.Errorf("%w: questions to a device need an auditing recorder", device.ErrDeviceWriteNotAllowed)
	}
	return line{port, rec, wait}, nil
}

// quiet reads what the port says by itself until it is silent for the time of hush, and for one read at least.
func (l line) quiet(ctx context.Context, hush, settle time.Duration) error {
	_, err := l.rest(ctx, hush, settle)
	return err
}

// rest is quiet and returns what it read, also with an error.
func (l line) rest(ctx context.Context, hush, settle time.Duration) ([]byte, error) {
	var got []byte
	silent := time.Now()
	for late := silent.Add(settle + hush); ; {
		p, err := l.receive(ctx)
		if err != nil {
			return got, err
		}
		if len(p) == 0 && time.Since(silent) >= hush {
			return got, nil
		}
		if len(p) > 0 {
			got, silent = append(got, p...), time.Now()
		}
		if len(got) > maxTalk || time.Now().After(late) {
			return got, ErrPortTalks
		}
	}
}

// send audits p, writes it and records the outcome.
func (l line) send(ctx context.Context, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := l.rec.TX(p); err != nil {
		return err
	}
	n, err := l.within(ctx, func() (int, error) { return l.port.Write(p) })
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, l.rec.TXResult(n, err))
}

// receive reads once; nothing after the read timeout of the port.
func (l line) receive(ctx context.Context) ([]byte, error) { return l.receiveAtMost(ctx, 1024) }

// receiveAtMost leaves what is beyond n bytes for the next read.
func (l line) receiveAtMost(ctx context.Context, n int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	n, err := l.within(ctx, func() (int, error) { return l.port.Read(buf) })
	if n > 0 {
		if rerr := l.rec.RX(buf[:n]); rerr != nil {
			return nil, rerr
		}
		return buf[:n], nil // an error comes again with the next read
	}
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the port was closed: %w", io.ErrUnexpectedEOF)
	}
	return nil, err
}

// callGrace is what a call of the driver still gets after its time is over or the examiner stopped it: a healthy one is
// back within the read timeout, and what it brings is recorded.
const callGrace = time.Second

// within runs one call of the driver, which knows no time limit of its own for a write.
func (l line) within(ctx context.Context, call func() (int, error)) (int, error) {
	type result struct {
		n   int
		err error
	}
	back := make(chan result, 1)
	go func() {
		n, err := call()
		back <- result{n, err}
	}()
	late := time.NewTimer(l.wait)
	defer late.Stop()
	select {
	case r := <-back:
		return r.n, r.err
	case <-ctx.Done():
	case <-late.C:
	}
	grace := time.NewTimer(callGrace)
	defer grace.Stop()
	select {
	case r := <-back:
		return r.n, r.err
	case <-grace.C:
		return SentUnknown, errors.Join(ErrPortStuck, ctx.Err())
	}
}
