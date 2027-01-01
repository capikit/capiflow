package engine

import (
	"context"
	"sync"
)

// slots bounds how many executions run steps at the same time. One that works
// holds a slot, whatever its other branches do. One where all that is left
// waits (for a date, a call or a person) gives it back, so any number of them
// may wait without stopping the others from running. The workflows that a run
// calls are in its slot.
type slots struct {
	free chan struct{}
	mu   sync.Mutex
	held map[string]*slotHold
}

// slotHold is what one execution has: a slot or not, and, while one of its
// steps waits for a slot for all of them, what says that it no longer does.
type slotHold struct {
	has    bool
	asking chan struct{}
	limit  *budget // its time, which counts while it has a slot
}

func newSlots(n int) *slots {
	s := &slots{free: make(chan struct{}, n), held: map[string]*slotHold{}}
	for i := 0; i < n; i++ {
		s.free <- struct{}{}
	}
	return s
}

// acquire takes a slot, or reports false when ctx ends first.
func (s *slots) acquire(ctx context.Context) bool {
	select {
	case <-s.free:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *slots) release() { s.free <- struct{}{} }

// begin records that an execution starts with the slot just acquired.
func (s *slots) begin(id string) {
	s.mu.Lock()
	s.held[id] = &slotHold{has: true}
	s.mu.Unlock()
}

// join records an execution that goes on after a restart: it holds no slot
// until a step of it works.
func (s *slots) join(id string) {
	s.mu.Lock()
	s.held[id] = &slotHold{}
	s.mu.Unlock()
}

// limit gives an execution its time limit.
func (s *slots) limit(id string, b *budget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.held[id]; h != nil {
		if h.limit = b; !h.has {
			b.pause()
		}
	}
}

// end gives back the slot of an execution that is over.
func (s *slots) end(id string) {
	s.rest(id)
	s.mu.Lock()
	delete(s.held, id)
	s.mu.Unlock()
}

// rest gives the slot back while nothing of the execution is at work. It does
// not block: there is room for every slot.
func (s *slots) rest(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.held[id]; h != nil && h.has {
		h.has = false
		h.limit.pause()
		s.release()
	}
}

// work is called by a step that is counted at work (see tree), before it goes
// on: it returns when the execution holds a slot, or false when ctx ends, which is
// a run being stopped. Of many steps that come at once, one asks for all.
func (s *slots) work(ctx context.Context, id string) bool {
	for ctx.Err() == nil {
		s.mu.Lock()
		h := s.held[id]
		if h == nil || h.has {
			s.mu.Unlock()
			return true
		}
		if asking := h.asking; asking != nil {
			s.mu.Unlock()
			select {
			case <-asking:
			case <-ctx.Done():
			}
			continue
		}
		asking := make(chan struct{})
		h.asking = asking
		s.mu.Unlock()
		got := s.acquire(ctx)
		s.mu.Lock()
		if h.asking = nil; got && s.held[id] == h {
			h.has = true
			h.limit.resume()
		} else if got {
			s.release()
		}
		s.mu.Unlock()
		close(asking)
	}
	return false
}
