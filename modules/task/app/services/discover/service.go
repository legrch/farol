// Package discover finds the local Codex executables that may be offered to the
// owner, in a bounded set of places and within a bounded time. It runs no
// candidate: the probe of the chosen one stays the authority on whether it runs.
package discover

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/domain/codex"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

const (
	// The desktop waits no longer than half a minute for one call.
	budget = 25 * time.Second
	// A file that does not answer must not spend the whole search.
	candidateBudget = 10 * time.Second
	// What the desktop's evidence schema accepts, of candidates and of searched
	// names alike.
	maximumPlaces = 32
)

// ErrUnbounded says that there are more places than an answer may name, so
// nothing is offered.
var ErrUnbounded = failure.New(failure.Unavailable, "CODEX_HOST_DISCOVERY_FAILED")

// Dependencies are a Service's ports. WithTimeout is the context function of
// that name, injected because this layer may not reach it.
type Dependencies struct {
	Places      codex.Places
	Files       client.Executables
	Signatures  client.Signatures
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Service holds no result: each call looks again.
type Service struct{ d Dependencies }

// New is inert.
func New(d Dependencies) *Service { return &Service{d: d} }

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
	places, searched := s.places()
	if len(places) > maximumPlaces || len(searched) > maximumPlaces {
		return nil, ErrUnbounded
	}
	// Two names of one file are read and judged once. A file that was not
	// finished is kept as nil and not read again.
	judged := map[string]*codex.Candidate{}
	unjudged := map[string]bool{}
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
// listed directory and each path once.
func (s *Service) places() ([]codex.Place, []string) {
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
		places = append(places, listing.Expand(s.d.Files.Versions(listing.Directory))...)
	}
	for _, place := range places {
		note(place.Path)
	}
	return places, searched
}

// resolve answers what one name holds, whether it holds anything and whether
// that was finished.
func (s *Service) resolve(ctx context.Context, place codex.Place, judged map[string]*codex.Candidate) (codex.Candidate, bool, bool) {
	switch s.d.Files.Entry(place.Path) {
	case codex.Named:
	case codex.Other:
		return codex.Refuse(place, place.Path, codex.NotRegular), true, true
	default:
		return codex.Candidate{}, false, true
	}
	canonical, refusal := s.d.Files.Resolve(place.Path)
	if refusal != "" {
		return codex.Refuse(place, place.Path, refusal), true, true
	}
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
		if again, refusal := s.d.Files.Resolve(place.Path); refusal != "" || again != canonical {
			changed := codex.Refuse(place, canonical, codex.Changed)
			changed.Bytes, changed.Digest = candidate.Bytes, candidate.Digest
			return changed, true, true
		}
	}
	return candidate, true, true
}

// read judges one canonical file within its own bound. What was answered after
// the bound is no evidence, so there is none.
func (s *Service) read(ctx context.Context, canonical string) *codex.Candidate {
	ctx, cancel := s.d.WithTimeout(ctx, candidateBudget)
	defer cancel()
	candidate, finished := s.judge(ctx, canonical)
	if !finished || ctx.Err() != nil {
		return nil
	}
	return &candidate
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
	if inspection.Unfinished {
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
