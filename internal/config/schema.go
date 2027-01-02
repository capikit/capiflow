package config

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/netguard"
)

// Key describes one configuration key: the single source of the defaults,
// the generated example file (`capiflow local config example`) and validation.
type Key struct {
	Name    string   // dotted path, e.g. db.dsn
	Default any      // string, int, bool or []string
	Help    string   // one line, shown as a comment above the key
	Values  []string // allowed values, when the key is an enumeration
	Kind    string   // "duration", "port", "netlist" (CIDR ranges, addresses, host names) or "capibox" (its address) for extra validation
	Secret  bool     // masked by `config show`, never written by `config init`
	NoZero  bool     // 0 and less give the default (Load); `config validate` says so
	Unset   bool     // left out, it follows the other settings: a written file has it as a comment while it holds the default
	Empty   bool     // nothing is a value of its own (none), so an empty variable of the environment counts
}

// Sections titles the top-level groups in the generated file, in order.
var sections = []struct{ prefix, title string }{
	{"", "Server"},
	{"tls", "HTTPS. With a certificate and key capiflow serves HTTPS itself; behind a reverse proxy leave them empty and set secure_cookies"},
	{"acme", "Automatic HTTPS for the addresses of apps and for public_host: certificates from an ACME CA (Let's Encrypt by default), served on https_addr"},
	{"capibox", "A capibox for the whole server: it runs code steps in other languages and can give apps their addresses. The other steps never use it: a workspace makes a connection of its own to a capibox, and its steps use that one"},
	{"db", "Database"},
	{"log", "Logs"},
	{"exec", "Workflow executions"},
	{"llm", "AI models from the environment (providers can also be added in Settings, encrypted in the database)"},
	{"mcp", "MCP server for external AI agents (Claude Code, Codex, OpenCode...) at /api/v1/mcp, authenticated with API keys (made by hand or by MCP sign-in)"},
	{"manifests", "A folder of YAML files (tables, workflows and apps) applied automatically when they change"},
	{"backup", "Backups of the whole server (database, users' tables, pictures, certificates, modules) on a schedule; restore with capiflow local restore"},
	{"legal", "Who runs this server, shown in its terms of use and privacy notice (the pages at /legal/terms and /legal/privacy)"},
	{"roles", "Roles of the server (the assistant's model loop, the workers' computing steps): each runs together with the server or apart, in a process the server starts and looks after"},
	{"outbound", "Outbound connections that workflows, the assistant, providers and connections make (HTTP steps, feeds, models, mail, SSH, databases, Docker hosts, a capibox). Loopback, link-local, cloud metadata and multicast addresses are refused unless listed in allow, private ranges unless allow_private is on; see docs/guide/configure.md"},
	{"modules", "Official modules (steps for one tool each), downloaded when they are used; the list of them is signed, and nothing that is not in it is installed as official"},
	{"update", "New releases, looked up on GitHub twice a day; an administrator approves each update in Settings, or lets them install on a schedule (update.auto)"},
}

