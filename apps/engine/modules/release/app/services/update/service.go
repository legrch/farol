// Package update is the one owner of an installed updater lifetime around the
// pure rules of domain/update. It applies one input at a time, hands the
// effects to the desktop in order, takes their answers and completes the
// commands. It opens no file and no connection.
package update

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// Service holds one updater state. Everything below gate is guarded by it, and
// no port is called while it is held.
type Service struct {
	clock  client.UpdateClock
	timers client.UpdateTimers
	gate   release.StateGate
	keeper client.HelperKeeper

	state rules.State
	calls uint64
	// waiters holds the callers still waiting, under the call of the rules they
	// wait for, so it is bounded by them.
	waiters map[uint64]map[chan rules.Completion]struct{}
	// running is the call of a Close or a normal Quit that has not completed.
	running map[rules.CommandKind]uint64
	// outbox holds the effects not handed out yet, in reduction order.
	outbox []rules.Effect
	// observed is the transfer whose observation the newest publication shows,
	// zero when another input published since.
	observed uint64
	// issued holds every effect still waiting for its answer.
	issued map[uint64]issued
	// ready wakes the consumer.
	ready                  chan struct{}
	reading, lost, drained bool

	bounds []bound
	// watching is closed when the timer owner returns; nil while none runs.
	watching chan struct{}
	// changed wakes the timer owner.
	changed chan struct{}
}

// issued is what the service remembers of an outstanding effect. taken is set
// under the same lock that removes it from the outbox, and offered once the consumer
// is to have it: only then does an answer count.
type issued struct {
	kind           rules.EffectKind
	taken, offered bool
}

// New returns a lifetime that is not initialized. The gate belongs to this
// service alone. Without a keeper no installation reaches the desktop.
func New(ports rules.Ports, clock client.UpdateClock, timers client.UpdateTimers, gate release.StateGate, keeper client.HelperKeeper) *Service {
	return fromState(rules.New(ports), clock, timers, gate, keeper)
}

// NewOwner creates an updater for the host's fresh generation. Failure to
// obtain that identity must not grant an unbound command path.
func NewOwner(ports rules.Ports, clock client.UpdateClock, timers client.UpdateTimers, gate release.StateGate, keeper client.HelperKeeper, generation string) (*Service, error) {
	state, ok := rules.NewOwner(ports, generation)
	if !ok {
		return nil, ErrUnavailable
	}
	return fromState(state, clock, timers, gate, keeper), nil
}

func fromState(state rules.State, clock client.UpdateClock, timers client.UpdateTimers, gate release.StateGate, keeper client.HelperKeeper) *Service {
	return &Service{
		clock: clock, timers: timers, gate: gate, keeper: keeper,
		state:   state,
		waiters: map[uint64]map[chan rules.Completion]struct{}{},
		running: map[rules.CommandKind]uint64{},
		issued:  map[uint64]issued{},
		ready:   make(chan struct{}, 1),
		changed: make(chan struct{}, 1),
	}
}

// read is one clock reading, taken before the gate because it is a port call.
func (s *Service) read() rules.Clock {
	milliseconds, ok := s.clock.Milliseconds()
	if !ok {
		return rules.Clock{}
	}
	return rules.Clock{Milliseconds: milliseconds, Read: true}
}

// reduce applies one input. The caller holds the gate, so effects are queued and
// callers released in the order of the reductions.
func (s *Service) reduce(now rules.Clock, input rules.Input) rules.Rejection {
	state, out := rules.Reduce(s.state, now, input)
	if out.Rejection != rules.Applied {
		return out.Rejection
	}
	s.state = state
	switch value := input.(type) {
	case rules.Reply:
		if bounded(s.issued[value.Effect].kind) {
			wake(s.changed)
		}
		delete(s.issued, value.Effect)
	case rules.Leaving:
		if out.Withdrawn {
			delete(s.issued, value.Effect)
		}
	}
	report, _ := input.(rules.Report)
	for _, effect := range out.Effects {
		if effect.ID != 0 {
			s.issued[effect.ID] = issued{kind: effect.Kind}
		}
		if effect.Kind == rules.Publish {
			if s.coalesce(effect, report.Effect) {
				continue
			}
			s.observed = report.Effect
		}
		s.outbox = append(s.outbox, effect)
	}
	for _, completion := range out.Completed {
		s.drained = s.drained || completion.Command == rules.Close
		if s.running[completion.Command] == completion.Call {
			delete(s.running, completion.Command)
		}
		for waiter := range s.waiters[completion.Call] {
			waiter <- completion // one buffered slot each, filled once
		}
		delete(s.waiters, completion.Call)
	}
	wake(s.ready)
	return rules.Applied
}

// coalesce puts a newer observation of a transfer in the place of the queued
// one, while that is still the newest publication: only the newest value matters
// to a consumer that lags, and no other effect moves or merges. transfer is zero
// for a publication that is no observation. It reports whether it did.
func (s *Service) coalesce(publication rules.Effect, transfer uint64) bool {
	if transfer == 0 || transfer != s.observed {
		return false
	}
	for index := len(s.outbox) - 1; index >= 0; index-- {
		if s.outbox[index].Kind == rules.Publish {
			s.outbox[index] = publication
			return true
		}
	}
	// It was taken, and with it every publication before it.
	return false
}

// wake signals without waiting; a pending signal already says to look again.
func wake(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}
