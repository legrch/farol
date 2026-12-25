// Package progress lets a long read say that it moves. What it says is a count
// of the things read so far and nothing about them.
package progress

import (
	"context"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// line is what one report writes, before the count.
const line = "farol-reading "

// every is the time between two reports.
var every = time.Second

type counted struct {
	out   io.Writer
	count atomic.Uint64
	// mu serializes the reports; told is the count of the last one.
	mu   sync.Mutex
	told uint64
}

type key struct{}

// To returns a context whose reads are counted and reported to out.
func To(ctx context.Context, out io.Writer) context.Context {
	if out == nil {
		return ctx
	}
	return context.WithValue(ctx, key{}, &counted{out: out})
}

// Add counts n more things read. It does nothing for a context that To did not
// give.
func Add(ctx context.Context, n int) {
	if ctx == nil || n <= 0 {
		return
	}
	if c, ok := ctx.Value(key{}).(*counted); ok {
		c.count.Add(uint64(n))
	}
}

// Report writes the count, one line, each time it grew since the last line, until
// stop is called. A read that stops moving reports nothing, and a read shorter
// than the time between two reports writes nothing at all. stop writes what was
// counted after the last line and returns when no more will be written.
func Report(ctx context.Context) (stop func()) {
	if ctx == nil {
		return func() {}
	}
	c, ok := ctx.Value(key{}).(*counted)
	if !ok {
		return func() {}
	}
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				c.tell(false)
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(done)
		<-ended
		c.tell(true)
	})
}

// tell writes the count where it grew. The last word of a read is written only
// after an earlier one, so that a short read stays silent. A failed write is
// ignored: a reader that is gone does not stop the read.
func (c *counted) tell(last bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.count.Load()
	if now == c.told || last && c.told == 0 {
		return
	}
	c.told = now
	_, _ = io.WriteString(c.out, line+strconv.FormatUint(now, 10)+"\n")
}
