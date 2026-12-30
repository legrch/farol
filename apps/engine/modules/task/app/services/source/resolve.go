package source

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

const (
	MaxSnapshotBytes = 1 << 20
	Invalid          = "TASK_CURRENT_SOURCE_INVALID"
	Unavailable      = "TASK_CURRENT_SOURCE_UNAVAILABLE"
	Available        = "available"
	Absent           = "absent"
)

// ResolveQuery is one immutable saved snapshot and the caller's sampled clock.
type ResolveQuery struct {
	Settings    []byte
	NowMillis   int64
	JournalOnly bool
}

// ResolveResult is the status of the source, with the source and exact read it admits.
type ResolveResult struct {
	Status string
	Source *source.CodexSource
	Read   *source.ReadReference
}

// Resolve consumes one immutable caller snapshot and explicit sampled clock.
// Saved metadata is not a physical recheck, publication or Task admission.
func (s *Service) Resolve(ctx context.Context, query ResolveQuery) (*ResolveResult, error) {
	raw, nowMillis := query.Settings, query.NowMillis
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
		return &ResolveResult{Status: Absent}, nil
	}
	if facts.Status != "parsed" {
		return fail(Invalid)
	}
	saved := savedFacts(facts)
	if !saved.Codex() {
		return &ResolveResult{Status: Absent}, nil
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
		return &ResolveResult{Status: Absent}, nil
	case "ready":
		if !resolution.Selection.Valid() {
			return fail(Unavailable)
		}
	default:
		return fail(Unavailable)
	}
	derived := source.Derive(saved, nowMillis, resolution.Selection, query.JournalOnly)
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	if derived == nil {
		return &ResolveResult{Status: Absent}, nil
	}
	result := &ResolveResult{Status: Available, Source: derived}
	if !query.JournalOnly {
		result.Read = saved.Read()
	}
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	return result, nil
}

func fail(code string) (*ResolveResult, error) { return nil, &Failure{Code: code} }

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// savedFacts hands the decoded facts of the source to its rules.
func savedFacts(f client.TaskCurrentSettingsFacts) source.Saved {
	workspaces := make([]source.Workspace, len(f.Computer.Workspaces))
	for i, w := range f.Computer.Workspaces {
		workspaces[i] = source.Workspace(w)
	}
	return source.Saved{
		HostGeneration: f.NativeHosts.Generation, Route: f.NativeHosts.Route, Host: f.NativeHosts.Host,
		ComputerGeneration: f.Computer.Generation, Workspaces: workspaces,
		Verified: f.Setup.Verified, Reachable: f.Setup.Reachable, OutcomeUnknown: f.Setup.OutcomeUnknown,
	}
}
