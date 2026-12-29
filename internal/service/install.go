package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrNoSystemd is returned on machines without systemd running, such as a
// plain container image: there capiflow runs in the foreground (capiflow local run).
var ErrNoSystemd = errors.New(`this machine is not running systemd (a container?), so capiflow cannot be installed as a service.
Run it in the foreground instead and let the container runtime restart it:
  CAPIFLOW_MASTER_KEY_FILE=/path/to/key capiflow local run --address 0.0.0.0`)

// HasSystemd reports whether systemd is the running init (sd_booted).
func HasSystemd() bool {
	fi, err := os.Stat("/run/systemd/system")
	return err == nil && fi.IsDir()
}

// Options are the choices of capiflow local install. Address and Port only
// shape the first config.yaml; Docker and PublicPorts are kept once granted.
type Options struct {
	Address     string
	Port        int
	Docker      bool
	PublicPorts bool
	NoStart     bool
	Out         io.Writer
}

// Installer sets up or upgrades the service. Running it again changes only
// what differs, and restarts capiflow only then.
type Installer struct {
	Layout
	Options
	changed bool
	// socketChanged: capiflow.socket is new or lists other ports.
	socketChanged bool
}

func (in *Installer) say(format string, a ...any) {
	fmt.Fprintf(in.Out, "==> "+format+"\n", a...)
}

func (in *Installer) warn(format string, a ...any) {
	fmt.Fprintf(in.Out, "warning: "+format+"\n", a...)
}

// Install runs every step; self is the running binary, copied into Prefix.
func (in *Installer) Install(ctx context.Context, self string) error {
	if os.Geteuid() != 0 {
		return errors.New("run as root: sudo capiflow local install")
	}
	if !HasSystemd() {
		return ErrNoSystemd
	}
	if in.Out == nil {
		in.Out = os.Stdout
	}
	steps := []func(context.Context) error{
		in.ensureUser,
		func(context.Context) error { return in.copyBinary(self) },
		in.link,
		in.writeConfig,
	}
	for _, s := range steps {
		if err := s(ctx); err != nil {
			return err
		}
	}
	encrypted, err := in.masterKey(ctx)
	if err != nil {
		return err
	}
	if err := in.units(ctx, encrypted); err != nil {
		return err
	}
	if err := run(ctx, "systemctl", "enable", "--now", "capiflow-update.path"); err != nil {
		in.warn("could not start capiflow-update.path; updates approved in the panel will not install: %v", err)
	}
	if in.NoStart {
		in.say("Installed. Start it with: sudo capiflow local start")
		return nil
	}
	if err := run(ctx, "systemctl", "enable", "capiflow.service"); err != nil {
		return err
	}
	_ = run(ctx, "systemctl", "enable", "capiflow.socket")
	// deploy/install.sh puts the new binary in place before this runs, so
	// the files are the same and only the process is of the version before.
	if pid, _ := strconv.Atoi(show(ctx, "MainPID")); runsAnother(pid, in.Bin()) {
		in.changed = true
	}
	if in.socketChanged {
		in.say("Starting capiflow")
		if err := movePorts(ctx, in.Out); err != nil {
			return err
		}
	} else if in.changed || run(ctx, "systemctl", "is-active", "--quiet", "capiflow.service") != nil {
		in.say("Starting capiflow")
		_ = run(ctx, "systemctl", "start", "capiflow.socket")
		if err := run(ctx, "systemctl", "restart", "capiflow.service"); err != nil {
			return err
		}
	} else {
		in.say("Nothing changed; capiflow keeps running.")
	}
	return nil
}

