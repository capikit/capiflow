package engine_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/store"
)

// untilItRests submits a run and waits for its end or its pause.
func untilItRests(t *testing.T, eng *engine.Engine, ex *domain.Execution, soon time.Duration) (domain.Execution, []engine.Wait) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := eng.Submit(ctx, ex); err != nil {
		t.Fatal(err)
	}
	res, waits, err := eng.WaitOrPause(ctx, "", ex.ID, soon)
	if err != nil {
		t.Fatal(err)
	}
	return res, waits
}

// steps are "name status" of a run's steps, in order.
func steps(ex domain.Execution) string {
	var out []string
	for _, r := range ex.NodeRuns {
		out = append(out, r.NodeName+" "+string(r.Status))
	}
	return strings.Join(out, ", ")
}

// One branch waits for a person while the other works: the run rests only
// when the second is done, and shows what it did although nothing is stored
// yet.
func TestAPausedRunShowsWhatItDid(t *testing.T) {
	eng, st := setup(t)
	g := graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
		{Op: "add_node", ID: "a", Type: "core.approval", Name: "Approve", Params: map[string]any{"message": "ok?"}},
		{Op: "add_node", ID: "w", Type: "core.wait", Name: "Short wait", Params: map[string]any{"amount": 0.6}},
		{Op: "add_node", ID: "s", Type: "core.set", Name: "Work", Params: map[string]any{"fields": map[string]any{"done": "yes"}}},
		{Op: "add_node", ID: "after", Type: "core.noop", Name: "After"},
		{Op: "connect", Source: "t", Target: "a"},
		{Op: "connect", Source: "t", Target: "w"},
		{Op: "connect", Source: "w", Target: "s"},
		{Op: "connect", Source: "a", SourcePort: "approved", Target: "after"},
	})
	ex := &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: g}
	res, waits := untilItRests(t, eng, ex, 5*time.Second)
	if len(waits) != 1 || waits[0].NodeName != "Approve" || waits[0].Kind != "approval" {
		t.Fatalf("waits: %+v", waits)
	}
	got := strings.Split(steps(res), ", ")
	sort.Strings(got)
	if strings.Join(got, ", ") != "Approve waiting, Short wait success, Start success, Work success" || res.NodeRuns[0].NodeName != "Start" {
		t.Fatalf("steps while it waits: %s", steps(res))
	}
	if out := runsOf(res, "s")[0].Output["main"]; len(out) != 1 || out[0]["done"] != "yes" {
		t.Fatalf("what a step gave: %v", out)
	}
	if stored, _ := st.Execution(context.Background(), "ws", ex.ID); len(stored.NodeRuns) != 0 {
		t.Fatal("the stored run has its steps already: this test proves nothing")
	}
	if _, err := eng.Resume(waits[0].ID, map[string]any{"decision": "approved"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	end, waits, err := eng.WaitOrPause(ctx, "", ex.ID, 0)
	if err != nil || len(waits) != 0 || end.Status != domain.StatusSuccess {
		t.Fatalf("after the answer: %s %v %v", end.Status, waits, err)
	}
	if again, err := eng.Execution(ctx, "ws", ex.ID); err != nil || len(again.NodeRuns) != 5 {
		t.Fatalf("the ended run: %s %v", steps(again), err)
	}
	if _, _, err := eng.WaitOrPause(ctx, "", ex.ID, 0); err != nil {
		t.Fatalf("a run that ended before: %v", err)
	}
}

// slowStore takes longer to write down what a run that waits did than
// WaitOrPause takes to look twice.
type slowStore struct{ *store.Store }

func (s slowStore) SavePausedSteps(ctx context.Context, id string, put []domain.PausedStep, drop []string) error {
	time.Sleep(300 * time.Millisecond)
	return s.Store.SavePausedSteps(ctx, id, put, drop)
}

// Between two steps, and between an answer and the step that receives it, the
// run is at work, however long that takes.
func TestARunIsNotAtRestBetweenTwoSteps(t *testing.T) {
	eng := startEngine(t, slowStore{openStore(t)}, engine.Options{Workers: 2})
	g := graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
		{Op: "add_node", ID: "a", Type: "core.approval", Name: "Approve", Params: map[string]any{"message": "ok?"}},
		{Op: "add_node", ID: "w", Type: "core.wait", Name: "Short wait", Params: map[string]any{"amount": 0.1}},
		{Op: "add_node", ID: "s", Type: "core.set", Name: "Work", Params: map[string]any{"fields": map[string]any{"done": "yes"}}},
		{Op: "connect", Source: "t", Target: "a"},
		{Op: "connect", Source: "t", Target: "w"},
		{Op: "connect", Source: "w", Target: "s"},
	})
	ex := &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: g}
	res, waits := untilItRests(t, eng, ex, 0)
	if len(waits) != 1 || len(runsOf(res, "s")) != 1 || runsOf(res, "s")[0].Status != domain.StatusSuccess {
		t.Fatalf("at rest with %d pauses and the steps %s", len(waits), steps(res))
	}
	answered := make(chan error, 1)
	go func() {
		_, err := eng.Resume(waits[0].ID, map[string]any{"decision": "approved"})
		answered <- err
	}()
	for len(eng.Waits("", ex.ID)) > 0 { // until the answer is there
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	end, waits, err := eng.WaitOrPause(ctx, "", ex.ID, 0)
	if err != nil || len(waits) != 0 || end.Status != domain.StatusSuccess {
		t.Fatalf("after the answer: %s %v %v", end.Status, waits, err)
	}
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
}

