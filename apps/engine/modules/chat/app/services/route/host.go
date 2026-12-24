package route

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The host side of a turn ends without its page: the host was lost, the turn
// expired or the owner closed. The page is not stopped.

type LostCommand struct {
	Turn  turn.ID
	Round turn.RoundID
}

type LostResult struct {
	// Ended: this report ended the turn's host side, with Code, and Call is the
	// pending call to reject.
	Ended bool
	Code  turn.Code
	Call  string
}

// Lost takes a response that could not be written, named by its round. Only the
// response that is open now can be lost: a report that comes after its Finish
// changes nothing, and its continuation is still accepted.
func (s *Service) Lost(ctx context.Context, cmd LostCommand) (*LostResult, error) {
	s.parts.Gate.Lock()
	if kept := s.turns[cmd.Turn]; kept == nil || cmd.Round == 0 || kept.round != cmd.Round {
		s.parts.Gate.Unlock()
		return &LostResult{}, nil
	}
	next, ending := s.route.Lost(cmd.Turn, cmd.Round)
	s.route = next
	if ending.Turn == 0 {
		s.parts.Gate.Unlock()
		return &LostResult{}, nil
	}
	ended := s.ended([]turn.Ending{ending})
	s.parts.Gate.Unlock()
	s.tell(ctx, ended, false)
	return &LostResult{Ended: true, Code: ending.Code, Call: ending.Call}, nil
}

// hostEnding is an ending with what is left to do for it outside the gate.
type hostEnding struct {
	ending turn.Ending
	key    string
	alarm  client.Alarm
}

// ended applies endings the Route took. The gate is held.
func (s *Service) ended(endings []turn.Ending) []hostEnding {
	var applied []hostEnding
	for _, ending := range endings {
		one := hostEnding{ending: ending}
		if kept := s.turns[ending.Turn]; kept != nil {
			one.key = kept.key
		}
		one.alarm = s.over(ending.Turn)
		applied = append(applied, one)
	}
	return applied
}

// tell releases each record the Route says to, before the host hears the end.
func (s *Service) tell(ctx context.Context, endings []hostEnding, notify bool) {
	for _, one := range endings {
		s.stop(one.alarm)
		if one.ending.Release {
			s.release(ctx, one.key)
		}
		if notify {
			s.parts.Host.Ended(one.ending)
		}
	}
}

// watch arms the alarm of an admitted turn for what is left of its lifetime,
// none if it has passed, and keeps it only if the same turn still has a host
// side. The alarm may run before this returns. A closing Service arms none: it
// ends the turn itself.
func (s *Service) watch(id turn.ID, kept *held, deadline time.Time) {
	if !s.enter() {
		return
	}
	alarm := s.parts.Clock.After(max(deadline.Sub(s.parts.Clock.Now()), 0), s.expire)
	s.parts.Gate.Lock()
	if s.turns[id] == kept && !kept.ended {
		kept.alarm, alarm = alarm, nil
	}
	s.parts.Gate.Unlock()
	s.stop(alarm)
}

// expire ends every turn whose lifetime has passed. It runs on an alarm.
func (s *Service) expire() {
	defer s.leave()
	now := s.parts.Clock.Now()
	s.parts.Gate.Lock()
	next, endings := s.route.Expire(now)
	s.route = next
	ended := s.ended(endings)
	s.parts.Gate.Unlock()
	s.tell(s.life, ended, true)
}
