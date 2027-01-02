package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Observe checks the transport once, with the recovery that follows, and nothing
// on a sleeping host. It answers the recoveries it ran; a call that joined one
// already under way answers nothing. Beside one under way it waits for it, and
// owes one more where that one began before a sleep or an invalidation.
func (s *Capability) Observe(ctx context.Context) []connection.Report {
	reports := []connection.Report{}
	s.mu.Lock()
	if s.supervision.Closed() || s.supervision.Suspended() {
		s.mu.Unlock()
		return reports
	}
	if running := s.checking; running != nil {
		if !s.supervision.Current(s.checkingAt) {
			s.again = true
		}
		s.mu.Unlock()
		select {
		case <-running:
		case <-ctx.Done():
		}
		return reports
	}
	done := make(chan struct{})
	s.checking = done
	for {
		s.checkingAt = s.supervision.Epoch()
		s.mu.Unlock()
		s.check(ctx, &reports)
		s.mu.Lock()
		if !s.again || s.supervision.Closed() || s.supervision.Suspended() {
			break
		}
		s.again = false
	}
	s.again, s.checking = false, nil
	close(done)
	s.mu.Unlock()
	return reports
}

const codeRecovered = "recovered_attachment_check_needed"

// standing reports that the observation made under epoch was not expired.
func (s *Capability) standing(epoch connector.Epoch) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supervision.Current(epoch)
}

func (s *Capability) spend(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supervision.Spend(key)
}

// check is one capture with its samples.
func (s *Capability) check(ctx context.Context, reports *[]connection.Report) {
	s.mu.Lock()
	epoch, asleep := s.supervision.Epoch(), s.supervision.Suspended()
	s.mu.Unlock()
	if asleep {
		return
	}
	original, captured := s.capture(ctx)
	if !captured {
		return
	}
	s.mu.Lock()
	fresh := s.supervision.Fresh(original.key())
	s.mu.Unlock()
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
		if delay > 0 && s.deps.Waits.Wait(ctx, delay) != nil {
			return
		}
		if !current() {
			return
		}
		asked := s.deps.Now()
		sample := s.deps.Samples.Sample(ctx, original.RuntimeGeneration)
		if !current() {
			return
		}
		var verdict connector.Verdict
		if sample != nil {
			verdict = *sample
			s.sampled(ctx, connectorSample{
				runtime: original.RuntimeGeneration,
				state:   health(verdict),
				took:    s.deps.Now().Sub(asked),
			})
		}
		switch connector.Judge(verdict, sample != nil, number) {
		case connector.MoveLeave:
			return
		case connector.MoveRecord:
			s.uncertain(ctx, original, epoch)
			return
		case connector.MoveRecover:
			if !current() || !s.spend(original.key()) {
				return
			}
			recovered, disposition := s.recover(ctx, original, observed, s.resumed(epoch))
			report := connection.Report{
				Binding:             original.Binding,
				ComputerGeneration:  original.ComputerGeneration,
				ConnectorGeneration: original.ConnectorGeneration,
				Code:                recovered.Code,
				Disposition:         disposition,
			}
			if recovered.Status == connector.RecordDone {
				report.Code = codeRecovered
			}
			*reports = append(*reports, report)
			return
		}
	}
}

// health is a sample as the operations log counts it: what is not healthy
// failed its check.
func health(verdict connector.Verdict) string {
	if verdict == connector.TransportHealthy {
		return sampleHealthy
	}
	return sampleFailed
}

// claim spends a runtime for the observation made under epoch, unless that
// expired meanwhile.
func (s *Capability) claim(epoch connector.Epoch, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supervision.Current(epoch) && s.supervision.Spend(key)
}

// uncertain saves a transport whose state nobody can tell as unknown. It is an
// attempt like a start, so withdraw finds it and waits for it, and the runtime
// is spent only once the record is about to be written.
func (s *Capability) uncertain(ctx context.Context, original transport, epoch connector.Epoch) {
	run, done, begun := s.begin(ctx)
	if !begun {
		return
	}
	defer done()
	if !s.free(ctx) || !s.stands(ctx, original, original.Revision, false) {
		return
	}
	end := s.deps.Reservation.HoldStart(ctx)
	if end == nil {
		return
	}
	defer end()
	release := s.deps.Slot.Claim()
	if release == nil {
		return
	}
	defer release()
	if !s.current(ctx, original, original.Revision, false, true) || run.ctx.Err() != nil ||
		!s.claim(epoch, original.key()) {
		return
	}
	recorded := run.note(s.deps.Records.Record(run.kept, request.Runtime(connector.RuntimeObservation{
		State:              connector.RuntimeUnknown,
		RuntimeGeneration:  original.RuntimeGeneration,
		ComputerGeneration: original.ComputerGeneration,
		BuildID:            s.deps.BuildID,
	}, s.deps.Now())))
	if recorded.Status != connector.RecordDone {
		s.lose()
	}
}

// resumed waits out a sleep for the recovery admitted under epoch.
func (s *Capability) resumed(epoch connector.Epoch) func(context.Context) func() bool {
	return func(ctx context.Context) func() bool {
		for {
			s.mu.Lock()
			admitted, asleep := s.supervision.Admitted(epoch), s.supervision.Suspended()
			woken, wake := s.supervision.Epoch(), s.wake
			s.mu.Unlock()
			if !admitted || ctx.Err() != nil {
				return nil
			}
			// A fresh observation guard, not a restored launch authority.
			if !asleep {
				return func() bool {
					s.mu.Lock()
					defer s.mu.Unlock()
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