// Keys lists every configuration key with its default.
var Keys = []Key{
	{Name: "address", Default: "127.0.0.1", Help: "address to listen on (0.0.0.0 for every interface)"},
	{Name: "port", Default: "7272", Help: "port to listen on", Kind: "port"},
	{Name: "http_addr", Default: "", Help: "public HTTP listener for the apps with an address of their own, e.g. :80; with https_addr it answers the ACME challenges and sends visitors to HTTPS (empty: none; :80 when acme.enabled)"},
	{Name: "https_addr", Default: "", Help: "public HTTPS listener for the apps with an address of their own, e.g. :443 (empty: none; :443 when acme.enabled). Ports below 1024 need CAP_NET_BIND_SERVICE: sudo capiflow local install --public-ports"},
	{Name: "public_host", Default: "", Help: "capiflow's own address on the public listeners, e.g. flow.example.com (it gets a certificate like those of the apps); empty keeps capiflow's pages off them"},
	{Name: "data_dir", Default: "", Help: "database (SQLite), the users' tables, pictures and modules; empty: /opt/capiflow/data for root, ~/.capiflow/data for anyone else"},
	{Name: "master_key_file", Default: "", Help: "file holding the master key; the key itself never goes in this file (or set CAPIFLOW_MASTER_KEY)"},
	{Name: "workers", Default: 8, NoZero: true, Help: "how many runs of workflows go on at the same time; the others wait their turn. A run that waits for a time, a call or an approval does not count"},
	{Name: "secure_cookies", Default: false, Unset: true, Help: "mark session cookies Secure (and send HSTS). Left out, capiflow does it by itself when it serves HTTPS and for requests to public_host; true does it for every address (behind an HTTPS proxy), false never (public_host served over plain HTTP)"},
	{Name: "auto_migrate", Default: true, Help: "apply database migrations on start"},
	{Name: "paused", Default: false, Help: "start nothing by itself: no schedules, no runs that waited their turn, no automatic backups or updates, no new certificates. To look at a copy of a server (a restored backup) that must not do its work a second time; what a person or a call starts still runs"},
	{Name: "docker_host", Default: "unix:///var/run/docker.sock", Empty: true, Help: "the Docker that runs code steps in other languages (Python, Go...) when there is no capibox for them, e.g. tcp://192.0.2.10:2375; empty: none"},
	{Name: "allowed_env", Default: []string{}, Help: "host environment variables workflows may read as $env"},

	{Name: "roles.assistant", Default: "together", Values: []string{"together", "process"}, Help: "where the assistant's model loop runs: together (inside the server) or process (a process of its own that the server starts and restarts; a turn it cannot take runs in the server)"},
	{Name: "roles.worker", Default: "process", Values: []string{"together", "process"}, Help: "where the steps of workflows that only compute run (shaping data, JavaScript code, HTTP calls to outside addresses): together (inside the server) or process (a process of its own that the server starts and restarts, so a script that eats memory does not take the server down); every other step, and all of them when that process is away, runs in the server"},
	{Name: "roles.worker_memory_mb", Default: 1024, Help: "the most memory the process of roles.worker may take, in MB (0: no limit); past it that process ends and is started again, and the steps it was running fail. Linux only"},
	{Name: "ctl_file", Default: true, Help: "write data_dir/ctl.yaml, an administrator's API key that capiflow uses on this machine without signing in; false removes nothing, revoke the key in Settings"},
	{Name: "manifests.dir", Default: "", Help: "folder whose YAML files are applied when they change (empty: data_dir/manifests; off turns it off); files in a subfolder go to the workspace of that name"},
	{Name: "backup.schedule", Default: "0 3 * * *", Empty: true, Help: "when to make a backup (cron: minute hour day month weekday, server time); empty turns scheduled backups off. Only what a new server starts with: Settings > Server > Backups or capiflow admin backup settings change it afterwards"},
	{Name: "backup.keep", Default: 7, NoZero: true, Help: "backups kept; older ones are deleted after each new one (a new server's starting value, as backup.schedule)"},
	{Name: "backup.dir", Default: "", Help: "folder for backups (empty: data_dir/backups); another disk is safer"},

	{Name: "tls.cert_file", Default: "", Help: "PEM certificate (full chain)"},
	{Name: "tls.key_file", Default: "", Help: "PEM private key"},

	{Name: "acme.enabled", Default: false, Help: "request certificates automatically; turning it on accepts the CA's subscriber agreement"},
	{Name: "acme.email", Default: "", Help: "contact for the CA account (expiry and policy notices), optional"},
	{Name: "acme.directory", Default: "https://acme-v02.api.letsencrypt.org/directory", Help: "ACME directory; try https://acme-staging-v02.api.letsencrypt.org/directory first (untrusted certificates, high rate limits)"},

	{Name: "capibox.url", Default: "", Help: "the address of the capibox, e.g. http://192.0.2.10:7171. Empty: the one linked in Settings > Server > capibox, or none", Kind: "capibox"},
	{Name: "capibox.key", Default: "", Help: "an API key made there (Settings > My account > API keys); prefer the environment file for it", Secret: true},
	{Name: "capibox.workspace", Default: "", Help: "the workspace of the capibox to work in (empty: the only one its key opens)"},
	{Name: "capibox.container", Default: "", Help: "the container of the capibox in which this capiflow runs, if it does: the addresses of apps are then made on the capibox. Empty: capiflow runs elsewhere and serves them itself, on its own port, http_addr and https_addr"},

	{Name: "db.driver", Default: "sqlite", Help: "database engine", Values: []string{"sqlite", "postgres", "mysql"}},
	{Name: "db.dsn", Default: "", Help: "connection string; empty uses data_dir/capiflow.db. postgres://user:pass@host:5432/capiflow or user:pass@tcp(host:3306)/capiflow?parseTime=true", Secret: true},

	{Name: "log.format", Default: "text", Help: "log format", Values: []string{"text", "json"}},
	{Name: "log.level", Default: "info", Help: "lowest level logged", Values: []string{"debug", "info", "warn", "error"}},

	{Name: "exec.timeout", Default: "30m", NoZero: true, Help: "longest a workflow execution may run", Kind: "duration"},
	{Name: "exec.retention_days", Default: 30, NoZero: true, Help: "days execution history is kept"},
	{Name: "exec.drain_timeout", Default: "10m", Help: "when the server is asked to stop (a restart, an update): how long it waits for running executions and assistant answers to finish before cutting them; 0 stops at once", Kind: "duration"},

	{Name: "llm.default_model", Default: "", Help: "model the assistant uses when none is chosen, e.g. claude-sonnet-5-5"},
	{Name: "llm.anthropic_api_key", Default: "", Help: "or ANTHROPIC_API_KEY; prefer the environment file for keys", Secret: true},
	{Name: "llm.openai_api_key", Default: "", Help: "or OPENAI_API_KEY", Secret: true},
	{Name: "llm.openai_base_url", Default: "https://api.openai.com/v1", Help: "any OpenAI-compatible endpoint"},
	{Name: "llm.ollama_base_url", Default: "", Help: "e.g. http://localhost:11434 (loopback must then be in outbound.allow, e.g. [127.0.0.1/32])"},
	{Name: "llm.room_parallel", Default: 2, Help: "agent rooms: how many agents on hosted APIs (Anthropic, OpenAI, NVIDIA) answer at once in a round; agents on local servers and CLI tools always answer one at a time"},
	{Name: "llm.nvidia_api_key", Default: "", Help: "or NVIDIA_API_KEY (build.nvidia.com)", Secret: true},

	{Name: "mcp.enabled", Default: true, Help: "serve the MCP endpoint and MCP sign-in; each agent needs an API key with the mcp scope, made in Settings or by signing in through the browser"},
	{Name: "trusted_proxies", Default: []string{}, Help: "addresses or CIDR ranges of reverse proxies in front of capiflow whose X-Forwarded-For is believed; everyone else's is ignored. A proxy on this machine counts only when listed (127.0.0.1, ::1)"},
	{Name: "legal.operator", Default: "", Help: "the person or company that runs this server and answers for its users' data"},
	{Name: "legal.contact", Default: "", Help: "where users write about their data or the terms: an e-mail address or a page"},
	{Name: "mcp.allowed_origins", Default: []string{}, Help: "browser origins allowed to call /api/v1/mcp (empty: none; agents send no Origin)"},

	{Name: "outbound.allow_private", Default: false, Help: "let outbound connections reach private ranges (10/8, 172.16/12, 192.168/16, fc00::/7, 100.64/10): servers on the LAN, never the metadata of a cloud"},
	{Name: "outbound.allow", Default: []string{}, Help: "CIDR ranges, addresses or host names always allowed, even loopback, e.g. [127.0.0.1/32] for a model server on this machine or [192.168.1.20] for a LAN Jenkins", Kind: "netlist"},

	{Name: "modules.source", Default: "https://github.com/capikit/capiflow/releases/download/modules", Help: "where official modules are downloaded from: an https address, or the full path of a folder of this server with the same files (a server without internet). Empty: this server has no official modules"},
	{Name: "modules.public_key", Default: "", Help: "the minisign public key the list of modules must be signed with, for a source of your own. Empty: capiflow's, which comes in the binary"},

	{Name: "update.check", Default: true, Help: "look up new releases"},
	{Name: "update.repository", Default: "capikit/capiflow", Help: "GitHub repository releases come from"},
	{Name: "update.public_key", Default: "", Help: "the minisign public key releases must be signed with, when update.repository is not the official one (whose key comes in the binary). Empty: that repository's releases are not signed"},
	{Name: "update.request_file", Default: "", Help: "set by the installer: where the app asks the root updater for a version"},
	{Name: "update.api_url", Default: "https://api.github.com", Help: "a mirror or GitHub Enterprise serving the same paths can stand in"},
	{Name: "update.download_url", Default: "https://github.com", Help: "where release files are downloaded from"},
	{Name: "update.auto", Default: "notify", Help: "notify: say a new release exists and let an administrator install it; auto: install it on update.auto_schedule (needs the server installed as a service). What is chosen in Settings > Server > Updates or through the API wins over this"},
	{Name: "update.auto_schedule", Default: "0 4 * * *", Help: "when update.auto installs a new release: a cron line of 5 fields, server-local (every day at 04:00; \"0 4 * * 1-5\" is weekdays only)"},
}

