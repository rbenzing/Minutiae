package childproc

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The test binary plays the other programs: "leaf" listens and says where, "middle" starts a leaf that is not ours to
// end, "holder" starts a leaf as this package does.
func TestMain(m *testing.M) {
	switch os.Getenv("CHILDPROC_TEST") {
	case "":
		os.Exit(m.Run())
	case "leaf":
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(3)
		}
		file := os.Getenv("CHILDPROC_FILE")
		if os.WriteFile(file+".part", []byte(l.Addr().String()), 0o600) != nil || os.Rename(file+".part", file) != nil { //nolint:gosec // the file the test names
			os.Exit(3)
		}
		time.Sleep(time.Minute)
	case "middle":
		if self("leaf", os.Getenv("CHILDPROC_FILE")).Run() != nil {
			os.Exit(3)
		}
	case "brief": // ends at once and leaves a leaf behind
		if self("leaf", os.Getenv("CHILDPROC_FILE")).Start() != nil {
			os.Exit(3)
		}
		time.Sleep(200 * time.Millisecond)
	case "holder":
		c, err := Start(self("leaf", os.Getenv("CHILDPROC_FILE")))
		if err != nil {
			os.Exit(3)
		}
		<-c.Done()
	}
	os.Exit(0)
}

func self(role, file string) *exec.Cmd {
	cmd := exec.Command(os.Args[0]) //nolint:gosec,noctx // this test binary
	cmd.Env = append(os.Environ(), "CHILDPROC_TEST="+role, "CHILDPROC_FILE="+file)
	return cmd
}

// address waits for the leaf and returns where it listens.
func address(t *testing.T, file string) string {
	t.Helper()
	for range 200 {
		if b, err := os.ReadFile(file); err == nil {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the leaf did not start")
	return ""
}

func gone(t *testing.T, addr string) {
	t.Helper()
	for range 100 {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return
		}
		_ = c.Close()
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("a process of the tree still runs")
}

func TestEndEndsTheGrandchild(t *testing.T) {
	file := filepath.Join(t.TempDir(), "addr")
	c, err := Start(self("middle", file))
	if err != nil {
		t.Fatal(err)
	}
	defer c.End()
	addr := address(t, file)
	select {
	case <-c.Done():
		t.Fatal("it ended by itself")
	default:
	}
	c.End()
	select {
	case <-c.Done():
	default:
		t.Error("End returned before the program ended")
	}
	c.End() // twice is safe
	if err := c.Err(); !errors.Is(err, ErrEnded) {
		t.Errorf("an ended program says %v", err)
	}
	gone(t, addr)
}

// A program that finishes takes what it started with it.
func TestNothingOutlivesTheProgram(t *testing.T) {
	file := filepath.Join(t.TempDir(), "addr")
	c, err := Start(self("brief", file))
	if err != nil {
		t.Fatal(err)
	}
	defer c.End()
	<-c.Done()
	if err := c.Err(); err != nil {
		t.Errorf("it finished well, but: %v", err)
	}
	if b, err := os.ReadFile(file); err == nil {
		gone(t, string(b))
	}
}

func TestRunEndsWithTheContext(t *testing.T) {
	file, why := filepath.Join(t.TempDir(), "addr"), errors.New("enough")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, self("middle", file)) }()
	addr := address(t, file)
	cancel(why)
	if err := <-done; !errors.Is(err, why) {
		t.Errorf("Run says %v, want the cause", err)
	}
	gone(t, addr)
	if err := Run(ctx, self("middle", file)); !errors.Is(err, why) {
		t.Errorf("Run after the end of its context says %v", err)
	}
}

func TestStartOfNoProgram(t *testing.T) {
	if c, err := Start(exec.Command(filepath.Join(t.TempDir(), "none"))); err == nil { //nolint:gosec,noctx // no program
		c.End()
		t.Error("a program that is not there started")
	}
}

// When Minutiae itself is killed, Windows closes the job and with it the tree. Elsewhere nothing does (docs/limitations).
func TestTreeEndsWhenWeAreKilled(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only a job of Windows ends the tree of a killed program")
	}
	file := filepath.Join(t.TempDir(), "addr")
	holder := self("holder", file)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	addr := address(t, file)
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	gone(t, addr)
}
