package capibox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/capikit/capiflow/internal/changes"
)

// Object is something the capibox has: a container, a job, a volume…
type Object struct {
	Kind   string
	Name   string
	Spec   map[string]any // its fields
	Status Status
}

// Status is how an object is.
type Status struct {
	State   string `json:"state"` // ready, progressing, failed, stopped, idle or unknown
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Summary string `json:"summary"`
	// Details are the facts of its kind: of a domain, its address (url) and
	// its certificate (tls).
	Details map[string]any `json:"details"`
}

// UnmarshalJSON reads an object as the capibox writes it: its fields beside
// its kind and name.
func (o *Object) UnmarshalJSON(b []byte) error {
	var known struct {
		Kind, Name string
		Status     Status
	}
	if err := json.Unmarshal(b, &known); err != nil {
		return err
	}
	spec := map[string]any{}
	if err := json.Unmarshal(b, &spec); err != nil {
		return err
	}
	for _, k := range []string{"kind", "name", "status", "meta"} {
		delete(spec, k)
	}
	*o = Object{Kind: known.Kind, Name: known.Name, Status: known.Status, Spec: spec}
	return nil
}

// Applied is what applying did, or would do, to one object.
type Applied struct {
	Kind    string           `json:"kind"`
	Name    string           `json:"name"`
	Action  string           `json:"action"` // created, updated or unchanged
	Message string           `json:"message"`
	Changes []changes.Change `json:"changes"`
}

// Changed reports whether it was not already as its document says.
func (a Applied) Changed() bool { return a.Action != "unchanged" }

// ApplyOpts are how documents are applied.
type ApplyOpts struct {
	DryRun bool // only say what would change
	// Secrets are the only ones the documents may change or hand to programs
	// that did not read them.
	Secrets []string
}

// Apply makes the workspace as the documents of a YAML text say (kind:
// container, domain, volume…). What was done before an error comes with it.
func (c *Client) Apply(ctx context.Context, yaml string, opt ApplyOpts) ([]Applied, error) {
	p, err := c.in(ctx, "infra", "apply")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute) // it may download the images
	defer cancel()
	body, err := json.Marshal(map[string]any{"yaml": yaml, "dryRun": opt.DryRun, "secrets": append([]string{}, opt.Secrets...)})
	if err != nil {
		return nil, err
	}
	var out struct {
		Results []Applied
		Error   *struct{ Code, Message, Resource string }
	}
	status, raw, err := c.whole(ctx, "POST", p, body)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &out) != nil || (status >= 300 && out.Error == nil) {
		return nil, c.refusal(status, raw)
	}
	if out.Error != nil {
		return out.Results, &Error{Status: status, Code: out.Error.Code, Message: out.Error.Message, Resource: out.Error.Resource}
	}
	return out.Results, nil
}

// whole sends JSON and gives the answer as it is, a refusal too.
func (c *Client) whole(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.link.URL+"/api/v1"+path, strings.NewReader(string(body)))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.link.Key)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, c.unreachable(ctx, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return 0, nil, c.unreachable(ctx, err)
	}
	return resp.StatusCode, raw, nil
}

// List is the objects of a kind.
func (c *Client) List(ctx context.Context, kind string) ([]Object, error) {
	p, err := c.in(ctx, "infra", kind)
	if err != nil {
		return nil, err
	}
	var out []Object
	return out, c.do(ctx, "GET", p, nil, &out)
}

// Get is one object.
func (c *Client) Get(ctx context.Context, kind, name string) (Object, error) {
	p, err := c.in(ctx, "infra", kind, name)
	if err != nil {
		return Object{}, err
	}
	var out Object
	if err := c.do(ctx, "GET", p, nil, &out); err != nil {
		return out, c.named(err, kind, name)
	}
	return out, nil
}

// Delete removes an object. What it leads to or uses stays.
func (c *Client) Delete(ctx context.Context, kind, name string) error {
	p, err := c.in(ctx, "infra", kind, name)
	if err != nil {
		return err
	}
	return c.named(c.do(ctx, "DELETE", p, nil, nil), kind, name)
}

