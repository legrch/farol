package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// ObserveCommand takes one look at the transport, with what follows from it.
type ObserveCommand struct{}

// ObserveResult says what changed: the runtime was saved as unknown, or
// recoveries ran. A call that joined one already under way answers nothing.
type ObserveResult struct {
	Recorded bool
	Reports  []Report
}

// Observe checks the transport once, and nothing on a sleeping host. Beside one
// under way it waits for it, and owes one more where that one began before a
// sleep or an invalidation.
func (s *Service) Observe(ctx context.Context, _ ObserveCommand) (*ObserveResult, error) {
	result := &ObserveResult{}
	s.mu.lock()
	if s.supervision.Closed() || s.supervision.Suspended() {
		s.mu.unlock()
		return result, nil
	}
	if running := s.checking; running != nil {
		if !s.supervision.Current(s.checkingAt) {
			s.again = true
		}
		s.mu.unlock()
		select {
		case <-running:
		case <-ctx.Done():
		}
		return result, nil
	}
	done := make(chan struct{})
	s.checking = done
	for {
		s.checkingAt = s.supervision.Epoch()
		s.mu.unlock()
		s.check(ctx, result)
		s.mu.lock()
		if !s.again || s.supervision.Closed() || s.supervision.Suspended() {
			break
		}
		s.again = false
	}
	s.again, s.checking = false, nil
	close(done)
	s.mu.unlock()
	return result, nil
}

// Report is the content-free account of one recovery the supervision made. Code
// is recovered or the refusal that ended it.
type Report struct {
	Binding                                 wire.Binding
	ComputerGeneration, ConnectorGeneration uint64
	Code, Disposition                       string
}

const codeRecovered = "recovered_attachment_check_needed"

// standing reports that the observation made under epoch was not expired.
func (s *Service) standing(epoch connector.Epoch) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.supervision.Current(epoch)
}

func (s *Service) spend(key string) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.supervision.Spend(key)
}

func (s *Service) restart() bool {
	s.mu.lock()
	defer s.mu.unlock()
	allowed := s.supervision.Restart(s.deps.Now())
	s.gaveUp = !allowed
	return allowed
}

// InheritCommand hands over what the cores before this one started of a lost
// connector. Successor says that the launch's own start takes the place of one of
// theirs.
type InheritCommand struct {
	Restarts  connector.Restarts
	Successor bool
}

// InheritResult is its answer.
type InheritResult struct{}

// Inherit counts those starts with this core's own: the limit is one, whichever
// core made them. It is asked before the launch starts anything.
func (s *Service) Inherit(_ context.Context, command InheritCommand) (*InheritResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.supervision.Inherit(command.Restarts, s.deps.Now())
	s.succeeds = command.Successor
	return &InheritResult{}, nil
}

// LaunchedCommand says that the launch started what it was to start, or nothing.
type LaunchedCommand struct{}

// LaunchedResult is its answer.
type LaunchedResult struct{}

// Launched ends the launch: no later automatic start takes the place of one that
// a lost core ran.
func (s *Service) Launched(context.Context, LaunchedCommand) (*LaunchedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.succeeds = false
	return &LaunchedResult{}, nil
}

// succession counts an automatic start made in the place of one that a lost core
// ran, once; false where it may not be made.
func (s *Service) succession() bool {
	s.mu.lock()
	succeeds := s.succeeds
	s.succeeds = false
	s.mu.unlock()
	return !succeeds || s.restart()
}

// check is one capture with its samples.
func (s *Service) check(ctx context.Context, result *ObserveResult) {
	s.mu.lock()
	epoch, asleep := s.supervision.Epoch(), s.supervision.Suspended()
	s.mu.unlock()
	if asleep {
		return
	}
	original, captured := s.capture(ctx)
	if !captured {
		return
	}
	s.mu.lock()
	fresh := s.supervision.Fresh(original.key())
	s.mu.unlock()
	if !fresh {
		return
	}
	observed := func() bool { return s.standing(epoch) }
	current := func() bool { return observed() && s.current(ctx, original, original.Revision, false, false) }
	// The waiting is for safe health reads alone: a runtime is acted on once.
	for number, delay := range connector.SampleDelays {
		if !current() {
			return
		}
		if delay > 0 && s.deps.Wait(ctx, delay) != nil {
			return
		}
		if !current() {
			return
		}
		asked := s.deps.Now()
		verdict, sampled := s.deps.Samples.Sample(ctx, original.RuntimeGeneration)
		if !current() {
			return
		}
		if sampled {
			s.deps.Log.Sampled(ctx, capability.ConnectorSample{
				Runtime: original.RuntimeGeneration, State: health(verdict), Took: s.deps.Now().Sub(asked)})
		}
		switch connector.Judge(verdict, sampled, number) {
		case connector.MoveLeave:
			return
		case connector.MoveRecord:
			if s.uncertain(ctx, original, epoch) {
				result.Recorded = true
			}
			return
		case connector.MoveRecover:
			if !current() || !s.spend(original.key()) {
				return
			}
			recovered, _ := s.Recover(ctx, RecoverCommand{Original: original, Observed: observed, Resumed: s.resumed(epoch)})
			report := Report{Binding: original.Binding, ComputerGeneration: original.ComputerGeneration,
				ConnectorGeneration: original.ConnectorGeneration, Code: recovered.Code, Disposition: recovered.Disposition}
			if recovered.Status == Done {
				report.Code = codeRecovered
			}
			result.Reports = append(result.Reports, report)
			return
		}
	}
}

