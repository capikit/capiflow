// Package service installs capiflow as a systemd service under one folder,
// /opt/capiflow, and manages it (capiflow local ...). deploy/install.sh only
// puts the binary on the machine; the binary sets up the service, so the units
// always match it, and a computer that only sends commands to servers gets no
// service.
package service

import (
	"bytes"
	"net"
	"strings"
	"text/template"
)

// Layout is where everything lives. Deleting Prefix (plus the units, the key
// and the user, which uninstall --purge does) removes capiflow completely.
type Layout struct {
	Prefix string // /opt/capiflow
	User   string // the service's system user
	Units  string // /etc/systemd/system
	Link   string // /usr/local/bin/capiflow, the one file outside Prefix on the PATH
}

// Default is where a server is installed.
var Default = Layout{Prefix: "/opt/capiflow", User: "capiflow", Units: "/etc/systemd/system", Link: "/usr/local/bin/capiflow"}

func (l Layout) Bin() string           { return l.Prefix + "/bin/capiflow" }
func (l Layout) Config() string        { return l.Prefix + "/config.yaml" }
func (l Layout) EnvFile() string       { return l.Prefix + "/capiflow.env" }
func (l Layout) Data() string          { return l.Prefix + "/data" }
func (l Layout) Home() string          { return l.Prefix + "/home" }
func (l Layout) UpdateRequest() string { return l.Data() + "/update/request" }
func (l Layout) Unit() string          { return l.Units + "/capiflow.service" }
func (l Layout) UpdatePath() string    { return l.Units + "/capiflow-update.path" }
func (l Layout) Socket() string        { return l.Units + "/capiflow.socket" }
func (l Layout) UpdateUnit() string    { return l.Units + "/capiflow-update.service" }

// Master key locations: encrypted by systemd-creds, or root-only on systemd
// older than 250.
const (
	KeyEncrypted = "/etc/credstore.encrypted/capiflow.master_key"
	KeyPlain     = "/etc/credstore/capiflow.master_key"
)

const capOn = "AmbientCapabilities=CAP_NET_BIND_SERVICE"

type unitData struct {
	Layout
	KeyLine, CapLine string
}

var unitTmpl = template.Must(template.New("unit").Parse(`[Unit]
Description=capiflow, workflows and apps
Documentation=https://github.com/capikit/capiflow
After=network-online.target capiflow.socket
Wants=network-online.target capiflow.socket

[Service]
Type=simple
User={{.User}}
Group={{.User}}
WorkingDirectory={{.Prefix}}
Environment=HOME={{.Home}}
Environment=CAPIFLOW_MASTER_KEY_FILE=%d/master_key
# Updates approved in the panel are written here and installed by capiflow-update.
Environment=CAPIFLOW_UPDATE_REQUEST_FILE={{.UpdateRequest}}
# Secrets and overrides (CAPIFLOW_*), kept out of config.yaml.
EnvironmentFile=-{{.EnvFile}}
{{.KeyLine}}
ExecStart={{.Bin}} local run --config {{.Config}}
Restart=on-failure
RestartSec=3
# On stop capiflow first lets running executions finish (exec.drain_timeout,
# 10 minutes unless changed); this is the most systemd waits for that.
TimeoutStopSec=900
# Only capiflow itself is asked to stop: the processes it started go on until its
# executions have finished, and end with it.
KillMode=mixed
LimitNOFILE=65536
# Only this capability, and only to listen on the public ports, for the apps with
# an address of their own; the service still runs as {{.User}}.
{{.CapLine}}
# What capiflow and the programs it starts have no need for.
NoNewPrivileges=yes
RestrictSUIDSGID=yes
PrivateTmp=yes
ProtectSystem=full
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
ReadWritePaths={{.Data}} {{.Home}}

[Install]
WantedBy=multi-user.target
`))

var updatePathTmpl = template.Must(template.New("path").Parse(`[Unit]
Description=Install capiflow updates approved in the panel

[Path]
PathExists={{.UpdateRequest}}
Unit=capiflow-update.service

[Install]
WantedBy=multi-user.target
`))

// The service user cannot replace its own binary: the server writes the
// approved version to UpdateRequest, and this root unit installs it.
var updateUnitTmpl = template.Must(template.New("update").Parse(`[Unit]
Description=Install the capiflow update approved in the panel
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart={{.Bin}} local recover --config {{.Config}} --request {{.UpdateRequest}} --restart capiflow.service
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=full
ProtectHome=yes
`))

func render(t *template.Template, d any) []byte {
	var b bytes.Buffer
	if err := t.Execute(&b, d); err != nil {
		panic(err) // the templates are fixed; a failure is a bug
	}
	return b.Bytes()
}

// Unit renders capiflow.service. encrypted says where the master key is;
// publicPorts grants binding :80/:443.
func (l Layout) UnitFile(encrypted, publicPorts bool) []byte {
	d := unitData{Layout: l, KeyLine: "LoadCredential=master_key:" + KeyPlain,
		CapLine: "# " + capOn + "   (capiflow local install --public-ports to listen on :80/:443)"}
	if encrypted {
		d.KeyLine = "LoadCredentialEncrypted=master_key:" + KeyEncrypted
	}
	if publicPorts {
		d.CapLine = capOn
	}
	return render(unitTmpl, d)
}

// The ports belong to this unit, not to the service: while capiflow
// restarts (an update) they stay open, and whoever connects in those
// seconds waits for the new process instead of being refused.
var socketTmpl = template.Must(template.New("socket").Parse(`[Unit]
Description=capiflow ports, kept open across restarts

[Socket]
{{range .Listen}}ListenStream={{.}}
{{end}}Backlog=4096
NoDelay=yes

[Install]
WantedBy=sockets.target
`))

// SocketFile renders capiflow.socket for the addresses capiflow
// listens on ("host:port" or ":port").
func (l Layout) SocketFile(addrs []string) []byte {
	var listen []string
	for _, a := range addrs {
		host, port, err := net.SplitHostPort(a)
		if err != nil || port == "" {
			continue
		}
		switch {
		case host == "":
			listen = append(listen, port)
		case strings.Contains(host, ":"):
			listen = append(listen, "["+host+"]:"+port)
		default:
			listen = append(listen, host+":"+port)
		}
	}
	return render(socketTmpl, struct{ Listen []string }{listen})
}

func (l Layout) UpdatePathFile() []byte { return render(updatePathTmpl, l) }
func (l Layout) UpdateUnitFile() []byte { return render(updateUnitTmpl, l) }

// HasPublicPorts reports whether an installed unit already grants the
// capability, so later installs keep it without --public-ports.
func HasPublicPorts(unit []byte) bool {
	for _, line := range bytes.Split(unit, []byte("\n")) {
		if string(bytes.TrimSpace(line)) == capOn {
			return true
		}
	}
	return false
}

// EnvTemplate is written once to capiflow.env.
const EnvTemplate = `# Secrets for capiflow, read by the systemd service. One VARIABLE=value per line.
# Any setting of config.yaml works here as CAPIFLOW_ + the key in upper case with
# "." as "_", and wins over the file. After editing: sudo capiflow local restart
#
# ANTHROPIC_API_KEY=
# OPENAI_API_KEY=
# CAPIFLOW_DB_DSN=postgres://capiflow:password@db.example.com:5432/capiflow
#
# The master key is not set here: it is kept encrypted by systemd-creds.
`
