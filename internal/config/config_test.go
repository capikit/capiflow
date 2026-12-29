package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACMEConfig(t *testing.T) {
	v := New()
	if c := Load(v); c.ACMEEnabled || c.HTTPAddr != "" || c.HTTPSAddr != "" || c.ACMEDirectory == "" {
		t.Fatalf("defaults: %+v", c)
	}
	t.Setenv("CAPIFLOW_ACME_ENABLED", "true")
	t.Setenv("CAPIFLOW_PUBLIC_HOST", "Flow.Example.com.")
	c := Load(New())
	if !c.ACMEEnabled || c.HTTPAddr != ":80" || c.HTTPSAddr != ":443" || c.PublicHost != "flow.example.com" {
		t.Fatalf("acme on: %+v", c)
	}
	t.Setenv("CAPIFLOW_HTTPS_ADDR", ":8443")
	if c := Load(New()); c.HTTPSAddr != ":8443" || c.HTTPAddr != "" {
		t.Fatalf("an explicit listener keeps the other off: %+v", c)
	}
}

// Running ./capiflow from its own folder must not read the binary as config.
func TestReadFileIgnoresBinaryNamedCapiflow(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(wd) })
	os.Chdir(dir)
	os.WriteFile(filepath.Join(dir, "capiflow"), []byte("\x7fELF\x00\x01binary"), 0o755)
	v := New()
	if err := ReadFile(v, ""); err != nil {
		t.Fatalf("binary was read as config: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "capiflow.yaml"), []byte("port: \"9999\"\n"), 0o644)
	v = New()
	if err := ReadFile(v, ""); err != nil || v.GetString("port") != "9999" {
		t.Fatalf("capiflow.yaml not read: %v %q", err, v.GetString("port"))
	}
}

// deploy/config.example.yaml in the repository is generated; it must match the code.
func TestExampleFileIsCurrent(t *testing.T) {
	want := Example()
	got, err := os.ReadFile("../../deploy/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("deploy/config.example.yaml is out of date: run `go run . local config example > deploy/config.example.yaml`")
	}
	if probs := Validate(want); len(probs) > 0 {
		t.Fatalf("the example does not validate: %v", probs)
	}
}

func TestValidate(t *testing.T) {
	probs := Validate([]byte("prot: 1\nport: \"8000\"\ndb:\n  driver: oracle\nworkers: many\ncode_runtimes: [{id: x}]\n"))
	if len(probs) != 3 || !probs[0].Warning || probs[0].Line != 1 || probs[1].Key != "db.driver" || probs[2].Key != "workers" {
		t.Fatalf("problems: %+v", probs)
	}
}

// What the server refuses to start with is an error here too: a name written
// twice, in a section or outside one, and a section written twice.
func TestValidateRepeatedNames(t *testing.T) {
	for text, want := range map[string]string{
		"port: \"8000\"\nworkers: 4\nport: \"9000\"\n":                         "line 3: port: already on line 1",
		"db:\n  driver: sqlite\n  driver: postgres\n":                          "line 3: db.driver: already on line 2",
		"exec:\n  timeout: 10m\nport: \"8000\"\nexec:\n  retention_days: 90\n": "line 4: exec: already on line 1",
		"code_runtimes:\n  - id: ruby\n    id: perl\n":                         "line 3: code_runtimes.id: already on line 2",
	} {
		probs := Validate([]byte(text))
		if len(probs) != 1 || probs[0].Warning || !strings.HasPrefix(probs[0].String(), want) {
			t.Errorf("%q: %v", text, probs)
		}
		file := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ReadFile(New(), file); err == nil {
			t.Errorf("%q: the server reads it", text)
		}
	}
	// The rest of what its reader refuses.
	if p := Validate([]byte("? [a, b]\n: 1\n")); len(p) != 1 || p[0].Warning {
		t.Errorf("a name that is a list: %v", p)
	}
}

