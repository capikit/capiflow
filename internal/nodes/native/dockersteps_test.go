package native

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/containers"
)

// dockerd answers as a Docker daemon does, and keeps what it is told to make.
type dockerd struct {
	mu       sync.Mutex
	images   map[string]string // the ID of each name
	boxes    map[string]*dockerBox
	networks map[string][]string // the containers in each one
	volumes  map[string]bool
	pulled   []string
	broken   atomic.Bool // answers every request with an error
}

type dockerBox struct {
	Image, ImageID string
	Env, Cmd       []string
	Labels         map[string]string
	HostConfig     struct {
		NetworkMode  string
		Memory       int64
		NanoCpus     int64
		PortBindings map[string][]map[string]string
		Mounts       []map[string]any
	}
	running bool
}

func newDockerd(t *testing.T) (*dockerd, *containers.Client) {
	t.Helper()
	d := &dockerd{images: map[string]string{}, boxes: map[string]*dockerBox{}, networks: map[string][]string{}, volumes: map[string]bool{}}
	mux := http.NewServeMux()
	on := func(pattern string, answer func(r *http.Request) any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			defer d.mu.Unlock()
			switch a := answer(r).(type) {
			case nil:
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"message":"no such thing"}`)
			case error:
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(map[string]string{"message": a.Error()})
			case string:
				io.WriteString(w, a)
			default:
				json.NewEncoder(w).Encode(a)
			}
		})
	}
	const done = ""

	on("GET /images/json", func(*http.Request) any {
		list := []any{}
		for _, name := range slices.Sorted(maps.Keys(d.images)) {
			list = append(list, map[string]any{"Id": d.images[name], "RepoTags": []string{name}, "Size": 3 << 20})
		}
		return list
	})
	on("GET /images/{name...}", func(r *http.Request) any {
		if id := d.images[strings.TrimSuffix(r.PathValue("name"), "/json")]; id != "" {
			return map[string]any{"Id": id}
		}
		return nil
	})
	on("POST /images/create", func(r *http.Request) any {
		name := r.FormValue("fromImage") + ":" + r.FormValue("tag")
		if strings.HasPrefix(name, "missing") {
			return nil
		}
		d.pulled = append(d.pulled, strings.TrimSpace(name+" "+r.Header.Get("X-Registry-Auth")))
		if d.images[name] == "" {
			d.images[name] = "sha256:" + name
		}
		return `{"status":"done"}`
	})
	on("DELETE /images/{name...}", func(r *http.Request) any {
		if d.images[r.PathValue("name")] == "" {
			return nil
		}
		delete(d.images, r.PathValue("name"))
		return []any{}
	})

	on("GET /containers/json", func(r *http.Request) any {
		list := []any{}
		for name, b := range d.boxes {
			mine := !strings.Contains(r.FormValue("filters"), domain.LabelManaged) || b.Labels[domain.LabelManaged] == "true"
			if mine && (b.running || r.FormValue("all") == "1") {
				list = append(list, map[string]any{"Id": "id-" + name, "Names": []string{"/" + name}, "Image": b.Image, "Labels": b.Labels})
			}
		}
		return list
	})
	on("POST /containers/create", func(r *http.Request) any {
		b := &dockerBox{}
		if err := json.NewDecoder(r.Body).Decode(b); err != nil {
			return err
		}
		if b.ImageID = d.images[b.Image]; b.ImageID == "" {
			return nil
		}
		d.boxes[r.FormValue("name")] = b
		return map[string]string{"Id": "id-" + r.FormValue("name")}
	})
	box := func(pattern string, answer func(name string, b *dockerBox) any) {
		on(pattern, func(r *http.Request) any {
			name := strings.TrimPrefix(r.PathValue("id"), "id-")
			if b := d.boxes[name]; b != nil {
				return answer(name, b)
			}
			return nil
		})
	}
	turn := func(running bool) func(string, *dockerBox) any {
		return func(_ string, b *dockerBox) any { b.running = running; return done }
	}
	box("GET /containers/{id}/json", func(name string, b *dockerBox) any {
		return map[string]any{"Id": "id-" + name, "Name": "/" + name, "Image": b.ImageID, "State": map[string]any{"Running": b.running},
			"Config": map[string]any{"Image": b.Image, "Env": b.Env, "Labels": b.Labels}}
	})
	box("POST /containers/{id}/start", turn(true))
	box("POST /containers/{id}/restart", turn(true))
	box("POST /containers/{id}/stop", turn(false))
	box("DELETE /containers/{id}", func(name string, _ *dockerBox) any { delete(d.boxes, name); return done })
	box("GET /containers/{id}/logs", func(string, *dockerBox) any { return dockerSaid(1, "ready\n") + dockerSaid(2, "slow\n") })
	box("POST /containers/{id}/exec", func(string, *dockerBox) any { return map[string]string{"Id": "e"} })
	on("POST /exec/e/start", func(*http.Request) any { return dockerSaid(2, "no room") })
	on("GET /exec/e/json", func(*http.Request) any { return map[string]int{"ExitCode": 3} })

	on("GET /networks", func(*http.Request) any {
		list := []any{}
		for _, name := range slices.Sorted(maps.Keys(d.networks)) {
			list = append(list, map[string]string{"Name": name})
		}
		return list
	})
	on("POST /networks/create", func(r *http.Request) any {
		var n struct{ Name string }
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			return err
		}
		d.networks[n.Name] = []string{}
		return map[string]string{"Id": n.Name}
	})
	network := func(pattern string, answer func(r *http.Request, name string) any) {
		on(pattern, func(r *http.Request) any {
			if _, there := d.networks[r.PathValue("name")]; !there {
				return nil
			}
			return answer(r, r.PathValue("name"))
		})
	}
	network("GET /networks/{name}", func(_ *http.Request, name string) any { return map[string]string{"Name": name} })
	network("DELETE /networks/{name}", func(_ *http.Request, name string) any { delete(d.networks, name); return done })
	network("POST /networks/{name}/connect", func(r *http.Request, name string) any {
		body, _ := io.ReadAll(r.Body)
		if slices.Contains(d.networks[name], string(body)) {
			return domain.Invalid("container", "it already exists in the network")
		}
		d.networks[name] = append(d.networks[name], string(body))
		return done
	})
	network("POST /networks/{name}/disconnect", func(_ *http.Request, name string) any { d.networks[name] = nil; return done })

	on("GET /volumes", func(*http.Request) any {
		list := []any{}
		for _, name := range slices.Sorted(maps.Keys(d.volumes)) {
			list = append(list, map[string]string{"Name": name})
		}
		return map[string]any{"Volumes": list}
	})
	on("POST /volumes/create", func(r *http.Request) any {
		var v struct{ Name string }
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
			return err
		}
		d.volumes[v.Name] = true
		return map[string]string{"Name": v.Name}
	})
	volume := func(pattern string, answer func(name string) any) {
		on(pattern, func(r *http.Request) any {
			if !d.volumes[r.PathValue("name")] {
				return nil
			}
			return answer(r.PathValue("name"))
		})
	}
	volume("GET /volumes/{name}", func(name string) any { return map[string]string{"Name": name} })
	volume("DELETE /volumes/{name}", func(name string) any { delete(d.volumes, name); return done })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.broken.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"message":"the disk is full"}`)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	cli, err := containers.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return d, cli
}