// named says which object is not there.
func (c *Client) named(err error, kind, name string) error {
	if errors.Is(err, ErrNotFound) {
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: fmt.Sprintf("the capibox has no %s called %q in the workspace %s", kind, name, c.name)}
	}
	return err
}

// Act does an action of an object: restart, stop, run, rollback…
func (c *Client) Act(ctx context.Context, kind, name, action string, args map[string]any, out any) error {
	p, err := c.in(ctx, "infra", kind, name, "actions", action)
	if err != nil {
		return err
	}
	return c.named(c.do(ctx, "POST", p, map[string]any{"args": args}, out), kind, name)
}

// Waited is how waiting for a container, a run of a job or a build ended.
type Waited struct {
	Works   bool   `json:"works"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Summary string `json:"summary"`
	Problem string `json:"problem"` // why it does not work
	Run     *Run   `json:"run"`
	Build   *Build `json:"build"`
}

// Run is a run of a job.
type Run struct {
	ID       string `json:"id"`
	Status   string `json:"status"` // running, success or error
	ExitCode int    `json:"exitCode"`
	Error    string `json:"error"`
	Output   string `json:"output"` // the end of what it wrote
	Attempt  int    `json:"attempt"`
	Attempts int    `json:"attempts"`
}

// Build is how the build of an image went.
type Build struct {
	Image   string `json:"image"` // what containers and jobs write
	Status  string `json:"status"`
	ImageID string `json:"imageId"`
	Cached  int    `json:"cached"`
	Steps   int    `json:"steps"`
	Error   string `json:"error"`
	Output  string `json:"output"`
}

// waitMax is the longest one request waits.
const waitMax = 24 * time.Hour

// Wait waits until a container works, a run of a job ends (run: its id) or an
// image is built, for as long as ctx lets it.
func (c *Client) Wait(ctx context.Context, kind, name, run string) (Waited, error) {
	p, err := c.in(ctx, "infra", kind, name, "actions", "wait")
	if err != nil {
		return Waited{}, err
	}
	long := waitMax
	if end, ok := ctx.Deadline(); ok {
		long = max(time.Until(end), time.Second)
	}
	args := map[string]any{"timeoutSec": int(long / time.Second)}
	if run != "" {
		args["run"] = run
	}
	var w Waited
	return w, c.named(c.long(ctx, "POST", p, map[string]any{"args": args}, &w), kind, name)
}

// Unpacked is what an archive left in a volume.
type Unpacked struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Unpack puts the files of a .tar.gz in a folder of a volume, in place of what
// the folder had, making the volume when it is not there. strip leaves out
// that many folders at the beginning of every path.
func (c *Client) Unpack(ctx context.Context, volume, folder string, strip int, archive io.Reader) (Unpacked, error) {
	var out Unpacked
	if _, err := c.Get(ctx, "volume", volume); errors.Is(err, ErrNotFound) {
		p, err := c.in(ctx, "infra", "volume")
		if err != nil {
			return out, err
		}
		if err := c.do(ctx, "POST", p, map[string]any{"name": volume}, nil); err != nil {
			return out, err
		}
	} else if err != nil {
		return out, err
	}
	p, err := c.in(ctx, "volumes", volume, "files", "archive")
	if err != nil {
		return out, err
	}
	q := url.Values{"path": {folder}, "strip": {strconv.Itoa(strip)}}
	resp, err := c.send(ctx, "PUT", p+"?"+q.Encode(), archive, http.Header{"Content-Type": {"application/gzip"}})
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

// File opens a file of a volume; ask are headers of the request (Range,
// If-Range), and the caller closes the body of the answer.
func (c *Client) File(ctx context.Context, volume, path string, ask http.Header) (*http.Response, error) {
	p, err := c.in(ctx, "volumes", volume, "files", "content")
	if err != nil {
		return nil, err
	}
	return c.send(ctx, "GET", p+"?"+url.Values{"path": {path}}.Encode(), nil, ask)
}
