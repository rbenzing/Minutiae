//go:build unix

package browserpdf

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func places() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	}
	return []string{
		"/opt/google/chrome/chrome", "/opt/microsoft/msedge/msedge", "/usr/lib/chromium/chromium", "/usr/lib64/chromium-browser/chromium-browser",
		"/usr/bin/google-chrome", "/usr/bin/microsoft-edge", "/usr/bin/chromium", "/usr/bin/chromium-browser",
	}
}

// fileVersion is what the program says of itself.
func fileVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output() //nolint:gosec // the program the examiner named or an installer put there
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return first[:min(len(first), 200)]
}

// tree is the process group of a started browser.
type tree struct{ pid int }

func prepare(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func hold(cmd *exec.Cmd) (*tree, error) { return &tree{cmd.Process.Pid}, nil }

func (t *tree) end() { _ = syscall.Kill(-t.pid, syscall.SIGKILL) }
