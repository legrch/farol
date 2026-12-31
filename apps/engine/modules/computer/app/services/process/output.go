package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type OutputCommand struct {
	Tail                       bool
	Handle                     string
	StdoutOffset, StderrOffset uint64
}

type OutputResult struct {
	State       process.State
	Observation process.Observation
}

func (s *Service) Output(ctx context.Context, request OutputCommand) (*OutputResult, error) {
	if s == nil || ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return s.read(ctx, request, s.withCurrent)
}

func (r OutputCommand) valid(full bool) bool {
	if r.Tail {
		return r.StdoutOffset == 0 && r.StderrOffset == 0
	}
	if full {
		return max(r.StdoutOffset, r.StderrOffset) <= process.MaximumPosition
	}
	return max(r.StdoutOffset, r.StderrOffset) <= MaximumOutput
}

func (r OutputCommand) relative(o process.Observation) OutputCommand {
	return OutputCommand{Handle: r.Handle, StdoutOffset: process.Position(r.StdoutOffset, o.StdoutDropped, o.StdoutBytes, r.Tail), StderrOffset: process.Position(r.StderrOffset, o.StderrDropped, o.StderrBytes, r.Tail)}
}

func validObservation(o *process.Observation, handle string, w client.Window) bool {
	if o == nil || o.Handle != handle || o.StdoutDropped > process.MaximumPosition-MaximumOutput || o.StderrDropped > process.MaximumPosition-MaximumOutput ||
		o.StdoutOffset != process.Position(w.StdoutOffset, o.StdoutDropped, o.StdoutBytes, w.Tail) ||
		o.StderrOffset != process.Position(w.StderrOffset, o.StderrDropped, o.StderrBytes, w.Tail) ||
		o.StdoutBytes > MaximumOutput || o.StderrBytes > MaximumOutput || o.StdoutBytes+o.StderrBytes > MaximumOutput ||
		len(o.Stdout) > windowBytes || len(o.Stderr) > windowBytes || o.StdoutNext != o.StdoutOffset+uint64(len(o.Stdout)) || o.StderrNext != o.StderrOffset+uint64(len(o.Stderr)) ||
		o.StdoutNext > o.StdoutBytes || o.StderrNext > o.StderrBytes {
		return false
	}
	return o.Coherent() && (!o.EndedLeftRunning || o.Supervisor == process.SupervisorExited)
}

// Both readers retain the SAME child and sticky fences. The guard is selected
// internally by the service/observer, never supplied in a request body.
func (s *Service) read(ctx context.Context, request OutputCommand, current func(context.Context, func() error) error) (*OutputResult, error) {
	s.gate.Lock()
	child, handle := s.child, s.handle
	s.gate.Unlock()
	if child == nil || request.Handle != handle {
		return nil, fail("PROCESS_HANDLE_MISMATCH", false)
	}
	if child.Handle() != handle {
		s.gate.Lock()
		s.uncertain = true
		s.gate.Unlock()
		return nil, fail("PROCESS_OBSERVATION_UNKNOWN", true)
	}
	if !request.valid(s.intent.Seal.Full) {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	if err := current(ctx, nil); err != nil {
		return nil, err
	}
	window := client.Window{Tail: request.Tail, StdoutOffset: request.StdoutOffset, StderrOffset: request.StderrOffset}
	observed, err := child.Read(ctx, window)
	if err != nil {
		classified := boundary(err)
		if failure, ok := classified.(*process.Failure); ok && failure.Unknown {
			s.gate.Lock()
			s.uncertain = true
			s.gate.Unlock()
		}
		return nil, classified
	}
	if child.Handle() != handle || !validObservation(observed, handle, window) || !s.intent.Seal.Full && (observed.StdoutDropped != 0 || observed.StderrDropped != 0) {
		s.gate.Lock()
		s.uncertain = true
		s.gate.Unlock()
		return nil, fail("PROCESS_OBSERVATION_UNKNOWN", true)
	}
	out := *observed
	out.Stdout = append([]byte(nil), observed.Stdout...)
	out.Stderr = append([]byte(nil), observed.Stderr...)
	if observed.ExitCode != nil {
		code := *observed.ExitCode
		out.ExitCode = &code
	}
	// Native observations and sticky uncertainty are recorded outside owner gates.
	s.gate.Lock()
	// Missing descendant proof on an explicitly selected live supervisor is
	// not an unknown dispatch. Its final Wait may still establish root result
	// preservation. Legacy and actual unknown observations retain sticky fences.
	if out.Supervisor == process.SupervisorUnknown ||
		out.Supervisor == "" && (out.GroupCleanup == process.CleanupUnverified || out.DescendantCleanup == process.CleanupUnverified) ||
		out.Root == process.RootExited && !out.OutputDrained && out.Supervisor != process.SupervisorRunning {
		s.uncertain = true
	}
	s.gate.Unlock()
	var response *OutputResult
	// Final response construction observes sticky state while under the current
	// authority gates. No native IO or authority-owner mutation occurs here.
	err = current(ctx, func() error {
		s.gate.Lock()
		state := process.Running
		if s.uncertain {
			state = process.Unknown
		} else if out.Root == process.RootExited && out.Supervisor == process.SupervisorRunning {
			// Running describes the original execution lifecycle. A known root
			// exit can precede supervisor Wait/output drain; keep it observable
			// without claiming completion or converting progress into UNKNOWN.
			state = process.Running
		} else if out.Completed() != process.Unknown {
			state = out.Completed()
		} else if out.Root == process.RootExited || out.GroupCleanup == process.CleanupUnverified || out.DescendantCleanup == process.CleanupUnverified {
			state = process.Unknown
		}
		response = &OutputResult{State: state, Observation: out}
		s.gate.Unlock()
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.gate.Lock()
	if (response.State == process.Terminal || response.State == process.Exited) && !s.uncertain {
		s.terminal = true
	}
	s.gate.Unlock()
	return response, nil
}