// health is a sample as the operations log counts it: what is not healthy
// failed its check.
func health(verdict connector.Verdict) string {
	if verdict == connector.TransportHealthy {
		return capability.SampleHealthy
	}
	return capability.SampleFailed
}

// claim spends a runtime for the observation made under epoch, unless that
// expired meanwhile.
func (s *Service) claim(epoch connector.Epoch, key string) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.supervision.Current(epoch) && s.supervision.Spend(key)
}

// uncertain saves a transport whose state nobody can tell as unknown. It is an
// attempt like a start, so Withdraw finds it and waits for it, and the runtime
// is spent only once the record is about to be written.
func (s *Service) uncertain(ctx context.Context, original Transport, epoch connector.Epoch) bool {
	run, done, begun := s.begin(ctx)
	if !begun {
		return false
	}
	defer done()
	if !s.free(ctx) || !s.stands(ctx, original, original.Revision, false) {
		return false
	}
	end, held := s.deps.Reservation.HoldStart(ctx)
	if !held {
		return false
	}
	defer end()
	release, claimed := s.deps.Slot.Claim()
	if !claimed {
		return false
	}
	defer release()
	if !s.current(ctx, original, original.Revision, false, true) || run.ctx.Err() != nil ||
		!s.claim(epoch, original.key()) {
		return false
	}
	recorded := run.note(s.deps.Records.Runtime(run.kept, connector.RuntimeObservation{
		State: connector.RuntimeUnknown, RuntimeGeneration: original.RuntimeGeneration,
		ComputerGeneration: original.ComputerGeneration, BuildID: s.deps.BuildID,
	}, s.deps.Now()))
	if recorded.Status != Done {
		s.lose()
		return false
	}
	return true
}

// resumed waits out a sleep for the recovery admitted under epoch.
func (s *Service) resumed(epoch connector.Epoch) func(context.Context) func() bool {
	return func(ctx context.Context) func() bool {
		for {
			s.mu.lock()
			admitted, asleep := s.supervision.Admitted(epoch), s.supervision.Suspended()
			woken, wake := s.supervision.Epoch(), s.wake
			s.mu.unlock()
			if !admitted || ctx.Err() != nil {
				return nil
			}
			// A fresh observation guard, not a restored launch authority.
			if !asleep {
				return func() bool {
					s.mu.lock()
					defer s.mu.unlock()
					return s.supervision.Admitted(epoch) && s.supervision.Current(woken)
				}
			}
			select {
			case <-wake:
			case <-ctx.Done():
				return nil
			}
		}
	}
}

// Signal is one event of the host or the owner for the supervision.
type Signal uint8

const (
	// Suspended expires what was observed; an admitted recovery waits.
	Suspended Signal = iota + 1
	Resumed
	// Invalidated: a Stop, a settings change, an update or a Quit.
	Invalidated
	// Suppressed invalidates and never acts on the present runtime.
	Suppressed
	// Closed ends the supervision.
	Closed
	// Abandoned: the desktop is gone. It admits nothing more in this process.
	Abandoned
)

// SignalCommand passes one event.
type SignalCommand struct{ Signal Signal }

// SignalResult is its answer.
type SignalResult struct{}

// Signal applies the event. It starts no observation.
func (s *Service) Signal(ctx context.Context, command SignalCommand) (*SignalResult, error) {
	s.mu.lock()
	switch command.Signal {
	case Suspended:
		s.supervision.Suspend()
		s.again = false
		s.mu.unlock()
		return &SignalResult{}, nil
	case Resumed:
		s.supervision.Resume()
	case Invalidated, Suppressed:
		s.supervision.Invalidate()
		s.again = false
	case Abandoned:
		s.abandoned = true
	case Closed:
		s.supervision.Close()
		s.again = false
		s.closes++
	}
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.unlock()
	if command.Signal == Closed {
		s.endLeftOnClose()
	}
	if command.Signal == Suppressed {
		if original, captured := s.capture(ctx); captured {
			s.spend(original.key())
		}
	}
	return &SignalResult{}, nil
}
