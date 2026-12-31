package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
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
func (c *Capability) Retained(result processdomain.Completion, state processdomain.State, current capability.ProcessReader, workspace client.ObservationWorkspace) (capability.RetainedProcess, error) {
	result = result.Clone()
	guard, err := newGuard(result.Scope, result.Intent.Seal.Full, current, workspace, c.d.Clock())
	if err != nil {
		return nil, err
	}
	return &retained{result: result, state: state, current: guard, workspace: workspace}, nil
}

// retained reads one immutable, complete bounded execution VALUE. It has
// no live command or child and cannot probe an old process, execute, admit,
// renew, settle, publish, acknowledge, cancel or retry anything.
type retained struct {
	result    processdomain.Completion
	state     processdomain.State
	current   observationGuard
	workspace client.ObservationWorkspace
}

// Read returns only the existing bounded windows and completion metadata of a
// result held whole, after current READ preflight, fresh physical observation
// outside owner gates, and current-authority recheck before disclosure. It never
// consults native state.
func (o *retained) Read(ctx context.Context, handle string, asked processdomain.Window) (*processdomain.Reading, error) {
	if ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	window, err := o.Select(handle, asked)
	if err != nil {
		return nil, err
	}
	stdout, stderr := o.result.Observation.Slice(window)
	return o.Answer(ctx, window, stdout, stderr)
}

// Select refuses a request that names no part of this result, and answers the
// window in the positions of its bytes.
func (o *retained) Select(handle string, asked processdomain.Window) (processdomain.Window, error) {
	var none processdomain.Window
	observed := o.result.Observation
	if handle == "" || handle != observed.Handle {
		return none, fail("PROCESS_HANDLE_MISMATCH", false)
	}
	if !asked.Valid(o.result.Intent.Seal.Full) {
		return none, fail("PROCESS_INPUT_INVALID", false)
	}
	window := asked.Relative(observed)
	if window.StdoutOffset > observed.StdoutBytes || window.StderrOffset > observed.StderrBytes {
		return none, fail("PROCESS_INPUT_INVALID", false)
	}
	return window, nil
}

// Answer discloses one selected window of each stream under the current
// authority.
func (o *retained) Answer(ctx context.Context, window processdomain.Window, stdout, stderr []byte) (*processdomain.Reading, error) {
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

func (o *retained) withAuthority(ctx context.Context, disclose func() error) error {
	return o.current.withAuthority(ctx, o.result.Intent.Seal, disclose)
}
