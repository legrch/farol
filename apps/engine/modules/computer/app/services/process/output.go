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

func (s *Service) Output(ctx context.Context, request OutputCommand) (*process.Reading, error) {
	if s == nil || ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return s.read(ctx, request, s.withCurrent)
}

func (r OutputCommand) window() process.Window {
	return process.Window{StdoutOffset: r.StdoutOffset, StderrOffset: r.StderrOffset, Tail: r.Tail}
}

// Both readers retain the SAME child and sticky fences. The guard is selected
// internally by the service/observer, never supplied in a request body.
func (s *Service) read(ctx context.Context, request OutputCommand, current func(context.Context, func() error) error) (*process.Reading, error) {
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
	if !request.window().Valid(s.intent.Seal.Full) {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	if err := current(ctx, nil); err != nil {
		return nil, err
	}
	observed, err := child.Read(ctx, client.Window(request.window()))
	if err != nil {
		classified := boundary(err)
		if failure, ok := classified.(*process.Failure); ok && failure.Unknown {
			s.gate.Lock()
			s.uncertain = true
			s.gate.Unlock()
		}
		return nil, classified
	}
	if child.Handle() != handle || observed == nil || !observed.Answers(handle, request.window()) || !s.intent.Seal.Full && (observed.StdoutDropped != 0 || observed.StderrDropped != 0) {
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
		response = &process.Reading{State: out.Live(s.uncertain), Observation: out}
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
