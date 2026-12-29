package ctl

import (
	"bytes"
	"strings"
	"testing"
)

func TestAPIPage(t *testing.T) {
	all := []apiRoute{
		{"System", "GET", "/health", "public", "whether the server is up: {status}"},
		{"Volumes", "GET", "/volumes", "view", "the volumes; newest first"},
		{"Volumes", "POST", "/volumes", "odd", strings.Repeat("word ", 40)},
	}
	if got := findRoutes(all, "vol"); len(got) != 2 {
		t.Errorf("a section by its beginning: %v", got)
	}
	if got := findRoutes(all, "get /VOLUMES"); len(got) != 1 {
		t.Errorf("one route: %v", got)
	}
	if got := findRoutes(all, "newest"); len(got) != 1 {
		t.Errorf("a word: %v", got)
	}
	var b bytes.Buffer
	p := apiPage{w: &b, width: 40, bold: true}
	p.routes(all)
	p.sections("https://capiflow.example.com/api/v1", all)
	for _, want := range []string{"\x1b[1mSYSTEM\x1b[0m", "Who: anyone, without signing in", "Who: odd", "Volumes                     2"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
	if cutTo("a long sentence", 7) != "a long…" || cutTo("ab", 7) != "ab" {
		t.Error("cutTo")
	}
}
