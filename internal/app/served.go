package app

import (
	"net"
	"strconv"

	"github.com/capikit/capiflow/internal/config"
)

// servedPorts are the ports of this server open to anyone who can reach it:
// capiflow's own and the public listeners. Workflows may call them at the
// server's own address, and nothing else there.
func servedPorts(cfg *config.Config) []uint16 {
	var out []uint16
	add := func(host, port string) {
		if onlyHere(host) {
			return
		}
		if n, err := strconv.ParseUint(port, 10, 16); err == nil && n > 0 {
			out = append(out, uint16(n))
		}
	}
	add(cfg.Address, cfg.Port)
	for _, addr := range []string{cfg.HTTPAddr, cfg.HTTPSAddr} {
		if host, port, err := net.SplitHostPort(addr); err == nil {
			add(host, port)
		}
	}
	return out
}
