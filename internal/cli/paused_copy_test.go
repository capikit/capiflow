package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/crypto"
)

// signUp makes the first administrator of a server, signs in and returns the
// workspace.
func (m *machine) signUp() (ws string) {
	m.t.Helper()
	const email, password = "ana@example.com", "a long enough password"
	m.call("POST", "/setup", map[string]any{"name": "Ana", "email": email, "password": password})
	m.signIn()
	return str(m.call("GET", "/workspaces", nil)["items"].([]any)[0].(map[string]any), "id")
}

func (m *machine) signIn() {
	m.t.Helper()
	m.call("POST", "/auth/login", map[string]any{"email": "ana@example.com", "password": "a long enough password"})
}

// backup makes one and returns its file.
func (m *machine) backup() string {
	m.t.Helper()
	m.call("POST", "/backups", nil)
	for range 100 {
		b := m.call("GET", "/backups", nil)
		if e := str(b, "lastError"); e != "" {
			m.t.Fatal(e)
		}
		if items, _ := b["backups"].([]any); len(items) > 0 {
			return filepath.Join(m.data, "backups", str(items[0].(map[string]any), "name"))
		}
		time.Sleep(100 * time.Millisecond)
	}
	m.t.Fatal("no backup was made")
	return ""
}

// workflow makes one that starts by hand and does a single thing.
func (m *machine) workflow(ws, name, does string, with map[string]any) (id string) {
	m.t.Helper()
	id = str(m.call("POST", "/workspaces/"+ws+"/workflows", map[string]any{"name": name}), "id")
	m.call("POST", "/workspaces/"+ws+"/workflows/"+id+"/patch", map[string]any{"operations": []any{
		map[string]any{"op": "add_node", "type": "trigger.manual", "name": "Start"},
		map[string]any{"op": "add_node", "type": does, "name": name, "params": with},
		map[string]any{"op": "connect", "source": "Start", "target": name}}})
	return id
}

func (m *machine) run(ws, workflow string) (id string) {
	m.t.Helper()
	return str(m.call("POST", "/workspaces/"+ws+"/workflows/"+workflow+"/run", map[string]any{}), "executionId")
}

// becomes waits until a run is how it should be.
func (m *machine) becomes(ws, run, status string) {
	m.t.Helper()
	var is string
	for range 100 {
		if is = str(m.call("GET", "/workspaces/"+ws+"/executions/"+run, nil), "status"); is == status {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.t.Fatalf("the run is %s, not %s", is, status)
}

// A copy of a server opened with --paused can be looked at: a run that waited
// its turn stays as it was, and the copy says that it is paused. Opened without
// it, the run does its work.
func TestPausedCopy(t *testing.T) {
	key := crypto.GenerateKey()
	from := newMachine(t)
	t.Setenv("CAPIFLOW_EXEC_DRAIN_TIMEOUT", "0s") // it stops without waiting for the run
	stop := from.start(key, "--workers", "1")
	ws := from.signUp()
	if me := from.call("GET", "/auth/me", nil); me["paused"] != nil {
		t.Errorf("a server that works says it is paused: %v", me["paused"])
	}
	from.call("POST", "/workspaces/"+ws+"/tables", map[string]any{"name": "orders", "columns": []any{map[string]any{"name": "item", "type": "text"}}})
	busy := from.run(ws, from.workflow(ws, "Hold the only worker", "core.wait", map[string]any{"amount": 50}))
	from.becomes(ws, busy, "running")
	order := from.run(ws, from.workflow(ws, "Note an order", "table.insert", map[string]any{"table": "orders", "values": map[string]any{"item": "coffee"}}))
	from.becomes(ws, order, "queued")
	file := from.backup()
	stop()

	to := newMachine(t)
	to.env(key)
	if err := capiflow(t.Context(), "local", "restore", file, "--yes"); err != nil {
		t.Fatal(err)
	}
	orders := func() string {
		b, _ := json.Marshal(to.call("GET", "/workspaces/"+ws+"/tables/orders/rows", nil))
		return string(b)
	}
	stop = to.start(key, "--paused")
	to.signIn()
	if me := to.call("GET", "/auth/me", nil); me["paused"] != true {
		t.Errorf("a paused server says %v", me["paused"])
	}
	time.Sleep(500 * time.Millisecond)
	to.becomes(ws, order, "queued")
	if has := orders(); strings.Contains(has, "coffee") {
		t.Errorf("a paused server ran a workflow: %s", has)
	}
	stop()
	stop = to.start(key)
	to.signIn()
	to.becomes(ws, order, "success")
	if has := orders(); !strings.Contains(has, "coffee") {
		t.Errorf("the run that waited did nothing: %s", has)
	}
	stop()
}
