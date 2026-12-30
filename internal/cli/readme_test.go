package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The README says the same thing in three languages, one after the other. What
// has no language is equal in all of them: the examples, the commands, the
// links and the parts. A change in one that forgets the others fails here.
func TestReadmeLanguages(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	top, rest, _ := strings.Cut(string(b), `<a name="english"></a>`)
	english, rest, _ := strings.Cut(rest, `<a name="português"></a>`)
	portuguese, spanish, ok := strings.Cut(rest, `<a name="español"></a>`)
	if !ok {
		t.Fatal("README.md has not the parts english, português and español, in this order")
	}
	for _, to := range []string{"(#english)", "(#português)", "(#español)"} {
		if !strings.Contains(top, to) {
			t.Errorf("the top of README.md does not lead to %s", to)
		}
	}
	fence := regexp.MustCompile("(?ms)^```[^\n]*\n.*?^```[ ]*$")
	for what, find := range map[string]func(string) []string{
		"example": func(s string) []string { return fence.FindAllString(s, -1) },
		"command": func(s string) []string {
			return regexp.MustCompile("`[^`\n]+`").FindAllString(fence.ReplaceAllString(s, ""), -1)
		},
		"link": func(s string) []string { return regexp.MustCompile(`\]\([^)\s]+\)`).FindAllString(s, -1) },
		"part": func(s string) []string { return regexp.MustCompile(`(?m)^#{2,5} `).FindAllString(s, -1) },
	} {
		want := find(english)
		if len(want) == 0 {
			t.Errorf("no %s was read: is the search broken?", what)
		}
		for name, text := range map[string]string{"Portuguese": portuguese, "Spanish": spanish} {
			got := find(text)
			// The order of the words changes from one language to another.
			slices.Sort(got)
			sorted := slices.Sorted(slices.Values(want))
			for _, w := range sorted {
				if i := slices.Index(got, w); i >= 0 {
					got = slices.Delete(got, i, i+1)
				} else {
					t.Errorf("%s has not the %s %q of the English", name, what, w)
				}
			}
			for _, extra := range got {
				t.Errorf("%s has the %s %q, and the English has not", name, what, extra)
			}
		}
	}
}
