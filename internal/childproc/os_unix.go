//go:build unix

package childproc

import (
	"os/exec"
	"syscall"
)

// tree is the process group of a started program.
type tree struct{ pid int }

func prepare(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func hold(cmd *exec.Cmd) (*tree, error) { return &tree{cmd.Process.Pid}, nil }

func (t *tree) end() { _ = syscall.Kill(-t.pid, syscall.SIGKILL) }
