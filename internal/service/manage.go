package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Uninstall stops capiflow and removes the service and the binary. purge also
// deletes Prefix (data, config), the master key and the user: everything
// capiflow put on the machine.
func (l Layout) Uninstall(ctx context.Context, purge bool, out io.Writer) error {
	if os.Geteuid() != 0 {
		return errors.New("run as root: sudo capiflow local uninstall")
	}
	say := func(f string, a ...any) { fmt.Fprintf(out, "==> "+f+"\n", a...) }
	if HasSystemd() {
		say("Stopping capiflow, once its running executions have finished, and removing the service")
		_ = run(ctx, "systemctl", "disable", "--now", "capiflow.service", "capiflow.socket", "capiflow-update.path")
	}
	for _, f := range []string{l.Unit(), l.Socket(), l.UpdatePath(), l.UpdateUnit()} {
		_ = os.Remove(f)
	}
	if HasSystemd() {
		_ = run(ctx, "systemctl", "daemon-reload")
	}
	if t, err := os.Readlink(l.Link); err == nil && t == l.Bin() {
		_ = os.Remove(l.Link)
	}
	if !purge {
		_ = os.RemoveAll(l.Prefix + "/bin")
		say("Kept %s (data and config) and the master key. Use --purge to delete them.", l.Prefix)
		return nil
	}
	say("Deleting %s, the master key and the %s user", l.Prefix, l.User)
	if err := os.RemoveAll(l.Prefix); err != nil {
		// A separately mounted data disk cannot be removed itself.
		fmt.Fprintf(out, "warning: kept what could not be removed under %s: %v\n", l.Prefix, err)
	}
	_ = os.Remove(KeyEncrypted)
	_ = os.Remove(KeyPlain)
	if err := run(ctx, "userdel", l.User); err != nil {
		fmt.Fprintf(out, "warning: %v\n", err)
	}
	return nil
}

// Installed reports whether the service unit exists.
func (l Layout) Installed() bool { return exists(l.Unit()) }

// Systemctl runs systemctl on capiflow.service, showing its output.
func Systemctl(ctx context.Context, args ...string) error {
	if !systemdRun() {
		return ErrNoSystemd
	}
	units := []string{unit}
	if len(args) > 0 && slices.Contains([]string{"stop", "enable", "disable"}, args[0]) {
		// Its ports too, or the next connection would start it again, also
		// after a boot.
		units = append(units, socketUnit)
	}
	cmd := exec.CommandContext(ctx, "systemctl", append(args, units...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// settings reads the installed service's settings (CAPIFLOW_* names).
func (l Layout) settings(ctx context.Context) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, l.Bin(), append(CmdConfigShow, "-o", "env", "--config", l.Config())...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")} // only what the service has
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("reading the settings in %s: %w", l.Config(), said(err))
	}
	vals := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			vals[k] = v
		}
	}
	return vals, nil
}

// said is what a command that failed wrote about it, when it wrote something.
func said(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if msg := strings.TrimSpace(string(exit.Stderr)); msg != "" {
			return errors.New(msg)
		}
	}
	return err
}

// Healthy waits up to wait for /api/v1/health to answer.
func Healthy(ctx context.Context, base string, wait time.Duration) bool {
	c := &http.Client{Timeout: 2 * time.Second, Transport: insecureTransport()}
	deadline := time.Now().Add(wait)
	for {
		req, _ := http.NewRequestWithContext(ctx, "GET", base+"/api/v1/health", nil)
		if res, err := c.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				return true
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(time.Second)
	}
}
