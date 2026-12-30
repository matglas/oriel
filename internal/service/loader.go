package service

import (
	"context"
	"sync"
	"time"
)

// jobTimeout bounds one background unit of work (a snapshot refresh or one
// on-demand view such as health). It is generous because bd itself has a
// per-command timeout.
const jobTimeout = 60 * time.Second

const (
	priorityLow = iota
	priorityNormal
	priorityUrgent
)

// jobQueue runs background bd-backed work with a fixed number of workers.
// Work is keyed so the same project/view is never queued twice. Urgent work
// (the page or panel the user is waiting on) jumps ahead of background
// refreshes and prewarm work.
type jobQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	urgent []string
	normal []string
	low    []string
	active map[string]func(context.Context)
}

func newJobQueue(workers int) *jobQueue {
	if workers < 1 {
		workers = 1
	}
	q := &jobQueue{active: map[string]func(context.Context){}}
	q.cond = sync.NewCond(&q.mu)
	for i := 0; i < workers; i++ {
		go q.worker()
	}
	return q
}

// enqueue adds fn under key unless a job with that key is already queued.
func (q *jobQueue) enqueue(key string, fn func(context.Context), priority int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.active[key]; ok {
		return false
	}
	q.active[key] = fn
	switch priority {
	case priorityUrgent:
		// Newest urgent request first: the view the user just opened should
		// not wait behind earlier background page loads.
		q.urgent = append(q.urgent, key)
	case priorityLow:
		q.low = append(q.low, key)
	default:
		q.normal = append(q.normal, key)
	}
	q.cond.Signal()
	return true
}

func (q *jobQueue) popLocked() string {
	if n := len(q.urgent); n > 0 {
		key := q.urgent[n-1]
		q.urgent = q.urgent[:n-1]
		return key
	}
	if len(q.normal) > 0 {
		key := q.normal[0]
		q.normal = q.normal[1:]
		return key
	}
	if len(q.low) > 0 {
		key := q.low[0]
		q.low = q.low[1:]
		return key
	}
	return ""
}

func (q *jobQueue) worker() {
	for {
		q.mu.Lock()
		key := ""
		for key == "" {
			key = q.popLocked()
			if key == "" {
				q.cond.Wait()
			}
		}
		fn := q.active[key]
		// Remove the key before running so a caller that sees the finished
		// state can immediately queue the next refresh without racing.
		delete(q.active, key)
		q.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
		fn(ctx)
		cancel()
	}
}
