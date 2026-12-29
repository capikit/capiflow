package app

import (
	"slices"
	"testing"

	"github.com/capikit/capiflow/internal/config"
)

func TestServedPorts(t *testing.T) {
	got := servedPorts(&config.Config{Address: "0.0.0.0", Port: "7272", HTTPAddr: ":80", HTTPSAddr: ":443"})
	want := []uint16{7272, 80, 443}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if got := servedPorts(&config.Config{Address: "127.0.0.1", Port: "7272", HTTPAddr: "[::1]:80"}); len(got) != 0 {
		t.Errorf("ports of loopback are not served to anyone: %v", got)
	}
}
