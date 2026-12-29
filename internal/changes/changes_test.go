package changes

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBetween(t *testing.T) {
	before := map[string]any{
		"with":    map[string]any{"wait": map[string]any{"for": "/", "times": json.Number("80")}},
		"retry":   json.Number("0.5"),
		"next":    "end",
		"outputs": []any{},
		"paused":  false,
		"every":   0,
		"labels":  map[string]any{},
		"blank":   nil,
	}
	after := map[string]any{
		"with":  map[string]any{"wait": map[string]any{"for": "/up", "times": 80.0}, "url": map[string]any{"path": "/"}},
		"retry": 0.5,
		"next":  map[string]any{"step": "Save"},
		"notes": "",
	}
	want := `~ next: "end" -> {"step":"Save"}
+ with.url: {"path":"/"}
~ with.wait.for: "/" -> "/up"
`
	if got := Text(Between(before, after)); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// A value that cannot be compared as JSON counts as changed.
	f := func() {}
	if d := Between(map[string]any{"f": f}, map[string]any{"f": f}); len(d) != 1 {
		t.Fatalf("func: %v", d)
	}
	if empty(func() {}) || !empty("") || empty("x") || !empty(0) || empty(json.Number("1")) || !empty([]any{}) || !empty(map[string]any{}) || empty(true) {
		t.Fatal("empty")
	}
}

func TestText(t *testing.T) {
	if Text(nil) != "" {
		t.Fatal("no changes")
	}
	if s := Text([]Change{{Field: "x", Before: 1}}); s != "- x: 1\n" {
		t.Fatalf("removed: %q", s)
	}
	// Of a long text, what changed is what is seen.
	code := strings.Repeat("const a = 1;\n", 20)
	s := Text([]Change{{Field: "code", Before: code + "return 1 < 2", After: code + "return 3 < 4"}})
	if !strings.Contains(s, "return 1 < 2") || !strings.Contains(s, "return 3 < 4") || len(s) > 200 {
		t.Errorf("got %s", s)
	}
	s = Text([]Change{{Field: "text", After: strings.Repeat("é", 100)}})
	if strings.Contains(s, "\uFFFD") || !strings.HasSuffix(s, "...\n") {
		t.Errorf("got %s", s)
	}
}
