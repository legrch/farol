package guide

import (
	"context"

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
	reduction, reduces := access.Reduction(req)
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
