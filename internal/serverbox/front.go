package serverbox

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/sites"
)

// Front gives the apps their addresses through the capibox that capiflow is
// a container of: a domain there leads each name to that container, and the
// capibox does the HTTPS.
type Front struct{ *Box }

// open gives the capibox and capiflow's container in it; nil when capiflow
// is not in one.
func (f Front) open(ctx context.Context) (*capibox.Client, string, error) {
	set, from, err := f.now(ctx)
	if err != nil || from == "" || set.Container == "" {
		return nil, "", err
	}
	box, err := capibox.New(set.link(), client)
	return box, set.Container, err
}

// On reports whether the addresses go through the capibox.
func (f Front) On(ctx context.Context) bool {
	set, from, err := f.now(ctx)
	return err == nil && from != "" && set.Container != ""
}

// Lead makes a name lead to capiflow in the capibox. A name that leads to
// something else there is refused: it has an owner.
func (f Front) Lead(ctx context.Context, host string) error {
	box, me, err := f.open(ctx)
	if err != nil || box == nil {
		return err
	}
	switch to, err := leadsTo(ctx, box, host); {
	case errors.Is(err, capibox.ErrNotFound):
	case err != nil:
		return err
	case to == me:
		return nil
	default:
		return domain.Invalid("domain", fmt.Sprintf("in the capibox, %s already leads to %s: choose another name, or delete that domain there first", host, or(to, "something else")))
	}
	doc, err := yaml.Marshal(map[string]string{"kind": "domain", "name": host, "to": me})
	if err != nil {
		return err
	}
	_, err = box.Apply(ctx, string(doc), capibox.ApplyOpts{})
	return err
}

// Release takes a name away from the capibox, when it still leads here.
func (f Front) Release(ctx context.Context, host string) error {
	box, me, err := f.open(ctx)
	if err != nil || box == nil {
		return err
	}
	to, err := leadsTo(ctx, box, host)
	if errors.Is(err, capibox.ErrNotFound) || err == nil && to != me {
		return nil
	}
	if err != nil {
		return err
	}
	return box.Delete(ctx, "domain", host)
}

// Look says how a name is in the capibox.
func (f Front) Look(ctx context.Context, host string) sites.Address {
	a := sites.Address{Domain: host, State: sites.Failed, HTTPS: "capibox"}
	box, me, err := f.open(ctx)
	if err != nil {
		a.Message = err.Error()
		return a
	}
	if box == nil {
		a.State = sites.Off
		return a
	}
	o, err := box.Get(ctx, "domain", host)
	switch {
	case errors.Is(err, capibox.ErrNotFound):
		a.Message = "The capibox has no domain with this name any more: save the address again."
		return a
	case err != nil:
		a.Message = err.Error()
		return a
	}
	if to := target(o); to != me {
		a.Message = fmt.Sprintf("In the capibox, %s leads to %s and not to capiflow.", host, or(to, "nothing"))
		return a
	}
	cert, _ := o.Status.Details["tls"].(map[string]any)
	state, _ := cert["state"].(string)
	why, _ := cert["error"].(string)
	a.URL, _ = o.Status.Details["url"].(string)
	switch {
	case state == "error" && a.URL == "":
		a.Message = fmt.Sprintf("The capibox has no certificate for this name: %s", or(why, o.Status.Message))
	case a.URL != "":
		a.State = sites.OK
	case o.Status.State == "failed":
		a.Message = o.Status.Message
	default:
		a.State, a.Message = sites.Waiting, or(o.Status.Message, "The capibox is asking for the certificate. The name has to lead to its server (a DNS record of type A with its address), with ports 80 and 443 open.")
	}
	return a
}

func leadsTo(ctx context.Context, box *capibox.Client, host string) (string, error) {
	o, err := box.Get(ctx, "domain", host)
	return target(o), err
}

// target is the container a whole domain leads to; "" when it leads
// elsewhere, or several ways.
func target(o capibox.Object) string {
	switch to := o.Spec["to"].(type) {
	case string:
		return strings.TrimPrefix(to, "container/")
	case map[string]any:
		if s, ok := to["/"].(string); ok && len(to) == 1 {
			return strings.TrimPrefix(s, "container/")
		}
		return "several places"
	}
	if to, _ := o.Spec["redirect"].(string); to != "" {
		return to
	}
	return ""
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
