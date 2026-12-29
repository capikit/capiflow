package nodes_test

import (
	"os"
	"regexp"
	"testing"
)

// brandsFile is the interface's table of logos, one "slug: siName" per line.
const brandsFile = "../ui/web/src/lib/brands.ts"

var brandLine = regexp.MustCompile(`(?m)^\s*([a-z0-9_]+): si[A-Z][A-Za-z0-9]*,?\s*$`)

// interfaceBrands reads the slugs the interface can draw.
func interfaceBrands(t *testing.T, file string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range brandLine.FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = true
	}
	if len(out) == 0 {
		t.Fatalf("%s: no logos found", file)
	}
	return out
}

// TestBuiltinBrandsDrawn fails when a built-in step names a logo the
// interface does not carry: it would silently show its plain icon.
func TestBuiltinBrandsDrawn(t *testing.T) {
	have := interfaceBrands(t, brandsFile)
	for _, d := range builtinDescriptors() {
		slugs := []string{d.Brand}
		if d.BrandBy != nil {
			for _, v := range d.BrandBy.Values {
				slugs = append(slugs, v)
			}
		}
		for _, s := range slugs {
			if s != "" && !have[s] {
				t.Errorf("%s: brand %q has no logo in %s", d.Type, s, brandsFile)
			}
		}
	}
}
