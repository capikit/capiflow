// Package app is the composition root: it wires configuration, storage,
// engine, agent, scheduler and HTTP server together and runs them.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/capikit/release/autoupdate"

	"github.com/capikit/assistant/llm"
	"github.com/capikit/capiflow/internal/agent"
	"github.com/capikit/capiflow/internal/api"
	"github.com/capikit/capiflow/internal/autodeploy"
	"github.com/capikit/capiflow/internal/backup"
	"github.com/capikit/capiflow/internal/config"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/eventbus"
	"github.com/capikit/capiflow/internal/media"
	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/nodes/core"
	"github.com/capikit/capiflow/internal/nodes/native"
	"github.com/capikit/capiflow/internal/oauthconn"
	"github.com/capikit/capiflow/internal/providers"
	"github.com/capikit/capiflow/internal/room"
	"github.com/capikit/capiflow/internal/scheduler"
	"github.com/capikit/capiflow/internal/script"
	"github.com/capikit/capiflow/internal/serverbox"
	"github.com/capikit/capiflow/internal/sites"
	"github.com/capikit/capiflow/internal/store"
	"github.com/capikit/capiflow/internal/ui"
	"github.com/capikit/capiflow/internal/update"
	"github.com/capikit/capiflow/internal/userdata"
	"github.com/capikit/containers"
	"github.com/capikit/netguard"
)

// Version is set at build time with -ldflags "-X github.com/capikit/capiflow/internal/app.Version=...".
var Version = "dev"

// App holds every long-lived component.
type App struct {
	Cfg       *config.Config
	Log       *slog.Logger
	Store     *store.Store
	Vault     *crypto.Vault
	Bus       *eventbus.Bus
	Registry  *nodes.Registry
	Engine    *engine.Engine
	LLM       *providers.Manager
	Agent     *agent.Agent
	Rooms     *room.Service
	Scheduler *scheduler.Scheduler
	OAuth     *oauthconn.Service
	Modules   *modules.Manager
	// UserData keeps the workspaces' tables, apart from capiflow's database.
	UserData *userdata.Store
	// Box is the capibox the server is linked to, when it is to one.
	Box *serverbox.Box
	// Sites answers at the addresses that apps have of their own.
	Sites *sites.Sites
	// Backups makes copies of the whole server, on a schedule or on request.
	Backups *backup.Manager

	docker  *containers.Client // runs the code steps when there is no capibox; may be nil
	reached reachedAt          // the address an administrator opens the panel at
	files   *runFiles          // applies the files of workflow steps, through the API
}

// NewLogger builds the process logger.
func NewLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.LogLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

// OpenStore connects to the database and applies migrations when enabled.
func OpenStore(ctx context.Context, cfg *config.Config, log *slog.Logger, migrate bool) (*store.Store, error) {
	st, err := store.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		return nil, err
	}
	if migrate {
		applied, err := st.Migrate(ctx)
		if err != nil {
			st.Close()
			return nil, fmt.Errorf("migrate: %w", err)
		}
		if len(applied) > 0 {
			log.Info("migrations applied", "names", applied)
		}
		if newer, err := st.NewerMigrations(ctx); err == nil && len(newer) > 0 {
			log.Warn("a newer release changed this database; what it added is not used by this version. Update again when you can", "migrations", newer)
		}
	}
	return st, nil
}