// Steps that have to wait until others leave them room do not keep a run from
// being at rest, and have their turn later.
func TestMorePausesThanStepsAtATime(t *testing.T) {
	eng := startEngine(t, openStore(t), engine.Options{Workers: 1, NodeParallelism: 2})
	ops := []domain.PatchOp{{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"}}
	for _, id := range []string{"a", "b", "c"} {
		ops = append(ops, domain.PatchOp{Op: "add_node", ID: id, Type: "core.approval", Name: id, Params: map[string]any{"message": "ok?"}},
			domain.PatchOp{Op: "connect", Source: "t", Target: id})
	}
	ex := &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: graph(t, ops)}
	res, waits := untilItRests(t, eng, ex, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, want := range []int{2, 2, 1} {
		if len(waits) != want {
			t.Fatalf("%d pauses, not %d: %s", len(waits), want, steps(res))
		}
		if _, err := eng.Resume(waits[0].ID, map[string]any{"decision": "approved"}); err != nil {
			t.Fatal(err)
		}
		var err error
		if res, waits, err = eng.WaitOrPause(ctx, "", ex.ID, 0); err != nil {
			t.Fatal(err)
		}
	}
	if len(waits) != 0 || res.Status != domain.StatusSuccess || len(res.NodeRuns) != 4 {
		t.Fatalf("the end: %s, %s", res.Status, steps(res))
	}
}

// pair does two items side by side, as an AI agent with tools does: for an item
// with "ask" it calls a workflow, and the others take until free is closed.
type pair struct{ free chan struct{} }

func (pair) Descriptor() nodes.Descriptor {
	return nodes.Descriptor{Type: "test.pair", Kind: nodes.KindAction, Risk: nodes.RiskWrite, Outputs: []string{"main"}, Inputs: []string{"main"}}
}

func (p pair) Execute(c nodes.Context) (nodes.Result, error) {
	id, _ := c.Raw("workflow").(string)
	out, err := nodes.PerItem(c, c.Input(), 2, func(_ int, it domain.Item) ([]domain.Item, error) {
		if it["ask"] == true {
			return c.CallWorkflow(id, []domain.Item{it})
		}
		select {
		case <-p.free:
		case <-c.Ctx().Done():
		}
		return []domain.Item{it}, c.Ctx().Err()
	})
	return nodes.Main(out), err
}

// A step that does items side by side is at rest only when all of them wait.
func TestItemsSideBySide(t *testing.T) {
	for name, c := range map[string]struct {
		items string
		works bool // an item is at work until free is closed
		first int  // pauses while it is
		waits int  // pauses when nothing is at work any more
	}{
		"one works":         {"[{ask: true}, {ask: false}]", true, 1, 1},
		"the last one asks": {"[{ask: false}, {ask: false}, {ask: false}, {ask: true}]", true, 0, 1},
		"both wait":         {"[{ask: true}, {ask: true}]", false, 0, 2},
	} {
		t.Run(name, func(t *testing.T) {
			p := pair{make(chan struct{})}
			st := openStore(t)
			eng := startEngine(t, st, engine.Options{Workers: 2}, p)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			callee := &domain.Workflow{WorkspaceID: "ws", Name: "Ask", Graph: graph(t, []domain.PatchOp{
				{Op: "add_node", ID: "t", Type: "trigger.called", Name: "Called"}, ask("a", "Boss"), link("t", "", "a")})}
			if err := st.CreateWorkflow(ctx, callee); err != nil {
				t.Fatal(err)
			}
			ex := &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: graph(t, []domain.PatchOp{
				{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
				{Op: "add_node", ID: "c", Type: "core.code", Name: "Items", Params: map[string]any{"code": "return " + c.items + ".map(json => ({json}))"}},
				{Op: "add_node", ID: "p", Type: "test.pair", Name: "Pair", Params: map[string]any{"workflow": callee.ID}},
				ask("z", "After"), link("t", "", "c"), link("c", "", "p"), link("p", "", "z")})}
			if err := eng.Submit(ctx, ex); err != nil {
				t.Fatal(err)
			}
			if c.works {
				for len(eng.Waits("", "")) < c.first && ctx.Err() == nil {
					time.Sleep(time.Millisecond)
				}
				short, stop := context.WithTimeout(ctx, 500*time.Millisecond)
				_, waits, err := eng.WaitOrPause(short, "", ex.ID, 0)
				stop()
				if !errors.Is(err, context.DeadlineExceeded) || eng.Busy() != 1 {
					t.Fatalf("at rest while an item is at work: %d pauses, %d runs at work, %v", len(waits), eng.Busy(), err)
				}
			}
			close(p.free)
			_, waits, err := eng.WaitOrPause(ctx, "", ex.ID, 0)
			if err != nil || len(waits) != c.waits {
				t.Fatalf("%d pauses, not %d: %v", len(waits), c.waits, err)
			}
			if n := eng.WaitIdle(ctx); n != 0 {
				t.Fatalf("%d runs at work while all of it waits", n)
			}
			for _, w := range waits {
				yes(t, eng, w)
			}
			if _, waits, err = eng.WaitOrPause(ctx, "", ex.ID, 0); err != nil || len(waits) != 1 || waits[0].NodeName != "After" || eng.Busy() != 0 {
				t.Fatalf("at the step after it: %+v, %d runs at work, %v", waits, eng.Busy(), err)
			}
			yes(t, eng, waits[0])
			end, waits, err := eng.WaitOrPause(ctx, "", ex.ID, 0)
			if err != nil || len(waits) != 0 || end.Status != domain.StatusSuccess {
				t.Fatalf("after the answers: %s %v %v", end.Status, waits, err)
			}
		})
	}
}

// A pause inside a loop, or in a workflow the run calls, is a pause of the
// run; and answers given beforehand reach both.
func TestPausesInsideLoopsAndCalledWorkflows(t *testing.T) {
	eng, st := setup(t)
	ctx := context.Background()
	callee := &domain.Workflow{WorkspaceID: "ws", Name: "Ask", Graph: graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.called", Name: "Called"},
		{Op: "add_node", ID: "a", Type: "core.approval", Name: "Boss", Params: map[string]any{"message": "ok?"}},
		{Op: "connect", Source: "t", Target: "a"},
	})}
	if err := st.CreateWorkflow(ctx, callee); err != nil {
		t.Fatal(err)
	}
	g := graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
		{Op: "add_node", ID: "c", Type: "core.code", Name: "Two", Params: map[string]any{"code": "return [{json:{n:1}},{json:{n:2}}]"}},
		{Op: "add_node", ID: "loop", Type: "core.loop", Name: "Each", Params: map[string]any{"batchSize": 1}},
		{Op: "add_node", ID: "w", Type: "core.wait", Name: "Call", Params: map[string]any{"mode": "webhook"}},
		{Op: "add_node", ID: "call", Type: "flow.call", Name: "Ask the boss", Params: map[string]any{"workflowId": callee.ID}},
		{Op: "connect", Source: "t", Target: "c"},
		{Op: "connect", Source: "c", Target: "loop"},
		{Op: "connect", Source: "loop", SourcePort: "batch", Target: "w"},
		{Op: "connect", Source: "loop", SourcePort: "done", Target: "call"},
	})
	ex := &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: g}
	res, waits := untilItRests(t, eng, ex, 0)
	if len(waits) != 1 || waits[0].NodeName != "Call" || !strings.HasSuffix(steps(res), "Each running, Call waiting") {
		t.Fatalf("in the loop: %+v, %s", waits, steps(res))
	}
	for i := 0; i < 2; i++ {
		if _, err := eng.Resume(waits[0].ID, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		var err error
		if res, waits, err = eng.WaitOrPause(ctx, "", ex.ID, 0); err != nil || len(waits) != 1 {
			t.Fatalf("round %d: %+v %v", i, waits, err)
		}
	}
	if waits[0].NodeName != "Boss" || waits[0].ExecutionID == ex.ID || !strings.HasSuffix(steps(res), "Ask the boss running") {
		t.Fatalf("in the called workflow: %+v, %s", waits, steps(res))
	}
	if !eng.Cancel(ex.ID) {
		t.Fatal("not stopped")
	}

	again := &domain.Execution{ID: domain.NewID(), WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: g}
	eng.Decide(again.ID, map[string]engine.Decision{"w": {Data: map[string]any{"body": "hi"}}, "Boss": {Data: map[string]any{"decision": "rejected"}}})
	res, waits = untilItRests(t, eng, again, 0)
	if len(waits) != 0 || res.Status != domain.StatusSuccess || len(runsOf(res, "w")) != 2 {
		t.Fatalf("answered beforehand: %s %+v, %s", res.Status, waits, steps(res))
	}
	if got := runsOf(res, "w")[0]; got.Output["main"][0]["resume"].(map[string]any)["body"] != "hi" || len(got.Logs) != 2 || !strings.Contains(got.Logs[1].Message, "the answer came with the run") {
		t.Fatalf("the call's data: %v %v", got.Output, got.Logs)
	}
}

