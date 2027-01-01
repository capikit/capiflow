package engine_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/nodes"
)

// bench is where the steps of type test.gate work: each stays there until the
// test lets it go, by its name.
type bench struct {
	t    *testing.T
	mu   sync.Mutex
	at   []string        // who works now
	free map[string]bool // who may go (and does not stay, if it comes later)
	most int             // the most that worked at the same time
}

func newBench(t *testing.T) *bench { return &bench{t: t, free: map[string]bool{}} }

func (b *bench) Descriptor() nodes.Descriptor {
	return nodes.Descriptor{Type: "test.gate", Kind: nodes.KindAction, Risk: nodes.RiskRead, Outputs: []string{"main"}, Inputs: []string{"main"}}
}

func (b *bench) Execute(c nodes.Context) (nodes.Result, error) {
	name := c.Node().Name
	b.mu.Lock()
	b.at = append(b.at, name)
	b.most = max(b.most, len(b.at))
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.at = slices.Delete(b.at, slices.Index(b.at, name), slices.Index(b.at, name)+1)
	}()
	for {
		b.mu.Lock()
		free := b.free[name]
		b.mu.Unlock()
		if free {
			return nodes.Main(c.Input()), nil
		}
		select {
		case <-time.After(time.Millisecond):
		case <-c.Ctx().Done():
			return nil, c.Ctx().Err()
		}
	}
}

func (b *bench) works(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Contains(b.at, name)
}

func (b *bench) let(names ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range names {
		b.free[n] = true
	}
}

// comes waits until a step is at work.
func (b *bench) comes(name string) {
	b.t.Helper()
	until(b.t, name+" works", func() bool { return b.works(name) })
}

