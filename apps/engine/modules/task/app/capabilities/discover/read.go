package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// named is what one name holds and where it leads.
type named struct {
	entry     codex.Entry
	canonical string
	refusal   codex.Refusal
}

func (c *Capability) look(ctx context.Context, path string) (named, bool) {
	ctx, end := c.d.Deadlines.WithTimeout(ctx, candidateBudget)
	defer end()
	return within(ctx, c, path, func(ctx context.Context) named {
		found := named{entry: c.d.Files.Entry(path)}
		if found.entry == codex.Named && ctx.Err() == nil {
			resolved := c.d.Files.Resolve(path)
			found.canonical, found.refusal = resolved.Path, resolved.Refusal
		}
		return found
	})
}

// judgment is what was found out about one file, where that was finished.
type judgment struct {
	candidate codex.Candidate
	finished  bool
}

// read judges one canonical file. There is no evidence of one that was not
// finished within ctx.
func (c *Capability) read(ctx context.Context, canonical string) *codex.Candidate {
	ctx, end := c.d.Deadlines.WithTimeout(ctx, candidateBudget)
	defer end()
	got, ok := within(ctx, c, canonical, func(ctx context.Context) judgment {
		candidate, finished := c.judge(ctx, canonical)
		return judgment{candidate, finished}
	})
	if !ok || !got.finished {
		return nil
	}
	return &got.candidate
}

// resolve answers what one name holds, whether it holds anything and whether
// that was finished within ctx.
func (c *Capability) resolve(ctx context.Context, place codex.Place, judged map[string]*codex.Candidate) (codex.Candidate, bool, bool) {
	first, ok := c.look(ctx, place.Path)
	if !ok {
		return codex.Candidate{}, false, false
	}
	switch first.entry {
	case codex.Named:
	case codex.Other:
		return codex.Refuse(place, place.Path, codex.NotRegular), true, true
	default:
		return codex.Candidate{}, false, true
	}
	if first.refusal != "" {
		return codex.Refuse(place, place.Path, first.refusal), true, true
	}
	canonical := first.canonical
	file, known := judged[canonical]
	if !known {
		file = c.read(ctx, canonical)
		judged[canonical] = file
	}
	if file == nil {
		return codex.Candidate{}, false, false
	}
	candidate := *file
	candidate.Requested, candidate.Source = place.Path, place.Source
	// Each name is checked for itself, after the signature: one that moved says
	// nothing of another.
	if candidate.Refusal == "" {
		again, ok := c.look(ctx, place.Path)
		if !ok {
			return codex.Candidate{}, false, false
		}
		if again.entry != codex.Named || again.refusal != "" || again.canonical != canonical {
			changed := codex.Refuse(place, canonical, codex.Changed)
			changed.Bytes, changed.Digest = candidate.Bytes, candidate.Digest
			return changed, true, true
		}
	}
	return candidate, true, true
}

// judge binds the signature verdict to the bytes that are reported: the
// signature tool reads a path, so the file is read again after it. It reports
// false where that tool did not answer in time.
func (c *Capability) judge(ctx context.Context, canonical string) (codex.Candidate, bool) {
	file := codex.Place{Path: canonical}
	before := c.d.Files.Identify(ctx, canonical)
	if before.Refusal != "" {
		return refused(file, canonical, before), true
	}
	inspection := c.d.Signatures.Inspect(ctx, canonical)
	// A read that was given up does nothing more.
	if inspection.Unfinished || ctx.Err() != nil {
		return codex.Candidate{}, false
	}
	after := c.d.Files.Identify(ctx, canonical)
	if after.Refusal != "" {
		return refused(file, canonical, after), true
	}
	if before.Identity != after.Identity {
		changed := codex.Refuse(file, canonical, codex.Changed)
		changed.Bytes, changed.Digest = after.Identity.Size, after.Identity.Digest
		return changed, true
	}
	return codex.Judge(file, canonical, before.Identity, inspection), true
}

func refused(place codex.Place, canonical string, identified codex.Identified) codex.Candidate {
	candidate := codex.Refuse(place, canonical, identified.Refusal)
	if identified.Measured {
		candidate.Bytes = identified.Identity.Size
	}
	return candidate
}

// A call on a file system that hangs cannot be cancelled: its goroutine is left
// to wait, what it finds is dropped, and no read of its path is begun until it
// returns. Close still waits for it.

// begun is one read of a path, made beside its search.
type begun struct {
	path string
	over chan struct{}
	// cancel ends the context of the read and of the wait for it.
	cancel context.CancelFunc
}

func (r *begun) done() bool {
	select {
	case <-r.over:
		return true
	default:
		return false
	}
}

// hangs reports a read of path that was left to run. It is called with mu held.
func (c *Capability) hangs(path string) bool {
	for r, left := range c.reads {
		if left && r.path == path {
			return true
		}
	}
	return false
}

// within makes one read of path beside the search and waits for it within ctx.
// It reports false where nothing was found out: the read did not end in time, or
// was not begun, as none is after Close. What was answered after the bound is no
// evidence. A panic of a read that is waited for is its search's.
func within[T any](ctx context.Context, c *Capability, path string, read func(context.Context) T) (T, bool) {
	var found, none T
	var panicked any
	c.mu.Lock()
	if c.closed || ctx.Err() != nil || c.hangs(path) {
		c.mu.Unlock()
		return none, false
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &begun{
		path:   path,
		over:   make(chan struct{}),
		cancel: cancel,
	}
	c.reads[r] = false
	c.mu.Unlock()
	go func() {
		defer func() {
			panicked = recover()
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.reads, r)
			close(r.over)
		}()
		found = read(ctx)
	}()
	select {
	case <-r.over:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !r.done() {
		c.reads[r] = true
		return none, false
	}
	if panicked != nil {
		panic(panicked)
	}
	if ctx.Err() != nil {
		return none, false
	}
	return found, true
}
