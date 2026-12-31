package guide

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	pendingSteps := access.Reductions(req, d)
	if state != "" && (len(pendingSteps) == 0 || state == "refused") {
		answer.State = state
		answer.Code = reason(state)
		s.finish(r, answer)
		return &GuideResult{answer}, nil
	}
	go s.follow(r, answer, plan, state, pendingSteps, owed)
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

func (s *Service) follow(r *run, a access.Answer, plan *access.Plan, state string, pending []access.Step, owed bool) {
	ctx := context.Background()
	// Full is saved: what follows only restores what that write withdrew. From
	// then on every end that is not done names a step of the restoration, verify,
	// check or start, which tells the caller that the write holds.
	saved := false
	// restored notes what a saved Full has still to restore, and ends it where
	// nothing is left.
	restored := func(d *document.Object) bool {
		next, end := plan.Next(d)
		switch end {
		case "":
			a.Step, a.WorkspaceID = next.Kind, next.WorkspaceID
		case "done":
			a.State, a.Step = end, ""
		}
		return end == "done"
	}
	defer func() {
		// Preserve the first failure. Only undispatched withdrawals may follow it.
		for _, step := range pending {
			if a.State == "done" || !s.begin(r, step) {
				break
			}
			s.execute(ctx, step, r.stops)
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
			if saved {
				a.State, a.Step = "done", ""
				return
			}
			a.State, a.Code = "refused", "SETTINGS_UNAVAILABLE"
			return
		}
		if step.Kind == "start" && s.deps.Connection.OwnerStops() != r.stops {
			a.State, a.Step = "done", ""
			return
		}
		if i := slices.Index(pending, step); i >= 0 {
			pending = slices.Delete(pending, i, i+1)
		}
		outcome := s.execute(ctx, step, r.stops)
		if step.CommandGeneration != nil && outcome.Status == "refused" && outcome.Code == string(settings.AuthorityMoved) {
			a.State, a.Code = "changed", reason("changed")
			return
		}
		if step.CommitsFull() {
			a.State, a.Code = outcome.Status, outcome.Code
			switch a.State {
			case "done":
				a.Step = ""
			case "refused":
				return
			default:
				a.State = "unknown"
				return
			}
			// A saved write with a caveat restores nothing. Nor does one whose
			// scope moved, and no later reading changes what became of the write.
			if a.Code != "" {
				return
			}
			after := s.deps.Settings.GuideDocument(ctx)
			if plan.Accept(step, before, after) != "" {
				return
			}
			saved, a.Step = true, "verify"
			if restored(after) {
				return
			}
			continue
		}
		if step.Kind == "stop" {
			gained := s.deps.Resume.OwesGuide()
			owed = owed || gained
			if gained && outcome.Status == "done" {
				plan.Owe()
			}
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
		step.Binding = outcome.Binding
		after := s.deps.Settings.GuideDocument(ctx)
		if end = plan.Accept(step, before, after); end != "" {
			a.State, a.Code = end, reason(end)
			return
		}
		// Accept checked the saved Git withdrawal implicit in either change.
		if step.Kind == "access" || step.Kind == "commands" {
			pending = slices.DeleteFunc(pending, func(s access.Step) bool { return s.Kind == "git" })
		}
		if step.Kind == "start" {
			a.Reconnected = true
		}
		if !saved {
			a.Step = ""
		} else if restored(after) {
			return
		}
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
		return s.check(ctx, step)
	default:
		return s.deps.Authority.ApplyGuide(ctx, step)
	}
}

// check has the folder's ordinary inspection and its record made.
func (s *Service) check(ctx context.Context, step access.Step) capability.GuideOutcome {
	result, err := s.deps.Folder.Check(ctx, capability.FolderCheckCommand{WorkspaceID: step.WorkspaceID, CheckID: step.CheckID, Generation: step.Generation})
	if err != nil || result == nil {
		return capability.GuideOutcome{Status: "unknown"}
	}
	answer := capability.GuideOutcome{Status: "unknown", Code: result.Code}
	switch result.Status {
	case connector.RecordDone:
		answer.Status = "done"
		if result.Code != "" {
			answer.Status = "failed"
		}
	case connector.RecordRefused:
		answer.Status = "refused"
	}
	return answer
}
