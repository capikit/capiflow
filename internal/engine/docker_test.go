package engine_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/netguard"
)

// A step reaches the Docker of its connection. One in the network of the
// server itself is refused, unless the settings open it.
func TestTheDockerOfAConnection(t *testing.T) {
	eng, st, vault := boxes(t)
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		io.WriteString(w, `[{"Id":"1","Names":["/web"],"Image":"ana/web:1"}]`)
	}))
	t.Cleanup(srv.Close)
	list := func(host string) domain.Execution {
		t.Helper()
		data, err := vault.EncryptJSON(t.Context(), "ws", map[string]any{"host": host})
		if err != nil {
			t.Fatal(err)
		}
		c := &domain.Credential{WorkspaceID: "ws", Name: domain.NewID(), Type: "dockerHost", Data: data}
		if err := st.CreateCredential(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		return run(t, eng, &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: graph(t, []domain.PatchOp{
			{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
			{Op: "add_node", ID: "d", Type: "docker.container", Name: "Containers", Credential: &c.ID, Params: map[string]any{"operation": "list"}},
			{Op: "connect", Source: "t", Target: "d"},
		})})
	}
	host := strings.Replace(srv.URL, "http://", "tcp://", 1)
	if ex := list(host); ex.Status != domain.StatusSuccess || asked.Load() != 1 {
		t.Fatalf("%s %s, asked %d times", ex.Status, ex.Error, asked.Load())
	}
	if ex := list("ssh://192.0.2.10"); ex.Status != domain.StatusError || !strings.Contains(ex.Error, "docker connection: ") {
		t.Errorf("an address of another kind: %s %s", ex.Status, ex.Error)
	}
	defer netguard.Swap(netguard.Config{})()
	if ex := list(host); ex.Status != domain.StatusError || asked.Load() != 1 {
		t.Errorf("one of the server's own network: %s, asked %d times", ex.Status, asked.Load())
	}
}
