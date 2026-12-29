//go:build linux

package cli

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A process that wants more memory than it may have ends; one that stays
// under it does not.
func TestLimitMemory(t *testing.T) {
	if want := os.Getenv("LIMIT_MEMORY_TEST"); want != "" {
		if err := limitMemory(256); err != nil {
			t.Fatal(err)
		}
		n := 100
		if want == "more" {
			n = 400
		}
		var kept [][]byte
		for range n {
			b := make([]byte, 1<<20)
			for i := 0; i < len(b); i += 4096 {
				b[i] = 1
			}
			kept = append(kept, b)
		}
		runtime.KeepAlive(kept)
		return
	}
	for want, ends := range map[string]bool{"less": false, "more": true} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLimitMemory$")
		cmd.Env = append(os.Environ(), "LIMIT_MEMORY_TEST="+want)
		out, err := cmd.CombinedOutput()
		// Go ends such a process where it happens to need the memory: mostly
		// for the program, now and then for its own bookkeeping or collector.
		died := slices.ContainsFunc([]string{"out of memory", "cannot allocate memory", "SIGSEGV"}, func(s string) bool { return strings.Contains(string(out), s) })
		if (err != nil) != ends || ends && !died {
			t.Errorf("%s: %v\n%.600s", want, err, out)
		}
	}
}
