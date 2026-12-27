package codex

import (
	"context"
	"errors"
	"unicode/utf8"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// errText is a path that is not text: it would reach the caller as another path.
var errText = errors.New("a path that no answer can carry")

var discovering = invocation.Call[wire.Empty, *taskv1.CodexDiscovered]{
	Request: "Empty", Response: "TaskCodexDiscoverResponse", Result: shown,
	Ended: func(*wire.Empty) error { return context.Canceled },
}

// Discover looks once. It refuses as a whole what cannot be carried unchanged.
func (s *Server) Discover(ctx context.Context, _ *taskv1.CodexDiscover) (*taskv1.CodexDiscovered, error) {
	result, err := s.discovery.Discover(ctx, app.DiscoverQuery{})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := &taskv1.CodexDiscovered{Searched: result.Searched, Incomplete: result.Incomplete}
	for _, c := range result.Candidates {
		if !utf8.ValidString(c.Requested) || !utf8.ValidString(c.Path) {
			return nil, errText
		}
		candidate := &taskv1.CodexCandidate{RequestedPath: c.Requested, Path: c.Path, Source: string(c.Source), Origin: string(c.Origin), Verdict: string(c.Verdict),
			Sha256: optional(c.Digest), RefusalReason: optional(string(c.Refusal))}
		if c.Bytes >= 0 {
			size := uint64(c.Bytes)
			candidate.Bytes = &size
		}
		out.Candidates = append(out.Candidates, candidate)
	}
	for _, path := range result.Searched {
		if !utf8.ValidString(path) {
			return nil, errText
		}
	}
	return out, nil
}

// shown is an answer as the wire spells it, where an empty list is written.
func shown(out *taskv1.CodexDiscovered) (any, error) {
	answer := wire.TaskCodexDiscoverResponse{Candidates: []wire.TaskCodexCandidate{}, Searched: append([]string{}, out.GetSearched()...)}
	if out.GetIncomplete() {
		answer.Incomplete = &out.Incomplete
	}
	for _, c := range out.GetCandidates() {
		candidate := wire.TaskCodexCandidate{RequestedPath: c.GetRequestedPath(), Path: c.GetPath(), Source: c.GetSource(), Origin: c.GetOrigin(), Verdict: c.GetVerdict(),
			Sha256: c.Sha256, RefusalReason: c.RefusalReason}
		if c.Bytes != nil {
			size := envelope.Decimal(c.GetBytes())
			candidate.Bytes = &size
		}
		answer.Candidates = append(answer.Candidates, candidate)
	}
	return answer, nil
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