// freeformKeys may hold anything (validated where they are used).
var freeformKeys = map[string]bool{"code_runtimes": true}

// KeyByName finds a key.
func KeyByName(name string) (Key, bool) {
	for _, k := range Keys {
		if k.Name == name {
			return k, true
		}
	}
	return Key{}, false
}

// EnvName is the environment variable of a key (db.dsn -> CAPIFLOW_DB_DSN).
func EnvName(key string) string {
	return "CAPIFLOW_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

func section(name string) string {
	if i := strings.IndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return ""
}

func yamlScalar(v any) string {
	switch t := v.(type) {
	case []string:
		if len(t) == 0 {
			return "[]"
		}
		return "[" + strings.Join(quoteAll(t), ", ") + "]"
	case []any:
		s := make([]string, len(t))
		for i, x := range t {
			s[i] = fmt.Sprint(x)
		}
		return yamlScalar(s)
	case string:
		b, _ := yaml.Marshal(t)
		out := strings.TrimSpace(string(b))
		if t == "" {
			return `""`
		}
		// Quote values YAML would read as another type (port numbers, booleans).
		if _, err := strconv.ParseFloat(t, 64); err == nil {
			return strconv.Quote(t)
		}
		return out
	default:
		return fmt.Sprint(t)
	}
}

func quoteAll(s []string) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = yamlScalar(x)
	}
	return out
}

