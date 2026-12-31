// Package config loads runtime configuration with viper. Values come from,
// in order of precedence: command-line flags, CAPIFLOW_* environment
// variables, a YAML config file (capiflow.yaml) and the defaults below.
package config

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/capikit/capiflow/internal/script"
)

// Config holds every runtime setting of the application.
type Config struct {
	Address string
	Port    string
	DataDir string

	DBDriver string // sqlite | postgres | mysql
	DBDSN    string
	// MasterKeyFile names a file with the master key; the key itself is never
	// part of the configuration.
	MasterKeyFile string

	Workers       int
	SecureCookies bool
	// SecureCookiesSet: secure_cookies was set in the file or the
	// environment. When it was not, requests for public_host (served over
	// HTTPS) get Secure cookies anyway.
	SecureCookiesSet bool
	LogFormat        string // text | json
	LogLevel         string

	ExecTimeout       time.Duration
	ExecRetentionDays int
	// DrainTimeout is how long a stop waits for running work to finish.
	DrainTimeout time.Duration
	// Capibox is the capibox of the whole server; without a URL there is none
	// in the configuration.
	Capibox Capibox
	// DockerHost runs the code steps in other languages when there is no
	// capibox for them (unix:///var/run/docker.sock or tcp://host:2375;
	// empty: none).
	DockerHost string
	// CodeRuntimes adds or overrides languages of the Code step (run in containers).
	CodeRuntimes    []script.Runtime
	CodeRuntimesErr error // set when code_runtimes could not be read
	AllowedEnvVars  []string
	AutoMigrate     bool
	// Paused: nothing starts by itself (a copy of a server, opened to look at).
	Paused          bool
	DefaultLLMModel string
	AnthropicAPIKey string
	OpenAIAPIKey    string
	OpenAIBaseURL   string
	OllamaBaseURL   string
	NvidiaAPIKey    string
	// RoomParallel is how many agents on hosted APIs answer at once in a room.
	RoomParallel int

	// ModulesSource is where official modules are downloaded from (an https
	// address or a folder), and ModulesPublicKey the key their list is signed
	// with when it is not capiflow's own.
	ModulesSource    string
	ModulesPublicKey string
	// UpdateCheck looks up new releases on GitHub (twice a day).
	UpdateCheck bool
	// UpdateRepository is the GitHub repository releases come from.
	UpdateRepository string
	// UpdatePublicKey is the minisign key another repository signs its
	// releases with; the official one's comes in the binary.
	UpdatePublicKey string
	// UpdateRequestFile, set by the systemd installer, is where the app asks the
	// root updater for a version; without it the app only reports updates.
	UpdateRequestFile string
	// UpdateAPIURL and UpdateDownloadURL point at GitHub by default; a mirror or
	// GitHub Enterprise serving the same paths can stand in.
	UpdateAPIURL      string
	UpdateDownloadURL string
	// UpdateAuto (notify | auto) and UpdateAutoSchedule (a cron line) are the
	// automatic update setting a server starts with; the panel's choice wins.
	UpdateAuto         string
	UpdateAutoSchedule string

	// TLSCertFile and TLSKeyFile make capiflow local run HTTPS itself.
	TLSCertFile string
	TLSKeyFile  string

	// HTTPAddr and HTTPSAddr are the public listeners for the apps with an
	// address of their own (:80, :443), which also answer on Port.
	HTTPAddr  string
	HTTPSAddr string
	// PublicHost is capiflow's own address on the public listeners.
	PublicHost string
	// ACMEEnabled requests certificates for the addresses of apps and for
	// PublicHost.
	ACMEEnabled   bool
	ACMEEmail     string
	ACMEDirectory string

	// MCPEnabled serves the control MCP endpoint (/api/v1/mcp) for external agents.
	MCPEnabled bool
	// TrustedProxies are the reverse proxies whose X-Forwarded-For counts.
	TrustedProxies []string
	// OutboundAllowPrivate and OutboundAllow open private ranges and chosen
	// addresses to outbound connections (internal/netguard).
	OutboundAllowPrivate bool
	OutboundAllow        []string
	// MCPAllowedOrigins lists browser origins allowed to call /api/v1/mcp.
	MCPAllowedOrigins []string

	// Backups (internal/backup): cron schedule (empty: off), how many to keep
	// and where they go.
	BackupSchedule string
	BackupKeep     int
	BackupDir      string
	// AssistantMode: "together" or "process" (the assistant role apart).
	AssistantMode string
	// WorkerMode: "together" or "process" (the worker role apart).
	WorkerMode string
	// WorkerMemoryMB: the most memory the worker process may take (0: no limit).
	WorkerMemoryMB int
	// LegalOperator and LegalContact name who runs the server, in its terms
	// of use and privacy notice.
	LegalOperator, LegalContact string
	// CtlFile writes data_dir/ctl.yaml for capiflow on the server.
	CtlFile bool
	// ManifestsDir is the folder applied automatically ("" when turned off).
	ManifestsDir string

	// File is the config file that was read, if any.
	File string
}

