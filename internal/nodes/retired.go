package nodes

import (
	"fmt"
	"strings"
)

// moved are step types of capivaraflow, which capiflow comes from, that it
// does not have, with the one that does the same here ("" when there is
// none). A workflow brought with them loads, opens, exports and deletes; the
// step itself fails with a clear message when it runs, and the workflow
// cannot be published until the step is replaced or removed.
var moved = map[string]string{
	"media.speech": "", "media.image": "", "media.align": "", "media.video": "", "media.animate": "",
	"container.manage": "capibox.action", "container.image": "capibox.build",
	"job.run": "capibox.job", "image.build": "capibox.build",
	"infra.action": "capibox.action", "infra.apply": ApplyFiles,
}

// Retired reports whether typ is a step type that capiflow does not have any
// more.
func Retired(typ string) bool {
	_, ok := moved[typ]
	return ok || strings.HasPrefix(typ, "infra.") || strings.HasPrefix(typ, "run.")
}

// UnknownType is the error for a step type the registry does not hold: a
// retired type says it is not part of capiflow and what to use, any other
// type (a typo, an uninstalled module) is unknown.
func UnknownType(typ string) error {
	switch now := moved[typ]; {
	case now != "":
		return fmt.Errorf("capiflow has no step type %s: use %s in its place", typ, now)
	case strings.HasPrefix(typ, "infra.") || strings.HasPrefix(typ, "run."):
		return fmt.Errorf("capiflow has no step type %s: what it declared belongs to a capibox. Write it in a file of the capibox (kind: container, domain…), and apply that file there or with the step %s", typ, ApplyFiles)
	case Retired(typ):
		return fmt.Errorf("step type %s is no longer part of capiflow; replace or remove this step", typ)
	}
	return fmt.Errorf("unknown node type %q", typ)
}
