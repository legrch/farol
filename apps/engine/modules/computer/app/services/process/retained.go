package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Read returns only the existing bounded windows and completion metadata, after
// current READ preflight, fresh physical observation outside owner gates, and
// current-authority recheck before disclosure. It never consults native state.
func (o *retainedObserver) Read(ctx context.Context, request OutputCommand) (*processdomain.Reading, error) {
	if o == nil || o.current.current == nil || o.workspace == nil && !o.result.Intent.Seal.Full || ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	if err := o.selects(request); err != nil {
		return nil, err
	}
	observed := o.result.Observation
	window := request.window().Relative(observed)
	stdout, stderr := observed.Slice(window)
	return o.answer(ctx, window, stdout, stderr)
}

// retainedObserver reads one immutable, complete bounded execution VALUE. It has
// no Service or Child and cannot probe an old process, execute, admit, renew,
// settle, publish, acknowledge, cancel or retry anything.
type retainedObserver struct {
	result    processdomain.Completion
	state     processdomain.State
	current   observationGuard
	workspace client.ObservationWorkspace
}

// newRetainedObserver clones a validated result without owner or physical IO.
// Trusted root MUST reject an original UNKNOWN outcome and select the exact
// retained value using existing repository/lifecycle provenance. Valid bytes or
// this constructor alone do not prove known publication, a known ACK, clean
// retirement or cold-start eligibility; this reader grants none of those facts.
// Original owner/profile/computer and workspace/root/physical identity/cwd stay
// fixed. Current session/task/epoch/participant/turn and host/build/generations
// may differ only under the existing current READ owner's coherent authority.
func newRetainedObserver(result processdomain.Completion, current connectorObservationAuthority, workspace client.ObservationWorkspace, clock port.Clock) (*retainedObserver, error) {
	if current == nil || workspace == nil && !result.Intent.Seal.Full || clock == nil || !result.Valid() {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	// Bound allocation before copying, then validate the independent value we
	// actually retain before consulting any selected authority value methods.
	result = result.Clone()
	if !result.Valid() {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return newRetained(result, result.State(), current, workspace, clock)
}

// newRetained holds a result its caller has proven, with or without its output, to
// the current READ authority.
func newRetained(result processdomain.Completion, state processdomain.State, current connectorObservationAuthority, workspace client.ObservationWorkspace, clock port.Clock) (*retainedObserver, error) {
	if current == nil || workspace == nil && !result.Intent.Seal.Full || clock == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	selected := current.ConnectorScope()
	if !selected.Valid() {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	binding, deadline := current.Binding(), current.Deadline()
	if err := result.Scope.Readable(selected, binding); err != nil {
		return nil, err
	}
	now := clock.Now()
	guard := observationGuard{current: current, binding: binding, deadline: deadline, connector: &selected, clock: clock}
	if deadline.UnixMilli() <= 0 || deadline.UnixMilli() > 9007199254740991 || deadline.After(now.Add(authority.OrdinaryExecutionLifetime)) {
		return nil, authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	if err := guard.selected(now); err != nil {
		return nil, err
	}
	return &retainedObserver{result: result, state: state, current: guard, workspace: workspace}, nil
}

// selects refuses a request that names no part of this result.
func (o *retainedObserver) selects(request OutputCommand) error {
	observed := o.result.Observation
	if request.Handle == "" || request.Handle != observed.Handle {
		return fail("PROCESS_HANDLE_MISMATCH", false)
	}
	if !request.window().Valid(o.result.Intent.Seal.Full) {
		return fail("PROCESS_INPUT_INVALID", false)
	}
	window := request.window().Relative(observed)
	if window.StdoutOffset > observed.StdoutBytes || window.StderrOffset > observed.StderrBytes {
		return fail("PROCESS_INPUT_INVALID", false)
	}
	return nil
}

// answer discloses one selected window of each stream under the current
// authority.
func (o *retainedObserver) answer(ctx context.Context, window processdomain.Window, stdout, stderr []byte) (*processdomain.Reading, error) {
	var response *processdomain.Reading
	err := withObservedWorkspace(ctx, o.workspace, o.result.Intent.Seal, o.withAuthority, func() error {
		out := o.result.Observation
		out.Stdout, out.Stderr = stdout, stderr
		out.StdoutOffset, out.StderrOffset = window.StdoutOffset, window.StderrOffset
		out.StdoutNext, out.StderrNext = window.StdoutOffset+uint64(len(stdout)), window.StderrOffset+uint64(len(stderr))
		if out.ExitCode != nil {
			code := *out.ExitCode
			out.ExitCode = &code
		}
		response = &processdomain.Reading{State: o.state, Observation: out}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func (o *retainedObserver) withAuthority(ctx context.Context, disclose func() error) error {
	return o.current.withAuthority(ctx, o.result.Intent.Seal, disclose)
}
