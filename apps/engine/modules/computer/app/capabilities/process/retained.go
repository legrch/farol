package process

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Retained holds a result its caller has proven, with or without its output, to
// the current READ authority. Trusted root MUST reject an original UNKNOWN
// outcome and select the exact retained value using existing
// repository/lifecycle provenance. Valid bytes alone do not prove known
// publication, a known ACK, clean retirement or cold-start eligibility; this
// reader grants none of those facts. Original owner/profile/computer and
// workspace/root/physical identity/cwd stay fixed. Current
// session/task/epoch/participant/turn and host/build/generations may differ
// only under the existing current READ owner's coherent authority.
func (c *Capability) Retained(params capabilityport.ProcessRetainedParams) (capabilityport.RetainedProcess, error) {
	result := params.Result.Clone()
	guard, err := newGuard(result.Scope, result.Intent.Seal.Full, params.Reader, params.Workspace, c.d.Clock.CurrentClock())
	if err != nil {
		return nil, err
	}
	return &retained{
		result:    result,
		state:     params.State,
		current:   guard,
		workspace: params.Workspace,
	}, nil
}

// retained reads one immutable, complete bounded execution VALUE. It has
// no live command or child and cannot probe an old process, execute, admit,
// renew, settle, publish, acknowledge, cancel or retry anything.
type retained struct {
	result    process.Completion
	state     process.State
	current   observationGuard
	workspace clientport.ObservationWorkspace
}

// Read returns only the existing bounded windows and completion metadata of a
// result held whole, after current READ preflight, fresh physical observation
// outside owner gates, and current-authority recheck before disclosure. It never
// consults native state.
func (o *retained) Read(ctx context.Context, params capabilityport.RetainedProcessReadParams) (*process.Reading, error) {
	if ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	window, err := o.Select(capabilityport.SelectParams{
		Handle: params.Handle,
		Window: params.Window,
	})
	if err != nil {
		return nil, err
	}
	stdout, stderr := o.result.Observation.Slice(window)
	return o.Answer(ctx, capabilityport.AnswerParams{
		Window: window,
		Stdout: stdout,
		Stderr: stderr,
	})
}

// Select refuses a request that names no part of this result, and answers the
// window in the positions of its bytes.
func (o *retained) Select(params capabilityport.SelectParams) (process.Window, error) {
	var none process.Window
	observed := o.result.Observation
	if params.Handle == "" || params.Handle != observed.Handle {
		return none, fail("PROCESS_HANDLE_MISMATCH", false)
	}
	if !params.Window.Valid(o.result.Intent.Seal.Full) {
		return none, fail("PROCESS_INPUT_INVALID", false)
	}
	window := params.Window.Relative(observed)
	if window.StdoutOffset > observed.StdoutBytes || window.StderrOffset > observed.StderrBytes {
		return none, fail("PROCESS_INPUT_INVALID", false)
	}
	return window, nil
}

// Answer discloses one selected window of each stream under the current
// authority.
func (o *retained) Answer(ctx context.Context, params capabilityport.AnswerParams) (*process.Reading, error) {
	window := params.Window
	stdout := params.Stdout
	stderr := params.Stderr

	var response *process.Reading
	err := withObservedWorkspace(ctx, o.workspace, o.result.Intent.Seal, o.withAuthority, func() error {
		out := o.result.Observation
		out.Stdout, out.Stderr = stdout, stderr
		out.StdoutOffset, out.StderrOffset = window.StdoutOffset, window.StderrOffset
		out.StdoutNext, out.StderrNext = window.StdoutOffset+uint64(len(stdout)), window.StderrOffset+uint64(len(stderr))
		if out.ExitCode != nil {
			code := *out.ExitCode
			out.ExitCode = &code
		}
		response = &process.Reading{
			State:       o.state,
			Observation: out,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func (o *retained) withAuthority(ctx context.Context, disclose func() error) error {
	return o.current.withAuthority(ctx, o.result.Intent.Seal, disclose)
}