// dockerSaid is a piece of what a container wrote: 1 is its output, 2 its
// errors.
func dockerSaid(where byte, text string) string {
	return string([]byte{where, 0, 0, 0, 0, 0, 0, byte(len(text))}) + text
}

type dockerCtx struct {
	*boxCtx
	cli *containers.Client
}

func (c *dockerCtx) Docker() (*containers.Client, error) { return c.cli, nil }
func (c *dockerCtx) WorkflowID() string                  { return "wf" }

// use runs a step against the daemon, and says what it left in the activity.
func use(cli *containers.Client, n nodes.Node, params map[string]any) ([]domain.Item, string, error) {
	c := &dockerCtx{cli: cli, boxCtx: &boxCtx{cred: map[string]any{"username": "ana", "password": "p", "server": "registry.example.com"},
		fakeCtx: &fakeCtx{desc: n.Descriptor(), params: params, in: []domain.Item{{}}}}}
	res, err := n.Execute(c)
	return res["main"], strings.Join(c.audited, "\n"), err
}

func pairs(name, value string) []any { return []any{map[string]any{"name": name, "value": value}} }

func TestDockerContainerStep(t *testing.T) {
	d, cli := newDockerd(t)
	do := func(params map[string]any, action, audited string) domain.Item {
		t.Helper()
		out, log, err := use(cli, dockerContainer(), params)
		if err != nil || len(out) != 1 || out[0]["action"] != action || log != audited {
			t.Fatalf("%v: %v %q %v, want %s", params["operation"], out, log, err, action)
		}
		if changed := action != "unchanged" && action != "absent"; out[0]["changed"] != changed {
			t.Fatalf("%v: changed is %v", params["operation"], out[0]["changed"])
		}
		return out[0]
	}
	web := map[string]any{"name": " web ", "image": "ana/web:1", "command": `serve --name "the shop"`, "network": "shop",
		"env": pairs("MODE", "a"), "labels": pairs("team", "sales"), "memoryMb": 64.0, "cpus": 0.5,
		"ports":   []any{map[string]any{"container": 80.0, "host": 8080.0, "bind": "127.0.0.1"}},
		"volumes": []any{map[string]any{"source": "photos", "target": "/photos", "readOnly": true}}}
	of := func(op string) map[string]any { return map[string]any{"operation": op, "name": "web"} }

	do(web, "created", "docker.container.created web")
	b := d.boxes["web"]
	if b == nil || !b.running || !slices.Equal(b.Cmd, []string{"serve", "--name", "the shop"}) || !slices.Equal(b.Env, []string{"MODE=a"}) {
		t.Fatalf("made: %+v", b)
	}
	if h := b.HostConfig; h.NetworkMode != "shop" || h.Memory != 64<<20 || h.NanoCpus != 5e8 || h.PortBindings["80/tcp"][0]["HostPort"] != "8080" ||
		h.PortBindings["80/tcp"][0]["HostIp"] != "127.0.0.1" || len(h.Mounts) != 1 || h.Mounts[0]["Source"] != "photos" || h.Mounts[0]["ReadOnly"] != true {
		t.Errorf("made with: %+v", h)
	}
	if b.Labels["team"] != "sales" || b.Labels[domain.LabelWorkspace] != "ws" || b.Labels[domain.LabelWorkflow] != "wf" {
		t.Errorf("labels: %v", b.Labels)
	}
	if _, there := d.networks["shop"]; !there || !slices.Equal(d.pulled, []string{"ana/web:1"}) {
		t.Errorf("networks %v, pulled %q", d.networks, d.pulled)
	}

	// The same again changes nothing. What is different makes another one, and
	// so does a newer image with the same name.
	do(web, "unchanged", "")
	do(of("stop"), "stopped", "docker.container.stopped web")
	do(of("stop"), "unchanged", "")
	do(web, "started", "docker.container.started web")
	web["env"] = pairs("MODE", "b")
	do(web, "recreated", "docker.container.recreated web")
	web["pull"] = "always"
	do(web, "unchanged", "")
	d.images["ana/web:1"] = "sha256:newer"
	do(web, "recreated", "docker.container.recreated web")
	do(of("restart"), "restarted", "docker.container.restarted web")
	do(of("stop"), "stopped", "docker.container.stopped web")
	do(of("start"), "started", "docker.container.started web")

	if out, _, err := use(cli, dockerContainer(), of("get")); err != nil || out[0]["name"] != "web" || out[0]["running"] != true {
		t.Errorf("get: %v %v", out, err)
	}
	if out, _, err := use(cli, dockerContainer(), of("logs")); err != nil || out[0]["stdout"] != "ready\n" || out[0]["stderr"] != "slow\n" {
		t.Errorf("logs: %v %v", out, err)
	}

	// One that somebody else made is not listed, unless it is asked for, and is
	// never replaced.
	d.boxes["db"] = &dockerBox{Image: "postgres:17", running: true}
	if out, _, err := use(cli, dockerContainer(), map[string]any{"operation": "list"}); err != nil || len(out) != 1 || out[0]["name"] != "web" {
		t.Errorf("list: %v %v", out, err)
	}
	if out, _, err := use(cli, dockerContainer(), map[string]any{"operation": "list", "scope": "all"}); err != nil || len(out) != 2 {
		t.Errorf("list of all: %v %v", out, err)
	}
	_, _, err := use(cli, dockerContainer(), map[string]any{"name": "db", "image": "ana/web:1"})
	fails(t, "one of somebody else", err, "was not created by capiflow")

	do(of("remove"), "removed", "docker.container.removed web")
	do(of("remove"), "absent", "")
}

