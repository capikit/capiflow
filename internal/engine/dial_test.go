package engine

import (
	"context"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/netguard"
)

// A step reaches nothing on this machine, on a private network or at the
// cloud's metadata address, unless the server's settings open it.
func TestStepDialIsGuarded(t *testing.T) {
	restore := netguard.Swap(netguard.Config{})
	defer restore()
	c := &nodeContext{ctx: context.Background(), eng: &Engine{}, ex: &domain.Execution{WorkspaceID: "w1"}}
	for _, addr := range []string{"127.0.0.1:7272", "localhost:7272", "[::1]:7272", "169.254.169.254:80", "[::ffff:127.0.0.1]:7272", "10.0.0.1:80", "[64:ff9b::a9fe:a9fe]:80"} {
		if conn, err := c.Dial(context.Background(), addr); !netguard.IsBlocked(err) {
			if conn != nil {
				conn.Close()
			}
			t.Errorf("%s: %v", addr, err)
		}
	}
}
