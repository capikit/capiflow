package main

import (
	"crypto/rand"
	"testing"

	"aead.dev/minisign"

	"github.com/capikit/capiflow/internal/modules"
)

// The key and the releases have their tests in capikit/release: here is only the list.
func TestSign(t *testing.T) {
	public, private, err := minisign.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	name, signed, said, err := sign([]byte(`{"serial":4,"modules":[{"module":"bird"}]}`), private)
	if err != nil || name != modules.CatalogFile || said != "list 4, 1 modules" {
		t.Fatalf("%q, %q: %v", name, said, err)
	}
	if l, err := modules.OpenCatalog(public, signed); err != nil || l.Serial != 4 || len(l.Modules) != 1 || l.Modules[0].Module != "bird" {
		t.Errorf("%+v %v", l, err)
	}
	for _, bad := range []string{"{", "{}", `{"serial":4}`, `{"serial":0,"modules":[{"module":"bird"}]}`} {
		if _, signed, _, err := sign([]byte(bad), private); err == nil || signed != nil {
			t.Errorf("signed %s", bad)
		}
	}
}
