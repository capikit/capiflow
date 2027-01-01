package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/nodes"
)

func timesOut(t *testing.T, eng *engine.Engine, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if ex, err := eng.Wait(ctx, "", id); err != nil || ex.Status != domain.StatusError || ex.Error != "execution timed out" {
		t.Fatalf("the end: %s %q %v", ex.Status, ex.Error, err)
	}
}

// The time of a run counts while one branch works, also when another waits.
func TestTheTimeLimitWhileABranchWaits(t *testing.T) {
	b := newBench(t)
	eng := startEngine(t, openStore(t), engine.Options{Workers: 2, Timeout: 500 * time.Millisecond}, b)
	timesOut(t, eng, submit(t, eng, ask("a", "Ask"), gate("w", "one"), link("t", "", "a"), link("t", "", "w")))
	if n := len(eng.Waits("", "")); n != 0 {
		t.Errorf("%d pauses of a run that ended", n)
	}
	// And so it does after one of two answers.
	two := submit(t, eng, twoBranches("two")...)
	until(t, "both wait", func() bool { return len(eng.Waits("", two)) == 2 && eng.Busy() == 0 })
	answer(t, eng, "two first")
	timesOut(t, eng, two)
}

// It does not count while all of the run waits, nor while it waits for a slot.
func TestTheTimeLimitWhileAllWaits(t *testing.T) {
	const limit = time.Second
	b := newBench(t)
	eng := startEngine(t, openStore(t), engine.Options{Workers: 1, Timeout: limit}, b)
	one := submit(t, eng, twoBranches("one")...)
	until(t, "both wait", func() bool { return len(eng.Waits("", one)) == 2 && eng.Busy() == 0 })
	time.Sleep(limit + 200*time.Millisecond)
	other := submit(t, eng, gate("w", "other"), link("t", "", "w"))
	b.comes("other")
	answer(t, eng, "one first") // its turn comes when the other one is out of time
	timesOut(t, eng, other)
	b.comes("one")
	b.let("one")
	until(t, "the second branch is all that is left", func() bool { return eng.Busy() == 0 })
	answer(t, eng, "one second")
	ends(t, eng, one)
}

// A run that goes on after a restart has the same limit.
func TestTheTimeLimitAfterARestart(t *testing.T) {
	b := newBench(t)
	s := newServer(t)
	s.stop()
	s.more = []nodes.Node{b}
	s.start()
	id := submit(t, s.eng, ask("a", "Ask"), gate("w", "one"), link("t", "", "a"), link("t", "", "w"))
	b.comes("one")
	until(t, "it waits", func() bool { return len(s.eng.Waits("", id)) == 1 })
	s.opts.Timeout = 500 * time.Millisecond
	s.restart()
	timesOut(t, s.eng, id)
}