// 0 in a setting where it does not mean "none" is said: the default counts.
func TestValidateZero(t *testing.T) {
	probs := Validate([]byte("workers: 0\nexec:\n  timeout: 0s\n  retention_days: -1\n  drain_timeout: 0s\nbackup:\n  keep: 0\n"))
	if len(probs) != 4 {
		t.Fatalf("problems: %v", probs)
	}
	for _, p := range probs {
		if !p.Warning || !strings.Contains(p.Message, "means the default") {
			t.Errorf("%v", p)
		}
	}
	// It is what Load does.
	v := New()
	for _, k := range Keys {
		if k.NoZero {
			v.Set(k.Name, 0)
		}
	}
	c, d := Load(v), Load(New())
	if c.Workers != d.Workers || c.ExecTimeout != d.ExecTimeout || c.ExecRetentionDays != d.ExecRetentionDays || c.BackupKeep != d.BackupKeep {
		t.Errorf("0 does not give the default: %+v", c)
	}
}

// outbound.allow takes only CIDR ranges, addresses and host names.
func TestValidateOutboundAllow(t *testing.T) {
	if p := Validate([]byte("outbound:\n  allow: [127.0.0.1/32, \"::1\", ollama.lan]\n  allow_private: true\n")); len(p) != 0 {
		t.Fatalf("good entries: %v", p)
	}
	if p := Validate([]byte("outbound:\n  allow: [\"http://ollama:11434\"]\n")); len(p) != 1 || !strings.Contains(p[0].Message, "outbound.allow") {
		t.Fatalf("bad entry: %v", p)
	}
}