// Capibox is the capibox of the whole server: where it is, what opens it and
// the workspace of it to work in. Container is the one capiflow itself runs in
// there.
type Capibox struct{ URL, Key, Workspace, Container string }

// New creates a viper instance with defaults and environment binding.
// Flags are bound to it by the commands; ReadFile adds the config file.
func New() *viper.Viper {
	v := viper.New()
	for _, k := range Keys {
		v.SetDefault(k.Name, k.Default)
	}
	v.SetEnvPrefix("CAPIFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	// Conventional provider variables work too.
	for key, name := range providerEnv {
		_ = v.BindEnv(key, EnvName(key), name)
	}
	emptyEnv(v)
	return v
}

// emptyEnv takes the variables that are there with nothing in them, for the
// settings where that means none: viper passes over an empty one.
func emptyEnv(v *viper.Viper) {
	for _, k := range Keys {
		if value, set := os.LookupEnv(EnvName(k.Name)); k.Empty && set && value == "" {
			v.Set(k.Name, "")
		}
	}
}

// ReadFile loads configFile, or the one FindFile finds, and the environment
// file beside it (EnvFileName). A missing file is only an error when it was
// named explicitly.
func ReadFile(v *viper.Viper, configFile string) error {
	if configFile == "" {
		if configFile = FindFile(); configFile == "" {
			return nil
		}
	}
	v.SetConfigFile(configFile)
	if err := v.ReadInConfig(); err != nil {
		return err
	}
	if err := loadEnvFile(v); err != nil {
		return err
	}
	emptyEnv(v)
	return nil
}

// FindFile searches for capiflow.yaml in the current directory, the user
// config directory and /etc/capiflow, then for config.yaml in the install
// prefix of the binary (/opt/capiflow/config.yaml). It gives "" when there
// is none.
func FindFile() string {
	// Look for the file by its full name: viper's own search also accepts a
	// file called just "capiflow", which is the binary itself when it is run
	// from its own folder (./capiflow server start).
	dirs := []string{"."}
	if dir, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(dir, "capiflow"))
	}
	dirs = append(dirs, "/etc/capiflow")
	// An installed binary (<prefix>/bin/capiflow) finds <prefix>/config.yaml,
	// so admin commands on the server need no --config.
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil && filepath.Base(filepath.Dir(exe)) == "bin" {
			dirs = append(dirs, filepath.Dir(filepath.Dir(exe)))
		}
	}
	for _, d := range dirs {
		for _, name := range []string{"capiflow.yaml", "capiflow.yml", "config.yaml"} {
			if name == "config.yaml" && d != dirs[len(dirs)-1] {
				continue
			}
			if st, err := os.Stat(filepath.Join(d, name)); err == nil && st.Mode().IsRegular() {
				return filepath.Join(d, name)
			}
		}
	}
	return ""
}

// BindServeFlags registers the flags of the serve command and binds them.
func BindServeFlags(v *viper.Viper, fs *pflag.FlagSet) {
	fs.String("address", "127.0.0.1", "address to listen on")
	fs.String("port", "7272", "port to listen on")
	fs.String("data-dir", "", "directory for the SQLite database and files (default: /opt/capiflow/data for root, ~/.capiflow/data for anyone else)")
	fs.Int("workers", 8, "how many runs of workflows go on at the same time")
	fs.Bool("paused", false, "start nothing by itself (schedules, waiting runs, automatic backups and updates): to look at a copy of a server")
	fs.String("http-addr", "", "public HTTP listener for the apps with an address of their own, e.g. :80")
	fs.String("https-addr", "", "public HTTPS listener for the apps with an address of their own, e.g. :443")
	fs.String("master-key-file", "", "file holding the master key (default: $CAPIFLOW_MASTER_KEY or $CAPIFLOW_MASTER_KEY_FILE)")
	_ = v.BindPFlag("address", fs.Lookup("address"))
	_ = v.BindPFlag("port", fs.Lookup("port"))
	_ = v.BindPFlag("data_dir", fs.Lookup("data-dir"))
	_ = v.BindPFlag("workers", fs.Lookup("workers"))
	_ = v.BindPFlag("paused", fs.Lookup("paused"))
	_ = v.BindPFlag("master_key_file", fs.Lookup("master-key-file"))
	_ = v.BindPFlag("http_addr", fs.Lookup("http-addr"))
	_ = v.BindPFlag("https_addr", fs.Lookup("https-addr"))
}

