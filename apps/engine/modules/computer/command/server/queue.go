package server

import (
	"io"
	"sync"
	"time"

	"github.com/legrch/farol/pkg/pipe"
)

// queue writes lines in the order they were put. Nobody who puts one waits for
// a slow reader of the stream: what it has not taken stays in memory.
type queue struct {
	out    io.Writer
	broken func()

	mu      sync.Mutex
	changed *sync.Cond
	lines   [][]byte
	// closed refuses further lines, stopped ends the writer.
	closed, stopped bool
	done            chan struct{} // closed when the writer has returned
}

// newQueue starts the writer. broken is called once if the stream refuses a
// line; what is left is then dropped.
func newQueue(out io.Writer, broken func()) *queue {
	q := &queue{out: out, broken: broken, done: make(chan struct{})}
	q.changed = sync.NewCond(&q.mu)
	go q.write()
	return q
}

func (q *queue) put(line []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed {
		q.lines = append(q.lines, line)
		q.changed.Signal()
	}
}

func (q *queue) write() {
	defer close(q.done)
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		for len(q.lines) == 0 && !q.stopped {
			q.changed.Wait()
		}
		if len(q.lines) == 0 {
			return
		}
		line := q.lines[0]
		q.lines[0], q.lines = nil, q.lines[1:]
		q.mu.Unlock()
		err := pipe.RawLine(q.out, line)
		if err != nil {
			q.broken()
		}
		q.mu.Lock()
		if err != nil {
			q.closed, q.lines = true, nil
			return
		}
	}
}

// close refuses every further line.
func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
}

// flush waits until the stream has taken every line, for a time at most.
func (q *queue) flush(bound time.Duration) {
	q.mu.Lock()
	q.closed, q.stopped = true, true
	q.changed.Signal()
	q.mu.Unlock()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-q.done:
	case <-timer.C:
	}
}
