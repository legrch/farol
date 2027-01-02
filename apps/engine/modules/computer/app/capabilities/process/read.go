package process

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Read reads one window of the live child's output under the current READ
// authority of current, over the fresh physical observation of workspace. It
// shares the sticky unknown, cancel and cleanup fences, and cannot select a
// replacement child, restore an operation or start another attempt.
func (s *live) Read(ctx context.Context, current capabilityport.ProcessReader, workspace clientport.ObservationWorkspace, handle string, window process.Window) (*process.Reading, error) {
	guard, err := newGuard(s.connector, s.intent.Seal.Full, current, workspace, s.clock)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return s.read(ctx, handle, window, s.over(guard, workspace))
}

// over is the current READ authority of one reader around the physical
// observation of the child's workspace.
func (s *live) over(guard observationGuard, workspace clientport.ObservationWorkspace) func(context.Context, func() error) error {
	return func(ctx context.Context, disclose func() error) error {
		s.gate.Lock()
		seal := s.intent.Seal
		s.gate.Unlock()
		return withObservedWorkspace(ctx, workspace, seal, func(ctx context.Context, disclose func() error) error {
			return guard.withAuthority(ctx, seal, disclose)
		}, disclose)
	}
}

// Both readers retain the SAME child and sticky fences. The guard is selected
// internally by the service/observer, never supplied in a request body.
func (s *live) read(ctx context.Context, requested string, asked process.Window, current func(context.Context, func() error) error) (*process.Reading, error) {
	s.gate.Lock()
	child, handle := s.child, s.handle
	s.gate.Unlock()
	if child == nil || requested != handle {
		return nil, fail("PROCESS_HANDLE_MISMATCH", false)
	}
	if child.Handle() != handle {
		s.gate.Lock()
		s.uncertain = true
		s.gate.Unlock()
		return nil, fail("PROCESS_OBSERVATION_UNKNOWN", true)
	}
	if !asked.Valid(s.intent.Seal.Full) {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	if err := current(ctx, nil); err != nil {
		return nil, err
	}
	observed, err := child.Read(ctx, process.Window(asked))
	if err != nil {
		classified := boundary(err)
		if failure, ok := classified.(*domain.ProcessFailure); ok && failure.Unknown {
			s.gate.Lock()
			s.uncertain = true
			s.gate.Unlock()
		}
		return nil, classified
	}
	if child.Handle() != handle || observed == nil || !observed.Answers(handle, asked) || !s.intent.Seal.Full && (observed.StdoutDropped != 0 || observed.StderrDropped != 0) {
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
	if out.Doubtful() {
		s.uncertain = true
	}
	s.gate.Unlock()
	var response *process.Reading
	// Final response construction observes sticky state while under the current
	// authority gates. No native IO or authority-owner mutation occurs here.
	err = current(ctx, func() error {
		s.gate.Lock()
		response = &process.Reading{
			State:       out.Live(s.uncertain),
			Observation: out,
		}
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
