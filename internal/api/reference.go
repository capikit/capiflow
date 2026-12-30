package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// The API reference: every route of /api/v1 with what it does and who may
// call it, served to signed-in users at GET /api/v1/reference (JSON, or
// Markdown with ?format=markdown) and printed by "capiflow api".
// TestReferenceCoversRoutes fails when a route is added without an entry
// here, or an entry outlives its route.

// endpoint documents one route. Access is who may call it: public, signedIn
// (any user or API key), agent (an API key with the mcp scope), turn (a token
// made for one turn of the assistant), person (a user signed in to the panel,
// not a key),
// administrator (of the server), or the workspace permission it needs (view, edit, manageConnections,
// manageMembers, manageWorkspace). Paths are relative to /api/v1.
type endpoint struct {
	Group   string `json:"group"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Access  string `json:"access"`
	Summary string `json:"summary"`
}

var reference = []endpoint{
	{"System", "GET", "/reference", "signedIn", "this reference (?format=markdown, ?q= to filter): {base, intro, endpoints, outside}; outside: the addresses that are not under the base, such as webhooks"},
	{"System", "GET", "/health", "public", "whether the server is up: {status}, \"draining\" while it finishes its work before a restart. Signed in, or asked on the server itself: also version, database and, while draining, running (executions still under way), answering (assistant answers under way) and until (when it stops waiting at the latest; POST /restart/now stops it at once). Without a session every other unknown or protected route answers 401 alike"},
	{"System", "GET", "/setup", "public", "whether the first administrator still has to be created, and who runs the server {legal: {operator, contact}}"},
	{"System", "POST", "/setup", "public", "create the first administrator"},
	{"System", "GET", "/update", "signedIn", "installed and latest release"},
	{"System", "POST", "/update", "signedIn", "install a newer release {version} (administrators; a person in the panel or an API key of capiflow that is not read-only, never MCP): a backup is made first and the server restarts"},
	{"System", "GET", "/update/releases", "signedIn", "the releases this server can install, newest first, and the one it runs {current, releases: [{version, name, notes, url, publishedAt}]}; ?refresh=1 looks again now (administrators)"},
	{"System", "GET", "/update/auto", "signedIn", "automatic updates: mode (notify | auto), schedule (a cron line, server-local), where the setting comes from (panel | config), whether this server can install on its own, the next planned check and the last automatic attempt (administrators)"},
	{"System", "POST", "/restart/now", "signedIn", "while the server is restarting (GET /health says draining), stop waiting for the executions and assistant answers still running: it stops now and they are cut; 409 when it is not restarting (administrators; a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"System", "PUT", "/update/auto", "signedIn", "only notify or install new releases automatically {mode: notify | auto, schedule: cron line of 5 fields, server-local}; wins over update.auto and update.auto_schedule (administrators; a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"System", "GET", "/schedule/next", "signedIn", "preview a cron line: the next times it comes in the server's local time {cron, next: [...]} (?cron=, ?n= 1 to 10, default 3; ?timezone=America/Sao_Paulo reads the line in that zone's clock); 400 with why when it does not parse"},
	{"System", "GET", "/manifests", "signedIn", "the manifests folder: files applied automatically when they change, and what each did (administrators)"},
	{"System", "GET", "/capibox", "administrator", "the capibox this server is linked to {url, workspace, container (capiflow's own there, when it runs in it), hasKey, from (panel | config | \"\": none), state (ok | error | off), version, message}, and code: where the steps in languages other than JavaScript run (capibox | docker | \"\": nowhere). A workspace with a capibox of its own (a connection) runs its code there"},
	{"System", "PUT", "/capibox", "administrator", "link the server to a capibox that answers, or change the link {url, apiKey (made there), workspace (by name; empty: the only one its key opens), container}: what is left out stays, and a new url needs its own apiKey; 409 when the link is in the server's settings. The addresses of the apps go with it (a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"System", "DELETE", "/capibox", "administrator", "end the link: what is in the capibox stays there; 409 when it is in the server's settings (a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"System", "POST", "/capibox/test", "administrator", "try a link without keeping it {url, apiKey, workspace}, or the one there is when they are left out; answers {version, workspace} (a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"System", "GET", "/audit", "signedIn", "what happened to the server itself: sign-ins, accounts, invites, modules, backups, updates (administrators; the filters of a workspace's audit log)"},
	{"System", "GET", "/backups", "signedIn", "backups of the whole server, the schedule, where they are kept and how full the disks are (administrators)"},
	{"System", "POST", "/backups", "signedIn", "start a backup now, in the background (GET /backups shows running and lastError): database, users' tables, pictures, certificates, modules (administrators)"},
	{"System", "PUT", "/backups/settings", "signedIn", "when backups are made and how long they are kept {schedule (cron; empty: off), keep (count; 0: no limit), keepDays (0: no limit)}; applies at once (administrators)"},
	{"System", "GET", "/backups/{name}", "signedIn", "download a backup (.tar.gz; administrators)"},
	{"System", "DELETE", "/backups/{name}", "signedIn", "delete a backup (administrators)"},
	{"System", "GET", "/users", "signedIn", "users of this server"},
	{"System", "POST", "/users", "person", "add a user (administrators)"},
	{"System", "GET", "/users/{uid}", "signedIn", "an account (by id or e-mail) and the workspaces it belongs to (administrators)"},
	{"System", "PATCH", "/users/{uid}", "signedIn", "change an account: name, email, disabled (it cannot sign in; its sessions and keys stop) and isAdmin (only a person signed in to the panel); a person, or an administrator's own key that is not read-only (administrators)"},
	{"System", "POST", "/users/{uid}/password", "person", "give an account a new password and sign it out everywhere (administrators)"},
	{"System", "POST", "/users/{uid}/signout", "signedIn", "end every session of an account and revoke its API keys; a person, or an administrator's own key that is not read-only (administrators)"},
	{"System", "GET", "/invites", "signedIn", "invites: single-use links that let a person create their own account (administrators)"},
	{"System", "POST", "/invites", "person", "create an invite; the answer has its link, shown this once (administrators)"},
	{"System", "DELETE", "/invites/{id}", "signedIn", "cancel an invite (administrators)"},
	{"System", "GET", "/invite/{token}", "public", "whether an invite link still works"},
	{"System", "POST", "/invite/{token}", "public", "create an account from an invite link and sign in"},
	{"Account", "GET", "/api-keys", "signedIn", "your API keys"},
	{"Account", "POST", "/api-keys", "person", "create an API key {name, scopes, readOnly}; the secret is shown once"},
	{"Account", "POST", "/cli-auth", "public", "a terminal asks to sign in (capiflow login URL): returns a code to show and a secret only it keeps"},
	{"Account", "POST", "/cli-auth/poll", "public", "the terminal asks whether its code was authorized; once, it receives its new API key"},
	{"Account", "GET", "/cli-auth/{code}", "person", "a terminal's waiting sign-in request, to show before answering"},
	{"Account", "POST", "/cli-auth/{code}", "person", "authorize (a new API key for the chosen workspace) or refuse a terminal's sign-in"},
	{"Account", "GET", "/oauth/requests/{id}", "person", "an agent's waiting MCP sign-in request, to show on the consent page: {clientName (what the agent says it is, unverified), redirectUri, redirectHost, loopback, expiresAt}"},
	{"Account", "POST", "/oauth/requests/{id}", "person", "allow {approve: true, workspace, readOnly} or refuse an agent's MCP sign-in; answers {status, redirect}, the address to send the browser back to the agent (with a single-use code, or error=access_denied). Never answered on its own"},
	{"Account", "DELETE", "/api-keys/{id}", "person", "revoke an API key (a key of MCP sign-in: its refresh token stops working too)"},
	{"Account", "POST", "/mcp", "agent", "MCP for external agents: API keys with the mcp scope, from Settings or from MCP sign-in; without one, 401 with WWW-Authenticate naming the metadata at /.well-known/oauth-protected-resource"},
	{"Account", "POST", "/mcp/agent", "turn", "tools of the built-in assistant for the coding tools that power it"},
	{"Account", "POST", "/auth/login", "public", "sign in; sets the session cookie"},
	{"Connections", "GET", "/oauth/callback", "public", "where an outside service sends the person back after they give a connection access (?state&code); single-use state, then a redirect to Connections"},
	{"Account", "POST", "/auth/logout", "signedIn", "sign out"},
	{"Account", "GET", "/auth/me", "signedIn", "the signed-in user and their workspaces; paused: true on a server where nothing starts by itself (its setting paused)"},
	{"Account", "PATCH", "/auth/me", "person", "change your name, language or password, or mark the first-visit tour as seen (welcomed)"},
	{"Workspaces", "GET", "/workspaces", "signedIn", "workspaces you belong to"},
	{"Workspaces", "POST", "/workspaces", "signedIn", "create a workspace {name}"},
	{"Workspaces", "GET", "/workspaces/{ws}", "view", "a workspace, your role in it and what it holds {contents: {projects, workflows, active (workflows that are on), tables, rows, apps, connections, providers, rooms, pictures, members, runs (executions that have not ended), answers (the assistant's, under way), manifests (files of the server's manifests folder applied to it)}}"},
	{"Workspaces", "PATCH", "/workspaces/{ws}", "manageWorkspace", "rename a workspace {name}"},
	{"Workspaces", "DELETE", "/workspaces/{ws}", "manageWorkspace", "delete a workspace with everything in it, for good (?name=: its exact name); 409 with what to do first while it has executions that have not ended, the assistant answering or files in the manifests folder (a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"Workspaces", "POST", "/workspaces/{ws}/owner", "manageWorkspace", "pass a workspace on to one of its admins {userId}: they become the owner and you an admin (a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"Workspaces", "POST", "/workspaces/{ws}/leave", "view", "leave a workspace; its owner passes it on first (a person in the panel or an API key of capiflow that is not read-only, never MCP)"},
	{"Workspaces", "GET", "/workspaces/{ws}/audit", "manageMembers", "audit log, newest first (?action= how an action starts, several with commas; ?actor=, ?workflowId=, ?projectId=, ?before=, ?limit=; ?format=csv)"},
	{"Workspaces", "GET", "/workspaces/{ws}/members", "view", "members and their roles"},
	{"Workspaces", "POST", "/workspaces/{ws}/members", "manageMembers", "add a member {email, role}"},
	{"Workspaces", "PATCH", "/workspaces/{ws}/members/{userId}", "manageMembers", "change a member's role"},
	{"Workspaces", "DELETE", "/workspaces/{ws}/members/{userId}", "manageMembers", "remove a member"},
	{"Catalog", "GET", "/credential-types", "signedIn", "kinds of connection and their fields"},
	{"Catalog", "GET", "/node-types", "signedIn", "every node type: parameters, ports, hints"},
	{"Catalog", "GET", "/provider-kinds", "signedIn", "kinds of AI provider: what each needs and, for the programs of a plan, whether it is installed and the command that signs it in (signIn)"},
	{"Modules", "GET", "/modules", "signedIn", "every official module, installed or not (installed), and the community modules installed"},
	{"Modules", "GET", "/modules/texts", "signedIn", "the translations modules bring, by English text (?locale=pt-BR or es)"},
	{"Modules", "GET", "/modules/{module}/icon", "signedIn", "a module's own logo, an SVG (?theme=dark for the dark theme's)"},
	{"Modules", "POST", "/modules", "person", "install the community module a preview showed {source, digest}: GitHub, GitLab or a .zip URL (administrators; the server must allow community modules)"},
	{"Modules", "POST", "/modules/preview", "person", "what a module is and where it reaches, without installing it {source}; answers its digest, and its description in the other languages it has (administrators)"},
	{"Modules", "GET", "/modules/options", "signedIn", "whether community modules may be installed {community}, and what went wrong with the list of official modules {problem}"},
	{"Modules", "PUT", "/modules/options", "person", "allow or stop installing community modules {community} (administrators); the installed ones keep working"},
	{"Modules", "DELETE", "/modules/{module}", "person", "remove a module (administrators); an official one only when no workflow or connection uses it"},
	{"Modules", "PUT", "/modules/{module}", "person", "install an official module, or its newest version (administrators); what is downloaded must be what the signed list says"},
	{"Modules", "POST", "/modules/{module}/rollback", "person", "go back to the version of a module from before its last update (administrators)"},
	{"Modules", "POST", "/modules/refresh", "person", "read the modules folder again and look up the list of official modules, now; answers the modules (administrators)"},
	{"AI providers", "GET", "/workspaces/{ws}/providers", "view", "AI providers of the workspace"},
	{"AI providers", "POST", "/workspaces/{ws}/providers", "manageWorkspace", "add a provider"},
	{"AI providers", "PATCH", "/workspaces/{ws}/providers/{id}", "manageWorkspace", "change a provider {name, baseUrl, defaultModel, apiKey}: baseUrl and defaultModel are replaced by what is sent; without apiKey the key it has stays"},
	{"AI providers", "DELETE", "/workspaces/{ws}/providers/{id}", "manageWorkspace", "remove a provider"},
	{"AI providers", "GET", "/workspaces/{ws}/providers/{id}/models", "view", "models the provider offers {models, default}; ?test=1, for one that was just saved, adds tested: all, address (the list is shown to anybody, so the key was not tried) or nothing (a tool of the server). 502 provider_error {problem, said (the provider's words)}, or no_model_list when the address has none"},
	{"Connections", "GET", "/workspaces/{ws}/credentials", "view", "connections (secrets are never returned)"},
	{"Connections", "POST", "/workspaces/{ws}/credentials", "edit", "create a connection {name, type, data}"},
	{"Connections", "GET", "/workspaces/{ws}/credentials/{id}", "view", "a connection without its secrets"},
	{"Connections", "POST", "/workspaces/{ws}/credentials/test", "edit", "try a connection that is not saved {type, data}: the server signs in and leaves, for the types with tests: true in GET /credential-types; {ok: true}, or an error with problem (login, address or empty)"},
	{"Connections", "POST", "/workspaces/{ws}/credentials/{id}/test", "edit", "try a saved connection; with {data}, as it would be after that change (manageConnections)"},
	{"Connections", "PATCH", "/workspaces/{ws}/credentials/{id}", "manageConnections", "change a connection"},
	{"Connections", "DELETE", "/workspaces/{ws}/credentials/{id}", "manageConnections", "delete a connection; when steps use it the answer names them, and ?confirm=1 deletes it all the same"},
	{"Connections", "POST", "/workspaces/{ws}/credentials/{id}/oauth/start", "manageConnections", "the address to open to connect the connection to an account {origin}; answers {url, redirectUri}"},
	{"Connections", "DELETE", "/workspaces/{ws}/credentials/{id}/oauth", "manageConnections", "forget the account's tokens"},
	{"Connections", "GET", "/workspaces/{ws}/capibox/{kind}", "view", "what a capibox has of a kind (container, job, build, volume, registry, domain or addresses) [{name, state, summary, reason, message}]: ?connection= is the id or the name of the workspace's connection to it, left out when there is only one"},
	{"Projects", "GET", "/workspaces/{ws}/projects", "view", "projects, each with how many workflows, folders, tables and apps it holds"},
	{"Projects", "POST", "/workspaces/{ws}/projects", "edit", "create a project"},
	{"Projects", "GET", "/workspaces/{ws}/projects/{pid}", "view", "a project with its folders and workflows, and counts {workflows, tables, apps}"},
	{"Projects", "PATCH", "/workspaces/{ws}/projects/{pid}", "edit", "rename a project"},
	{"Projects", "DELETE", "/workspaces/{ws}/projects/{pid}", "edit", "delete a project; refused while it holds workflows, tables or apps (move or delete them first); its folders go with it"},
	{"Projects", "GET", "/workspaces/{ws}/projects/{pid}/activity", "view", "recent activity in a project"},
	{"Projects", "POST", "/workspaces/{ws}/projects/{pid}/folders", "edit", "create a folder"},
	{"Projects", "PATCH", "/workspaces/{ws}/projects/{pid}/folders/{fid}", "edit", "rename or move a folder"},
	{"Projects", "DELETE", "/workspaces/{ws}/projects/{pid}/folders/{fid}", "edit", "delete an empty folder (no subfolders, workflows or tables)"},
	{"Workflows", "GET", "/workspaces/{ws}/workflows", "view", "workflows, each with its folderId (?projectId= for those of one project)"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows", "edit", "create a workflow {name, description, projectId, folderId, graph}"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows/apply", "edit", "create or update a workflow from its YAML (?dry_run=1: only check it and say what would change, field by field; ?publish=1: publish it too, when what runs is not what the file says (publishes in the answer); ?strict=1: warnings are errors, ?tables=a,b: tables that come with the same change)"},
	{"Workflows", "GET", "/workspaces/{ws}/workflows/{id}", "view", "a workflow with its draft graph"},
	{"Workflows", "GET", "/workspaces/{ws}/workflows/{id}/resources", "view", "what the workflow is tied to {tables, apps}: the tables its steps name, the apps whose blocks call it, and what the assistant created in its conversation; each {kind, name, id (apps), exists, rows (tables), via [steps|app|assistant], steps}"},
	{"Workflows", "PATCH", "/workspaces/{ws}/workflows/{id}", "edit", "rename, move or change settings"},
	{"Workflows", "DELETE", "/workspaces/{ws}/workflows/{id}", "edit", "delete a workflow, with its versions, its runs and its conversation"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows/{id}/activate", "edit", "switch triggers on or off"},
	{"Workflows", "GET", "/workspaces/{ws}/workflows/{id}/events", "view", "live events (server-sent events): runs, assistant"},
	{"Workflows", "GET", "/workspaces/{ws}/workflows/{id}/export", "view", "the workflow as YAML"},
	{"Workflows", "PUT", "/workspaces/{ws}/workflows/{id}/graph", "edit", "replace the draft graph {graph, revision}"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows/{id}/patch", "edit", "change the draft with patch operations {operations} (add_node, update_node, move_node, remove_node, connect, disconnect, add_note, update_note, remove_note, arrange: lay the whole graph out); with dryRun (and optionally graph) nothing is saved and the result is returned"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows/{id}/publish", "edit", "publish the draft as the running version {message, activate (default true: its triggers start it)}"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows/{id}/run", "edit", "test run the draft {startNode, upTo, triggerData, check}; startNode: the step to begin with, which goes on from what the steps before it gave the last time they ran; upTo: the last step to run, with what leads to it (both by id or name); check: change nothing, the execution then carries a plan"},
	{"Workflows", "GET", "/workspaces/{ws}/workflows/{id}/versions", "view", "published versions"},
	{"Workflows", "POST", "/workspaces/{ws}/workflows/{id}/versions/{vid}/restore", "edit", "make an old version the draft"},
	{"Assistant", "POST", "/workspaces/{ws}/interactions/{iid}", "edit", "answer an assistant request {approved, answers, message}"},
	{"Assistant", "GET", "/workspaces/{ws}/workflows/{id}/conversation/context", "view", "how full the model's context window is (?providerId=, ?model=); 204 without an AI provider"},
	{"Assistant", "GET", "/workspaces/{ws}/workflows/{id}/conversation", "view", "the assistant conversation, whether it is busy, what it waits on, why its last turn failed (lastError) and its last turns (turns: when each began and ended, how, and why)"},
	{"Assistant", "POST", "/workspaces/{ws}/workflows/{id}/conversation/clear", "edit", "forget the conversation"},
	{"Assistant", "POST", "/workspaces/{ws}/workflows/{id}/conversation/compact", "edit", "summarise older messages for the model {focus, providerId, model}"},
	{"Assistant", "POST", "/workspaces/{ws}/workflows/{id}/conversation/messages", "edit", "send a message {text, mode, providerId, model, effort, subagents, timezone (yours, as America/Sao_Paulo: \"at 8\" is your 8 o'clock)}; replaceFrom (the id of an earlier message of yours) first removes that message and what followed: an edited message, or an answer asked for again"},
	{"Assistant", "POST", "/workspaces/{ws}/workflows/{id}/conversation/stop", "edit", "stop the current answer"},
	{"Assistant", "GET", "/workspaces/{ws}/assistant/conversation", "view", "your conversation with the workspace assistant (the one opened from any screen but a workflow's editor; it belongs to no workflow: it makes new ones and opens the one it is to change): messages, busy, pending, lastError, turns"},
	{"Assistant", "GET", "/workspaces/{ws}/assistant/conversation/context", "view", "how full the model's context window is in the workspace assistant's conversation (?providerId=, ?model=)"},
	{"Assistant", "POST", "/workspaces/{ws}/assistant/conversation/messages", "edit", "send a message to the workspace assistant {text, mode, providerId, model, effort, subagents, timezone, replaceFrom, page {kind, id, name, path}: the screen you write from, so \"this app\" means the open one}"},
	{"Assistant", "POST", "/workspaces/{ws}/assistant/conversation/stop", "edit", "stop the workspace assistant's current answer"},
	{"Assistant", "POST", "/workspaces/{ws}/assistant/conversation/clear", "edit", "forget your conversation with the workspace assistant"},
	{"Assistant", "POST", "/workspaces/{ws}/assistant/conversation/compact", "edit", "summarise the workspace assistant's older messages {focus, providerId, model}"},
	{"Assistant", "GET", "/workspaces/{ws}/assistant/events", "view", "server-sent events of your workspace assistant conversation (agent.*); only yours: its questions and approvals are answered by you or an administrator"},
	{"Rooms", "GET", "/workspaces/{ws}/rooms", "view", "agent rooms of the workspace, newest change first, with their agents' names and whether a round runs, and for a workflow's room its workflow (?project=ID|none, ?workflow=ID: that workflow's room)"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms", "edit", "create a room {name, projectId, plainCalls (everyone | nobody: who answers a message without @), participants: [{name, providerId, model, instruction}]}; whoever creates it manages it. With workflowId it opens that workflow's own room (one per workflow, named after it, in its project): the existing one (200) or a new one (201); its tasks work on that workflow"},
	{"Rooms", "GET", "/workspaces/{ws}/rooms/{rid}", "view", "a room: its agents, tasks, decisions, the providers that receive its content (remote or local), whether a round runs, the approvals running tasks wait on, and what the caller may do (canPost, canManage)"},
	{"Rooms", "PATCH", "/workspaces/{ws}/rooms/{rid}", "edit", "rename a room or change {projectId, plainCalls} (the room's creator or a workspace administrator)"},
	{"Rooms", "DELETE", "/workspaces/{ws}/rooms/{rid}", "edit", "delete a room with its messages and tasks; a running round and running tasks stop (the room's creator or a workspace administrator)"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/participants", "edit", "add an agent {name (one word, called with @name), providerId, model, instruction}; 8 at most (the room's creator or a workspace administrator)"},
	{"Rooms", "PATCH", "/workspaces/{ws}/rooms/{rid}/participants/{pid}", "edit", "change an agent's name, provider, model, instruction or position (the room's creator or a workspace administrator)"},
	{"Rooms", "DELETE", "/workspaces/{ws}/rooms/{rid}/participants/{pid}", "edit", "remove an agent; its messages stay (the room's creator or a workspace administrator)"},
	{"Rooms", "GET", "/workspaces/{ws}/rooms/{rid}/messages", "view", "messages in order, the newest page (?limit= up to 500, default 100; ?before=SEQ for older ones) {messages, hasMore}; reading never starts a call"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/messages", "edit", "write in the room {text, replyTo, acknowledge}: @Name calls that agent, @all or @todos every agent, @person only highlights; replying to an agent's message calls that agent; a message without @ calls every agent once or nobody (plainCalls). Answers {message, answers}. 409 acknowledge {providers} until the providers it would call are confirmed with acknowledge: true; 409 while a round runs"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/messages/{mid}/retry", "edit", "try again one agent answer that failed or was stopped, with the context it had {acknowledge}"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/messages/{mid}/decision", "edit", "mark or unmark a message as a decision {decision}: decisions are pinned and given to every agent first"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/comment", "edit", "one round in which every agent comments on the latest proposals, once each {acknowledge}"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/stop", "edit", "stop the running round: finished answers stay, the rest are marked stopped {stopped}"},
	{"Rooms", "GET", "/workspaces/{ws}/rooms/{rid}/tasks", "view", "the room's tasks: assignee, scope, workflow, state (assigned, running, done, failed) and result message"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/tasks", "edit", "propose a task for one agent {assigneeId, scope, workflowId (default: a workflow room's workflow), messageId}; it runs nothing until approved"},
	{"Rooms", "POST", "/workspaces/{ws}/rooms/{rid}/tasks/{tid}/approve", "edit", "approve a task: with a workflow, only the assignee runs it through the assistant in Ask mode, its approvals answerable only by the room's creator or an administrator, and its result comes back to the room; while another task works on the same workflow it waits as queued; without one it stays assigned (the room's creator or a workspace administrator)"},
	{"Rooms", "GET", "/workspaces/{ws}/rooms/{rid}/events", "view", "the room's live events (SSE): room.message, room.delta, room.round, room.task, room.updated, room.participants, room.deleted, and agent.interaction of running tasks"},
	{"Executions", "GET", "/workspaces/{ws}/executions", "view", "runs (filter by workflow and status)"},
	{"Executions", "GET", "/workspaces/{ws}/executions/events", "view", "server-sent events of the workspace's runs, whichever workflow they are of: execution.changed {executionId, workflowId, status} when one is queued, begins, waits or ends"},
	{"Executions", "GET", "/workspaces/{ws}/executions/{id}", "view", "a run with each step's data; times are UTC. The addresses that answer its pauses come whole only to callers who may answer them (edit, and not a read-only key)"},
	{"Executions", "POST", "/workspaces/{ws}/executions/{id}/stop", "edit", "stop a run"},
	{"Executions", "GET", "/workspaces/{ws}/waits", "view", "paused runs: approvals, waits for a call or a date (?execution= for one run); links: the addresses that answer them, for callers who may (edit, and not a read-only key)"},
	{"Executions", "POST", "/workspaces/{ws}/waits/{wid}", "edit", "answer an approval or resume a wait"},
	{"Data", "GET", "/workspaces/{ws}/tables", "view", "tables, with the projectId and folderId each sits in (\"\" for none); ?project=ID|NAME keeps one project's, ?project=none those in no project"},
	{"Data", "POST", "/workspaces/{ws}/tables", "edit", "create a table: {name, columns, projectId?, folderId?} (no project when projectId is empty; the folder must be of that project). Names stay unique in the workspace"},
	{"Data", "GET", "/workspaces/{ws}/tables/{table}", "view", "a table's columns, projectId and folderId"},
	{"Data", "PATCH", "/workspaces/{ws}/tables/{table}", "edit", "change columns ({add, rename, drop}) or move the table ({projectId, folderId}: \"\" for no project or the project root; a new project without folderId puts it at its root). Steps and apps keep finding it by name"},
	{"Data", "DELETE", "/workspaces/{ws}/tables/{table}", "edit", "delete a table and its rows"},
	{"Data", "GET", "/workspaces/{ws}/tables/{table}/export.csv", "view", "rows as CSV; for a spreadsheet program: ?separator=semicolon (decimals then have a comma) or tab, ?bom=1 writes the byte-order mark, ?tz=America/Sao_Paulo writes dates on that clock"},
	{"Data", "GET", "/workspaces/{ws}/tables/{table}/uses", "view", "the workflows and apps that name the table {workflows: [{id, name, steps}], apps: [{id, name}]}; ?column= only those that also mention that column"},
	{"Data", "POST", "/workspaces/{ws}/tables/{table}/import", "edit", "import the rows of a CSV file, whose first line names the columns (values apart by commas, semicolons or tabs); a new column gets the type its values have, or the one of ?type=code:text (repeat); ?create=1 makes a missing table, in the project of ?projectId= and ?folderId=; ?tz=America/Sao_Paulo is the time zone of times written without one"},
	{"Data", "POST", "/workspaces/{ws}/tables/{table}/query", "view", "query rows"},
	{"Data", "GET", "/workspaces/{ws}/tables/{table}/rows", "view", "rows (?where= filters as JSON, ?search= words found in any column, ?sort=, ?limit=, ?offset=)"},
	{"Data", "POST", "/workspaces/{ws}/tables/{table}/rows", "edit", "insert rows"},
	{"Data", "PATCH", "/workspaces/{ws}/tables/{table}/rows/{rid}", "edit", "change a row"},
	{"Data", "DELETE", "/workspaces/{ws}/tables/{table}/rows/{rid}", "edit", "delete a row"},
	{"Apps", "GET", "/workspaces/{ws}/apps", "view", "apps, each with its projectId (\"\" for none); ?project=ID|NAME keeps one project's, ?project=none those in no project"},
	{"Apps", "POST", "/workspaces/{ws}/apps", "edit", "create an app (projectId: a project of the workspace, or none when empty; domain: an address of its own, as in PUT .../address)"},
	{"Apps", "GET", "/workspaces/{ws}/apps/{app}", "view", "an app with its pages and blocks; with an address of its own, that is domain, and url where people open it"},
	{"Apps", "PUT", "/workspaces/{ws}/apps/{app}", "edit", "replace an app (an empty projectId keeps its project; domain left out keeps its address, \"\" takes it away)"},
	{"Apps", "GET", "/workspaces/{ws}/apps/{app}/address", "view", "the address of its own that an app has {domain, url (where people open it), state (ok | waiting: its certificate is being asked for | error | off: it has none), message (what is missing), https: who does it (own | capibox | proxy)}"},
	{"Apps", "PUT", "/workspaces/{ws}/apps/{app}/address", "edit", "give an app an address of its own {domain: shop.example.com}; \"\" takes it away. An address is of one app of the server"},
	{"Apps", "POST", "/workspaces/{ws}/apps/{app}/move", "edit", "move an app to another project {projectId} (\"\" for no project); its address and slug stay"},
	{"Apps", "POST", "/workspaces/{ws}/apps/{app}/preview", "view", "what a page shows before it is saved: {block, filters} answers as the data of a block of the app (with ?f.<filterId>=value and ?tz= as there), {filter} answers the choices of a select filter; it saves nothing"},
	{"Apps", "DELETE", "/workspaces/{ws}/apps/{app}", "edit", "delete an app, with its versions, its personal links and its address"},
	{"Apps", "GET", "/workspaces/{ws}/apps/{app}/versions", "view", "the versions kept of an app, newest first: {number, source, actorName, changes, current, createdAt, updatedAt}. Saves of one person, the same way, minutes apart are one version; the last 30 are kept, fewer of a very large app"},
	{"Apps", "GET", "/workspaces/{ws}/apps/{app}/versions/{version}", "view", "a version of an app by its number, with the whole app as it was (app)"},
	{"Apps", "POST", "/workspaces/{ws}/apps/{app}/versions/{version}/restore", "edit", "make the app what it was in a version, as a new version; its address, short name, project and who can open it stay. Answers the app"},
	{"Apps", "GET", "/workspaces/{ws}/apps/{app}/links", "edit", "personal links to a restricted app (who each is for, when it was last used; never the key)"},
	{"Apps", "POST", "/workspaces/{ws}/apps/{app}/links", "edit", "make a personal link {label}: answers {link, key, path} and, when the app has an address of its own, the whole address there (url); the only time the key is shown"},
	{"Apps", "DELETE", "/workspaces/{ws}/apps/{app}/links/{link}", "edit", "take a personal link back"},
	{"Apps", "GET", "/workspaces/{ws}/media", "view", "pictures uploaded for the workspace's apps; each has the url to use in a block"},
	{"Apps", "POST", "/workspaces/{ws}/media", "edit", "upload a picture: multipart form, field file (PNG, JPEG, GIF or WebP, up to 10 MB)"},
	{"Apps", "DELETE", "/workspaces/{ws}/media/{id}", "edit", "delete a picture"},
	{"Apps", "GET", "/media/{id}", "public", "a picture's file, for anyone who has its address"},
	{"App visitors", "GET", "/apps/{app}", "public", "an app as its visitors see it: what its pages are drawn from; who may edit it gets the pages as they were saved"},
	{"App visitors", "GET", "/apps/{app}/manifest.webmanifest", "public", "what a phone reads to keep the app on its home screen: its name, its icon and the address it opens"},
	{"App visitors", "POST", "/apps/{app}/enter", "public", "open a restricted app with the key of a personal link {key}: sets a cookie for this app on this address"},
	{"App visitors", "GET", "/apps/{app}/blocks/{block}/data", "public", "data of an app block; ?f.<filterId>=value narrows it with the page's filters, ?tz=America/Sao_Paulo is the visitor's time zone for the periods"},
	{"App visitors", "GET", "/apps/{app}/filters/{filter}/options", "public", "choices of a select filter of an app page"},
	{"App visitors", "GET", "/apps/{app}/blocks/{block}/file", "public", "a file shown by an app block (video: ?row=<id> plays a row of its list, ?download=1 sends it as an attachment when the block offers downloads)"},
	{"App visitors", "POST", "/apps/{app}/blocks/{block}/press", "public", "press an app button (runs its workflow); 202 with running: true when the run goes on after the answer"},
	{"App visitors", "POST", "/apps/{app}/blocks/{block}/submit", "public", "send an app form; 202 with running: true when its workflow goes on after the answer"},
	{"App visitors", "POST", "/apps/{app}/blocks/{block}/rows", "public", "add a row through an editable table block {values}: workspace members only, when the block allows add"},
	{"App visitors", "PATCH", "/apps/{app}/blocks/{block}/rows/{row}", "public", "change a row an editable table block shows {values}, only its columns: members only, when the block allows edit"},
	{"App visitors", "DELETE", "/apps/{app}/blocks/{block}/rows/{row}", "public", "delete a row an editable table block shows: members only, when the block allows remove"},
	{"Forms and approvals", "GET", "/approvals/{exec}/{token}", "public", "an approval page"},
	{"Forms and approvals", "POST", "/approvals/{exec}/{token}", "public", "approve or reject"},
	{"Forms and approvals", "GET", "/forms/*", "public", "a hosted form"},
	{"Forms and approvals", "POST", "/forms/*", "public", "send a hosted form (starts its workflow)"},
}

var referenceIntro = `Base path: /api/v1. Send a session cookie (the panel) or an API key
as "Authorization: Bearer <key>". Bodies and answers are JSON. Workspace
routes start with /workspaces/{ws}, where {ws} is the workspace id. Errors
come as {"error": {"code": "invalid|not_found|conflict|forbidden|unauthorized|internal",
"message": "...", "field": "..."}}; field names the parameter at fault.

Access: public (no sign-in), signedIn (any user or API key), agent (an API key
with the mcp scope), turn (a token made for one turn of the assistant), person (a user
signed in to the panel; API keys are refused), or the workspace permission
the route needs: view (every role), edit (editor, admin, owner),
manageConnections and manageMembers (admin, owner), manageWorkspace (owner);
administrator is an administrator of the whole server.

Other entry points, outside /api/v1:` + entryPointsText()

// entryPoint documents a route outside /api/v1. TestReferenceCoversRoutes
// checks these too.
type entryPoint struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Summary string `json:"summary"`
}

var entryPoints = []entryPoint{
	{"*", "/webhook/*", "workflow webhooks: the address that starts a published workflow whose first step is a webhook, at the path the step gives"},
	{"*", "/webhook-test/*", "workflow webhooks of a draft, while the editor waits for a test call"},
	{"*", "/webhook-resume/{exec}/{token}", "resume a waiting run"},
	{"*", "/hooks/m/{wf}", "a module trigger's address for an active workflow: GET answers the service's subscription handshake, POST takes signed deliveries (1 MB, rate-limited, deduplicated); one run per event"},
	{"*", "/hooks/m/{wf}/{node}", "the same for one trigger step, when a workflow has several"},
	{"GET", "/.well-known/oauth-protected-resource", "MCP sign-in: protected resource metadata (RFC 9728) of /api/v1/mcp"},
	{"GET", "/.well-known/oauth-protected-resource/api/v1/mcp", "the same, at the address made from /api/v1/mcp"},
	{"GET", "/.well-known/oauth-authorization-server", "MCP sign-in: authorization server metadata (RFC 8414)"},
	{"*", "/.well-known/*", "anything else there: 404"},
	{"POST", "/oauth/register", "MCP sign-in: an agent registers itself (RFC 7591; public clients, redirect to loopback http or https; rate-limited)"},
	{"GET", "/oauth/authorize", "MCP sign-in: authorization request (code, PKCE S256, state, resource); sends the browser to the consent page"},
	{"POST", "/oauth/token", "MCP sign-in: a code or refresh token for a key of the mcp scope (form-encoded)"},
}

func entryPointsText() string {
	var b strings.Builder
	for _, e := range entryPoints {
		fmt.Fprintf(&b, "\n- %s %s: %s", e.Method, e.Path, e.Summary)
	}
	return b.String()
}

func (s *Server) apiReference(w http.ResponseWriter, r *http.Request) {
	list := reference
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
		list = nil
		for _, e := range reference {
			if strings.Contains(strings.ToLower(e.Group+" "+e.Method+" "+e.Path+" "+e.Summary), q) {
				list = append(list, e)
			}
		}
	}
	if r.URL.Query().Get("format") == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(referenceMarkdown(list)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"base": "/api/v1", "intro": referenceIntro, "endpoints": list, "outside": entryPoints})
}

func referenceMarkdown(list []endpoint) string {
	var b strings.Builder
	b.WriteString("# capiflow REST API\n\n" + referenceIntro + "\n")
	group := ""
	for _, e := range list {
		if e.Group != group {
			group = e.Group
			fmt.Fprintf(&b, "\n## %s\n\n| Method | Path | Access | What it does |\n|---|---|---|---|\n", group)
		}
		fmt.Fprintf(&b, "| %s | `%s` | %s | %s |\n", e.Method, e.Path, e.Access, strings.ReplaceAll(e.Summary, "|", "\\|"))
	}
	return b.String()
}

// routesOf lists the method and path (relative to /api/v1) of every API route.
func routesOf(h http.Handler) []string {
	var out []string
	routes, ok := h.(chi.Routes)
	if !ok {
		return nil
	}
	_ = chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if p, ok := strings.CutPrefix(route, "/api/v1"); ok && method != "HEAD" && method != "OPTIONS" && method != "CONNECT" && method != "TRACE" {
			if p = strings.TrimSuffix(p, "/"); p == "" {
				p = "/"
			}
			// The MCP addresses take POST only, and say so (405) themselves.
			if (p == "/mcp" || strings.HasPrefix(p, "/mcp/")) && method != "POST" {
				return nil
			}
			out = append(out, method+" "+p)
		}
		return nil
	})
	return out
}
