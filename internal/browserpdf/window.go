package browserpdf

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/rbenzing/minutiae/internal/childproc"
)

// Window shows address, an http address of this computer, in a new window and returns when the reader closed it or ctx
// ended. The window is a private one of a new profile in the folder for temporary files, told to use no extensions and
// to reach no other address; a policy of the computer can overrule that. When Window returns, the processes of the
// browser and the profile are gone.
func (b Browser) Window(ctx context.Context, address string) error { return b.window(ctx, address) }

// window is Window with more arguments, for a test that shows no window.
func (b Browser) window(ctx context.Context, address string, more ...string) (err error) {
	u, err := url.Parse(address)
	if err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return fmt.Errorf("window: %q is no address of this computer", u.Host)
	}
	profile, err := os.MkdirTemp("", "minutiae-window-")
	if err != nil {
		return fmt.Errorf("browser profile: %w", err)
	}
	defer func() { err = errors.Join(err, removeAll(profile)) }()
	// a file, not a pipe: a child that holds it does not keep Wait from returning
	said, err := os.OpenFile(filepath.Join(profile, "said.txt"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("browser profile: %w", err)
	}
	defer func() { err = errors.Join(err, said.Close()) }()
	cmd := exec.Command(b.Path, append(more, windowArguments(profile, u.Host, address)...)...) //nolint:gosec,noctx // the browser of Find; childproc ends it with its children
	cmd.Dir = profile
	cmd.Stdout, cmd.Stderr = said, said
	if err := childproc.Run(ctx, cmd); err != nil {
		return fmt.Errorf("window: %w%s", err, tail(said))
	}
	return nil
}

// windowArguments start the browser for the window. Chrome and Edge have their own word for a private window, which keeps
// the addresses and the searches off the disk; each ignores that of the other.
func windowArguments(profile, host, address string) []string {
	return append(quiet(profile, "<-loopback>;"+host), "--disable-background-mode", "--incognito", "--inprivate", "--new-window", address)
}