// New wires the application.
func New(ctx context.Context, cfg *config.Config) (*App, error) {
	log := NewLogger(cfg)
	// Every outbound connection a workflow, the assistant or a connection
	// makes passes this policy (loopback, metadata and private ranges are
	// refused unless the configuration opens them).
	if err := netguard.Configure(netguard.Config{AllowPrivate: cfg.OutboundAllowPrivate, Allow: cfg.OutboundAllow, Served: netguard.Each(servedPorts(cfg)...)}); err != nil {
		return nil, err
	}
	st, err := OpenStore(ctx, cfg, log, cfg.AutoMigrate)
	if err != nil {
		return nil, err
	}
	vault, err := OpenVault(ctx, cfg, st, log)
	if err != nil {
		st.Close()
		return nil, err
	}
	if cfg.CodeRuntimesErr != nil {
		st.Close()
		return nil, fmt.Errorf("code_runtimes in the configuration: %w", cfg.CodeRuntimesErr)
	}
	runtimes, err := script.MergeRuntimes(cfg.CodeRuntimes)
	if err != nil {
		st.Close()
		return nil, err
	}
	core.SetCodeRuntimes(runtimes)
	reg := ownSteps()
	builtin := ownNames(reg)
	mods := &modules.Manager{Dir: filepath.Join(cfg.DataDir, "modules"), Registry: reg, JS: script.New(2 * time.Second), Log: log,
		Reserved: func(id string) bool { return builtin[id] }, Choices: moduleChoices{st}, Version: Version}
	if mods.Source, err = modules.NewSource(cfg.ModulesSource); err != nil {
		st.Close()
		return nil, err
	}
	if mods.Key, err = update.Program.PublicKey(cfg.ModulesPublicKey); err != nil {
		st.Close()
		return nil, fmt.Errorf("modules.public_key: %w", err)
	}
	if err := mods.LoadAll(); err != nil {
		log.Warn("modules not loaded", "err", err)
	}

	bus := eventbus.New()
	mgr := providers.NewManager(st, vault, llm.EnvConfig{AnthropicKey: cfg.AnthropicAPIKey, OpenAIKey: cfg.OpenAIAPIKey,
		OpenAIBaseURL: cfg.OpenAIBaseURL, OllamaBaseURL: cfg.OllamaBaseURL, NvidiaKey: cfg.NvidiaAPIKey, DefaultModel: cfg.DefaultLLMModel})
	envVars := map[string]any{}
	for _, k := range cfg.AllowedEnvVars {
		envVars[k] = os.Getenv(k)
	}
	udata := userdata.New(filepath.Join(cfg.DataDir, "userdata"))
	var dock *containers.Client
	if cfg.DockerHost != "" {
		if dock, err = containers.New(cfg.DockerHost); err != nil {
			st.Close()
			return nil, fmt.Errorf("docker_host: %w", err)
		}
	}
	if cfg.Paused {
		log.Warn("this server is paused: schedules, waiting runs, automatic backups and updates and new certificates do not start by themselves")
	}
	eng := engine.New(reg, script.New(2*time.Second), st, bus, vault, mgr, engine.Options{
		Workers: cfg.Workers, Timeout: cfg.ExecTimeout, EnvVars: envVars, Docker: dock,
		Runtimes: script.RuntimeMap(runtimes), UserData: udata, Paused: cfg.Paused}, log)
	box := &serverbox.Box{Store: st, Vault: vault, Fixed: serverbox.Settings{
		URL: cfg.Capibox.URL, Key: cfg.Capibox.Key, Workspace: cfg.Capibox.Workspace, Container: cfg.Capibox.Container}}
	eng.SetServerCapibox(box.Link)
	oauth := &oauthconn.Service{Store: st, Vault: vault, Type: reg.Credential}
	eng.SetCredentialResolver(oauth.Resolve)
	files := newRunFiles(st)
	eng.SetFiles(files)
	ag := agent.New(st, eng, mgr, bus, log)
	ag.SetUserData(udata)
	ag.SetMedia(&media.Library{Dir: filepath.Join(cfg.DataDir, "media"), Records: st})
	mcpHost := cfg.Address
	if mcpHost == "" || mcpHost == "0.0.0.0" || mcpHost == "::" {
		mcpHost = "127.0.0.1"
	}
	ag.SetMCPURL("http://" + net.JoinHostPort(mcpHost, cfg.Port) + "/api/v1/mcp/agent")
	sch := scheduler.New(st, eng, log)
	sch.Paused = cfg.Paused
	sch.Secrets = eng.CredentialData
	sch.IsHook = func(typ string) bool {
		n, ok := reg.Get(typ)
		_, hook := n.(nodes.HookTrigger)
		return ok && hook
	}
	sch.Poller = func(typ string) nodes.PollTrigger {
		n, _ := reg.Get(typ)
		p, _ := n.(nodes.PollTrigger)
		return p
	}
	mods.InUse = sch.HooksInUse
	backups := &backup.Manager{DataDir: cfg.DataDir, Dir: cfg.BackupDir, Keep: cfg.BackupKeep,
		Driver: st.Driver(), Version: Version, Snap: snapshots{st: st, ud: udata}, Log: log, Paused: cfg.Paused}
	rooms := &room.Service{Store: st, Providers: mgr, Bus: bus, Log: log, Parallel: cfg.RoomParallel,
		Tasks: room.AgentTasks{Agent: ag, Store: st}, Workflows: room.GraphSummary{Store: st, Registry: reg}}
	a := &App{Cfg: cfg, Log: log, Store: st, Vault: vault, Bus: bus, Registry: reg, Engine: eng, LLM: mgr, Agent: ag, Rooms: rooms, Scheduler: sch,
		OAuth: oauth, Modules: mods, UserData: udata, Box: box, Backups: backups, docker: dock, files: files}
	a.Sites = &sites.Sites{Store: st, Front: serverbox.Front{Box: box}, Log: log, Panel: a.panelAt}
	box.Names = a.Sites
	a.reached.st, a.reached.log = st, log
	a.reached.apps = func(host string) bool { _, ok := a.Sites.App(host); return ok }
	eng.SetPublicURL(a.publicURL)
	ag.SetPublicURL(a.publicURL)
	return a, nil
}

