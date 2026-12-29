package ctl

import (
	"strings"
	"testing"
)

func TestProviders(t *testing.T) {
	const kinds = `[{"kind":"anthropic","name":"Claude (Anthropic)","key":"required","baseUrl":"none","modelHint":"claude-sonnet-5-5"},{"kind":"ollama","name":"Ollama","key":"none","baseUrl":"required"},{"kind":"openai_compat","name":"Compatible","key":"optional","baseUrl":"required","signIn":"run login"}]`
	const post, patch = "POST ws/providers", "PATCH ws/providers/a1"
	answers := map[string]string{"GET ws/providers": twoProviders, "GET /provider-kinds": kinds, "GET ws/providers/a1/models": `{"models":["small","large"],"default":"large","tested":"all"}`, "GET ws/providers/a9/models": `{"models":["small"],"tested":"address"}`,
		post: `{"id":"a9","name":"New","kind":"anthropic"}`, patch: "{}", "DELETE ws/providers/a1": "204 "}
	srv := play(t, answers)
	if out, _, err := run(t, "provider"); err != nil || flat(out) != "NAME KIND MODEL ADDRESS FROM ENV Claude anthropic claude-sonnet-5-5 - no Local ollama - http://192.0.2.10:11434 no Given openai - - yes" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "provider", "kinds"); err != nil || flat(out) != "KIND NAME API KEY ADDRESS A MODEL SIGN IN, ON THE SERVER anthropic Claude (Anthropic) required none claude-sonnet-5-5 - ollama Ollama none required - - openai_compat Compatible optional required - run login" {
		t.Errorf("kinds: %v\n%s", err, out)
	}
	if out, _, err := run(t, "provider", "models", "claude"); err != nil || flat(out) != "MODEL small * large" {
		t.Errorf("models: %v\n%s", err, out)
	}

	// A key that its kind needs is asked for, never shown.
	atTerminal(t, " sk-secret-1 ")
	body := func(kind, url, model, key string) map[string]any {
		m := map[string]any{"name": "New", "kind": kind, "baseUrl": url, "defaultModel": model}
		if key != "" {
			m["apiKey"] = key
		}
		return m
	}
	const answered = "Created provider \"New\" (anthropic).\nIt answered, but it shows its models to anybody: the first message is what tries the key.\n"
	checkChanges(t, srv, "provider", []change{{"create New --kind Anthropic --model large", post, body("anthropic", "", "large", "sk-secret-1"), answered}})
	noTerminal(t)
	checkChanges(t, srv, "provider", []change{{"create New --kind ollama --base-url http://192.0.2.10:11434", post, body("ollama", "http://192.0.2.10:11434", "", ""), answered}})
	typeIn(t, "sk-secret-1\n")
	out, errOut, err := run(t, "provider", "create", "New", "--kind", "openai_compat", "--base-url", "https://ai.example.com/v1", "--key-stdin")
	if err != nil || strings.Contains(out+errOut, "secret") || srv.sent(t, post)["apiKey"] != "sk-secret-1" {
		t.Errorf("a key piped in: %v\n%s%s", err, out, errOut)
	}
	const updated = "Updated provider \"Claude\".\nIt answered with 2 models.\n"
	checkChanges(t, srv, "provider", []change{
		{"edit claude --model small", patch, map[string]any{"name": "", "baseUrl": "", "defaultModel": "small"}, updated},
		{"edit claude --name Main --base-url https://ai.example.com", patch, map[string]any{"name": "Main", "baseUrl": "https://ai.example.com", "defaultModel": "claude-sonnet-5-5"}, updated},
	})
	atTerminal(t, "sk-secret-2", "Claude", "no")
	checkChanges(t, srv, "provider", []change{{"edit claude --ask-key", patch, map[string]any{"name": "", "baseUrl": "", "defaultModel": "claude-sonnet-5-5", "apiKey": "sk-secret-2"}, updated}})
	if out, _, err := run(t, "provider", "delete", "Claude"); err != nil || out != "Deleted provider \"Claude\".\n" {
		t.Errorf("delete: %v %q", err, out)
	}
	srv.took()
	checkRefusals(t, "provider", map[string]string{"delete Claude": "nothing was deleted", "delete Given": `"Given" comes from the server's environment: take it away there`, "edit Given --model x": `"Given" comes from the server's environment: change it there`,
		"edit Claude": "nothing to change: use --name, --base-url, --model, --ask-key or --key-stdin", "edit Nope --model x": `no AI provider named "Nope"`, "delete Nope": `no AI provider named "Nope"`, "models Nope": `no AI provider named "Nope"`,
		"create New": `required flag(s) "kind" not set`, "create New --kind nope": `no kind of provider named "nope" (capiflow provider kinds lists them)`, "create New --kind ollama --ask-key --key-stdin": "none of the others can be"})
	noTerminal(t)
	checkRefusals(t, "provider", map[string]string{"create New --kind anthropic": "there is no terminal to ask on for the API key: --key-stdin < FILE reads it from a file", "edit Claude --ask-key": "there is no terminal to ask on"})
	for _, got := range srv.took() {
		if !strings.HasPrefix(got, "GET ") {
			t.Errorf("it did %s anyway", got)
		}
	}
	checkBroken(t, answers, "provider", map[string]string{"": "GET ws/providers", "kinds": "GET /provider-kinds", "models Claude": "GET ws/providers/a1/models", "create New --kind ollama": post, "create New --kind Ollama": "GET /provider-kinds", "edit Claude --model x": patch, "delete Claude --yes": "DELETE ws/providers/a1"})

	// Saved, though its models could not be asked for.
	answers["GET ws/providers/a9/models"] = refusing(502, "the key was refused")
	play(t, answers)
	if out, errOut, err := run(t, "provider", "create", "New", "--kind", "ollama"); err != nil || out != "Created provider \"New\" (anthropic).\n" || !strings.HasSuffix(errOut, "note: it is saved, but asking for its models failed: the key was refused\n") {
		t.Errorf("one that does not answer: %v %q %q", err, out, errOut)
	}
}

func TestModules(t *testing.T) {
	answers := map[string]string{"GET /modules": `[{"module":"acme.shop","version":"1.2.0","name":"Shop","hosts":["api.example.com"],"ownServer":true,"nodes":["a","b"],"included":true,"installed":true,"update":"1.3.0"},{"module":"acme.mail","version":"1.0.0","name":"Mail","included":true},{"module":"mine","version":"0.1.0","name":"Mine","nodes":["x"]}]`}
	play(t, answers)
	if out, _, err := run(t, "module"); err != nil || flat(out) != "MODULE VERSION NAME STEPS REACHES STATE acme.shop 1.2.0 Shop 2 api.example.com, your own server official, 1.3.0 available acme.mail 1.0.0 Mail 0 - official, not installed mine 0.1.0 Mine 1 - installed" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "modules", "--installed"); err != nil || strings.Contains(out, "acme.mail") || !strings.Contains(out, "acme.shop") || !strings.Contains(out, "mine") {
		t.Errorf("--installed: %v\n%s", err, out)
	}
	checkBroken(t, answers, "module", map[string]string{"": "GET /modules"})
	for want, m := range map[string]module{"error: no module.yaml": {Error: "no module.yaml", Included: true}, "community": {Community: true}, "official, needs capiflow v0.2.0": {Included: true, Needs: "v0.2.0"}, "official": {Included: true, Installed: true}} {
		if got := m.state(); got != want {
			t.Errorf("state %q, want %q", got, want)
		}
	}
}