func (in *Installer) ensureUser(ctx context.Context) error {
	if _, err := user.Lookup(in.User); err != nil {
		in.say("Creating the system user %s", in.User)
		if err := run(ctx, "useradd", "--system", "--user-group", "--home-dir", in.Home(), "--no-create-home",
			"--shell", "/usr/sbin/nologin", "--comment", "capiflow", in.User); err != nil {
			return err
		}
		in.changed = true
	}
	uid, gid, err := ids(in.User)
	if err != nil {
		return err
	}
	for _, d := range []string{in.Prefix, in.Prefix + "/bin"} {
		if err := mkdir(d, 0o755, 0, 0); err != nil {
			return err
		}
	}
	for _, d := range []string{in.Data(), in.Home(), in.Data() + "/update"} {
		if err := mkdir(d, 0o750, uid, gid); err != nil {
			return err
		}
	}
	if in.Docker {
		if _, err := user.LookupGroup("docker"); err != nil {
			return errors.New("--docker needs Docker on this machine: there is no group docker")
		}
		out, _ := exec.CommandContext(ctx, "id", "-nG", in.User).Output()
		if !strings.Contains(" "+strings.TrimSpace(string(out))+" ", " docker ") {
			if err := run(ctx, "usermod", "-aG", "docker", in.User); err != nil {
				return err
			}
			in.changed = true
		}
	}
	return nil
}

// The commands of the binary the installer runs; a test in internal/cli
// checks each one exists.
var (
	CmdConfigInit     = []string{"local", "config", "init"}
	CmdConfigValidate = []string{"local", "config", "validate"}
	CmdConfigShow     = []string{"local", "config", "show"}
	CmdKeygen         = []string{"local", "keygen"}
)

// copyBinary puts this binary at Prefix/bin/capiflow, atomically.
func (in *Installer) copyBinary(self string) error {
	dst := in.Bin()
	if same(self, dst) {
		return nil
	}
	data, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, data) {
		return nil
	}
	in.say("Installing the binary at %s", dst)
	if _, err := WriteIfChanged(dst, data, 0o755); err != nil {
		return err
	}
	in.changed = true
	return nil
}

// runsAnother says whether process pid was started from another file than
// bin, such as the one bin replaced. Where root may not look at the processes of
// others, as in some containers, it may have been: a restart too many is better
// than the version before left running.
func runsAnother(pid int, bin string) bool {
	if pid <= 0 {
		return false
	}
	running, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return errors.Is(err, os.ErrPermission)
	}
	now, err := os.Stat(bin)
	return err == nil && !os.SameFile(running, now)
}

// link puts the command on the PATH, for sudo too (which ignores profile
// scripts): one symlink, the only file outside Prefix.
func (in *Installer) link(context.Context) error {
	if t, err := os.Readlink(in.Link); err == nil && t == in.Bin() {
		return nil
	}
	if fi, err := os.Lstat(in.Link); err == nil && fi.Mode()&os.ModeSymlink == 0 {
		in.warn("%s is another file; left it alone (capiflow is at %s)", in.Link, in.Bin())
		return nil
	}
	_ = os.Remove(in.Link)
	return os.Symlink(in.Bin(), in.Link)
}

func (in *Installer) writeConfig(ctx context.Context) error {
	_, gid, err := ids(in.User)
	if err != nil {
		return err
	}
	// Written once, by the binary, so every key is there with its explanation;
	// later installs leave the administrator's edits alone.
	if _, err := os.Stat(in.Config()); errors.Is(err, os.ErrNotExist) {
		in.say("Writing %s", in.Config())
		cmd := exec.CommandContext(ctx, in.Bin(), append(CmdConfigInit, "-o", in.Config())...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "CAPIFLOW_ADDRESS=" + in.Address,
			"CAPIFLOW_PORT=" + strconv.Itoa(in.Port), "CAPIFLOW_DATA_DIR=" + in.Data()}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("config init: %v: %s", err, out)
		}
		if err := chownMode(in.Config(), 0, gid, 0o640); err != nil {
			return err
		}
		in.changed = true
	}
	if _, err := os.Stat(in.EnvFile()); errors.Is(err, os.ErrNotExist) {
		in.say("Writing %s (for secrets)", in.EnvFile())
		if err := os.WriteFile(in.EnvFile(), []byte(EnvTemplate), 0o640); err != nil {
			return err
		}
		if err := chownMode(in.EnvFile(), 0, gid, 0o640); err != nil {
			return err
		}
		in.changed = true
	}
	if out, err := exec.CommandContext(ctx, in.Bin(), append(CmdConfigValidate, in.Config())...).CombinedOutput(); err != nil {
		in.warn("%s\nfix %s, then: sudo capiflow local restart", strings.TrimSpace(string(out)), in.Config())
	}
	return nil
}

