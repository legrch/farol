// Package route is the one owner of the Route B turns of this process. It holds
// one turn.Route behind one gate: a transition is taken and published under the
// gate, every port is called outside it, and after a call only the answer of the
// next transition is believed. The desktop app's provider and runtime ask it
// over chat.route.*: they run the turns, and it decides them.
//
// It takes IDs, digests and facts only, never prompt, argument, output or answer
// text. A refusal is a turn.Code, the one closed set of its errors. One whose
// cause may have left something stored also matches ErrUnproven.
package route

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ErrUnproven marks a refusal that does not say that nothing was done: a record
// or a task write is not proven either way. The turn is refused like any other.
var ErrUnproven = errors.New("route_turn_unproven")

// declined is the error of a refused turn.
func declined(code turn.Code, unproven bool) error {
	if unproven {
		return errors.Join(code, ErrUnproven)
	}
	return code
}

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Gate is held for one transition and never across a port call.
	Gate    domainowner.Gate
	Records repo.TurnAdmissionStore
	Tasks   peer.Tasks
	Page    client.Page
	Host    client.Host
	Clock   client.Clock
	Entropy client.CallEntropy
	Log     client.Log
}

// Service owns the Route B turns. One Service lives as long as the task registry
// it writes to: both number a thread's turns for the life of the process, and a
// Service made again would offer epochs the registry has already passed.
type Service struct {
	parts Dependencies
	// life ends when Close is called; page attempts run under it.
	life context.Context
	end  context.CancelFunc

	// The gate guards every field below.
	route turn.Route
	turns map[turn.ID]*held
	stops map[turn.StopID]*asked
	// writes is the end of the latest task registry call of each thread that
	// has one out or waiting.
	writes map[string]chan struct{}
	// unsettled has the threads whose task may still be admitted by a write
	// that outlasted its answer. They take no turn until it is compensated.
	unsettled map[string]bool
	// debts has what each thread still owes the task registry (later.go).
	debts map[string]*debt
	// running counts the armed alarms, the page attempts, the late writes
	// awaited and the owed writes a Close sends, quiet is closed when a closing
	// Service has none left, and closed when Close has told its endings.
	running       int
	quiet, closed chan struct{}
}

// stage is how far the owner's own calls for a turn have come. It only
// increases, and says which call is out.
type stage uint8

const (
	// reserved: the request holds its thread and a slot.
	reserved stage = iota
	// recording: the record store is asked.
	recording
	// admitted: the record is written.
	admitted
	// beginning: the task registry is asked to begin.
	beginning
	// begun: the registry proved the begin.
	begun
	// launching: the page turn exists and the registry is asked to launch it.
	launching
	// started: the page may run.
	started
	// returned: the page run ended and a call is still unanswered.
	returned
)

// held is what the owner keeps beside the Route for one turn.
type held struct {
	thread, key string
	stage       stage
	epoch       uint64
	// task is the registry's name of the thread's admission.
	task string
	// round is the response open to the host, 0 for none.
	round turn.RoundID
	// ended: the host side is over, so the turn needs no alarm.
	ended bool
	// denied: a Stop refused this turn a grant.
	denied bool
	// calls has the entropy drawn for each request of the page that was issued.
	calls map[string]string
	alarm client.Alarm
}

// New is inert: it calls no port and starts nothing.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Records == nil || parts.Tasks == nil || parts.Page == nil ||
		parts.Host == nil || parts.Clock == nil || parts.Entropy == nil || parts.Log == nil {
		return nil, turn.Invalid
	}
	life, end := context.WithCancel(context.Background())
	return &Service{parts: parts, life: life, end: end, turns: map[turn.ID]*held{},
		stops: map[turn.StopID]*asked{}, writes: map[string]chan struct{}{}, unsettled: map[string]bool{},
		debts: map[string]*debt{}}, nil
}

// at is the kept turn, if it has come to the stage wanted. The gate is held.
func (s *Service) at(id turn.ID, want stage) *held {
	if kept := s.turns[id]; kept != nil && kept.stage == want {
		return kept
	}
	return nil
}

// current is the turn whose page turn is numbered epoch. The gate is held.
func (s *Service) current(thread string, epoch uint64) *held {
	for _, kept := range s.turns {
		if kept.thread == thread && kept.epoch == epoch {
			return kept
		}
	}
	return nil
}

// drop forgets a turn that nothing can happen to any more and answers its alarm,
// which the caller stops outside the gate. The gate is held.
func (s *Service) drop(id turn.ID) client.Alarm {
	kept := s.turns[id]
	if kept == nil {
		return nil
	}
	delete(s.turns, id)
	alarm := kept.alarm
	kept.alarm = nil
	return alarm
}

// over ends the host side of a turn. It is forgotten unless its record is still
// to be answered or its page may still return, and its alarm is answered for the
// caller to stop outside the gate. The gate is held.
func (s *Service) over(id turn.ID) client.Alarm {
	kept := s.turns[id]
	if kept == nil {
		return nil
	}
	if kept.stage == admitted || kept.stage == returned {
		return s.drop(id)
	}
	alarm := kept.alarm
	kept.alarm, kept.round, kept.ended = nil, 0, true
	return alarm
}

// stop disarms an alarm. One that already runs leaves the count itself.
func (s *Service) stop(alarm client.Alarm) {
	if alarm != nil && alarm.Stop() {
		s.leave()
	}
}

// enter counts an alarm about to be armed; a closing Service arms none.
func (s *Service) enter() bool {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if s.closed != nil {
		return false
	}
	s.running++
	return true
}

func (s *Service) leave() {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.running--
	if s.running == 0 && s.quiet != nil {
		close(s.quiet)
		s.quiet = nil
	}
}