// aboutApp is the title and description of a page of an app anyone may open.
func (a *App) aboutApp(ctx context.Context, id, path string) (name, description string) {
	app, err := a.Store.AppByID(ctx, id)
	if err != nil || app.Access != "public" {
		return "", ""
	}
	name, description = app.Name, app.Description
	for _, p := range app.Pages {
		if p.Path != path {
			continue
		}
		if p.Path != "" && p.Title != app.Name {
			name = p.Title + " · " + app.Name
		}
		if p.Summary != "" {
			description = p.Summary
		}
	}
	return name, description
}

// Run starts workers, triggers and the HTTP server until ctx is canceled.
func (a *App) Run(sig context.Context) error {
	// sig ends when the server is asked to stop. Its parts run on a context
	// of their own, so they keep working while it drains (see drain): the
	// schedules still queue their runs, requests are still answered.
	ctx, stopAll := context.WithCancel(context.WithoutCancel(sig))
	defer stopAll()
	defer a.Store.Close()
	defer a.UserData.Close()
	spa, err := ui.NewSPA()
	if err != nil {
		return err
	}
	spa.About = a.aboutApp
	// The addresses come before the work: the links of the runs that waited
	// for this start name them.
	var certs *certReloader
	if a.Cfg.TLSCertFile != "" || a.Cfg.TLSKeyFile != "" {
		if certs, err = newCertReloader(a.Cfg.TLSCertFile, a.Cfg.TLSKeyFile); err != nil {
			return err
		}
	}
	issued := a.openSites(certs)
	if err := a.Sites.Reload(ctx); err != nil {
		a.Log.Warn("the addresses of the apps could not be read", "error", err)
	}
	engCtx, stopEngine := context.WithCancel(context.Background())
	a.Engine.Start(engCtx)
	if a.Cfg.WorkerMode == "process" {
		if err := a.startWorkerRole(engCtx); err != nil {
			a.Log.Warn("the worker process could not be started; every step runs in the server", "error", err)
		}
	}
	if a.Cfg.AssistantMode == "process" {
		if err := a.startAssistantRole(engCtx); err != nil {
			a.Log.Warn("the assistant process could not be started; the assistant runs in the server", "error", err)
		}
	}
	// Turns a previous process left running are closed, with the reason
	// (here and not in New: only the process that serves may say so).
	if n, err := a.Store.InterruptAgentTurns(ctx); err != nil {
		a.Log.Warn("closing the assistant's interrupted turns", "error", err)
	} else if n > 0 {
		a.Log.Info("the assistant's turns interrupted by the restart were closed", "turns", n)
	}
	a.readyModules(ctx)
	if err := a.Scheduler.Start(ctx); err != nil {
		stopEngine()
		return fmt.Errorf("start scheduler: %w", err)
	}
	go a.maintenance(ctx)
	// What an administrator chose in the panel wins over the configuration
	// file, which only gives the values a new server starts with.
	schedule := a.Cfg.BackupSchedule
	if raw, err := a.Store.Setting(ctx, backupSetting); err == nil {
		var set backup.Settings
		if json.Unmarshal([]byte(raw), &set) == nil && set.Validate() == nil {
			schedule, a.Backups.Keep, a.Backups.KeepDays = set.Schedule, set.Keep, set.KeepDays
		}
	}
	a.Backups.Persist = func(ctx context.Context, set backup.Settings) error {
		raw, err := json.Marshal(set)
		if err != nil {
			return err
		}
		return a.Store.SetSetting(ctx, backupSetting, string(raw))
	}
	if err := a.Backups.Start(schedule); err != nil {
		a.Log.Warn("backups are not scheduled", "error", err)
	}
	defer a.Backups.Stop()

	closing := make(chan struct{})
	var manifests *autodeploy.Watcher
	var apiSrv *api.Server
	if a.Cfg.ManifestsDir != "" {
		manifests = &autodeploy.Watcher{Dir: a.Cfg.ManifestsDir, Log: a.Log, Workspaces: a.Store.AllWorkspaces,
			Apply: func(ctx context.Context, ws domain.Workspace, data []byte) (string, error) {
				return applyManifest(ctx, a.Store, apiSrv, ws, data)
			}}
	}
	updates := a.updates(ctx)
	autoUpdate := a.autoUpdates(ctx, updates)
	apiSrv = api.New(api.Deps{Store: a.Store, Engine: a.Engine, Agent: a.Agent, Rooms: a.Rooms, LLM: a.LLM, Scheduler: a.Scheduler,
		Bus: a.Bus, Vault: a.Vault, Log: a.Log, SecureCookies: a.Cfg.SecureCookies, PanelHost: a.Sites.PublicHost, Reached: a.reached.note,
		SecurePanel: securePanel(a.Cfg), TrustedProxies: a.Cfg.TrustedProxies, Version: Version, SPA: spa,
		Sites: a.Sites, Box: a.Box, Docker: a.dockerAnswers, Modules: a.Modules, OAuth: a.OAuth, UserData: a.UserData,
		Media:   &media.Library{Dir: filepath.Join(a.Cfg.DataDir, "media"), Records: a.Store},
		Closing: closing, Updates: updates, AutoUpdate: autoUpdate, Backups: a.Backups, Manifests: manifests, MCP: a.Cfg.MCPEnabled, MCPOrigins: a.Cfg.MCPAllowedOrigins,
		LegalOperator: a.Cfg.LegalOperator, LegalContact: a.Cfg.LegalContact, Paused: a.Cfg.Paused})
	a.Sites.Page = func(w http.ResponseWriter, r *http.Request, appID string) {
		apiSrv.PageHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { spa.ServeApp(w, r, appID) })).ServeHTTP(w, r)
	}
	// The visitor's address (from a trusted proxy's X-Forwarded-For) is known
	// before anything answers. The apps answer at their own addresses at every
	// port, so a server behind a proxy, or in a capibox, needs no other.
	handler := apiSrv.RealIP(a.Sites.Wrap(apiSrv.Handler()))
	a.files.serve(apiSrv) // after Handler: both apply files through the API
	if manifests != nil && !a.Cfg.Paused {
		go manifests.Run(ctx)
	}
	go a.keepCtlFile(ctx, certs != nil)
	public, err := a.publicServers(handler)
	if err != nil {
		stopEngine()
		return err
	}
	if issued != nil {
		go issued.Run(ctx)
	}
	if !a.Cfg.Paused { // a copy of a server leaves the names to the real one
		go a.Sites.Again(ctx)
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort(a.Cfg.Address, a.Cfg.Port),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	mainLn, err := listen(srv.Addr, a.Log)
	if err != nil {
		stopEngine()
		return fmt.Errorf("listen on %s: %w", srv.Addr, err)
	}
	refuseInherited(ctx, a.Log)
	scheme := "http://"
	if certs != nil {
		srv.TLSConfig, scheme = certs.config(), "https://"
	}
	errCh := make(chan error, 1)
	go func() {
		a.Log.Info("capiflow is running", "url", scheme+srv.Addr, "database", a.Store.Driver(), "config", a.Cfg.File, "version", Version)
		var err error
		if certs != nil {
			err = srv.ServeTLS(mainLn, "", "")
		} else {
			err = srv.Serve(mainLn)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case <-sig.Done():
	case err := <-errCh:
		stopEngine()
		return err
	}
	a.drain()
	stopAll()
	a.Log.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	close(closing)
	for _, p := range public {
		_ = p.Shutdown(shutCtx)
	}
	_ = srv.Shutdown(shutCtx)
	stopEngine()
	a.Engine.Stop()
	return nil
}

// dockerAnswers says whether the Docker of docker_host answers now: the
// setting has a value by itself, also on a computer without one.
func (a *App) dockerAnswers(ctx context.Context) bool {
	if a.docker == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := a.docker.Version(ctx)
	return err == nil
}

// updates returns the release checker, or nil when update checks are off. It
// looks for a new release shortly after start and then twice a day.
func (a *App) updates(ctx context.Context) *autoupdate.Checker {
	if !a.Cfg.UpdateCheck {
		return nil
	}
	k := &autoupdate.Checker{Client: update.Client(a.Cfg), Current: Version,
		RequestFile: a.Cfg.UpdateRequestFile, Every: 12 * time.Hour}
	go func() {
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				k.Refresh(ctx)
				if st := k.Status(ctx, false); st.Available {
					a.Log.Info("a new capiflow release is available", "current", Version, "latest", st.Latest.Version)
				}
				t.Reset(12 * time.Hour)
			}
		}
	}()
	return k
}

