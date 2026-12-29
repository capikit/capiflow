package engine

import (
	"fmt"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
)

// A program in a container gets copies of the items: one it gives back as it
// was is still that item, wherever it put it.
func TestWhatAProgramGaveBack(t *testing.T) {
	in := []domain.Item{{"n": 1}, {"n": 2}, {"n": 2}, {"n": 4}}
	c := &nodeContext{in: map[string][]domain.Item{"main": in}, trail: newTrail(map[string]lot{"main": {items: in}})}
	sources := func(v []any) [][]int {
		t.Helper()
		c.sameAs(v, in)
		items, err := nodes.ToItems(v)
		if err != nil {
			t.Fatal(err)
		}
		return c.trail.sources(nodes.Main(items))["main"]
	}
	item := func(n float64) map[string]any { return map[string]any{"json": map[string]any{"n": n}} }
	for name, tc := range map[string]struct {
		gave []any
		want string
	}{
		"in another order":     {[]any{item(4), item(1)}, "[[3] [0]]"},
		"as they came":         {[]any{item(1), item(2), item(2), item(4)}, "[[0] [1] [2] [3]]"},
		"two that are alike":   {[]any{map[string]any{"n": 2.0}}, "[[1 2]]"},
		"new ones, one each":   {[]any{item(10), item(20), item(20), item(40)}, "[[0] [1] [2] [3]]"},
		"new ones, sorted too": {[]any{item(4), item(20), item(20), item(1)}, "[[3] [] [] [0]]"},
		"not items at all":     {[]any{"a", nil}, "[[] []]"},
	} {
		if got := fmt.Sprint(sources(tc.gave)); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}
