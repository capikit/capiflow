package store

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

// How long each step took is stored, also when the first one took no time.
func TestStepsKeepTheirTime(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	_, ws := seed(t, st)
	ex := &domain.Execution{WorkspaceID: ws.ID, WorkflowID: "wf", Mode: domain.ModeManual}
	must(t, st.CreateExecution(ctx, ex))
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	end := start.Add(2 * time.Second)
	step := func(id string, finished *time.Time, ms int64) domain.NodeRun {
		return domain.NodeRun{ExecutionID: ex.ID, NodeID: id, NodeName: id, Status: domain.StatusSuccess, StartedAt: start, FinishedAt: finished, DurationMs: ms}
	}
	must(t, st.SaveNodeRuns(ctx, []domain.NodeRun{step("1-start", &start, 0), step("2-wait", &end, 2000), step("3-cut", nil, 0)}))
	want := []int64{0, 2000, 0}

	got, err := st.Execution(ctx, ws.ID, ex.ID)
	must(t, err)
	slices.SortFunc(got.NodeRuns, func(a, b domain.NodeRun) int { return int(a.NodeID[0]) - int(b.NodeID[0]) })
	if len(got.NodeRuns) != len(want) {
		t.Fatalf("%d steps", len(got.NodeRuns))
	}
	for i, r := range got.NodeRuns {
		if r.DurationMs != want[i] {
			t.Errorf("%s: %d ms, not %d", r.NodeName, r.DurationMs, want[i])
		}
	}
}

// On a database that takes no DEFAULT among the values (SQLite), bun leaves a
// column out of a whole insert when it has its default in the first row: what
// the other rows have in it would be lost. So no row that is written several
// at a time has a default in its tags.
func TestRowsWrittenTogetherHaveNoDefaults(t *testing.T) {
	st := newStore(t)
	for _, row := range []any{nodeRunRow{}, pausedStepRow{}} {
		for _, f := range st.db.Table(reflect.TypeOf(row)).Fields {
			if f.NotNull && (f.SQLDefault != "" || f.NullZero) {
				t.Errorf("%T: %s has a default", row, f.Name)
			}
		}
	}
}
