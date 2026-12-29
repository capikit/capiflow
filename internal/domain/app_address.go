package domain

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// hostRE is a name of the internet: labels of letters, digits and dashes,
// with a dot between them.
var hostRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// AppHost is the address of its own that somebody typed for an app, as it is
// kept: shop.example.com, out of https://Shop.example.com/ too. Empty: none.
func AppHost(typed string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(typed))
	if h == "" {
		return "", nil
	}
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	h, path, _ := strings.Cut(h, "/")
	h = strings.TrimSuffix(h, ".")
	switch {
	case path != "":
		return "", Invalid("domain", fmt.Sprintf("only the name, without a path: %s", h))
	case strings.Contains(h, "*"):
		return "", Invalid("domain", "one name, like shop.example.com: an app does not answer at every name under a domain")
	case strings.Contains(h, ":"):
		return "", Invalid("domain", "only the name, without a port: shop.example.com")
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return "", Invalid("domain", "a name, like shop.example.com, and not the number of a machine")
	}
	if len(h) > 253 || !hostRE.MatchString(h) {
		return "", Invalid("domain", "a name of the internet, like shop.example.com")
	}
	return h, nil
}

// ErrDomainTaken refuses an address that another app has. The app may be of a
// workspace the person does not see: which one is not said.
func ErrDomainTaken(host string) error {
	return Invalid("domain", fmt.Sprintf("%s is already the address of another app of this server", host))
}

// OnlyHere reports whether a name leads every browser to its own machine
// (shop.localhost): nobody else gets there, and no authority signs it.
func OnlyHere(host string) bool { return host == "localhost" || strings.HasSuffix(host, ".localhost") }
