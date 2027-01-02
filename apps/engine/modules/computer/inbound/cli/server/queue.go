package server

import (
	"io"
	"sync"
	"time"

	"github.com/legrch/farol/pkg/pipe"
)

// maximumQueued is the most that waits for the reader of the stream, the line
// being written included: several times the largest answer, so only a client
// that has stopped reading gets there, and memory does not grow without end.
const maximumQueued = 64 << 20

// queue writes lines in the order they were put. Nobody who puts one waits for
// a slow reader of the stream: what it has not taken stays in memory.
//
// A line may come with a function that is called once if the stream does not
// take the line, and never under the queue's lock. It is not called for a line
// that the stream took.
type queue struct {
	out    io.Writer
	broken func()
	full   func()

	mu      sync.Mutex
	changed *sync.Cond
	lines   []queued
	// size is the bytes of the lines and of the one being written.
	size int
	// writing is the function of the line being written, until it is called.
	writing func()
	// closed refuses further lines, stopped ends the writer.
	closed  bool
	stopped bool
	// telling is there once the writer took what a broken stream lost, and
	// closed when each function of it was called.
	telling chan struct{}
	done    chan struct{} // closed when the writer has returned
}

type queued struct {
	data []byte
	lost func()
}

// newQueue starts the writer. broken is called once if the stream refuses a
// line; what is left is then dropped. full is called once if a line does not
// fit; what is queued is still written.
func newQueue(out io.Writer, broken, full func()) *queue {
	q := &queue{
		out:    out,
		broken: broken,
		full:   full,
		done:   make(chan struct{}),
	}
	q.changed = sync.NewCond(&q.mu)
	go q.write()
	return q
}

// put adds a line. lost may be nil.
func (q *queue) put(line []byte, lost func()) {
	q.mu.Lock()
	refused, filled := q.closed, !q.closed && len(line) > maximumQueued-q.size
	if filled {
		// A later line would otherwise get in front of this one.
		q.closed = true
	}
	if !refused && !filled {
		q.lines = append(q.lines, queued{line, lost})
		q.size += len(line)
		q.changed.Signal()
	}
	q.mu.Unlock()
	if refused || filled {
		tell(lost)
	}
	if filled {
		q.full()
	}
}

func tell(lost func()) {
	if lost != nil {
		lost()
	}
}

func (q *queue) write() {
	defer close(q.done)
	q.mu.Lock()
	for {
		for len(q.lines) == 0 && !q.stopped {
			q.changed.Wait()
		}
		if len(q.lines) == 0 {
			q.mu.Unlock()
			return
		}
		line := q.lines[0]
		q.lines[0], q.lines = queued{}, q.lines[1:]
		q.writing = line.lost
		q.mu.Unlock()
		err := pipe.RawLine(q.out, line.data)
		q.mu.Lock()
		lost := q.writing
		q.writing = nil
		q.size -= len(line.data)
		if err == nil {
			continue
		}
		behind := q.lines
		q.closed, q.lines = true, nil
		telling := make(chan struct{})
		q.telling = telling
		q.mu.Unlock()
		tell(lost)
		for _, one := range behind {
			tell(one.lost)
		}
		close(telling)
		q.broken()
		return
	}
}

// close refuses every further line.
func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
}

// flush waits until the stream has taken every line, for a time at most. What it
// has not taken then is given up. The line being written may still get out: it
// counts as not taken, which claims less than may have happened. Every loss was
// told when it returns, those that the writer tells included: only the stream is
// waited for no longer than the bound.
func (q *queue) flush(bound time.Duration) {
	q.mu.Lock()
	q.closed, q.stopped = true, true
	q.changed.Signal()
	q.mu.Unlock()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-q.done:
		return
	case <-timer.C:
	}
	q.mu.Lock()
	lost, behind, telling := q.writing, q.lines, q.telling
	q.writing, q.lines = nil, nil
	q.mu.Unlock()
	if telling != nil {
		<-telling
	}
	tell(lost)
	for _, one := range behind {
		tell(one.lost)
	}
}
