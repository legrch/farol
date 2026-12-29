package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func (s *Service) follow(r *run, a access.Answer, plan *access.Plan, state string, reduction access.Step, owed bool) {
	ctx := context.Background()
	defer func() {
		a.LeftStopped = owed && !a.Reconnected && s.deps.Connection.OwnerStops() == r.stops
		s.finish(r, a)
	}()
	if state == "unknown" {
		a.State, a.Code = state, reason(state)
		s.withdraw(ctx, r, &a, reduction)
		return
	}
	for {
		before := s.deps.Settings.GuideDocument(ctx)
		step, end := plan.Next(before)
		if end != "" {
			a.State, a.Code = end, reason(end)
			return
		}
		if step.Kind == "verify" || step.Kind == "check" {
			step.CheckID = s.deps.NewID()
		}
		a.Step, a.WorkspaceID = step.Kind, step.WorkspaceID
		if !s.begin(r, step) {
			a.State, a.Code = "refused", "SETTINGS_UNAVAILABLE"
			return
		}
		if step.Kind == "start" && s.deps.Connection.OwnerStops() != r.stops {
			a.State, a.Step = "done", ""
			return
		}
		outcome := s.execute(ctx, step, r.stops)
		if step.Kind == "stop" {
			owed = owed || s.deps.Resume.OwesGuide()
		}
		if outcome.Status != "done" || outcome.Code != "" {
			a.Code = outcome.Code
			switch {
			case outcome.Status != "refused" && outcome.Status != "failed" && outcome.Status != "done":
				a.State = "unknown"
			case step.Kind == "start" && outcome.Status == "refused":
				a.State = "done"
			default:
				a.State = "failed"
			}
			if step.Kind == "stop" {
				s.withdraw(ctx, r, &a, reduction)
			}
			return
		}
		after := s.deps.Settings.GuideDocument(ctx)
		if end = plan.Accept(step, before, after); end != "" {
			a.State, a.Code = end, reason(end)
			if step.Kind == "stop" {
				s.withdraw(ctx, r, &a, reduction)
			}
			return
		}
		if step.Kind == "start" {
			a.Reconnected = true
		}
		a.Step = ""
	}
}

// A lost Stop never suppresses a withdrawal. No other step follows it.
func (s *Service) withdraw(ctx context.Context, r *run, a *access.Answer, step access.Step) {
	if step.Kind == "" || !s.begin(r, step) {
		return
	}
	outcome := s.execute(ctx, step, r.stops)
	// A second lost answer must not hide the Stop only a Disconnect can settle.
	if outcome.Status == "unknown" && !(a.Step == "stop" && a.State == "unknown") {
		a.State, a.Code, a.Step, a.WorkspaceID = "unknown", outcome.Code, step.Kind, step.WorkspaceID
	}
}