// autoUpdates installs new releases on its own when an administrator chose
// so (Settings > Server > Updates, or update.auto in the configuration). It takes the
// panel's path: a backup, then the request the root updater acts on. Nil
// when update checks are off.
func (a *App) autoUpdates(ctx context.Context, k *autoupdate.Checker) *autoupdate.Auto {
	if k == nil {
		return nil
	}
	au := &autoupdate.Auto{Source: k, Parse: domain.ParseSchedule, Defaults: autoupdate.AutoSettings{Mode: a.Cfg.UpdateAuto, Schedule: a.Cfg.UpdateAutoSchedule},
		Get: a.Store.Setting, Set: a.Store.SetSetting,
		Apply: func(ctx context.Context, version string) (string, error) {
			var backupFirst func(context.Context) (string, error)
			if a.Backups != nil {
				backupFirst = func(ctx context.Context) (string, error) {
					info, err := a.Backups.Create(ctx, "update")
					if errors.Is(err, backup.ErrBusy) {
						// someone else is backing up (a manual update, say): try again later
						err = fmt.Errorf("%w: %w", autoupdate.ErrBusy, err)
					}
					return info.Name, err
				}
			}
			return k.RequestWithBackup(ctx, version, backupFirst)
		},
		Audit: func(ctx context.Context, action, version string, details map[string]any) {
			a.Log.Info("automatic update", "action", action, "version", version)
			if err := a.Store.Audit(ctx, domain.AuditEvent{Actor: domain.ActorSystem, Action: action,
				Target: version, TargetName: version, Details: details}); err != nil {
				a.Log.Warn("audit failed", "error", err)
			}
		}}
	if _, err := au.Defaults.Normalize().Validate(au.Parse); err != nil {
		a.Log.Warn("update.auto / update.auto_schedule are not valid; only notifying", "error", err)
	}
	if !a.Cfg.Paused {
		go au.Run(ctx)
	}
	return au
}

