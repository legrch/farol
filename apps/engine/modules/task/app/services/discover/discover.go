package discover

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// DiscoverQuery carries nothing: the places are the service's own.
type DiscoverQuery struct{}

// DiscoverResult is what was offered and everywhere that was looked at.
// Incomplete says that some place was not judged in time: what is not here may
// exist.
type DiscoverResult struct {
	Candidates []codex.Candidate
	Searched   []string
	Incomplete bool
}

// Discover judges every place once. What it finished before the time ran out
// stands; what it did not finish is left out.
func (s *Service) Discover(ctx context.Context, _ DiscoverQuery) (*DiscoverResult, error) {
	ctx, cancel := s.d.WithTimeout(ctx, budget)
	defer cancel()
	unjudged := map[string]bool{}
	places, searched := s.places(ctx, unjudged)
	if len(places) > maximumPlaces || len(searched) > maximumPlaces {
		return nil, ErrUnbounded
	}
	// Two names of one file are read and judged once. A file that was not
	// finished is kept as nil and not read again.
	judged := map[string]*codex.Candidate{}
	var found []codex.Candidate
	for _, place := range places {
		if ctx.Err() != nil {
			unjudged[place.Path] = true
			continue
		}
		candidate, present, finished := s.resolve(ctx, place, judged)
		if !finished {
			unjudged[place.Path] = true
		} else if present {
			found = append(found, candidate)
		}
	}
	looked := []string{}
	for _, name := range searched {
		if !unjudged[name] {
			looked = append(looked, name)
		}
	}
	return &DiscoverResult{Candidates: codex.Choose(found), Searched: looked, Incomplete: len(unjudged) > 0}, nil
}

// places are the fixed paths and then the listed ones; searched names each
// listed directory and each path once. A directory that was not listed in time
// is marked unjudged.
func (s *Service) places(ctx context.Context, unjudged map[string]bool) ([]codex.Place, []string) {
	searched := []string{}
	seen := map[string]bool{}
	note := func(path string) {
		if !seen[path] {
			seen[path] = true
			searched = append(searched, path)
		}
	}
	places := append([]codex.Place(nil), s.d.Places.Fixed...)
	for _, listing := range s.d.Places.Listings {
		note(listing.Directory)
		bounded, end := s.d.WithTimeout(ctx, candidateBudget)
		versions, listed := within(bounded, s, listing.Directory, func(context.Context) []string {
			return s.d.Files.Versions(listing.Directory)
		})
		end()
		if !listed {
			unjudged[listing.Directory] = true
		}
		places = append(places, listing.Expand(versions)...)
	}
	for _, place := range places {
		note(place.Path)
	}
	return places, searched
}

// named is what one name holds and where it leads.
type named struct {
	entry     codex.Entry
	canonical string
	refusal   codex.Refusal
}

func (s *Service) look(ctx context.Context, path string) (named, bool) {
	ctx, end := s.d.WithTimeout(ctx, candidateBudget)
	defer end()
	return within(ctx, s, path, func(ctx context.Context) named {
		found := named{entry: s.d.Files.Entry(path)}
		if found.entry == codex.Named && ctx.Err() == nil {
			found.canonical, found.refusal = s.d.Files.Resolve(path)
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
func (s *Service) read(ctx context.Context, canonical string) *codex.Candidate {
	ctx, end := s.d.WithTimeout(ctx, candidateBudget)
	defer end()
	got, ok := within(ctx, s, canonical, func(ctx context.Context) judgment {
		candidate, finished := s.judge(ctx, canonical)
		return judgment{candidate, finished}
	})
	if !ok || !got.finished {
		return nil
	}
	return &got.candidate
}

// resolve answers what one name holds, whether it holds anything and whether
// that was finished within ctx.
func (s *Service) resolve(ctx context.Context, place codex.Place, judged map[string]*codex.Candidate) (codex.Candidate, bool, bool) {
	first, ok := s.look(ctx, place.Path)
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
		file = s.read(ctx, canonical)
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
		again, ok := s.look(ctx, place.Path)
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
func (s *Service) judge(ctx context.Context, canonical string) (codex.Candidate, bool) {
	file := codex.Place{Path: canonical}
	before := s.d.Files.Identify(ctx, canonical)
	if before.Refusal != "" {
		return refused(file, canonical, before), true
	}
	inspection := s.d.Signatures.Inspect(ctx, canonical)
	// A read that was given up does nothing more.
	if inspection.Unfinished || ctx.Err() != nil {
		return codex.Candidate{}, false
	}
	after := s.d.Files.Identify(ctx, canonical)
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

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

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
func (s *Service) hangs(path string) bool {
	for r, left := range s.reads {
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
func within[T any](ctx context.Context, s *Service, path string, read func(context.Context) T) (T, bool) {
	var found, none T
	var panicked any
	s.mu.lock()
	if s.closed || ctx.Err() != nil || s.hangs(path) {
		s.mu.unlock()
		return none, false
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &begun{path: path, over: make(chan struct{}), cancel: cancel}
	s.reads[r] = false
	s.mu.unlock()
	go func() {
		defer func() {
			panicked = recover()
			s.mu.lock()
			defer s.mu.unlock()
			delete(s.reads, r)
			close(r.over)
		}()
		found = read(ctx)
	}()
	select {
	case <-r.over:
	case <-ctx.Done():
	}
	s.mu.lock()
	defer s.mu.unlock()
	if !r.done() {
		s.reads[r] = true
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
