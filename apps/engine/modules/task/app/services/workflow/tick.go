package workflow

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// TickCommand carries one finite scheduling round: the immutable plan, the
// caller's budget and whether new known-missing work may be admitted.
type TickCommand struct {
	Plan   wf.Plan
	Budget wf.Budget
	Mode   wf.Mode
}

// TickResult is the progress report of one finite round.
type TickResult struct{ Report wf.Report }

// Tick performs one finite scheduling round. There are no goroutines, waits,
// timers, retries, persistence maps or automatic parent delivery in this service.
// Caller-owned activation controls whether new known-missing work is admitted.
func (s *Service) Tick(ctx context.Context, req TickCommand) (*TickResult, error) {
	p, budget, mode := req.Plan, req.Budget, req.Mode
	p, err := s.capture(ctx, p)
	if err != nil {
		return nil, err
	}
	if mode != wf.Reconnect && mode != wf.AdmitNew || budget.Slots < 0 {
		return nil, wf.ErrWorkflowInvalid
	}
	// Capture only recognized capabilities, before any port can mutate caller data.
	available := make(map[wf.Capability]bool, 5)
	for _, capability := range []wf.Capability{wf.CapabilityCreate, wf.CapabilityCancel, wf.CapabilityContinue, wf.CapabilityResume, wf.CapabilityMessage} {
		available[capability] = budget.Available[capability]
	}
	budget.Available = available
	v := s.read(ctx, p, mode)
	remaining := budget.Slots
	for _, o := range v.outcomes {
		if o.State == wf.Running || o.State == wf.Unknown {
			remaining--
		}
	}
	candidates := budget
	// Read-only per-provider capability refusals don't consume a launch slot or
	// starve later independent work. The actual budget still bounds callbacks.
	candidates.Slots = 2 * len(p.Steps)
	ready := wf.Ready(p, v.outcomes, candidates)
	if remaining <= 0 || budget.Paused || budget.ParentClosed {
		ready = nil
	}
	started := []string{}
	if mode == wf.AdmitNew {
		for _, id := range ready {
			if ctx.Err() != nil || remaining <= 0 {
				break
			}
			var step wf.Step
			for _, candidate := range p.Steps {
				if candidate.ID == id {
					step = candidate
					break
				}
			}
			deps := map[string]string{}
			for _, dep := range step.Dependencies {
				deps[dep] = v.outputs[dep]
			}
			selection, message, err := s.composer.Compose(ctx, step.Clone(), deps)
			if err != nil {
				v.outcomes[id] = wf.Outcome{State: wf.NeedsInput}
				continue
			}
			if message == "" || len(message) > 32768 || !utf8.ValidString(message) || strings.ContainsRune(message, 0) {
				v.outcomes[id] = wf.Outcome{State: wf.InvalidOutput}
				continue
			}
			caps, err := s.tasks.Resolve(ctx, selection)
			available := err == nil && caps[wf.CapabilityCreate]
			for _, required := range step.Required {
				available = available && caps[required]
			}
			if !available {
				v.outcomes[id] = wf.Outcome{State: wf.Unavailable}
				continue
			}
			called := false
			var r wf.Record
			err = s.admission.Do(ctx, p.Parent, step.TaskID, func() error {
				if called {
					return wf.ErrWorkflowState
				}
				called = true
				var effectErr error
				r, effectErr = s.tasks.Create(ctx, capabilityport.WorkflowLaunch{TaskID: step.TaskID, OperationID: step.OperationID, Message: message, Selection: selection, Parent: p.Parent})
				return effectErr
			})
			if !called {
				v.outcomes[id] = wf.Outcome{State: wf.Unavailable}
				continue
			}
			if errors.Is(err, task.ErrBusy) {
				// Its folder is at work: nothing was stored, and a later round may start it.
				v.outcomes[id] = wf.Outcome{State: wf.Unavailable}
				continue
			}
			remaining--
			started = append(started, id)
			if err != nil || !r.Found || !r.Answers(step.TaskID, step.OperationID, "create") {
				v.outcomes[id] = wf.Outcome{State: wf.Unknown}
				continue
			}
			v.records[id] = r
			v.outcomes[id] = s.outcome(r, step.Output)
		}
	}
	out := s.report(ctx, p, v)
	out.Started = started
	if ctx.Err() != nil {
		return &TickResult{Report: out}, ctx.Err()
	}
	return &TickResult{Report: out}, nil
}

func (e Engine) Tick(ctx context.Context, p wf.Plan, budget wf.Budget, mode wf.Mode) (wf.Report, error) {
	out, err := e.service.Tick(ctx, TickCommand{Plan: p, Budget: budget, Mode: mode})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}
