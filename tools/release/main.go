// Command release makes the key of the releases and signs what servers take from
// GitHub: the versions of capiflow and the list of the official modules. People
// call it by the Makefile: make new-key, make sign-release VERSION=v1.2.3 and
// make sign-modules. How it works is in github.com/capikit/release/signing.
//
// The private key never goes to GitHub. It is the one of the whole family:
// ~/.config/capikit/release.key, or the file that CAPIKIT_RELEASE_KEY names. The
// password is asked for, or comes from CAPIKIT_RELEASE_PASSWORD.
package main

import (
	"context"

	"aead.dev/minisign"

	"github.com/capikit/release/signing"

	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/update"
)

func main() { tool().Main() }

func tool() signing.Tool {
	return signing.Tool{
		Program:   update.Program,
		PublicKey: "internal/update/release.pub",
		AlsoIn: []signing.Place{
			{File: "deploy/install.sh", Pattern: `CAPIFLOW_PUBLIC_KEY:-([^}]+)}`},
			{File: "SECURITY.md", Pattern: `minisign -Vm SHA256SUMS -P (\S+)`},
		},
		KeyFile:  "capikit/release.key",
		Variable: "CAPIKIT_RELEASE_KEY",
		Password: "CAPIKIT_RELEASE_PASSWORD",
		Prepare:  [][]string{{"make", "web"}},
		Build:    []string{"make", "release", "VERSION=$VERSION"},
		Before: func(ctx context.Context, w *signing.Work) error {
			return modulesAreOut(ctx, w.Dir, from(w))
		},
		Lists: []signing.List{{
			Name:  "modules",
			Tag:   tag,
			File:  modules.CatalogFile,
			Title: "Official modules",
			Notes: "The official modules and their signed list. Servers download them from here; this is not a version of capiflow.",
			Done:  `Servers see the list within 12 hours, or now with "Reload modules".`,
			Build: func(ctx context.Context, w *signing.Work) ([]byte, string, error) {
				return listModules(ctx, w.Dir, w.Out, w.Run, from(w))
			},
			Sign: func(_ context.Context, _ *signing.Work, list []byte, key minisign.PrivateKey) ([]byte, error) {
				return signModules(list, key)
			},
		}},
	}
}
