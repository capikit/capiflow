package nodes

import (
	"strings"
	"testing"
)

func TestUnknownType(t *testing.T) {
	for _, typ := range []string{"media.speech", "media.image", "media.align", "media.video", "media.animate"} {
		if !Retired(typ) || UnknownType(typ).Error() != "step type "+typ+" is no longer part of capiflow; replace or remove this step" {
			t.Fatalf("%s: %v", typ, UnknownType(typ))
		}
	}
	// What a capibox does now says so.
	for typ, now := range map[string]string{
		"infra.action": "use capibox.action in its place", "infra.apply": "use files.apply in its place",
		"image.build": "use capibox.build in its place", "job.run": "use capibox.job in its place",
		"infra.container": "Write it in a file of the capibox", "run.database": "with the step files.apply",
	} {
		if !Retired(typ) || !strings.Contains(UnknownType(typ).Error(), now) {
			t.Errorf("%s: %v", typ, UnknownType(typ))
		}
	}
	if Retired("http.request") || UnknownType("no.such").Error() != `unknown node type "no.such"` {
		t.Fatal(UnknownType("no.such"))
	}
}