// Template renders a commented configuration file. value gives each key's
// value (defaults for the example, effective values for `config init`);
// secret keys are always written empty.
func Template(value func(Key) any) []byte {
	var b bytes.Buffer
	b.WriteString(`# capiflow configuration (generated by "capiflow local config example").
#
# Every key can also be an environment variable: CAPIFLOW_ + the key in upper
# case with "." as "_" (db.dsn -> CAPIFLOW_DB_DSN). Precedence: flags >
# environment > this file > defaults. Check it with "capiflow local config validate"
# and see what is in effect with "capiflow local config show".
#
# Keep secrets (API keys, database passwords) out of this file: put them in the
# environment file (/opt/capiflow/capiflow.env when installed as a service).
# The master key is never read from here.
`)
	for _, s := range sections {
		b.WriteString("\n# " + s.title + "\n")
		indent := ""
		if s.prefix != "" {
			b.WriteString(s.prefix + ":\n")
			indent = "  "
		}
		for _, k := range Keys {
			if section(k.Name) != s.prefix {
				continue
			}
			name := strings.TrimPrefix(k.Name, s.prefix+".")
			if s.prefix == "" {
				name = k.Name
			}
			help := k.Help
			if len(k.Values) > 0 {
				help += ": " + strings.Join(k.Values, " | ")
			}
			v := value(k)
			if k.Secret {
				v = ""
			}
			comment := ""
			if k.Unset && v == k.Default {
				comment = "# "
			}
			fmt.Fprintf(&b, "%s# %s\n%s%s%s: %s\n", indent, help, indent, comment, name, yamlScalar(v))
		}
	}
	b.WriteString(`
# Extra languages for the Code step, each run in a container of its image:
# code_runtimes:
#   - id: ruby
#     label: Ruby
#     image: docker.io/library/ruby:3-alpine
#     file: main.rb
#     cmd: ["ruby", "{file}"]
`)
	return b.Bytes()
}

