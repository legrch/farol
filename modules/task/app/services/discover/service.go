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
	budget        = 25 * time.Second
	maximumPlaces = 128
)

// ErrIncomplete says that not every place was judged, so nothing is offered.
var ErrIncomplete = failure.New(failure.Unavailable, "CODEX_HOST_DISCOVERY_FAILED")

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
type DiscoverResult struct {
	Candidates []codex.Candidate
	Searched   []string
}

// Discover judges every place once.
func (s *Service) Discover(ctx context.Context, _ DiscoverQuery) (*DiscoverResult, error) {
	ctx, cancel := s.d.WithTimeout(ctx, budget)
	defer cancel()
	places, searched := s.places()
	if len(places) > maximumPlaces {
		return nil, ErrIncomplete
	}
	// Two names of one file are read and judged once.
	judged := map[string]codex.Candidate{}
	var found []codex.Candidate
	for _, place := range places {
		candidate, present := s.resolve(ctx, place, judged)
		// What was answered after the deadline is no evidence.
		if ctx.Err() != nil {
			return nil, ErrIncomplete
		}
		if present {
			found = append(found, candidate)
		}
	}
	return &DiscoverResult{Candidates: codex.Choose(found), Searched: searched}, nil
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

func (s *Service) resolve(ctx context.Context, place codex.Place, judged map[string]codex.Candidate) (codex.Candidate, bool) {
	switch s.d.Files.Entry(place.Path) {
	case codex.Named:
	case codex.Other:
		return codex.Refuse(place, place.Path, codex.NotRegular), true
	default:
		return codex.Candidate{}, false
	}
	canonical, refusal := s.d.Files.Resolve(place.Path)
	if refusal != "" {
		return codex.Refuse(place, place.Path, refusal), true
	}
	candidate, known := judged[canonical]
	if !known {
		candidate = s.judge(ctx, place, canonical)
		judged[canonical] = candidate
	}
	candidate.Requested, candidate.Source = place.Path, place.Source
	return candidate, true
}

// judge binds the signature verdict to the bytes that are reported: the
// signature tool reads a path, so the file is read again after it and the name
// must still lead to it.
func (s *Service) judge(ctx context.Context, place codex.Place, canonical string) codex.Candidate {
	before := s.d.Files.Identify(ctx, canonical)
	if before.Refusal != "" {
		return refused(place, canonical, before)
	}
	inspection := s.d.Signatures.Inspect(ctx, canonical)
	after := s.d.Files.Identify(ctx, canonical)
	if after.Refusal != "" {
		return refused(place, canonical, after)
	}
	again, refusal := s.d.Files.Resolve(place.Path)
	if before.Identity != after.Identity || refusal != "" || again != canonical {
		changed := codex.Refuse(place, canonical, codex.Changed)
		changed.Bytes, changed.Digest = after.Identity.Size, after.Identity.Digest
		return changed
	}
	return codex.Judge(place, canonical, before.Identity, inspection)
}

func refused(place codex.Place, canonical string, identified codex.Identified) codex.Candidate {
	candidate := codex.Refuse(place, canonical, identified.Refusal)
	if identified.Measured {
		candidate.Bytes = identified.Identity.Size
	}
	return candidate
}
