// Package update says whose releases these are. What finds, checks and installs
// them is in github.com/capikit/release, which every tool of the family uses:
// release for the releases, and autoupdate for a server that updates itself.
package update

import (
	_ "embed"
	"os"

	"github.com/capikit/release"
	"github.com/capikit/release/autoupdate"

	"github.com/capikit/capiflow/internal/config"
)

// The key that signs the releases. Its owner keeps the private half outside
// GitHub (scripts/release-sign).
//
//go:embed release.pub
var key string

// Program is capiflow: its releases need a signature of the key in this binary.
var Program = release.Program{Name: "capiflow", Repository: "capikit/capiflow", Key: key}

// Client looks for releases where the settings say.
func Client(cfg *config.Config) *release.Client {
	return &release.Client{Program: Program, Repository: cfg.UpdateRepository, Key: cfg.UpdatePublicKey,
		API: cfg.UpdateAPIURL, Download: cfg.UpdateDownloadURL}
}

// ThisMachine says where a capiflow server would be on this machine.
func ThisMachine() autoupdate.Machine {
	return autoupdate.ThisMachine(Program.Name, os.Getenv("CAPIFLOW_DATA_DIR"))
}