// BindDBFlags registers database flags shared by every command.
func BindDBFlags(v *viper.Viper, fs *pflag.FlagSet) {
	fs.String("db-driver", "sqlite", "database driver: sqlite, postgres or mysql")
	fs.String("db-dsn", "", "database connection string (default: SQLite file in the data dir)")
	_ = v.BindPFlag("db.driver", fs.Lookup("db-driver"))
	_ = v.BindPFlag("db.dsn", fs.Lookup("db-dsn"))
}

// Load builds the Config from a viper instance.
func Load(v *viper.Viper) *Config {
	cfg := &Config{
		Address:              v.GetString("address"),
		ModulesSource:        v.GetString("modules.source"),
		ModulesPublicKey:     v.GetString("modules.public_key"),
		UpdateCheck:          v.GetBool("update.check"),
		UpdateRepository:     v.GetString("update.repository"),
		UpdatePublicKey:      v.GetString("update.public_key"),
		UpdateRequestFile:    v.GetString("update.request_file"),
		UpdateAPIURL:         strings.TrimRight(v.GetString("update.api_url"), "/"),
		UpdateDownloadURL:    strings.TrimRight(v.GetString("update.download_url"), "/"),
		UpdateAuto:           v.GetString("update.auto"),
		UpdateAutoSchedule:   v.GetString("update.auto_schedule"),
		Port:                 v.GetString("port"),
		DataDir:              strings.TrimSpace(v.GetString("data_dir")),
		MasterKeyFile:        v.GetString("master_key_file"),
		DBDriver:             strings.ToLower(v.GetString("db.driver")),
		DBDSN:                v.GetString("db.dsn"),
		Workers:              v.GetInt("workers"),
		SecureCookies:        v.GetBool("secure_cookies"),
		LogFormat:            v.GetString("log.format"),
		LogLevel:             v.GetString("log.level"),
		ExecTimeout:          v.GetDuration("exec.timeout"),
		ExecRetentionDays:    v.GetInt("exec.retention_days"),
		DrainTimeout:         v.GetDuration("exec.drain_timeout"),
		DockerHost:           strings.TrimSpace(v.GetString("docker_host")),
		AutoMigrate:          v.GetBool("auto_migrate"),
		Paused:               v.GetBool("paused"),
		DefaultLLMModel:      v.GetString("llm.default_model"),
		RoomParallel:         v.GetInt("llm.room_parallel"),
		AnthropicAPIKey:      v.GetString("llm.anthropic_api_key"),
		OpenAIAPIKey:         v.GetString("llm.openai_api_key"),
		OpenAIBaseURL:        v.GetString("llm.openai_base_url"),
		OllamaBaseURL:        strings.TrimRight(v.GetString("llm.ollama_base_url"), "/"),
		NvidiaAPIKey:         v.GetString("llm.nvidia_api_key"),
		File:                 v.ConfigFileUsed(),
		TLSCertFile:          v.GetString("tls.cert_file"),
		TLSKeyFile:           v.GetString("tls.key_file"),
		HTTPAddr:             strings.TrimSpace(v.GetString("http_addr")),
		HTTPSAddr:            strings.TrimSpace(v.GetString("https_addr")),
		PublicHost:           strings.TrimSuffix(strings.ToLower(strings.TrimSpace(v.GetString("public_host"))), "."),
		ACMEEnabled:          v.GetBool("acme.enabled"),
		ACMEEmail:            strings.TrimSpace(v.GetString("acme.email")),
		ACMEDirectory:        strings.TrimSpace(v.GetString("acme.directory")),
		MCPEnabled:           v.GetBool("mcp.enabled"),
		TrustedProxies:       list(v.GetStringSlice("trusted_proxies")),
		MCPAllowedOrigins:    list(v.GetStringSlice("mcp.allowed_origins")),
		OutboundAllowPrivate: v.GetBool("outbound.allow_private"),
		OutboundAllow:        list(v.GetStringSlice("outbound.allow")),
		BackupSchedule:       strings.TrimSpace(v.GetString("backup.schedule")),
		AssistantMode:        strings.TrimSpace(v.GetString("roles.assistant")),
		WorkerMode:           strings.TrimSpace(v.GetString("roles.worker")),
		WorkerMemoryMB:       v.GetInt("roles.worker_memory_mb"),
		ManifestsDir:         strings.TrimSpace(v.GetString("manifests.dir")),
		CtlFile:              v.GetBool("ctl_file"),
		LegalOperator:        strings.TrimSpace(v.GetString("legal.operator")),
		LegalContact:         strings.TrimSpace(v.GetString("legal.contact")),
		BackupKeep:           v.GetInt("backup.keep"),
		BackupDir:            strings.TrimSpace(v.GetString("backup.dir")),
		Capibox: Capibox{
			URL:       strings.TrimSpace(v.GetString("capibox.url")),
			Key:       strings.TrimSpace(v.GetString("capibox.key")),
			Workspace: strings.TrimSpace(v.GetString("capibox.workspace")),
			Container: strings.TrimSpace(v.GetString("capibox.container")),
		},
	}
	if cfg.DataDir == "" {
		cfg.DataDir = defaultDataDir(os.Geteuid(), os.UserHomeDir)
	}
	cfg.DataDir = absolute(cfg.DataDir)
	switch strings.ToLower(cfg.ManifestsDir) {
	case "":
		cfg.ManifestsDir = filepath.Join(cfg.DataDir, "manifests")
	case "off", "false", "none", "-":
		cfg.ManifestsDir = ""
	default:
		cfg.ManifestsDir = absolute(cfg.ManifestsDir)
	}
	if cfg.BackupDir == "" {
		cfg.BackupDir = filepath.Join(cfg.DataDir, "backups")
	}
	cfg.BackupDir = absolute(cfg.BackupDir)
	if cfg.BackupKeep <= 0 {
		cfg.BackupKeep = 7
	}
	if err := v.UnmarshalKey("code_runtimes", &cfg.CodeRuntimes); err != nil {
		cfg.CodeRuntimesErr = err
	}
	cfg.AllowedEnvVars = list(v.GetStringSlice("allowed_env"))
	_, inEnv := os.LookupEnv("CAPIFLOW_SECURE_COOKIES")
	cfg.SecureCookiesSet = v.InConfig("secure_cookies") || inEnv
	if cfg.TLSCertFile != "" {
		cfg.SecureCookies = true
	}
	// Automatic HTTPS needs public listeners: the standard ports unless set.
	if cfg.ACMEEnabled && cfg.HTTPAddr == "" && cfg.HTTPSAddr == "" {
		cfg.HTTPAddr, cfg.HTTPSAddr = ":80", ":443"
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 8
	}
	if cfg.ExecTimeout <= 0 {
		cfg.ExecTimeout = 30 * time.Minute
	}
	if cfg.ExecRetentionDays <= 0 {
		cfg.ExecRetentionDays = 30
	}
	if cfg.DBDSN == "" && cfg.DBDriver == "sqlite" {
		cfg.DBDSN = "file:" + filepath.Join(cfg.DataDir, "capiflow.db") +
			"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)"
	}
	return cfg
}

