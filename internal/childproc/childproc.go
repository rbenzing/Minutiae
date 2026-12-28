// Package childproc runs another program so that nothing of it stays behind: when it ends, or is ended, every process it
// started is ended too. It knows nothing of a case. On Windows that holds even when this process is killed; elsewhere a
// killed Minutiae leaves the program running.
package childproc

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"sync/atomic"
)

// ErrEnded says that End ended the program. Windows alone would report that as success.
var ErrEnded = errors.New("the program was ended")

// Child is a started program with the processes it starts.
type Child struct {
	end   func()
	ended atomic.Bool
	done  chan struct{}
	err   error
}

// Start starts cmd. The caller must call End.
func Start(cmd *exec.Cmd) (*Child, error) {
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	t, err := hold(cmd)
	if err != nil {
		return nil, errors.Join(err, cmd.Process.Kill(), cmd.Wait())
	}
	c := &Child{end: sync.OnceFunc(t.end), done: make(chan struct{})}
	go func() {
		c.err = cmd.Wait()
		if c.ended.Load() {
			c.err = ErrEnded
		}
		c.end()
		close(c.done)
	}()
	return c, nil
}

// Done is closed when the program has ended and its processes have been ended.
func (c *Child) Done() <-chan struct{} { return c.done }

// Err is how the program ended; it waits for the end.
func (c *Child) Err() error {
	<-c.done
	return c.err
}

// End ends the program and every process it started, and waits for it. It may be called more than once.
func (c *Child) End() {
	select {
	case <-c.done:
		return
	default:
	}
	c.ended.Store(true)
	c.end()
	<-c.done
}

// Run starts cmd and waits for it. When ctx ends first the program is ended and the cause of ctx returned.
func Run(ctx context.Context, cmd *exec.Cmd) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	c, err := Start(cmd)
	if err != nil {
		return err
	}
	select {
	case <-c.done:
		return c.err
	case <-ctx.Done():
		c.End()
		return context.Cause(ctx)
	}
}