func (a *App) maintenance(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	retention := time.Duration(a.Cfg.ExecRetentionDays) * 24 * time.Hour
	for {
		_ = a.Store.PurgeExpiredSessions(ctx)
		if err := a.Store.PurgeExecutions(ctx, time.Now().Add(-retention)); err != nil {
			a.Log.Warn("purge executions", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// backupSetting is the instance setting holding the backup schedule and
// retention chosen in the panel.
const backupSetting = "backup"

// drain is the first part of stopping: the engine starts no more
// executions (what arrives stays queued for the next start) and the server
// waits for the executions and assistant answers under way, up to
// exec.drain_timeout, while it goes on answering requests. A restart or an
// update then cuts nothing short that could finish in that time. A second
// signal, or an administrator's "restart now" (POST /restart/now), ends
// the wait at once.
func (a *App) drain() {
	a.Engine.Drain()
	again := make(chan os.Signal, 1)
	signal.Notify(again, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(again)
	waitForWork(a.Log, a.Cfg.DrainTimeout, func() (int, int) { return a.Engine.Busy(), a.Agent.Answering() }, a.Engine, again)
}

// waitForWork waits until busy counts no executions and assistant answers,
// up to limit, or until a second signal (again) or an administrator
// (eng.WaitStopped) says not to wait.
func waitForWork(log *slog.Logger, limit time.Duration, busy func() (int, int), eng *engine.Engine, again <-chan os.Signal) {
	ex, conv := busy()
	if ex+conv == 0 || limit <= 0 {
		return
	}
	log.Info("stopping: waiting for running work to finish", "executions", ex, "conversations", conv, "limit", limit.String())
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	eng.WaitUntil(time.Now().Add(limit))
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-again:
			ex, conv = busy()
			log.Warn("stopping now: asked again", "executions cut", ex, "conversations cut", conv)
			return
		case <-eng.WaitStopped():
			ex, conv = busy()
			log.Warn("stopping now: an administrator asked not to wait", "executions cut", ex, "conversations cut", conv)
			return
		case <-ctx.Done():
			ex, conv = busy()
			log.Warn("stopping: the wait reached its limit", "executions cut", ex, "conversations cut", conv)
			return
		case <-t.C:
			if ex, conv = busy(); ex+conv == 0 {
				log.Info("stopping: nothing is running any more")
				return
			}
		}
	}
}

// ownSteps are the steps and connections that are part of the program.
func ownSteps() *nodes.Registry {
	reg := nodes.NewRegistry()
	reg.Register(core.All()...)
	reg.Register(native.All()...)
	reg.RegisterCredential(native.Credentials()...)
	reg.RegisterCredential(core.Credentials()...)
	return reg
}

// OwnNames are the module names taken by capiflow's own steps.
func OwnNames() map[string]bool { return ownNames(ownSteps()) }

// ownNames lists the first word of capiflow's own step and connection
// types (http, table, slack...): a module cannot be called one of them.
func ownNames(reg *nodes.Registry) map[string]bool {
	own := map[string]bool{}
	for _, d := range reg.List() {
		own[strings.SplitN(d.Type, ".", 2)[0]] = true
	}
	for _, c := range reg.Credentials() {
		own[strings.SplitN(c.Name, ".", 2)[0]] = true
	}
	return own
}
