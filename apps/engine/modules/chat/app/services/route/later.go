package route

import (
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The writes a thread owes. A settlement or a Cancel's result that the task
// registry certainly did not store, and may store later, has nobody else to ask
// for it again. The Service keeps it and sends it in the thread's line: before
// what the thread would write next, on an alarm, and once when it closes.

// unsaved is the registry's word for a change it did not save. A settlement or
// a Cancel's result that may be stored later is refused with it: every other
// refusal says that the task or its turn is no longer the one written about.
const unsaved turn.Code = "TASK_STATE_UNAVAILABLE"

// behind answers what is not sent, since the thread still owes a write.
var behind = peer.TaskAnswer{Outcome: peer.TaskRefused, Code: unsaved}

// The pause before a debt's first alarm, doubled for each next one up to the
// longest.
const (
	firstPause   = 2 * time.Second
	longestPause = 30 * time.Second
)

// owed is one write, sent again until its answer is final.
type owed struct {
	// cancel: the result of a Cancel, which a newer ticket would make stale.
	cancel bool
	send   func() peer.TaskAnswer
}

// debt is what one thread owes, kept only while that is something.
type debt struct {
	// writes are in the order they were decided. There are at most two, those of
	// the thread's ended turn: no turn begins while anything is owed, no Cancel
	// takes a ticket while a result is, and the Stop of an older turn is dropped
	// when the next one is numbered.
	writes []owed
	// armed: an alarm is due. alarm is that one once the clock has answered it,
	// and pause is how long it was armed for.
	armed bool
	alarm client.Alarm
	pause time.Duration
}

// pay sends one write of the thread after what it already owes, and keeps it if
// it has to be sent again. It runs in the thread's line.
func (s *Service) pay(thread string, write owed) peer.TaskOutcome {
	answer := behind
	if s.repay(thread) {
		answer = write.send()
	}
	if answer == behind {
		s.owe(thread, write)
	}
	return answer.Outcome
}

// owe puts a write at the end of what the thread owes. It runs in the thread's
// line.
func (s *Service) owe(thread string, write owed) {
	s.parts.Gate.Lock()
	kept := s.debts[thread]
	if kept == nil {
		kept = &debt{}
		s.debts[thread] = kept
	}
	kept.writes = append(kept.writes, write)
	s.parts.Gate.Unlock()
	s.retry(thread)
}

// repay sends what the thread owes, oldest first, and says whether nothing is
// owed any more. An answer that may have been written is never sent again. It
// runs in the thread's line.
func (s *Service) repay(thread string) bool {
	for {
		s.parts.Gate.Lock()
		kept := s.debts[thread]
		if kept == nil {
			s.parts.Gate.Unlock()
			return true
		}
		write := kept.writes[0]
		s.parts.Gate.Unlock()

		answer := write.send()
		if answer == behind {
			s.retry(thread)
			return false
		}

		var alarm client.Alarm
		s.parts.Gate.Lock()
		if kept.writes = kept.writes[1:]; len(kept.writes) == 0 {
			delete(s.debts, thread)
			alarm = kept.alarm
		}
		s.parts.Gate.Unlock()
		s.stop(alarm)
		// The task file may have changed with no call of the desktop out.
		if answer.Outcome != peer.TaskRefused {
			s.parts.Host.Changed()
		}
	}
}

func (s *Service) owesCancel(thread string) bool {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	kept := s.debts[thread]
	return kept != nil && slices.ContainsFunc(kept.writes, func(write owed) bool { return write.cancel })
}

// retry arms the alarm of a thread that owes and has none. A closing Service
// arms none. It runs in the thread's line, which an alarm waits for.
func (s *Service) retry(thread string) {
	s.parts.Gate.Lock()
	kept := s.debts[thread]
	if kept == nil || kept.armed || s.closed != nil {
		s.parts.Gate.Unlock()
		return
	}
	kept.armed, kept.pause = true, min(max(2*kept.pause, firstPause), longestPause)
	pause := kept.pause
	s.running++
	s.parts.Gate.Unlock()

	alarm := s.parts.Clock.After(pause, func() { s.due(thread, kept) })
	s.parts.Gate.Lock()
	// It may have run already, or a Close come in between.
	if kept.armed && s.closed == nil {
		kept.alarm, alarm = alarm, nil
	}
	s.parts.Gate.Unlock()
	s.stop(alarm)
}

// due sends what a thread owes. It runs on an alarm.
func (s *Service) due(thread string, kept *debt) {
	defer s.leave()
	s.parts.Gate.Lock()
	// Paid meanwhile, or a closing Service sends it.
	if s.debts[thread] != kept || s.closed != nil {
		s.parts.Gate.Unlock()
		return
	}
	kept.armed, kept.alarm = false, nil
	place := s.slot(thread)
	s.parts.Gate.Unlock()
	place.run(func() { s.repay(thread) })
}

// last takes the alarm of every debt and answers what sends each once, which
// the caller runs beside its wait. The gate is held, by the first Close.
func (s *Service) last() []func() {
	var attempts []func()
	for thread, kept := range s.debts {
		alarm, place := kept.alarm, s.slot(thread)
		kept.armed, kept.alarm = false, nil
		s.running++
		attempts = append(attempts, func() {
			defer s.leave()
			s.stop(alarm)
			place.run(func() { s.repay(thread) })
		})
	}
	return attempts
}
