package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// ResolveQuery carries the executable that was saved. The zero value saves none.
type ResolveQuery struct{ Saved codex.Expected }

// ResolveResult is the executable an agent may be started with, as it was proven.
type ResolveResult struct{ Probed codex.Probed }

// Resolve answers the one executable an agent may be started with. The saved one
// is taken where it is still what was saved, without a search; then the offered
// ones in the order of a search. Nothing that needs the owner's choice and
// nothing refused is run. Where none qualifies, the refusal is that of the first
// one that was run. It starts no task and opens no connection.
func (s *Service) Resolve(ctx context.Context, query ResolveQuery) (*ResolveResult, error) {
	var first error
	var tried codex.Expected
	if query.Saved.Path != "" {
		saved := s.read(ctx, query.Saved.Path)
		if saved != nil && saved.Verdict == codex.Offer && expectation(*saved) == query.Saved {
			probed, err := s.qualify(ctx, *saved)
			if err == nil {
				return &ResolveResult{Probed: probed}, nil
			}
			first, tried = err, query.Saved
		}
	}
	found, err := s.Discover(ctx, DiscoverQuery{})
	if err != nil {
		return nil, err
	}
	for _, candidate := range found.Candidates {
		if ctx.Err() != nil {
			break
		}
		if candidate.Verdict != codex.Offer || expectation(candidate) == tried {
			continue
		}
		probed, err := s.qualify(ctx, candidate)
		if err == nil {
			return &ResolveResult{Probed: probed}, nil
		}
		if first == nil {
			first = err
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if first == nil {
		return nil, &codex.Failure{Code: codex.HostNotConfigured}
	}
	return nil, first
}

func expectation(candidate codex.Candidate) codex.Expected {
	return codex.Expected{Path: candidate.Path, SHA256: candidate.Digest}
}

// measurement is one file as it was judged: its canonical path and its identity,
// which holds the digest of its bytes.
type measurement struct {
	path     string
	identity codex.Identity
}

// qualify runs an offered file once for as long as it stays that file. Only a
// proof that qualifies is kept. Two callers at once may both run it.
func (s *Service) qualify(ctx context.Context, candidate codex.Candidate) (codex.Probed, error) {
	key := measurement{candidate.Path, candidate.Identity}
	s.mu.lock()
	probed, known := s.qualified[key]
	s.mu.unlock()
	if known {
		return probed, nil
	}
	expected := expectation(candidate)
	probed, err := s.d.Probe.Pick(ctx, candidate.Path, &expected)
	if err != nil {
		return codex.Probed{}, err
	}
	if refused := probed.Delegable(); refused != nil {
		return codex.Probed{}, refused
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.qualified[key] = probed
	return probed, nil
}
