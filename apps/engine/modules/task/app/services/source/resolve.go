package source

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

// ResolveSourceQuery is one immutable saved snapshot and the caller's sampled clock.
type ResolveSourceQuery struct {
	Settings    []byte
	NowMillis   int64
	JournalOnly bool
}

// ResolveSourceResult is the status of the source, with the source it admits.
type ResolveSourceResult struct {
	Status string
	Source *source.CodexSource
}

// ResolveSource consumes one immutable caller snapshot and explicit sampled clock.
// Saved metadata is not a physical recheck, publication or Task admission.
func (s *Service) ResolveSource(ctx context.Context, q ResolveSourceQuery) (*ResolveSourceResult, error) {
	raw, nowMillis := q.Settings, q.NowMillis
	if s == nil || s.decoder == nil || s.resolver == nil || ctx == nil || ctx.Err() != nil {
		return fail(Unavailable)
	}
	if len(raw) > MaxSnapshotBytes || nowMillis < -source.MaxSafe || nowMillis > source.MaxSafe {
		return fail(Invalid)
	}
	facts, err := s.decoder.Decode(append([]byte(nil), raw...))
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	if err != nil {
		return fail(Invalid)
	}
	if facts.Status == "settings-invalid" {
		return &ResolveSourceResult{Status: Absent}, nil
	}
	if facts.Status != "parsed" {
		return fail(Invalid)
	}
	saved := savedFacts(facts)
	if !saved.Codex() {
		return &ResolveSourceResult{Status: Absent}, nil
	}
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	resolution, err := s.resolver.ResolveTaskSourceModel(ctx, append([]byte(nil), facts.Tasks...))
	if ctx.Err() != nil || err != nil {
		return fail(Unavailable)
	}
	switch resolution.Status {
	case "config-missing", "config-invalid", "harness-missing", "harness-unsupported", "model-missing":
		if resolution.Selection != nil {
			return fail(Unavailable)
		}
		return &ResolveSourceResult{Status: Absent}, nil
	case "ready":
		if !resolution.Selection.Valid() {
			return fail(Unavailable)
		}
	default:
		return fail(Unavailable)
	}
	derived := source.Derive(saved, nowMillis, resolution.Selection, q.JournalOnly)
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	if derived == nil {
		return &ResolveSourceResult{Status: Absent}, nil
	}
	result := &ResolveSourceResult{
		Status: Available,
		Source: derived,
	}
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	return result, nil
}

func fail(code string) (*ResolveSourceResult, error) {
	return nil, &Failure{Code: code}
}

type Failure struct {
	Code string
}

func (f *Failure) Error() string { return f.Code }

// savedFacts hands the decoded facts of the source to its rules.
func savedFacts(f clientport.TaskCurrentSettingsFacts) source.Saved {
	return source.Saved{
		HostGeneration:     f.NativeHosts.Generation,
		Route:              f.NativeHosts.Route,
		Host:               f.NativeHosts.Host,
		ComputerGeneration: f.Computer.Generation,
		Workspaces:         f.Computer.Workspaces,
		Verified:           f.Setup.Verified,
	}
}