// secure_cookies left unset is told apart from one set to false, so the
// server can treat public_host as HTTPS only in the first case.
func TestSecureCookiesSet(t *testing.T) {
	if c := Load(New()); c.SecureCookies || c.SecureCookiesSet {
		t.Fatalf("default: %+v", c)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "capiflow.yaml")
	if err := os.WriteFile(p, []byte("secure_cookies: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := New()
	if err := ReadFile(v, p); err != nil {
		t.Fatal(err)
	}
	if c := Load(v); c.SecureCookies || !c.SecureCookiesSet {
		t.Fatalf("false in the file: %+v", c)
	}
	t.Setenv("CAPIFLOW_SECURE_COOKIES", "true")
	if c := Load(New()); !c.SecureCookies || !c.SecureCookiesSet {
		t.Fatalf("true in the environment: %+v", c)
	}
}

// A file written by capiflow leaves secure_cookies to it, unless it was
// given a value; one that turns it off beside public_host is told.
func TestWrittenFileLeavesSecureCookiesOut(t *testing.T) {
	set := func(data []byte) (probs []Problem, isSet bool) {
		t.Helper()
		p := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		v := New()
		if err := ReadFile(v, p); err != nil {
			t.Fatal(err)
		}
		return Validate(data), Load(v).SecureCookiesSet
	}
	v := New()
	written := Template(func(k Key) any { return v.Get(k.Name) })
	if probs, isSet := set(written); len(probs) != 0 || isSet || !strings.Contains(string(written), "\n# secure_cookies: false\n") {
		t.Errorf("a new file sets it (%v), problems %v", isSet, probs)
	}
	t.Setenv("CAPIFLOW_SECURE_COOKIES", "true")
	v = New()
	if _, isSet := set(Template(func(k Key) any { return v.Get(k.Name) })); !isSet {
		t.Error("the value given was not written")
	}
	os.Unsetenv("CAPIFLOW_SECURE_COOKIES")
	for data, warned := range map[string]bool{
		"public_host: flow.example.com\nsecure_cookies: false\n": true,
		"public_host: flow.example.com\nsecure_cookies: true\n":  false,
		"public_host: flow.example.com\n":                        false,
		"public_host: \"\"\nsecure_cookies: false\n":             false,
		"secure_cookies: false\n":                                false,
	} {
		probs := Validate([]byte(data))
		if got := len(probs) == 1 && probs[0].Warning && probs[0].Key == "secure_cookies" && probs[0].Line == 2; got != warned || !warned && len(probs) > 0 {
			t.Errorf("%q: %v", data, probs)
		}
	}
}

// Every key belongs to a section of the example file; one that does not
// would be left out of it without a word.
func TestEveryKeyHasASection(t *testing.T) {
	ex := string(Example())
	for _, k := range Keys {
		leaf := k.Name[strings.LastIndex(k.Name, ".")+1:]
		if !strings.Contains(ex, leaf+":") {
			t.Errorf("%s is not in the example file: add its section to sections", k.Name)
		}
	}
}

// The capibox of the whole server: from the file, or from the environment,
// where its key belongs.
func TestCapibox(t *testing.T) {
	if c := Load(New()); c.Capibox != (Capibox{}) {
		t.Fatalf("one by default: %+v", c.Capibox)
	}
	file := installed(t, "capibox:\n  url: http://192.0.2.10:7171\n  workspace: Shop\n  container: flow\n", "CAPIFLOW_CAPIBOX_KEY=cbx_made-up\n")
	unset(t, "CAPIFLOW_CAPIBOX_KEY")
	v := New()
	if err := ReadFile(v, file); err != nil {
		t.Fatal(err)
	}
	if c := Load(v); c.Capibox != (Capibox{URL: "http://192.0.2.10:7171", Key: "cbx_made-up", Workspace: "Shop", Container: "flow"}) {
		t.Errorf("read as %+v", c.Capibox)
	}
	if key := Effective(v)["capibox.key"]; key != "********" {
		t.Errorf("its key is shown: %v", key)
	}
	for url, wrong := range map[string]bool{"http://192.0.2.10:7171": false, "box.example.com": false, `""`: false, "ftp://box.example.com": true, "http://": true} {
		if probs := Validate([]byte("capibox:\n  url: " + url + "\n")); len(probs) > 0 != wrong {
			t.Errorf("%s: %v", url, probs)
		}
	}
}

// The Docker of this machine runs code in other languages, unless there is to
// be none.
func TestDockerHost(t *testing.T) {
	if c := Load(New()); c.DockerHost != "unix:///var/run/docker.sock" {
		t.Errorf("default: %q", c.DockerHost)
	}
	v := New()
	if err := ReadFile(v, installed(t, "docker_host: \"\"\n", "")); err != nil {
		t.Fatal(err)
	}
	if c := Load(v); c.DockerHost != "" {
		t.Errorf("turned off: %q", c.DockerHost)
	}
}

// A variable with nothing in it says none where that means something: typed
// before the command, or a line of the environment file. Elsewhere it is as if
// it were not there.
func TestEmptyVariables(t *testing.T) {
	t.Setenv("CAPIFLOW_DOCKER_HOST", "")
	t.Setenv("CAPIFLOW_PORT", "")
	v := New()
	if c := Load(v); c.DockerHost != "" || c.Port != "7272" {
		t.Errorf("without a file: %q, port %q", c.DockerHost, c.Port)
	}
	unset(t, "CAPIFLOW_BACKUP_SCHEDULE")
	if err := ReadFile(v, installed(t, "docker_host: tcp://192.0.2.10:2375\nbackup:\n  schedule: \"0 4 * * *\"\n", "CAPIFLOW_BACKUP_SCHEDULE=\n")); err != nil {
		t.Fatal(err)
	}
	if c := Load(v); c.DockerHost != "" || c.BackupSchedule != "" {
		t.Errorf("over the file: %q, %q", c.DockerHost, c.BackupSchedule)
	}
	if v.GetString("docker_host") != "" {
		t.Error("config show says another thing")
	}
}

// The providers' own variables still set the keys, and are known as
// secrets of the environment.
func TestProviderEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "from-plain")
	t.Setenv("CAPIFLOW_LLM_NVIDIA_API_KEY", "from-prefixed")
	t.Setenv("OLLAMA_BASE_URL", "http://ollama.example:11434")
	v := New()
	if v.GetString("llm.anthropic_api_key") != "from-plain" || v.GetString("llm.nvidia_api_key") != "from-prefixed" ||
		v.GetString("llm.ollama_base_url") != "http://ollama.example:11434" {
		t.Fatalf("keys: %q %q %q", v.GetString("llm.anthropic_api_key"), v.GetString("llm.nvidia_api_key"), v.GetString("llm.ollama_base_url"))
	}
	for _, n := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "NVIDIA_API_KEY", "OPENAI_BASE_URL", "OLLAMA_BASE_URL"} {
		if !IsEnvSecret(n) {
			t.Errorf("%s is not taken for a secret", n)
		}
	}
	if IsEnvSecret("PATH") || IsEnvSecret("HOME") {
		t.Fatal("an ordinary variable was taken for a secret")
	}
}
