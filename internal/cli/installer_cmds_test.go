package cli

import (
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/service"
)

// Every command the service installer runs on the binary exists, as the
// command it means.
func TestInstallerCommandsExist(t *testing.T) {
	root := newRoot()
	for _, args := range [][]string{service.CmdConfigInit, service.CmdConfigValidate, service.CmdConfigShow, service.CmdKeygen} {
		cmd, rest, err := root.Find(args)
		if err != nil || len(rest) != 0 || cmd.CommandPath() != "capiflow "+strings.Join(args, " ") {
			t.Errorf("%v: found %q (rest %v) %v", args, cmd.CommandPath(), rest, err)
		}
	}
}