func TestDockerContainerStepRefuses(t *testing.T) {
	d, cli := newDockerd(t)
	for _, c := range []struct {
		want   string
		params map[string]any
	}{
		{"set the container name", map[string]any{"name": " "}},
		{"set the image", map[string]any{"name": "web", "image": " "}},
		{"needs a container port", map[string]any{"name": "web", "image": "a:1", "ports": []any{map[string]any{"host": 80.0}}}},
		{"needs a source and an absolute path", map[string]any{"name": "web", "image": "a:1", "volumes": []any{map[string]any{"source": "x", "target": "y"}}}},
		{"no such thing", map[string]any{"name": "web", "image": "missing:1"}},
		{"no such thing", map[string]any{"name": "web", "image": "missing:1", "pull": "always"}},
		{"no such thing", map[string]any{"name": "web", "image": "a:1", "pull": "never"}},
		{"no such thing", map[string]any{"name": "web", "operation": "start"}},
		{"no such thing", map[string]any{"name": "web", "operation": "get"}},
		{"no such thing", map[string]any{"name": "web", "operation": "logs"}},
		{`unknown operation "burn"`, map[string]any{"name": "web", "operation": "burn"}},
	} {
		_, _, err := use(cli, dockerContainer(), c.params)
		fails(t, fmt.Sprint(c.params), err, c.want)
	}
	d.broken.Store(true)
	for _, op := range []string{"run", "list", "get", "logs", "remove", "start", "stop", "restart"} {
		_, _, err := use(cli, dockerContainer(), map[string]any{"operation": op, "name": "web", "image": "a:1"})
		fails(t, op, err, "the disk is full")
	}
}