// Example is the configuration file with every default.
func Example() []byte { return Template(func(k Key) any { return k.Default }) }

// Effective returns the value of every key in v, with secrets masked.
func Effective(v *viper.Viper) map[string]any {
	out := map[string]any{}
	for _, k := range Keys {
		val := v.Get(k.Name)
		if k.Secret && fmt.Sprint(val) != "" {
			val = "********"
		}
		out[k.Name] = val
	}
	return out
}

// Nested turns dotted keys into nested maps, for YAML and JSON output.
func Nested(flat map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range flat {
		parts := strings.Split(k, ".")
		m := out
		for _, p := range parts[:len(parts)-1] {
			sub, ok := m[p].(map[string]any)
			if !ok {
				sub = map[string]any{}
				m[p] = sub
			}
			m = sub
		}
		m[parts[len(parts)-1]] = v
	}
	return out
}

// Problem is one finding of Validate.
type Problem struct {
	Line    int
	Key     string
	Message string
	Warning bool // unknown keys are warnings: the file still loads
}

func (p Problem) String() string {
	loc := p.Key
	if p.Line > 0 {
		loc = fmt.Sprintf("line %d: %s", p.Line, p.Key)
	}
	return loc + ": " + p.Message
}

// Validate checks a YAML configuration file: syntax, names written twice,
// unknown keys (with a suggestion), types and allowed values.
func Validate(data []byte) []Problem {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return []Problem{{Key: "file", Message: err.Error()}}
	}
	if len(root.Content) == 0 {
		return nil
	}
	probs := repeated(root.Content[0], "")
	if len(probs) == 0 {
		// Anything else the server could not read when it starts.
		var all any
		if err := root.Decode(&all); err != nil {
			return []Problem{{Key: "file", Message: err.Error()}}
		}
	}
	var walk func(n *yaml.Node, prefix string)
	walk = func(n *yaml.Node, prefix string) {
		if n.Kind != yaml.MappingNode {
			probs = append(probs, Problem{Line: n.Line, Key: strings.TrimSuffix(prefix, "."), Message: "expected a mapping of keys"})
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			kn, vn := n.Content[i], n.Content[i+1]
			name := prefix + kn.Value
			if freeformKeys[name] {
				continue
			}
			if isSection(name) {
				if vn.Kind == yaml.MappingNode || (vn.Kind == yaml.ScalarNode && vn.Tag == "!!null") {
					if vn.Kind == yaml.MappingNode {
						walk(vn, name+".")
					}
					continue
				}
			}
			k, ok := KeyByName(name)
			if !ok {
				msg := "unknown key"
				if s := suggest(name, func(k Key) string { return k.Name }); s != "" {
					msg += fmt.Sprintf("; did you mean %q?", s)
				}
				probs = append(probs, Problem{Line: kn.Line, Key: name, Message: msg, Warning: true})
				continue
			}
			if msg, warning := checkValue(k, vn); msg != "" {
				probs = append(probs, Problem{Line: vn.Line, Key: name, Message: msg, Warning: warning})
			}
		}
	}
	walk(root.Content[0], "")
	if host, cookies := value(root.Content[0], "public_host"), value(root.Content[0], "secure_cookies"); host != nil && host.Value != "" && cookies != nil && strings.EqualFold(cookies.Value, "false") {
		probs = append(probs, Problem{Line: cookies.Line, Key: "secure_cookies", Warning: true,
			Message: "false keeps the cookies of " + host.Value + " from being marked Secure: take this line out, unless that address is served over plain HTTP"})
	}
	sort.SliceStable(probs, func(i, j int) bool { return probs[i].Line < probs[j].Line })
	return probs
}