// stays sees that a step does not come to work while it has no slot.
func (b *bench) stays(name string) {
	b.t.Helper()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if b.works(name) {
			b.t.Fatalf("%s works without a slot", name)
		}
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

func gate(id, name string) domain.PatchOp {
	return domain.PatchOp{Op: "add_node", ID: id, Type: "test.gate", Name: name}
}

var start = domain.PatchOp{Op: "add_node", ID: "t", Type: "trigger.manual", Name: "Start"}

func submit(t *testing.T, eng *engine.Engine, ops ...domain.PatchOp) string {
	t.Helper()
	ex := &domain.Execution{WorkspaceID: "ws", WorkflowID: "wf", Mode: domain.ModeManual, Graph: graph(t, append([]domain.PatchOp{start}, ops...))}
	if err := eng.Submit(context.Background(), ex); err != nil {
		t.Fatal(err)
	}
	return ex.ID
}

// answer says yes to the step with this name once it waits.
func answer(t *testing.T, eng *engine.Engine, names ...string) {
	t.Helper()
	for _, name := range names {
		var w engine.Wait
		until(t, name+" waits", func() bool {
			i := slices.IndexFunc(eng.Waits("", ""), func(w engine.Wait) bool { return w.NodeName == name })
			if i >= 0 {
				w = eng.Waits("", "")[i]
			}
			return i >= 0
		})
		yes(t, eng, w)
	}
}

func ends(t *testing.T, eng *engine.Engine, ids ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, id := range ids {
		if ex, err := eng.Wait(ctx, "", id); err != nil || ex.Status != domain.StatusSuccess {
			t.Fatalf("the end: %s %q %v", ex.Status, ex.Error, err)
		}
	}
}

// twoBranches waits for two answers, and works after the first one.
func twoBranches(name string) []domain.PatchOp {
	return []domain.PatchOp{ask("a", name+" first"), ask("b", name+" second"), gate("w", name), link("t", "", "a"), link("t", "", "b"), link("a", "approved", "w")}
}

// With the limit full, a run that goes on in one branch takes its turn, also
// while another branch of it waits.
func TestABranchThatGoesOnTakesASlot(t *testing.T) {
	b := newBench(t)
	eng := startEngine(t, openStore(t), engine.Options{Workers: 1}, b)
	one := submit(t, eng, twoBranches("one")...)
	until(t, "both wait", func() bool { return len(eng.Waits("", one)) == 2 && eng.Busy() == 0 })
	other := submit(t, eng, gate("w", "other"), link("t", "", "w"))
	b.comes("other")
	answer(t, eng, "one first")
	b.stays("one")
	b.let("other")
	b.comes("one")
	ends(t, eng, other)
	b.let("one")
	answer(t, eng, "one second")
	ends(t, eng, one)
}

// A run keeps its slot while one branch works, when another begins to wait.
func TestAPauseKeepsTheSlotOfTheOtherBranch(t *testing.T) {
	b := newBench(t)
	eng := startEngine(t, openStore(t), engine.Options{Workers: 1}, b)
	one := submit(t, eng, ask("a", "Ask"), gate("w", "one"), link("t", "", "a"), link("t", "", "w"))
	b.comes("one")
	until(t, "it waits", func() bool { return len(eng.Waits("", one)) == 1 })
	other := submit(t, eng, gate("w", "other"), link("t", "", "w"))
	b.stays("other")
	b.let("one") // what is left of it waits
	b.comes("other")
	b.let("other")
	ends(t, eng, other)
	answer(t, eng, "Ask")
	ends(t, eng, one)
}

// A workflow and the ones it calls share one slot: with a limit of 1 nobody
// waits for a slot that the run itself holds.
func TestACalledWorkflowSharesTheSlot(t *testing.T) {
	b, st := newBench(t), openStore(t)
	eng := startEngine(t, st, engine.Options{Workers: 1}, b)
	callee := &domain.Workflow{WorkspaceID: "ws", Name: "Ask", Graph: graph(t, []domain.PatchOp{
		{Op: "add_node", ID: "t", Type: "trigger.called", Name: "Called"}, ask("a", "Boss"), gate("w", "called"), link("t", "", "a"), link("a", "approved", "w")})}
	if err := st.CreateWorkflow(context.Background(), callee); err != nil {
		t.Fatal(err)
	}
	call := domain.PatchOp{Op: "add_node", ID: "c", Type: "flow.call", Name: "Call", Params: map[string]any{"workflowId": callee.ID}}

	// The called one goes on while the other branch of the caller works.
	one := submit(t, eng, call, gate("w", "caller"), link("t", "", "c"), link("t", "", "w"))
	b.comes("caller")
	answer(t, eng, "Boss")
	b.comes("called")
	b.let("caller", "called")
	ends(t, eng, one)

	// And when all of it waited and the limit is full, it takes its turn.
	b.free = map[string]bool{}
	two := submit(t, eng, call, link("t", "", "c"))
	until(t, "it waits", func() bool { return len(eng.Waits("", "")) == 1 && eng.Busy() == 0 })
	other := submit(t, eng, gate("w", "other"), link("t", "", "w"))
	b.comes("other")
	answer(t, eng, "Boss")
	b.stays("called")
	b.let("other")
	b.comes("called")
	b.let("called")
	ends(t, eng, two, other)
}

// Many answers at once: one run works at a time, and all of them end.
func TestAnswersAtOnceShareTheSlots(t *testing.T) {
	b := newBench(t)
	eng := startEngine(t, openStore(t), engine.Options{Workers: 1}, b)
	names := []string{"one", "two", "three"}
	var ids, asked []string
	for _, n := range names {
		ids = append(ids, submit(t, eng, twoBranches(n)...))
		asked = append(asked, n+" first", n+" second")
	}
	until(t, "all wait", func() bool { return len(eng.Waits("", "")) == 6 && eng.Busy() == 0 })
	answer(t, eng, asked...)
	b.let(names...)
	ends(t, eng, ids...)
	if b.most != 1 {
		t.Errorf("%d worked at the same time", b.most)
	}
}

// Runs that were cut when the server stopped, one branch at work and another
// waiting, take their turns when it is back.
func TestRunsThatGoOnAfterARestartTakeSlots(t *testing.T) {
	b := newBench(t)
	s := newServer(t)
	s.stop()
	s.more, s.opts.Workers = []nodes.Node{b}, 3
	s.start()
	var ids []string
	names := []string{"one", "two", "three"}
	for _, n := range names {
		ids = append(ids, submit(t, s.eng, ask("a", n+" asks"), gate("w", n), link("t", "", "a"), link("t", "", "w")))
	}
	for _, n := range names {
		b.comes(n)
	}
	until(t, "all wait", func() bool { return len(s.eng.Waits("", "")) == 3 })
	b.mu.Lock()
	b.most = 0
	b.mu.Unlock()
	s.opts.Workers = 1
	s.restart()
	until(t, "one works", func() bool { return b.works("one") || b.works("two") || b.works("three") })
	time.Sleep(200 * time.Millisecond) // for the others to come, if they do
	b.let(names...)
	for _, n := range names {
		answer(t, s.eng, n+" asks")
	}
	ends(t, s.eng, ids...)
	if b.most != 1 {
		t.Errorf("%d worked at the same time", b.most)
	}
}

// A step that had no slot yet when the server stopped did not begin: it is done
// when the server is back, once.
func TestAStepWithNoSlotWhenTheServerStops(t *testing.T) {
	b := newBench(t)
	s := newServer(t)
	s.stop()
	s.more, s.opts.Workers = []nodes.Node{b}, 1
	s.start()
	id := submit(t, s.eng, ask("a", "Boss"), do("p", "Pay", "all"), link("t", "", "a"), link("a", "approved", "p"))
	until(t, "it waits", func() bool { return len(s.eng.Waits("", id)) == 1 && s.eng.Busy() == 0 })
	submit(t, s.eng, gate("w", "other"), link("t", "", "w"))
	b.comes("other")
	answer(t, s.eng, "Boss")
	s.restart()
	ends(t, s.eng, id)
	if s.work() != "Pay all" {
		t.Errorf("it did %q", s.work())
	}
}
