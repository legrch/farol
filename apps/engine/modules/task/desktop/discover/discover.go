// Package discover offers the desktop the one read of the local Codex
// executables. It carries no path in: where to look is Task's own.
package discover

import (
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Discovery looks once.
type Discovery interface {
	Discover(ctx context.Context, query app.DiscoverQuery) (*app.DiscoverResult, error)
}

// Methods is the desktop's method set of this read. It waits on the signature
// tool, so it runs beside the other calls.
func Methods(discovery Discovery) map[string]envelope.Method {
	return map[string]envelope.Method{"task.codex.discover": {Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var body wire.Empty
		if !envelope.DecodeRead(request, "Empty", &body) {
			return envelope.InvalidRequest()
		}
		result, err := discovery.Discover(ctx, app.DiscoverQuery{})
		if err != nil || ctx.Err() != nil {
			return unavailable()
		}
		return answer(result)
	}}}
}

// answer refuses as a whole what the wire cannot carry unchanged: a path that
// is not text would reach the desktop as another path.
func answer(result *app.DiscoverResult) (*envelope.Outcome, error) {
	response := wire.TaskCodexDiscoverResponse{Candidates: []wire.TaskCodexCandidate{}, Searched: []string{}}
	for _, c := range result.Candidates {
		if !utf8.ValidString(c.Requested) || !utf8.ValidString(c.Path) {
			return unavailable()
		}
		candidate := wire.TaskCodexCandidate{RequestedPath: c.Requested, Path: c.Path, Source: string(c.Source), Origin: string(c.Origin), Verdict: string(c.Verdict)}
		if c.Bytes >= 0 {
			size := strconv.FormatInt(c.Bytes, 10)
			candidate.Bytes = &size
		}
		if c.Digest != "" {
			digest := c.Digest
			candidate.Sha256 = &digest
		}
		if c.Refusal != "" {
			reason := string(c.Refusal)
			candidate.RefusalReason = &reason
		}
		response.Candidates = append(response.Candidates, candidate)
	}
	for _, path := range result.Searched {
		if !utf8.ValidString(path) {
			return unavailable()
		}
		response.Searched = append(response.Searched, path)
	}
	if result.Incomplete {
		response.Incomplete = &result.Incomplete
	}
	raw, err := json.Marshal(response)
	if err != nil || wire.Validate("TaskCodexDiscoverResponse", raw) != nil {
		return unavailable()
	}
	return &envelope.Outcome{Status: "ok", Data: raw}, nil
}

func unavailable() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "unavailable", Code: app.ErrUnbounded.Error()}, nil
}
