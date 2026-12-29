package script

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/docker"
)

// Program is what a container runs once.
type Program struct {
	Image    string
	Cmd      []string
	Env      map[string]string
	Files    map[string][]byte // by absolute path
	MemoryMB int64
	CPUs     float64
	Network  bool // it reaches the network
	Timeout  time.Duration
	Labels   map[string]string
}

// Output is what it wrote and how it ended.
type Output struct {
	Stdout, Stderr string
	ExitCode       int
	Cut            bool // it wrote more than was kept
}

// ErrTooLong is a program that did not end in the time it had.
var ErrTooLong = errors.New("it did not end in the time it had")

// Place is where containers run: a capibox, or Docker.
type Place interface {
	// Once runs a program to its end, in a container that is removed
	// afterwards. say hears of what takes long before it starts: the download
	// of its image.
	Once(ctx context.Context, p Program, say func(string)) (Output, error)
}

// OnCapibox is a capibox.
type OnCapibox struct{ Client *capibox.Client }

// Once runs a program in a container of the capibox.
func (o OnCapibox) Once(ctx context.Context, p Program, say func(string)) (Output, error) {
	once := capibox.Once{Image: p.Image, Command: p.Cmd, Env: p.Env, Files: p.Files, WorkDir: "/tmp",
		MemoryMB: p.MemoryMB, CPUs: p.CPUs, Timeout: p.Timeout}
	if !p.Network {
		once.Network = "none"
	}
	got, err := o.Client.Once(ctx, once, say, nil)
	var bad *capibox.ErrOnce
	if errors.As(err, &bad) && strings.Contains(bad.Message, "time limit") {
		err = ErrTooLong
	}
	return Output{Stdout: got.Stdout, Stderr: got.Stderr, ExitCode: got.ExitCode, Cut: got.Cut}, err
}

// OnDocker is a Docker daemon.
type OnDocker struct{ Client *docker.Client }

// Once runs a program in a container of the daemon, as a user with no rights.
func (o OnDocker) Once(ctx context.Context, p Program, say func(string)) (Output, error) {
	there, err := o.Client.ImageExists(ctx, p.Image)
	if err != nil {
		return Output{}, err
	}
	if !there {
		say(fmt.Sprintf("Downloading the image %s (only the first time)", p.Image))
		if err := o.Client.PullImage(ctx, p.Image, nil); err != nil {
			return Output{}, err
		}
	}
	short, cancel := context.WithTimeoutCause(ctx, p.Timeout, ErrTooLong)
	defer cancel()
	got, err := o.Client.RunOnce(short, docker.ContainerSpec{Image: p.Image, Cmd: p.Cmd, Env: p.Env, Labels: p.Labels, WorkingDir: "/tmp",
		User: "65534:65534", MemoryMB: p.MemoryMB, CPUs: p.CPUs, NetworkNone: !p.Network}, p.Files)
	if errors.Is(context.Cause(short), ErrTooLong) {
		err = ErrTooLong
	}
	return Output{Stdout: got.Stdout, Stderr: got.Stderr, ExitCode: got.ExitCode}, err
}