func TestDockerExecStep(t *testing.T) {
	d, cli := newDockerd(t)
	d.boxes["db"] = &dockerBox{running: true}
	params := map[string]any{"container": "db", "command": "dump"}
	_, log, err := use(cli, dockerExec(), params)
	fails(t, "a command that fails", err, "command exited with 3: no room")
	if log != "docker.container.exec db" {
		t.Errorf("activity: %q", log)
	}
	params["failOnError"] = false
	if out, _, err := use(cli, dockerExec(), params); err != nil || out[0]["exitCode"] != 3 || out[0]["stderr"] != "no room" {
		t.Errorf("the failure as a result: %v %v", out, err)
	}
	params["container"] = "gone"
	_, _, err = use(cli, dockerExec(), params)
	fails(t, "no container", err, "no such thing")
}

// The steps for images, networks and volumes make what is missing, and say
// that nothing changed when there is nothing to do.
func TestDockerImageNetworkAndVolumeSteps(t *testing.T) {
	d, cli := newDockerd(t)
	for _, c := range []struct {
		step    nodes.Node
		params  map[string]any
		key     string
		want    any
		audited string
	}{
		{dockerImage(), map[string]any{"image": "ana/web:2"}, "pulled", true, "docker.image.pulled ana/web:2"},
		{dockerImage(), map[string]any{"operation": "list"}, "id", "sha256:ana/web:2", ""},
		{dockerImage(), map[string]any{"operation": "remove", "image": "ana/web:2"}, "changed", true, "docker.image.removed ana/web:2"},
		{dockerImage(), map[string]any{"operation": "remove", "image": "ana/web:2"}, "changed", false, ""},
		{dockerNetwork(), map[string]any{"name": "shop"}, "changed", true, "docker.network.created shop"},
		{dockerNetwork(), map[string]any{"name": "shop"}, "changed", false, ""},
		{dockerNetwork(), map[string]any{"operation": "list"}, "name", "shop", ""},
		{dockerNetwork(), map[string]any{"operation": "connect", "name": "shop", "container": "web", "alias": "www"}, "changed", true, ""},
		{dockerNetwork(), map[string]any{"operation": "connect", "name": "shop", "container": "web", "alias": "www"}, "changed", false, ""},
		{dockerNetwork(), map[string]any{"operation": "disconnect", "name": "shop", "container": "web"}, "changed", true, ""},
		{dockerNetwork(), map[string]any{"operation": "remove", "name": "shop"}, "changed", true, "docker.network.removed shop"},
		{dockerNetwork(), map[string]any{"operation": "remove", "name": "shop"}, "changed", false, ""},
		{dockerVolume(), map[string]any{"name": "photos"}, "changed", true, "docker.volume.created photos"},
		{dockerVolume(), map[string]any{"name": "photos"}, "changed", false, ""},
		{dockerVolume(), map[string]any{"operation": "list"}, "name", "photos", ""},
		{dockerVolume(), map[string]any{"operation": "remove", "name": "photos"}, "changed", true, "docker.volume.removed photos"},
		{dockerVolume(), map[string]any{"operation": "remove", "name": "photos"}, "changed", false, ""},
	} {
		out, log, err := use(cli, c.step, c.params)
		if err != nil || len(out) != 1 || out[0][c.key] != c.want || log != c.audited {
			t.Errorf("%s %v: %v %q %v", c.step.Descriptor().Type, c.params, out, log, err)
		}
	}
	if len(d.pulled) != 1 || !strings.HasPrefix(d.pulled[0], "ana/web:2 ") {
		t.Errorf("the registry was asked without the connection: %q", d.pulled)
	}
	d.broken.Store(true)
	for _, n := range []nodes.Node{dockerImage(), dockerNetwork(), dockerVolume()} {
		what := n.Descriptor().Type
		_, _, err := use(cli, n, map[string]any{"name": " ", "image": " "})
		fails(t, what+" without a name", err, "set the ")
		for _, op := range []string{"list", "remove", ""} {
			params := map[string]any{"name": "x", "image": "x"}
			if op != "" {
				params["operation"] = op
			}
			_, log, err := use(cli, n, params)
			fails(t, what+" "+op, err, "the disk is full")
			if log != "" {
				t.Errorf("%s %s failed and is in the activity: %q", what, op, log)
			}
		}
	}
}
