package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/docker"
)

// What the server says about code in other languages is what is so now, not
// that docker_host has a value.
func TestDockerAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Version":"28.0.0"}`))
	}))
	there, err := docker.New(strings.Replace(srv.URL, "http://", "tcp://", 1))
	if err != nil {
		t.Fatal(err)
	}
	if a := (&App{docker: there}); !a.dockerAnswers(t.Context()) {
		t.Error("one that answers")
	}
	srv.Close()
	if a := (&App{docker: there}); a.dockerAnswers(t.Context()) {
		t.Error("one that is gone")
	}
	missing, _ := docker.New("unix://" + t.TempDir() + "/docker.sock")
	if a := (&App{docker: missing}); a.dockerAnswers(t.Context()) {
		t.Error("a computer without Docker")
	}
	if (&App{}).dockerAnswers(t.Context()) {
		t.Error("none in the settings")
	}
}
