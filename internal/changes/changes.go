// Package changes says what differs between two forms of a thing: a file and
// what it would replace.
package changes

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Change is one field that differs.
type Change struct {
	Field  string `json:"field"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}

// Between lists what differs between two things, field by field (maps key by
// key: settings.timeout), in order.
func Between(before, after map[string]any) []Change {
	var out []Change
	diff("", before, after, &out)
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}

func diff(prefix string, a, b map[string]any, out *[]Change) {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	for k := range keys {
		av, aok := a[k]
		bv, bok := b[k]
		name := prefix + k
		am, aIsMap := av.(map[string]any)
		bm, bIsMap := bv.(map[string]any)
		if aIsMap && bIsMap {
			diff(name+".", am, bm, out)
			continue
		}
		if aok && bok && same(av, bv) {
			continue
		}
		if !aok && empty(bv) || !bok && empty(av) {
			continue
		}
		c := Change{Field: name}
		if aok {
			c.Before = av
		}
		if bok {
			c.After = bv
		}
		*out = append(*out, c)
	}
}

// same compares two values after a round trip through JSON, so 3 and
// json.Number("3") are the same.
func same(a, b any) bool {
	return reflect.DeepEqual(canon(a), canon(b))
}

func canon(v any) any {
	bs, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	_ = json.Unmarshal(bs, &out)
	return out
}

// empty reports whether a value is the same as none.
func empty(v any) bool {
	switch t := canon(v).(type) {
	case nil:
		return true
	case string:
		return t == ""
	case bool:
		return !t
	case float64:
		return t == 0
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// Text writes changes as lines: "~ copies: 3 -> 5".
func Text(changes []Change) string {
	var b strings.Builder
	for _, c := range changes {
		switch {
		case c.Before == nil:
			fmt.Fprintf(&b, "+ %s: %s\n", c.Field, short(c.After))
		case c.After == nil:
			fmt.Fprintf(&b, "- %s: %s\n", c.Field, short(c.Before))
		default:
			before, after := pair(c.Before, c.After)
			fmt.Fprintf(&b, "~ %s: %s -> %s\n", c.Field, before, after)
		}
	}
	return b.String()
}

func short(v any) string { return cut([]rune(text(v))) }

// text is a value as JSON, with <, > and & as they are.
func text(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func cut(r []rune) string {
	if len(r) > 80 {
		return string(r[:77]) + "..."
	}
	return string(r)
}

// pair is two values that differ; long ones (code, a text) start a little
// before the first difference, so what changed is what is seen.
func pair(before, after any) (string, string) {
	a, b := []rune(text(before)), []rune(text(after))
	same := 0
	for same < len(a) && same < len(b) && a[same] == b[same] {
		same++
	}
	if from := same - 20; from > 0 && (len(a) > 80 || len(b) > 80) {
		return "..." + cut(a[from:]), "..." + cut(b[from:])
	}
	return cut(a), cut(b)
}
