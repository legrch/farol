package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

type GuideCommand struct{ Request access.Request }
type GuideResult struct{ access.Answer }

// Guide reserves the turn before reading consent. Close joins even an admission
// that is still reading the document.
func (s *Service) Guide(ctx context.Context, cmd GuideCommand) (*GuideResult, error) {
	req := cmd.Request
	stops := s.deps.Connection.OwnerStops()
	answer := access.Answer{OperationID: req.OperationID, WorkspaceID: req.WorkspaceID, State: "running"}
	s.lock()
	switch {
	case s.closed || req.OperationID == "":
		answer.State, answer.Code = "refused", "SETTINGS_UNAVAILABLE"
	case s.results[req.OperationID] != nil:
		answer.State, answer.Code = "refused", "computer_folder_repeated"
	case s.active != nil:
		answer.State, answer.Code = "busy", "AUTHORITY_CHANGE_IN_PROGRESS"
	}
	if answer.State != "running" {
		s.unlock()
		return &GuideResult{answer}, nil
	}
	r := &run{answer: answer, stops: stops, done: make(chan struct{})}
	s.results[req.OperationID], s.active = r, r
	pending := s.uncertain
	s.unlock()
	if pending != nil && s.deps.Connection.ConfirmedStops() > *pending {
		s.lock()
		s.uncertain = nil
		s.unlock()
		pending = nil
	}
	d := s.deps.Settings.GuideDocument(ctx)
	owed := s.deps.Resume.OwesGuide()
	plan, state := access.New(req, s.deps.BuildID, d, owed)
	if pending != nil && (state == "" || state == "unknown") {
		state, answer.Step = "unknown", "stop"
	}
	// The addition is spent only by a request whose consent holds. Without it the
	// folder is checked, and nothing is approved beside it.
	if state == "" && req.Continues == "addition" && s.deps.Folder.NewlyAdded(req.WorkspaceID, req.Generation) {
		req.NewlyAdded = true
		plan, state = access.New(req, s.deps.BuildID, d, owed)
	}
	reduction, reduces := access.Reduction(req, d)
	if state != "" && (!reduces || state == "refused") {
		answer.State = state
		answer.Code = reason(state)
		s.finish(r, answer)
		return &GuideResult{answer}, nil
	}
	go s.follow(r, answer, plan, state, reduction, owed)
	return &GuideResult{answer}, nil
}

func reason(state string) string {
	switch state {
	case "changed":
		return "WORKSPACE_ROOT_CHANGED"
	case "unknown":
		return "SETTINGS_WRITE_FAILED"
	case "refused":
		return "SETTINGS_INPUT_INVALID"
	default:
		return ""
	}
}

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
		if step.Kind == reduction.Kind && step.Value == reduction.Value && step.WorkspaceID == reduction.WorkspaceID {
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

func (s *Service) finish(r *run, answer access.Answer) {
	s.lock()
	defer s.unlock()
	r.answer = answer
	if r.lostStop != nil {
		s.uncertain = r.lostStop
	}
	s.active = nil
	close(r.done)
}

func (s *Service) begin(r *run, step access.Step) bool {
	s.lock()
	defer s.unlock()
	if s.closed {
		return false
	}
	r.answer.Step = step.Kind
	r.answer.WorkspaceID = step.WorkspaceID
	return true
}

func (s *Service) execute(ctx context.Context, step access.Step, stops uint64) capability.GuideOutcome {
	switch step.Kind {
	case "stop":
		return s.deps.Connection.StopGuide(ctx)
	case "start":
		return s.deps.Connection.StartGuide(ctx, stops)
	case "check":
		return s.deps.Folder.CheckGuide(ctx, step)
	default:
		return s.deps.Authority.ApplyGuide(ctx, step)
	}
}