// masterKey creates the key once, piped straight from capiflow local keygen into
// systemd-creds, so it never touches the disk in clear text.
func (in *Installer) masterKey(ctx context.Context) (encrypted bool, err error) {
	if exists(KeyEncrypted) {
		return true, nil
	}
	if exists(KeyPlain) {
		return false, nil
	}
	key, err := exec.CommandContext(ctx, in.Bin(), CmdKeygen...).Output()
	if err != nil {
		return false, fmt.Errorf("keygen: %w", err)
	}
	if credsWork(ctx) {
		in.say("Creating the master key (encrypted with systemd-creds)")
		if err := os.MkdirAll(filepath.Dir(KeyEncrypted), 0o700); err != nil {
			return false, err
		}
		cmd := exec.CommandContext(ctx, "systemd-creds", "encrypt", "--name=master_key", "-", KeyEncrypted)
		cmd.Stdin = bytes.NewReader(key)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Errorf("systemd-creds encrypt: %v: %s", err, out)
		}
		in.changed = true
		return true, os.Chmod(KeyEncrypted, 0o600)
	}
	in.warn("systemd-creds needs systemd 250 or newer; the master key is stored root-only, unencrypted.")
	if err := os.MkdirAll(filepath.Dir(KeyPlain), 0o700); err != nil {
		return false, err
	}
	in.changed = true
	return false, os.WriteFile(KeyPlain, key, 0o600)
}

func credsWork(ctx context.Context) bool {
	if _, err := exec.LookPath("systemd-creds"); err != nil {
		return false
	}
	out, err := exec.CommandContext(ctx, "systemctl", "--version").Output()
	if err != nil {
		return false
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		return false
	}
	v, _ := strconv.Atoi(f[1])
	return v >= 250
}

func (in *Installer) units(ctx context.Context, encrypted bool) error {
	// Binding :80/:443 is granted only when asked and kept when an earlier
	// install granted it, so upgrades never change it silently.
	old, _ := os.ReadFile(in.Unit())
	public := in.PublicPorts || HasPublicPorts(old)
	any := false
	type file struct {
		path string
		data []byte
	}
	files := []file{
		{in.Unit(), in.UnitFile(encrypted, public)},
		{in.UpdatePath(), in.UpdatePathFile()},
		{in.UpdateUnit(), in.UpdateUnitFile()},
	}
	if addrs, err := in.Listens(ctx); err != nil {
		in.warn("%v\nIts addresses and ports stay as they were.", err)
	} else {
		oldSocket, _ := os.ReadFile(in.Socket())
		socket := in.SocketFile(addrs)
		in.socketChanged = !bytes.Equal(oldSocket, socket)
		files = append(files, file{in.Socket(), socket})
	}
	for _, f := range files {
		wrote, err := WriteIfChanged(f.path, f.data, 0o644)
		if err != nil {
			return err
		}
		if wrote {
			in.say("Wrote %s", f.path)
			any = true
		}
	}
	if any {
		in.changed = true
		return run(ctx, "systemctl", "daemon-reload")
	}
	return nil
}

// WriteIfChanged replaces file atomically when data differs; true when it
// wrote.
func WriteIfChanged(file string, data []byte, mode os.FileMode) (bool, error) {
	if old, err := os.ReadFile(file); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".capiflow-install.*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), file)
}

func run(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func ids(name string) (int, int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return uid, gid, nil
}

func mkdir(d string, mode os.FileMode, uid, gid int) error {
	if err := os.MkdirAll(d, mode); err != nil {
		return err
	}
	return chownMode(d, uid, gid, mode)
}

func chownMode(p string, uid, gid int, mode os.FileMode) error {
	if err := os.Chown(p, uid, gid); err != nil {
		return err
	}
	return os.Chmod(p, mode)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func same(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}
