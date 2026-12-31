// Command release-sign makes the key that signs what servers take from
// GitHub, and signs with it: the sums of a release and the list of modules.
// It runs on the machine of the releases' owner: the private key is encrypted
// with a password and never goes to GitHub. The key is one for the whole
// family (capiops, capibox, capiflow): ~/.config/capikit/release.key, or the
// file CAPIKIT_RELEASE_KEY names.
//
//	go run ./scripts/release-sign new     # once: the key pair
//	go run ./scripts/release-sign sign VERSION SHA256SUMS [-- CHECK...]
//	go run ./scripts/release-sign modules catalog.json [-- CHECK...]
//
// CHECK is a command that runs once the key is open and before the file is
// read: it may write it. Nothing is signed unless it succeeds, and a list of
// modules it leaves out is one there is no need to sign.
package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"aead.dev/minisign"

	"github.com/capikit/release/signing"

	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/update"
)

func main() {
	signing.Tool{
		Program:   update.Program,
		PublicKey: "internal/update/release.pub",
		KeyFile:   "capikit/release.key",
		Variable:  "CAPIKIT_RELEASE_KEY",
		Lists:     []signing.List{{Name: "modules", File: "catalog.json", Sign: sign}},
	}.Main()
}

// sign signs a list that scripts/modules packed.
func sign(list []byte, key minisign.PrivateKey) (name string, signed []byte, said string, err error) {
	var l modules.Catalog
	if err := json.Unmarshal(list, &l); err != nil {
		return "", nil, "", err
	}
	if l.Serial < 1 || len(l.Modules) == 0 {
		return "", nil, "", errors.New("it holds no modules")
	}
	if signed, err = l.Sign(key); err != nil {
		return "", nil, "", err
	}
	public, _ := key.Public().(minisign.PublicKey)
	if _, err := modules.OpenCatalog(public, signed); err != nil {
		return "", nil, "", err
	}
	return modules.CatalogFile, signed, fmt.Sprintf("list %d, %d modules", l.Serial, len(l.Modules)), nil
}
