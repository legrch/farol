package process

import (
	"bytes"
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Read returns only the existing bounded windows and completion metadata, after
// current READ preflight, fresh physical observation outside owner gates, and
// current-authority recheck before disclosure. It never consults native state.
func (o *retainedObserver) Read(ctx context.Context, request OutputCommand) (*OutputResult, error) {
	if o == nil || o.current.current == nil || o.workspace == nil && !o.result.Intent.Seal.Full || ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	if err := o.selects(request); err != nil {
		return nil, err
	}
	window := func(data []byte, offset uint64) []byte {
		return bytes.Clone(data[offset:min(offset+windowBytes, uint64(len(data)))])
	}
	observed := o.result.Observation
	request = request.relative(observed)
	return o.answer(ctx, request, window(observed.Stdout, request.StdoutOffset), window(observed.Stderr, request.StderrOffset))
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
	if !validConnectorReadScope(selected) {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	binding, deadline := current.Binding(), current.Deadline()
	if selected.OwnerID != result.Scope.OwnerID || binding.OwnerID != result.Scope.OwnerID {
		return nil, authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	if !result.Scope.BelongsTo(selected.ConnectionID) {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	if selected.Host.ProfileID != result.Scope.Host.ProfileID || selected.ComputerID != result.Scope.ComputerID {
		return nil, authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
	if !identifier(binding.SessionID) || !identifier(binding.TaskID) || !identifier(binding.ParticipantID) || !identifier(binding.TurnID) || binding.TaskEpoch > 9007199254740991 {
		return nil, fail("PROCESS_INPUT_INVALID", false)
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
	if !request.valid(o.result.Intent.Seal.Full) {
		return fail("PROCESS_INPUT_INVALID", false)
	}
	request = request.relative(observed)
	if request.StdoutOffset > observed.StdoutBytes || request.StderrOffset > observed.StderrBytes {
		return fail("PROCESS_INPUT_INVALID", false)
	}
	return nil
}

// answer discloses one selected window of each stream under the current
// authority.
func (o *retainedObserver) answer(ctx context.Context, request OutputCommand, stdout, stderr []byte) (*OutputResult, error) {
	var response *OutputResult
	err := withObservedWorkspace(ctx, o.workspace, o.result.Intent.Seal, o.withAuthority, func() error {
		out := o.result.Observation
		out.Stdout, out.Stderr = stdout, stderr
		out.StdoutOffset, out.StderrOffset = request.StdoutOffset, request.StderrOffset
		out.StdoutNext, out.StderrNext = request.StdoutOffset+uint64(len(stdout)), request.StderrOffset+uint64(len(stderr))
		if out.ExitCode != nil {
			code := *out.ExitCode
			out.ExitCode = &code
		}
		response = &OutputResult{State: o.state, Observation: out}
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
