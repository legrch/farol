package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func (s *Service) follow(r *run, a access.Answer, plan *access.Plan, state string, reduction access.Step, owed bool) {
	ctx := context.Background()
	defer func() {
		// Even stale consent can withdraw rights. Never retry a dispatched withdrawal.
		if reduction.Kind != "" && a.State != "done" && s.begin(r, reduction) {
			outcome := s.execute(ctx, reduction, r.stops)
			// An earlier unknown step stays the one that is told.
			if outcome.Status == "unknown" && (a.State != "unknown" || a.Step == "") {
				a.State, a.Code = "unknown", outcome.Code
				a.Step, a.WorkspaceID = reduction.Kind, reduction.WorkspaceID
			}
		}
		a.LeftStopped = owed && !a.Reconnected && s.deps.Connection.OwnerStops() == r.stops
		s.finish(r, a)
	}()
	if state != "" {
		a.State, a.Code = state, reason(state)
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
		if step == reduction {
			reduction = access.Step{}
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
				if step.Kind == "stop" {
					r.lostStop = &outcome.StopNumber
				}
			case step.Kind == "start" && outcome.Status == "refused":
				a.State = "done"
			default:
				a.State = "failed"
				if outcome.Status == "refused" || outcome.Code == reason("changed") {
					if _, end := plan.Next(s.deps.Settings.GuideDocument(ctx)); end == "changed" {
						a.State, a.Code = end, reason(end)
					}
				}
			}
			return
		}
		after := s.deps.Settings.GuideDocument(ctx)
		if end = plan.Accept(step, before, after); end != "" {
			a.State, a.Code = end, reason(end)
			return
		}
		if step.Kind == "start" {
			a.Reconnected = true
		}
		a.Step = ""
	}
}
