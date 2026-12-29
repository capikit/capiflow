package ctl

import (
	"fmt"
	"strings"
)

// kindOfThing is how the errors of named call what it looks for, and the
// command that lists them.
type kindOfThing struct{ one, many, lists string }

// named finds one of a list by its id, or by its name in any capitals. of
// gives the id of an item and the names it answers to.
func named[T any](list []T, ref string, kind kindOfThing, of func(T) (id string, names []string)) (T, error) {
	var none T
	var hits []T
	var ids []string
	for _, x := range list {
		id, names := of(x)
		if id == ref {
			return x, nil
		}
		for _, name := range names {
			if strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(ref)) {
				hits, ids = append(hits, x), append(ids, id)
				break
			}
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return none, fmt.Errorf("no %s named %q (%s lists them)", kind.one, ref, kind.lists)
	}
	return none, fmt.Errorf("%d %s are named %q; use the id: %s", len(hits), kind.many, ref, strings.Join(ids, ", "))
}
