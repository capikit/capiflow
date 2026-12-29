package domain

import "testing"

func TestAppHost(t *testing.T) {
	for typed, want := range map[string]string{
		"": "", "  ": "", "shop.example.com": "shop.example.com", " https://Shop.Example.com/ ": "shop.example.com",
		"http://shop.example.com.": "shop.example.com", "shop.localhost": "shop.localhost", "a-1.example.com": "a-1.example.com",
	} {
		if got, err := AppHost(typed); err != nil || got != want {
			t.Errorf("%q: %q %v", typed, got, err)
		}
	}
	for _, typed := range []string{"shop", "localhost", "*.example.com", "shop.example.com:8080", "shop.example.com/a", "192.0.2.10", "::1",
		"-a.example.com", "a_b.example.com", "shop..example.com", "loja são.example.com"} {
		if got, err := AppHost(typed); err == nil {
			t.Errorf("%q was taken as %q", typed, got)
		}
	}
	if !OnlyHere("shop.localhost") || !OnlyHere("localhost") || OnlyHere("shop.example.com") || OnlyHere("notlocalhost") {
		t.Error("names of this machine")
	}
}
