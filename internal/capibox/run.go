package capibox

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Once is a container that runs once, to its end, and is removed.
type Once struct {
	Image   string
	Command []string
	Env     map[string]string
	// Volumes are written as in a file: "data:/data:ro".
	Volumes []string
	// Files are put in the container before it starts, by absolute path.
	Files    map[string][]byte
	Stdin    string // what the program reads
	WorkDir  string
	Network  string // none, or empty for the workspace's own
	Registry string // the login for a private image
	MemoryMB int64
	CPUs     float64
	Timeout  time.Duration
}

// Ended is how it went.
type Ended struct {
	Stdout, Stderr string
	ExitCode       int
	Cut            bool // it wrote more than was kept
}

// outputMax is how much of each output is kept.
var outputMax = 32 << 20

// ErrOnce is a container that could not run, or that ran out of time.
type ErrOnce struct{ Message string }

func (e *ErrOnce) Error() string { return e.Message }

// Once runs a container to its end. say hears what the capibox tells
// meanwhile (that it downloads the image); each hears what the program writes,
// as it does; both may be nil.
func (c *Client) Once(ctx context.Context, o Once, say func(string), each func(stream, text string)) (Ended, error) {
	var got Ended
	p, err := c.in(ctx, "run")
	if err != nil {
		return got, err
	}
	type file struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	ask := map[string]any{"image": o.Image}
	for k, v := range map[string]any{"command": o.Command, "volumes": o.Volumes} {
		if s := v.([]string); len(s) > 0 {
			ask[k] = s
		}
	}
	if len(o.Env) > 0 {
		ask["env"] = o.Env
	}
	if len(o.Files) > 0 {
		files := make([]file, 0, len(o.Files))
		for path, b := range o.Files {
			files = append(files, file{path, string(b)})
		}
		slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.Path, b.Path) })
		ask["files"] = files
	}
	for k, v := range map[string]string{"stdin": o.Stdin, "workDir": o.WorkDir, "network": o.Network, "registry": o.Registry} {
		if v != "" {
			ask[k] = v
		}
	}
	if o.MemoryMB > 0 {
		ask["memoryMb"] = o.MemoryMB
	}
	if o.CPUs > 0 {
		ask["cpus"] = o.CPUs
	}
	if o.Timeout > 0 {
		ask["timeoutSec"] = max(1, int(o.Timeout.Round(time.Second)/time.Second))
	}
	body, err := json.Marshal(ask)
	if err != nil {
		return got, err
	}
	resp, err := c.send(ctx, "POST", p, bytes.NewReader(body), http.Header{"Content-Type": {"application/json"}})
	if err != nil {
		return got, err
	}
	defer resp.Body.Close()
	var out, errs strings.Builder
	keep := func(b *strings.Builder, text string) {
		if room := outputMax - b.Len(); len(text) > room {
			text, got.Cut = text[:max(room, 0)], true
		}
		b.WriteString(text)
	}
	for dec := json.NewDecoder(resp.Body); ; {
		var l struct {
			Message, Stream, Text, Encoding, Error string
			ExitCode                               *int
		}
		if err := dec.Decode(&l); err != nil {
			if ctx.Err() != nil {
				return got, ctx.Err()
			}
			if errors.Is(err, io.EOF) {
				err = errors.New("it closed the connection")
			}
			return got, fmt.Errorf("the capibox at %s stopped answering while the container ran: %w", c.link.URL, err)
		}
		if l.Encoding == "base64" {
			if b, err := base64.StdEncoding.DecodeString(l.Text); err == nil {
				l.Text = string(b)
			}
		}
		switch {
		case l.ExitCode != nil || l.Error != "":
			got.Stdout, got.Stderr = out.String(), errs.String()
			if l.ExitCode != nil {
				got.ExitCode = *l.ExitCode
			}
			if l.Error != "" {
				return got, &ErrOnce{l.Error}
			}
			return got, nil
		case l.Stream != "":
			if l.Stream == "stderr" {
				keep(&errs, l.Text)
			} else {
				keep(&out, l.Text)
			}
			if each != nil {
				each(l.Stream, l.Text)
			}
		case l.Message != "" && say != nil:
			say(l.Message)
		}
	}
}
