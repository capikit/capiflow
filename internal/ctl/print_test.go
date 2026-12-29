package ctl

import (
	"strings"
	"testing"
	"time"
)

func TestSizeText(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 12: "12 B", 2048: "2 KB", 1536: "1.5 KB", 128 << 20: "128 MB", 5 << 30: "5 GB", 3 << 40: "3 TB", 4 << 50: "4096 TB"} {
		if got := sizeText(n); got != want {
			t.Errorf("sizeText(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestTimeText(t *testing.T) {
	now := time.Now()
	old := now.Add(-72 * time.Hour)
	for want, at := range map[string]time.Time{"-": {}, "just now": now, "5m ago": now.Add(-5*time.Minute - time.Second), "47h ago": now.Add(-47*time.Hour - time.Second), old.Local().Format("2006-01-02"): old} {
		if got := ago(at); got != want {
			t.Errorf("ago = %q, want %q", got, want)
		}
	}
	if agoPtr(nil) != "-" || agoPtr(&now) != "just now" {
		t.Error("a time that may not be there")
	}
	for d, want := range map[time.Duration]string{340 * time.Millisecond: "340ms", 2130 * time.Millisecond: "2.1s", 200 * time.Second: "3m20s"} {
		if got := lasted(d); got != want {
			t.Errorf("lasted(%v) = %q, want %q", d, got, want)
		}
	}
}

// Every list takes the same -o, and refuses another.
func TestRender(t *testing.T) {
	list := []map[string]any{{"name": "a", "count": 1}}
	for format, want := range map[string]string{"json": "[\n  {\n    \"count\": 1,\n    \"name\": \"a\"\n  }\n]\n", "yaml": "- count: 1\n  name: a\n", "table": "NAME\na\n", "": "NAME\na\n"} {
		var err error
		out, _ := captured(t, func() { err = render(format, list, func(t *table) { t.head("NAME"); t.row("a") }) })
		if err != nil || out != want {
			t.Errorf("-o %s: %q %v", format, out, err)
		}
	}
	if err := render("xml", list, nil); err == nil || !strings.Contains(err.Error(), `unknown output "xml": use table, json or yaml`) {
		t.Errorf("-o xml: %v", err)
	}
	if err := render("yaml", func() {}, nil); err == nil {
		t.Error("something that cannot be written")
	}
}
