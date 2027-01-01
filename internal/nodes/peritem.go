package nodes

import (
	"fmt"
	"sync"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

// PerItem runs f for every item of in with bounded concurrency while keeping
// the output order. Goroutines make slow APIs or SSH hosts run in parallel.
//
// When the step has continue_on_error, a failure stays on its own item: that
// item goes on as its input plus "error" (after the step's retries, made for
// that item alone), and the items that worked keep their results. Without
// it, the first failure fails the step, as before.
//
// Each item that f gives was made from the one it got (see From).
func PerItem(c Context, in []domain.Item, concurrency int, f func(i int, it domain.Item) ([]domain.Item, error)) ([]domain.Item, error) {
	if len(in) == 0 {
		in = []domain.Item{{}}
	}
	if concurrency < 1 {
		concurrency = 1
	}
	node := c.Node()
	keepGoing := node.ContinueOnFail
	// The engine retries the whole step when it fails; with keepGoing the
	// step does not fail, so the retries are made here, item by item.
	attempts := 1
	if keepGoing {
		attempts = min(node.RetryOnFail+1, 5)
	}
	ctx := c.Ctx()
	results := make([][]domain.Item, len(in))
	errs := make([]error, len(in))
	item := func(i int) {
		for a := 0; a < attempts; a++ {
			if a > 0 {
				select {
				case <-time.After(time.Duration(a) * time.Second):
				case <-ctx.Done():
					return
				}
			}
			results[i], errs[i] = safeItem(f, i, in[i])
			if errs[i] == nil || ctx.Err() != nil {
				return
			}
		}
	}
	// Each one that takes items counts as at work in the run: the first with
	// the turn of the step, which the last to end leaves to it.
	workers := min(concurrency, len(in))
	atWork(c, workers-1)
	var (
		mu    sync.Mutex
		next  int
		alive = workers
	)
	take := func() (i int, ok bool) {
		mu.Lock()
		defer mu.Unlock()
		// One at a time, the first failure stops the rest: they are not sent
		// by a step that has already failed.
		failed := concurrency == 1 && !keepGoing && next > 0 && errs[next-1] != nil
		if next == len(in) || failed {
			if alive--; alive > 0 {
				atWork(c, -1)
			}
			return 0, false
		}
		next++
		return next - 1, true
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i, ok := take(); ok; i, ok = take() {
				item(i)
			}
		})
	}
	wg.Wait()
	// A stopped run is not an item's failure: the step stops.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []domain.Item
	for i := range in {
		if errs[i] != nil {
			if keepGoing {
				failed := domain.Item{}
				for k, v := range in[i] {
					failed[k] = v
				}
				failed["error"] = errs[i].Error()
				From(c, failed, in[i])
				out = append(out, failed)
				continue
			}
			if len(in) > 1 {
				return nil, fmt.Errorf("item %d: %w", i, errs[i])
			}
			return nil, errs[i]
		}
		for _, it := range results[i] {
			From(c, it, in[i])
		}
		out = append(out, results[i]...)
	}
	return out, nil
}

// atWork tells the run that more parts of a step are at work side by side, or
// fewer: each may come to wait (in a workflow it calls), and the run is at rest
// only when all do.
func atWork(c Context, more int) {
	if r, ok := c.(interface{ AtWork(more int) }); ok && more != 0 {
		r.AtWork(more)
	}
}

// safeItem runs f for one item. A panic in a goroutine would stop the whole
// server: it becomes that item's error instead.
func safeItem(f func(i int, it domain.Item) ([]domain.Item, error), i int, it domain.Item) (out []domain.Item, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("internal error: %v", r)
		}
	}()
	return f(i, it)
}
