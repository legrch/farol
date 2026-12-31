package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// captureOwnedTerminalCommand retains the one completed child's output.
type captureOwnedTerminalCommand struct{}

// captureOwnedTerminalResult is the complete bounded result.
type captureOwnedTerminalResult struct{ Terminal processdomain.Completion }

// captureOwnedTerminal is INTERNAL retention of an already-owned connector
// result, never a public read/disclosure API. Completion notification is required
// before bounded reads of the SAME child. Expired/closed execution does not lose
// result facts, including unverified cleanup after known supervisor exit, but no
// admission, renewal, workspace probe or effect is allowed.
// Root must serialize publication/cancel and retain its single publication attempt.
func (s *Service) captureOwnedTerminal(ctx context.Context, _ captureOwnedTerminalCommand) (*captureOwnedTerminalResult, error) {
	if s == nil || ctx == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	s.gate.Lock()
	selected := s.completionOwner
	if s.connector == nil || selected == nil || selected.connector == nil {
		s.gate.Unlock()
		return nil, fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	err := s.ownedCaptureCurrentLocked(ctx, selected)
	s.gate.Unlock()
	if err != nil {
		return nil, err
	}
	var captured *processdomain.Observation
	var stdout, stderr []byte
	w := client.Window{}
	for page := 0; page < maximumTerminalPages; page++ {
		if err := s.ownedCaptureCurrent(ctx, selected); err != nil {
			return nil, err
		}
		observed, err := selected.child.Read(ctx, w)
		if err != nil {
			classified := boundary(err)
			if classified.(*processdomain.Failure).Unknown {
				return nil, s.terminalCaptureUnknown()
			}
			if ownerErr := s.ownedCaptureCurrent(ctx, selected); ownerErr != nil {
				return nil, ownerErr
			}
			return nil, classified
		}
		if err := s.ownedCaptureCurrent(ctx, selected); err != nil {
			return nil, err
		}
		if !validObservation(observed, selected.handle, w) || observed.Root != processdomain.RootExited ||
			observed.Completed() == processdomain.Unknown {
			return nil, s.terminalCaptureUnknown()
		}
		if captured == nil {
			copy := *observed
			copy.Stdout, copy.Stderr = nil, nil
			if observed.ExitCode != nil {
				code := *observed.ExitCode
				copy.ExitCode = &code
			}
			captured = &copy
		} else if !sameTerminalFacts(*captured, *observed) {
			return nil, s.terminalCaptureUnknown()
		}
		stdout = append(stdout, observed.Stdout...)
		stderr = append(stderr, observed.Stderr...)
		if observed.StdoutNext == observed.StdoutBytes && observed.StderrNext == observed.StderrBytes {
			captured.Stdout, captured.Stderr = stdout, stderr
			captured.StdoutOffset, captured.StderrOffset = 0, 0
			captured.StdoutNext, captured.StderrNext = uint64(len(stdout)), uint64(len(stderr))
			result := processdomain.Completion{Scope: *selected.connector, Intent: selected.intent, Observation: *captured}
			if !result.Valid() {
				return nil, s.terminalCaptureUnknown()
			}
			s.gate.Lock()
			err := s.ownedCaptureCurrentLocked(ctx, selected)
			if err == nil {
				s.terminal = true
			}
			s.gate.Unlock()
			if err != nil {
				return nil, err
			}
			return &captureOwnedTerminalResult{Terminal: result}, nil
		}
		if len(observed.Stdout) == 0 && len(observed.Stderr) == 0 {
			return nil, s.terminalCaptureUnknown()
		}
		w = client.Window{StdoutOffset: observed.StdoutDropped + observed.StdoutNext, StderrOffset: observed.StderrDropped + observed.StderrNext}
	}
	return nil, fail("PROCESS_RESULT_WINDOW_LIMIT", false)
}

func (s *Service) ownedCaptureCurrent(ctx context.Context, selected *ownedSelection) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.ownedCaptureCurrentLocked(ctx, selected)
}

func (s *Service) ownedCaptureCurrentLocked(ctx context.Context, selected *ownedSelection) error {
	if err := s.ownedCurrentLocked(selected); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return fail("PROCESS_CANCELLED", false)
	}
	if s.cancelAttempted && s.cancellation == nil {
		return fail("PROCESS_CANCEL_PENDING", true)
	}
	if !s.completed || s.completionPending || s.completionFailure != nil || s.completionOwner != selected {
		return fail("PROCESS_COMPLETION_UNAVAILABLE", false)
	}
	return nil
}

// Bound both retained bytes and calls. Normal retained children return full
// windows; smaller valid windows remain readable, but cannot force an unbounded
// terminal capture loop under a clock-controlled authority implementation.
const maximumTerminalPages = 2*(MaximumOutput/windowBytes) + 2

func (s *Service) terminalCaptureUnknown() error {
	s.gate.Lock()
	s.uncertain = true
	s.gate.Unlock()
	return fail("PROCESS_OBSERVATION_UNKNOWN", true)
}

func sameTerminalFacts(a, b processdomain.Observation) bool {
	sameCode := a.ExitCode == nil && b.ExitCode == nil || a.ExitCode != nil && b.ExitCode != nil && *a.ExitCode == *b.ExitCode
	return a.Supervisor == b.Supervisor && a.Handle == b.Handle && a.Root == b.Root && a.Waited == b.Waited && sameCode && a.ExitSignal == b.ExitSignal &&
		a.GroupCleanup == b.GroupCleanup && a.DescendantCleanup == b.DescendantCleanup && a.OutputDrained == b.OutputDrained &&
		a.StdoutDropped == b.StdoutDropped && a.StderrDropped == b.StderrDropped && a.StdoutBytes == b.StdoutBytes && a.StderrBytes == b.StderrBytes && a.OutputLimitReached == b.OutputLimitReached &&
		a.CancelRequested == b.CancelRequested && a.TimedOut == b.TimedOut && a.AuthorityLost == b.AuthorityLost && a.EndedLeftRunning == b.EndedLeftRunning
}