// value is what a name of the first level is set to, nil when it is not there.
func value(n *yaml.Node, name string) *yaml.Node {
	for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == name {
			return n.Content[i+1]
		}
	}
	return nil
}

// repeated finds the names written more than once in the same place: the
// server does not start with such a file, as either value could be meant.
func repeated(n *yaml.Node, prefix string) []Problem {
	var probs []Problem
	if n.Kind != yaml.MappingNode {
		for _, c := range n.Content {
			probs = append(probs, repeated(c, prefix)...)
		}
		return probs
	}
	first := map[string]int{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		name := prefix + k.Value
		if line, twice := first[k.Value]; twice {
			probs = append(probs, Problem{Line: k.Line, Key: name, Message: fmt.Sprintf("already on line %d: keep one of them", line)})
		} else {
			first[k.Value] = k.Line
		}
		probs = append(probs, repeated(n.Content[i+1], name+".")...)
	}
	return probs
}

func isSection(name string) bool {
	for _, s := range sections {
		if s.prefix != "" && s.prefix == name {
			return true
		}
	}
	return false
}

// checkValue says what is wrong with the value of a key, "" when nothing is;
// with warning, the server starts all the same.
func checkValue(k Key, n *yaml.Node) (msg string, warning bool) {
	if msg := wrongValue(k, n); msg != "" {
		return msg, false
	}
	if k.NoZero && zero(n.Value) {
		return fmt.Sprintf("%s means the default, %v", n.Value, k.Default), true
	}
	return "", false
}

// zero reports whether v is a number or a duration of 0 or less.
func zero(v string) bool {
	if n, err := strconv.Atoi(v); err == nil {
		return n <= 0
	}
	d, err := time.ParseDuration(v)
	return err == nil && d <= 0
}

func wrongValue(k Key, n *yaml.Node) string {
	if _, isList := k.Default.([]string); isList {
		if n.Kind == yaml.SequenceNode || (n.Kind == yaml.ScalarNode && n.Tag != "!!map") {
			if k.Kind == "netlist" {
				var items []string
				if n.Kind == yaml.SequenceNode {
					for _, c := range n.Content {
						items = append(items, c.Value)
					}
				} else {
					items = strings.Split(n.Value, ",")
				}
				if err := netguard.Validate(items); err != nil {
					return err.Error()
				}
			}
			return ""
		}
		return "expected a list"
	}
	if n.Kind != yaml.ScalarNode {
		return "expected a single value"
	}
	v := n.Value
	switch k.Default.(type) {
	case bool:
		if _, err := strconv.ParseBool(v); err != nil {
			return fmt.Sprintf("expected true or false, got %q", v)
		}
	case int:
		if _, err := strconv.Atoi(v); err != nil {
			return fmt.Sprintf("expected a whole number, got %q", v)
		}
	}
	switch k.Kind {
	case "duration":
		if _, err := time.ParseDuration(v); err != nil {
			return fmt.Sprintf("expected a duration such as 30m or 2h, got %q", v)
		}
	case "port":
		if p, err := strconv.Atoi(v); err != nil || p < 1 || p > 65535 {
			return fmt.Sprintf("expected a port between 1 and 65535, got %q", v)
		}
	case "capibox":
		if _, err := capibox.New(capibox.Link{URL: v, Key: "any"}, nil); v != "" && err != nil {
			return err.Error()
		}
	}
	if len(k.Values) > 0 {
		for _, a := range k.Values {
			if strings.EqualFold(a, v) {
				return ""
			}
		}
		return fmt.Sprintf("must be one of %s, got %q", strings.Join(k.Values, ", "), v)
	}
	return ""
}

// suggest finds the closest known key, for typos; written gives a key as it is
// written where name was found.
func suggest(name string, written func(Key) string) string {
	best, bestD := "", 4
	for _, k := range Keys {
		if d := distance(name, written(k)); d < bestD {
			best, bestD = k.Name, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev = cur
	}
	return prev[len(b)]
}
