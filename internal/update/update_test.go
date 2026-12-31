package update

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/config"
)

// The settings as they come look for the official releases, which need a
// signature: capikit/release has the tests of what is refused.
func TestOfficialReleasesNeedASignature(t *testing.T) {
	if _, err := Program.PublicKey(""); err != nil {
		t.Fatal(err)
	}
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		fmt.Fprint(w, `[{"tag_name":"v9.9.9","assets":[{"name":"SHA256SUMS"}]}]`)
	}))
	defer srv.Close()
	c := Client(&config.Config{UpdateAPIURL: srv.URL, UpdateDownloadURL: srv.URL})
	if r, err := c.Latest(t.Context()); err == nil || !strings.Contains(err.Error(), "no signed release") || asked != "/repos/capikit/capiflow/releases" {
		t.Errorf("%s: %+v %v", asked, r, err)
	}
}

func TestThisMachine(t *testing.T) {
	t.Setenv("CAPIFLOW_DATA_DIR", "/srv/data")
	if m := ThisMachine(); m.Name != "capiflow" || !slices.Contains(m.DataDirs, "/srv/data") {
		t.Errorf("%+v", m)
	}
}
