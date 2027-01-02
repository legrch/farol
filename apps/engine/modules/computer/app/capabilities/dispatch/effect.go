package dispatch

import (
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// remembered bounds the effects a session remembers. An evicted one is taken
// for new, as after a reconnect.
const remembered = 1024

// mark counts the calls of one effect that are under way or ended without a
// refusal.
type mark struct {
	calls int
}

// named is the key of an effect, empty for a call that names none.
func named(effect capabilityport.ToolEffect) string {
	if !effect.Effect || effect.OperationID == "" {
		return ""
	}
	return effect.Family + " " + effect.OperationID
}

func (s *Session) resent(effect capabilityport.ToolEffect) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent[named(effect)] != nil
}

// mark remembers an effect that is about to be sent, and says whether it was.
func (s *Session) mark(effect capabilityport.ToolEffect) (*mark, bool) {
	name := named(effect)
	if name == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	marked, resent := s.sent[name]
	if !resent {
		if len(s.order) >= remembered {
			delete(s.sent, s.order[0])
			s.order = s.order[1:]
		}
		marked = &mark{}
		s.sent[name] = marked
		s.order = append(s.order, name)
	}
	marked.calls++
	return marked, resent
}

// unmark takes back one call's own mark: another call of the same effect may
// have had it.
func (s *Session) unmark(effect capabilityport.ToolEffect, marked *mark) {
	if marked == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	marked.calls--
	name := named(effect)
	if marked.calls == 0 && s.sent[name] == marked {
		delete(s.sent, name)
		s.order = slices.DeleteFunc(s.order, func(other string) bool { return other == name })
	}
}
