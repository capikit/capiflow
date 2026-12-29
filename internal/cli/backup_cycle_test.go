package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/app"
	"github.com/capikit/capiflow/internal/config"
	"github.com/capikit/capiflow/internal/crypto"
)

func TestMain(m *testing.M) {
	// The server under test starts its roles with this same program: they
	// are capiflow then, not the tests once more.
	if len(os.Args) > 2 && os.Args[1] == "local" && os.Args[2] == "role" {
		if err := Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// machine is a data folder with the server that runs on it.
type machine struct {
	t    *testing.T
	data string
	port string
	http *http.Client
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	jar, _ := cookiejar.New(nil)
	return &machine{t: t, data: filepath.Join(t.TempDir(), "data"), port: strconv.Itoa(l.Addr().(*net.TCPAddr).Port),
		http: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

// env points the command line at this machine, and away from the settings of
// whoever runs the tests. The server takes the key out of the environment when
// it starts, so it is set before each command.
func (m *machine) env(key string) {
	home := filepath.Dir(m.data)
	m.t.Setenv("HOME", home)
	m.t.Setenv("XDG_CONFIG_HOME", "")
	m.t.Setenv("CAPIFLOW_CTL_CONFIG", filepath.Join(home, "ctl.yaml"))
	m.t.Setenv("CAPIFLOW_DATA_DIR", m.data)
	m.t.Setenv("CAPIFLOW_PORT", m.port)
	m.t.Setenv("CAPIFLOW_MASTER_KEY", key)
	m.t.Setenv("CAPIFLOW_MODULES_SOURCE", home) // no list there, and nothing to download
	m.t.Setenv("CAPIFLOW_UPDATE_CHECK", "false")
}

func capiflow(ctx context.Context, args ...string) error {
	root := newRoot()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.ExecuteContext(ctx)
}

// start runs "capiflow local run" with flags until the returned function stops
// it.
func (m *machine) start(key string, flags ...string) (stop func()) {
	m.t.Helper()
	m.env(key)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- capiflow(ctx, append([]string{"local", "run"}, flags...)...) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				m.t.Errorf("the server ended with %v", err)
			}
		case <-time.After(30 * time.Second):
			m.t.Error("the server did not stop")
		}
	}
	m.t.Cleanup(stop)
	for range 200 {
		select {
		case err := <-done:
			done <- nil
			m.t.Fatalf("the server did not start: %v", err)
		default:
		}
		if res, err := m.http.Get("http://127.0.0.1:" + m.port + "/api/v1/health"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return stop
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	m.t.Fatal("the server does not answer")
	return nil
}

func (m *machine) call(method, path string, body any) map[string]any {
	m.t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, "http://127.0.0.1:"+m.port+"/api/v1"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "capiflow")
	res, err := m.http.Do(req)
	if err != nil {
		m.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		m.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
	}
	var out any
	_ = json.Unmarshal(b, &out)
	if o, ok := out.(map[string]any); ok {
		return o
	}
	return map[string]any{"items": out}
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// upload adds a picture to a workspace and answers its address and its bytes.
func (m *machine) upload(ws string) (id string, picture []byte) {
	m.t.Helper()
	var file, form bytes.Buffer
	if err := png.Encode(&file, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		m.t.Fatal(err)
	}
	w := multipart.NewWriter(&form)
	part, _ := w.CreateFormFile("file", "shop.png")
	_, _ = part.Write(file.Bytes())
	_ = w.Close()
	req, _ := http.NewRequest("POST", "http://127.0.0.1:"+m.port+"/api/v1/workspaces/"+ws+"/media", &form)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Requested-With", "capiflow")
	res, err := m.http.Do(req)
	if err != nil {
		m.t.Fatal(err)
	}
	defer res.Body.Close()
	var made map[string]any
	if err := json.NewDecoder(res.Body).Decode(&made); err != nil || res.StatusCode != http.StatusCreated {
		m.t.Fatalf("the picture: %d %v %v", res.StatusCode, made, err)
	}
	return str(made, "id"), file.Bytes()
}

// A server's backup, put back on an empty machine with the same master key,
// is the same server: the person signs in, the connection opens, and the
// rows, the app and its picture are there.
func TestBackupBringsAServerBack(t *testing.T) {
	ctx := context.Background()
	key := crypto.GenerateKey()
	from := newMachine(t)
	stop := from.start(key)
	ws := from.signUp()
	conn := str(from.call("POST", "/workspaces/"+ws+"/credentials", map[string]any{"type": "smtp", "name": "lab",
		"data": map[string]any{"host": "mail.example.com", "username": "ana", "password": "made-up", "from": "ana@example.com"}}), "id")
	from.call("POST", "/workspaces/"+ws+"/tables", map[string]any{"name": "orders", "columns": []any{map[string]any{"name": "item", "type": "text"}}})
	from.call("POST", "/workspaces/"+ws+"/tables/orders/rows", map[string]any{"item": "coffee"})
	site := str(from.call("POST", "/workspaces/"+ws+"/apps", map[string]any{"name": "Shop", "access": "public"}), "id")
	photo, picture := from.upload(ws)
	file := from.backup()

	// While the server runs, and with a damaged file, nothing is touched.
	from.env(key)
	if err := capiflow(ctx, "local", "restore", file, "--yes"); err == nil || !strings.Contains(err.Error(), "is running") {
		t.Errorf("restoring under a running server: %v", err)
	}
	stop()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	cut := filepath.Join(t.TempDir(), filepath.Base(file))
	if err := os.WriteFile(cut, raw[:len(raw)-20], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := capiflow(ctx, "local", "restore", cut, "--yes"); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("restoring a truncated file: %v", err)
	}
	if aside, _ := filepath.Glob(filepath.Join(from.data, "before-restore-*")); len(aside) > 0 {
		t.Errorf("a damaged backup moved the data aside: %v", aside)
	}

	to := newMachine(t)
	to.env(key)
	if out := runCLI(t, "local", "restore", file, "--yes"); !strings.Contains(out, "  - the database\n  - the tables of 1 workspace(s), pictures, certificates and installed modules\n") {
		t.Errorf("the restore says:\n%s", out)
	}
	other := crypto.GenerateKey()
	to.env(other)
	if err := capiflow(ctx, "local", "run"); err == nil || !strings.Contains(err.Error(), "does not match the key") {
		t.Errorf("starting with another master key: %v", err)
	}

	stop = to.start(key)
	if name := str(to.call("GET", "/apps/"+site, nil), "name"); name != "Shop" {
		t.Errorf("the public app is called %q", name)
	}
	res, err := http.Get("http://127.0.0.1:" + to.port + "/api/v1/media/" + photo)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK || !bytes.Equal(b, picture) {
		t.Errorf("the picture: %d, %d bytes of %d", res.StatusCode, len(b), len(picture))
	}
	res.Body.Close()
	to.signIn()
	rows, _ := json.Marshal(to.call("GET", "/workspaces/"+ws+"/tables/orders/rows", nil))
	if !strings.Contains(string(rows), "coffee") {
		t.Errorf("rows: %s", rows)
	}
	stop()
	to.env(key)
	a, err := app.New(ctx, config.Load(config.New()))
	if err != nil {
		t.Fatal(err)
	}
	data, err := a.Engine.CredentialData(ctx, ws, conn)
	a.UserData.Close()
	a.Store.Close()
	if err != nil || data["password"] != "made-up" {
		t.Errorf("the connection: %v %v", data["host"], err)
	}

	// What a second restore replaces is kept.
	to.env(key)
	if out := runCLI(t, "local", "restore", file, "--yes"); !strings.Contains(out, "before-restore-") {
		t.Errorf("the second restore does not say where the old files are:\n%s", out)
	}
	for _, old := range []string{"capiflow.db", filepath.Join("media", "*")} {
		if kept, _ := filepath.Glob(filepath.Join(to.data, "before-restore-*", old)); len(kept) == 0 {
			t.Errorf("the replaced %s was not kept", old)
		}
	}
}
