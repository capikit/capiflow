package ctl

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// runScenario makes a project, has the assistant build in it what the scenario
// asks for, uses what was built and judges it. The project goes away with all
// that is in it unless keep is set. with is the AI provider and the model to
// use.
func (c *Client) runScenario(ctx context.Context, s scenario, with map[string]any, keep bool) (res scenarioResult) {
	start := time.Now()
	res = scenarioResult{Name: s.Name}
	defer func() {
		res.Passed = len(res.Problems) == 0
		res.Seconds = int(time.Since(start).Seconds())
	}()
	fail := func(err error) scenarioResult {
		res.Problems = append(res.Problems, err.Error())
		return res
	}
	name := fmt.Sprintf("scenario: %s (%s)", s.Name, start.Format("01-02 15:04:05"))
	var p struct {
		ID string `json:"id"`
	}
	if err := c.Do(ctx, "POST", c.ws("/projects"), map[string]any{"name": name}, &p); err != nil {
		return fail(err)
	}
	if keep {
		res.Project = name
	} else {
		defer func() {
			if err := c.dropProject(context.WithoutCancel(ctx), p.ID); err != nil {
				fmt.Fprintf(stderr, "The project %q could not be deleted: %v\n", name, err)
			}
		}()
	}
	if err := c.give(ctx, p.ID, s.Given); err != nil {
		return fail(err)
	}
	// Named as the screens name a new one: giving it a name is the assistant's.
	var wf workflow
	if err := c.Do(ctx, "POST", c.ws("/workflows"), map[string]any{"name": "Untitled workflow", "projectId": p.ID}, &wf); err != nil {
		return fail(err)
	}
	if keep {
		res.Workflow = wf.ID
	}
	conv, err := c.converse(ctx, s, chat{path: workflowPath(wf.ID) + "/conversation"}, with, start.Add(s.Timeout))
	res.told(conv)
	if err != nil {
		return fail(err)
	}
	t := &trial{c: c, ctx: ctx, project: p.ID, flow: wf.ID, given: s.Given, seen: map[string]bool{}}
	if err := t.look(); err != nil {
		return fail(err)
	}
	res.Steps = len(t.workflow().Graph.Nodes)
	t.judge(s.Expect)
	t.use(s.Expect)
	res.Problems = t.problems
	return res
}

// give makes the tables a scenario starts from. They are its own: a table of
// the workspace with the same name is left alone and the scenario does not run.
func (c *Client) give(ctx context.Context, project string, given map[string]string) error {
	for name, text := range given {
		var ae *APIError
		err := c.Do(ctx, "GET", c.ws(tablePath(name)), nil, nil)
		if err == nil {
			return fmt.Errorf("the workspace already has a table %q; a scenario makes its own: rename or delete that one first", name)
		}
		if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
			return err
		}
		q := url.Values{"create": {"1"}, "tz": {localZone()}}
		resp, err := c.Stream(ctx, "POST", c.ws(tablePath(name)+"/import")+"?"+q.Encode(), strings.NewReader(withDays(text, time.Now())), "text/csv")
		if err != nil {
			return fmt.Errorf("the table %s: %w", name, err)
		}
		resp.Body.Close()
		if err := c.Do(ctx, "PATCH", c.ws(tablePath(name)), map[string]any{"projectId": project}, nil); err != nil {
			return fmt.Errorf("the table %s: %w", name, err)
		}
	}
	return nil
}

// converse sends the scenario's messages, each once the assistant finished
// with the one before.
func (c *Client) converse(ctx context.Context, s scenario, at chat, with map[string]any, deadline time.Time) (conv conversation, err error) {
	for _, text := range append([]string{s.Ask}, s.Then...) {
		body := maps.Clone(with)
		body["text"], body["mode"], body["timezone"] = text, s.Mode, localZone()
		if err = c.Do(ctx, "POST", c.ws(at.path+"/messages"), body, nil); err != nil {
			return conv, err
		}
		if conv, err = c.waitAssistant(ctx, at, deadline); err != nil {
			_ = c.Do(context.WithoutCancel(ctx), "POST", c.ws(at.path+"/stop"), map[string]any{}, nil)
			return conv, err
		}
	}
	return conv, nil
}

// told reads a finished conversation: the assistant's last words to the
// person, and the tokens the model read and wrote.
func (r *scenarioResult) told(conv conversation) {
	r.Messages = len(conv.Messages)
	for _, m := range conv.Messages {
		r.TokensIn += m.InputTokens
		r.TokensOut += m.OutputTokens
		if text := strings.TrimSpace(messageText(m)); m.Role == "assistant" && text != "" {
			r.Said = text
		}
	}
}

// waitAssistant waits for the assistant to finish its turn. The form for a
// connection is closed, as somebody without those details at hand does: the
// work goes on without it. A question or an approval counts as a failure:
// nobody is there to answer.
func (c *Client) waitAssistant(ctx context.Context, at chat, deadline time.Time) (conversation, error) {
	for pause := waitEvery / 8; ; pause = min(2*pause, waitEvery) {
		select {
		case <-ctx.Done():
			return conversation{}, ctx.Err()
		case <-time.After(pause):
		}
		conv, err := c.conversation(ctx, at)
		if err != nil {
			return conv, err
		}
		if len(conv.Pending) > 0 && conv.Pending[0].kind() == "credential" {
			if err := c.Do(ctx, "POST", c.ws("/interactions/"+url.PathEscape(conv.Pending[0].id())), map[string]any{"approved": false}, nil); err != nil {
				return conv, err
			}
			pause = waitEvery / 8
			continue
		}
		if len(conv.Pending) > 0 {
			return conv, fmt.Errorf("the assistant stopped to ask (%s): %s", conv.Pending[0].kind(), conv.Pending[0].asks())
		}
		if !conv.Busy {
			if conv.LastError != "" {
				return conv, fmt.Errorf("the assistant stopped: %s", conv.LastError)
			}
			return conv, nil
		}
		if time.Now().After(deadline) {
			return conv, errors.New("the assistant was still working when the scenario's time ended")
		}
	}
}

// dropProject deletes a project a scenario made with everything in it. All of
// it is the scenario's: what the assistant makes for a workflow, and what the
// workflow makes, goes in the workflow's project.
func (c *Client) dropProject(ctx context.Context, id string) error {
	var failed error
	drop := func(path string) {
		if err := c.Do(ctx, "DELETE", c.ws(path), nil, nil); err != nil && failed == nil {
			failed = err
		}
	}
	p, err := c.wholeProject(ctx, id)
	if err != nil {
		return err
	}
	for _, w := range p.Workflows {
		runs, _ := c.executions(ctx, url.Values{"workflowId": {w.ID}})
		for _, ex := range runs {
			if !ex.Status.Finished() { // one that waits for somebody would wait for days
				_ = c.Do(ctx, "POST", c.ws("/executions/"+url.PathEscape(ex.ID)+"/stop"), map[string]any{}, nil)
			}
		}
		drop(workflowPath(w.ID))
	}
	var apps []app
	_ = c.Do(ctx, "GET", c.ws("/apps"+projectQuery(id)), nil, &apps)
	for _, a := range apps {
		drop(appPath(a.ID))
	}
	var tables []tableInfo
	_ = c.Do(ctx, "GET", c.ws("/tables"+projectQuery(id)), nil, &tables)
	for _, t := range tables {
		drop(tablePath(t.Name))
	}
	return errors.Join(failed, c.Do(ctx, "DELETE", c.ws("/projects/"+url.PathEscape(id)), nil, nil))
}
