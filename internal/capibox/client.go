// Package capibox talks to a capibox, the program that runs the containers of
// a server, through its REST API: what the steps, the code of the Code step
// and the addresses of the apps ask of it.
package capibox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Link is where a capibox is and what opens it.
type Link struct {
	URL string // http://192.0.2.10:7171
	Key string // an API key of it
	// Workspace is the one of its workspaces to work in, by name or id;
	// empty: the only one the key reaches.
	Workspace string
}

// Client talks to one capibox.
type Client struct {
	link Link
	http *http.Client
	mu   sync.Mutex
	ws   string // the id of the workspace, once known
	name string
}

// ErrNotFound is what is wrong when what was named is not there.
var ErrNotFound = errors.New("not found")

// ErrWorkspace is what is wrong when the link has to name another workspace.
var ErrWorkspace = errors.New("another workspace has to be named")

// noWorkspace says why the workspace of the link does not do.
type noWorkspace string

func (e noWorkspace) Error() string        { return string(e) }
func (e noWorkspace) Is(target error) bool { return target == ErrWorkspace }

// Error is an answer that is not a success.
type Error struct {
	Status   int
	Code     string
	Message  string
	Resource string // what it is about, of several: container/api
}

func (e *Error) Error() string {
	switch {
	case e.Status == http.StatusUnauthorized:
		return "the capibox does not know this API key: it may have been deleted there"
	case e.Status == http.StatusForbidden:
		return "the API key of the capibox may not do this" + detail(e.Message, "not allowed")
	case e.Resource != "":
		return e.Resource + ": " + e.Message
	}
	return e.Message
}

func (e *Error) Is(target error) bool {
	return target == ErrNotFound && e.Status == http.StatusNotFound
}

func detail(msg, known string) string {
	if msg == "" || msg == known {
		return ""
	}
	return ": " + msg
}

// New opens a capibox. hc makes the requests (through the outbound guard, for
// an address that a workspace chose); it must have no time limit of its own.
func New(l Link, hc *http.Client) (*Client, error) {
	u, err := Address(l.URL)
	if err != nil {
		return nil, err
	}
	l.URL, l.Key, l.Workspace = u, strings.TrimSpace(l.Key), strings.TrimSpace(l.Workspace)
	if l.Key == "" {
		return nil, errors.New("the capibox needs an API key: make one there, in Settings > My account > API keys")
	}
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{link: l, http: hc}, nil
}

// Address checks where a capibox is said to be: it completes what was left out
// (http://) and drops what is not needed.
func Address(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("write the address of the capibox, like http://192.0.2.10:7171")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%q is not the address of a capibox: it is like http://192.0.2.10:7171", raw)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// SameAddress reports whether two addresses are of the same capibox.
func SameAddress(a, b string) bool {
	x, errA := Address(a)
	y, errB := Address(b)
	return errA == nil && errB == nil && x == y
}

// URL is the address of the capibox.
func (c *Client) URL() string { return c.link.URL }

// send makes a request; the caller closes the body of the answer. An answer
// that is not a success is an *Error.
func (c *Client) send(ctx context.Context, method, path string, body io.Reader, head http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.link.URL+"/api/v1"+path, body)
	if err != nil {
		return nil, err
	}
	for k, v := range head {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+c.link.Key)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.unreachable(ctx, err)
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return nil, c.refusal(resp.StatusCode, raw)
}

// unreachable says that the capibox did not answer.
func (c *Client) unreachable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return fmt.Errorf("the capibox at %s did not answer in time", c.link.URL)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("the capibox at %s cannot be reached: %w", c.link.URL, err)
}

func (c *Client) refusal(status int, raw []byte) error {
	var out struct {
		Error struct{ Code, Message, Resource string }
	}
	if json.Unmarshal(raw, &out) != nil || out.Error.Message == "" {
		return fmt.Errorf("%s answered %d, which is not how a capibox answers: check the address", c.link.URL, status)
	}
	return &Error{Status: status, Code: out.Error.Code, Message: out.Error.Message, Resource: out.Error.Resource}
}

// shortly is the time a request that only reads or writes a thing may take.
const shortly = 2 * time.Minute

// do sends in as JSON and reads the answer into out.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, shortly)
	defer cancel()
	return c.long(ctx, method, path, in, out)
}

// long is do for a request that takes as long as ctx lets it.
func (c *Client) long(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	head := http.Header{"Accept": {"application/json"}}
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
		head.Set("Content-Type", "application/json")
	}
	resp, err := c.send(ctx, method, path, body, head)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("the capibox at %s stopped answering: %w", c.link.URL, err)
	}
	return nil
}

// About is what a capibox says of itself to who has a key.
type About struct {
	Version   string
	Workspace string // the name of the one worked in
}

// Check tries the link: the address, the key and the workspace.
func (c *Client) Check(ctx context.Context) (About, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var health struct{ Status, Version string }
	if err := c.long(ctx, "GET", "/health", nil, &health); err != nil {
		return About{}, err
	}
	if health.Status == "" {
		return About{}, fmt.Errorf("%s is not a capibox: check the address", c.link.URL)
	}
	if _, err := c.workspace(ctx); err != nil {
		return About{}, err
	}
	return About{Version: health.Version, Workspace: c.name}, nil
}

// systemWorkspace is where a capibox keeps what is its own.
const systemWorkspace = "system"

// workspace is the id of the workspace to work in.
func (c *Client) workspace(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ws != "" {
		return c.ws, nil
	}
	var all []struct{ ID, Name string }
	if err := c.do(ctx, "GET", "/workspaces", nil, &all); err != nil {
		return "", err
	}
	var names []string
	for _, w := range all {
		if c.link.Workspace == "" && w.ID == systemWorkspace {
			continue
		}
		if c.link.Workspace == w.ID || strings.EqualFold(c.link.Workspace, w.Name) {
			c.ws, c.name = w.ID, w.Name
			return c.ws, nil
		}
		names = append(names, w.Name)
		if c.link.Workspace == "" && len(names) == 1 {
			c.ws, c.name = w.ID, w.Name
		}
	}
	switch {
	case c.link.Workspace != "":
		return "", noWorkspace(fmt.Sprintf("the API key of the capibox reaches no workspace called %q (it reaches: %s)", c.link.Workspace, strings.Join(names, ", ")))
	case len(names) == 0:
		return "", noWorkspace("the API key of the capibox reaches no workspace")
	case len(names) > 1:
		c.ws, c.name = "", ""
		return "", noWorkspace(fmt.Sprintf("the API key of the capibox reaches several workspaces (%s): write which one to work in", strings.Join(names, ", ")))
	}
	return c.ws, nil
}

// in is the address of something of the workspace.
func (c *Client) in(ctx context.Context, parts ...string) (string, error) {
	ws, err := c.workspace(ctx)
	if err != nil {
		return "", err
	}
	p := "/workspaces/" + url.PathEscape(ws)
	for _, x := range parts {
		p += "/" + url.PathEscape(x)
	}
	return p, nil
}
