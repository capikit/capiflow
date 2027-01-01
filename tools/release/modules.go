package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"aead.dev/minisign"

	"github.com/capikit/release"
	"github.com/capikit/release/signing"

	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/update"
)

// tag is the release that has the modules and their list.
const tag = "modules"

// Where tools/modules leaves its work, in the clean copy.
const (
	folder   = "dist/modules"
	listFile = "catalog.json"
)

type (
	// runner runs a command in the clean copy, as signing.Work does.
	runner func(ctx context.Context, args ...string) (string, error)
	// published gives the signed list that servers have now.
	published func(ctx context.Context) ([]byte, error)
)

func from(w *signing.Work) published {
	return func(ctx context.Context) ([]byte, error) { return w.Published(ctx, tag, modules.CatalogFile) }
}

// errOther is a list that is there and that the key of the program did not sign.
var errOther = errors.New("the published list of modules is not signed with the key of this source")

// current is the list that servers have now, empty when there is none yet.
func current(ctx context.Context, get published) (modules.Catalog, error) {
	signed, err := get(ctx)
	if errors.Is(err, release.ErrMissing) {
		return modules.Catalog{}, nil
	}
	if err != nil {
		return modules.Catalog{}, err
	}
	key, err := update.Program.PublicKey("")
	if err != nil {
		return modules.Catalog{}, err
	}
	c, err := modules.OpenCatalog(key, signed)
	if err != nil {
		return modules.Catalog{}, fmt.Errorf("%w: %w", errOther, err)
	}
	return c, nil
}

// modulesAreOut refuses a version whose modules are not published: a new server
// would have none, or older ones.
func modulesAreOut(ctx context.Context, dir string, get published) error {
	b, err := os.ReadFile(filepath.Join(dir, "modules", "versions.json"))
	if err != nil {
		return err
	}
	var l modules.Ledger
	if err := json.Unmarshal(b, &l); err != nil {
		return err
	}
	now, err := current(ctx, get)
	if err == nil && now.Serial < l.Serial {
		err = fmt.Errorf("the modules of this version are not published yet: they are list %d, and servers have list %d", l.Serial, now.Serial)
	}
	if err != nil {
		return fmt.Errorf("%w\nIf they only have to be signed, run this first: make sign-modules", err)
	}
	return nil
}

// listModules packs the modules of the copy in dir and makes the next list. There
// is none when servers have it already. Only the packages that are not published
// go to out.
func listModules(ctx context.Context, dir, out string, run runner, get published) ([]byte, string, error) {
	// It refuses a module that changed and has no new version.
	if _, err := run(ctx, "go", "run", "./tools/modules", "pack", folder); err != nil {
		return nil, "", err
	}
	list, err := os.ReadFile(filepath.Join(dir, folder, listFile))
	if err != nil {
		return nil, "", err
	}
	next, err := readList(list)
	if err != nil {
		return nil, "", err
	}
	now, err := current(ctx, get)
	if err != nil && !errors.Is(err, errOther) {
		return nil, "", err
	}
	var said strings.Builder
	if err != nil { // the key is another since then
		fmt.Fprintf(&said, "The published list is not signed with the key of this source: list %d takes its place.\n", next.Serial)
	} else if next.Serial <= now.Serial {
		return nil, fmt.Sprintf("List %d of the modules is published already.", now.Serial), nil
	} else {
		fmt.Fprintf(&said, "List %d of the modules, after list %d:\n", next.Serial, now.Serial)
	}
	if err := keeps(now, next); err != nil {
		return nil, "", err
	}
	for _, m := range next.Modules {
		newest := m.Versions[0]
		if has(now, m.Module, newest) {
			continue
		}
		name := modules.PackageName(m.Module, newest.Version)
		if err := os.Rename(filepath.Join(dir, folder, name), filepath.Join(out, name)); err != nil {
			return nil, "", err
		}
		fmt.Fprintf(&said, "  %s %s\n", m.Module, newest.Version)
	}
	return list, said.String(), nil
}

// keeps refuses a list where a version that servers have is another one now.
// Leaving a whole module out is allowed: it is no longer an official one.
func keeps(now, next modules.Catalog) error {
	for _, m := range now.Modules {
		if !slices.ContainsFunc(next.Modules, func(n modules.CatalogModule) bool { return n.Module == m.Module }) {
			continue
		}
		for _, v := range m.Versions {
			if !has(next, m.Module, v) {
				return fmt.Errorf("%s %s was published, and is not the same in modules/versions.json: a published version never changes", m.Module, v.Version)
			}
		}
	}
	return nil
}

func has(c modules.Catalog, module string, version modules.CatalogVersion) bool {
	return slices.ContainsFunc(c.Modules, func(m modules.CatalogModule) bool {
		return m.Module == module && slices.ContainsFunc(m.Versions, func(v modules.CatalogVersion) bool {
			return v.Version == version.Version && v.Digest == version.Digest
		})
	})
}

func readList(list []byte) (modules.Catalog, error) {
	var c modules.Catalog
	if err := json.Unmarshal(list, &c); err != nil {
		return c, fmt.Errorf("the list of modules: %w", err)
	}
	if c.Serial < 1 || len(c.Modules) == 0 || slices.ContainsFunc(c.Modules, func(m modules.CatalogModule) bool { return m.Module == "" || len(m.Versions) == 0 }) {
		return c, errors.New("this is not a list of modules")
	}
	return c, nil
}

// signModules signs the list as servers read it: its signature says which list it
// is, so none that is made for a release, or for another list, passes for it.
func signModules(list []byte, key minisign.PrivateKey) ([]byte, error) {
	c, err := readList(list)
	if err != nil {
		return nil, err
	}
	signed, err := c.Sign(key)
	if err != nil {
		return nil, err
	}
	public, _ := key.Public().(minisign.PublicKey)
	if _, err := modules.OpenCatalog(public, signed); err != nil {
		return nil, err
	}
	return signed, nil
}