// list accepts a YAML list or a comma-separated environment value.
func list(in []string) []string {
	var out []string
	for _, s := range in {
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// absolute writes a folder from the root of the disk. What unpacks an image, or
// runs in another place, does not start from the folder that the server did.
func absolute(dir string) string {
	if full, err := filepath.Abs(dir); err == nil {
		return full
	}
	return dir
}

// defaultDataDir is where a server keeps its data when data_dir is not set:
// /opt/capiflow/data for root (where capiflow local install puts everything),
// ~/.capiflow/data for anyone else (beside ~/.capiflow/bin, where
// install.sh puts capiflow).
func defaultDataDir(euid int, home func() (string, error)) string {
	if euid == 0 {
		return "/opt/capiflow/data"
	}
	h, err := home()
	if err != nil || h == "" {
		return "data"
	}
	return filepath.Join(h, ".capiflow", "data")
}

// providerEnv: the providers' own variable names a setting is also read from.
var providerEnv = map[string]string{
	"llm.anthropic_api_key": "ANTHROPIC_API_KEY",
	"llm.openai_api_key":    "OPENAI_API_KEY",
	"llm.openai_base_url":   "OPENAI_BASE_URL",
	"llm.ollama_base_url":   "OLLAMA_BASE_URL",
	"llm.nvidia_api_key":    "NVIDIA_API_KEY",
}

// IsEnvSecret reports whether an environment variable without the
// CAPIFLOW_ prefix is one the settings read: like the prefixed ones, it
// is not handed to the processes the server starts.
func IsEnvSecret(name string) bool {
	for _, n := range providerEnv {
		if n == name {
			return true
		}
	}
	return false
}