func TestAPauseThatNobodyAnsweredInTime(t *testing.T) {
	eng, _ := setup(t)
	g := graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
		{Op: "add_node", ID: "a", Type: "core.approval", Name: "Approve", Params: map[string]any{"message": "ok?"}},
		{Op: "add_node", ID: "late", Type: "core.noop", Name: "Late"},
		{Op: "connect", Source: "t", Target: "a"},
		{Op: "connect", Source: "a", SourcePort: "timeout", Target: "late"},
	})
	ex := &domain.Execution{ID: domain.NewID(), WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: g}
	eng.Decide(ex.ID, map[string]engine.Decision{"Approve": {TimedOut: true}})
	if res, waits := untilItRests(t, eng, ex, 0); len(waits) != 0 || steps(res) != "Start success, Approve success, Late success" {
		t.Fatalf("%+v, %s", waits, steps(res))
	}
}

// A check run changes nothing, and goes the way it is told to: each way a
// decision can go is looked at before anything is sent to anybody.
func TestACheckRunTakesTheAnswersGivenWithIt(t *testing.T) {
	eng, _ := setup(t)
	g := graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"},
		{Op: "add_node", ID: "a", Type: "core.approval", Name: "Approve", Params: map[string]any{"message": "ok?"}},
		{Op: "add_node", ID: "yes", Type: "core.noop", Name: "Pay"},
		{Op: "add_node", ID: "no", Type: "core.noop", Name: "Refuse"},
		{Op: "add_node", ID: "late", Type: "core.noop", Name: "Remind"},
		{Op: "connect", Source: "t", Target: "a"},
		{Op: "connect", Source: "a", SourcePort: "approved", Target: "yes"},
		{Op: "connect", Source: "a", SourcePort: "rejected", Target: "no"},
		{Op: "connect", Source: "a", SourcePort: "timeout", Target: "late"},
	})
	for want, answers := range map[string]map[string]engine.Decision{
		"Pay":    nil, // the way that covers most
		"Refuse": {"Approve": {Data: map[string]any{"decision": "rejected"}}},
		"Remind": {"Approve": {TimedOut: true}},
	} {
		ex := &domain.Execution{ID: domain.NewID(), WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: g, Check: true}
		if answers != nil {
			eng.Decide(ex.ID, answers)
		}
		res, waits := untilItRests(t, eng, ex, 0)
		if len(waits) != 0 || res.Status != domain.StatusSuccess {
			t.Fatalf("%s: %s, %+v", want, res.Status, waits)
		}
		for _, id := range []string{"yes", "no", "late"} {
			runs := runsOf(res, id)
			ran := len(runs) == 1 && runs[0].Status == domain.StatusSuccess
			if name := g.Node(id).Name; ran != (name == want) {
				t.Errorf("answered %v: %s ran: %v (%s)", answers, name, ran, steps(res))
			}
		}
	}
}
