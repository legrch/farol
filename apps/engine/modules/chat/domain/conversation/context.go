package conversation

import "github.com/legrch/farol/apps/engine/modules/chat/domain/session"

// ContextSummary is what a task shows of its context continuity.
type ContextSummary struct {
	Presence Presence
	Epoch    uint64
	Phase    session.Phase
	Source   session.Source
	Code     string
}

func (c ContextSummary) valid() bool {
	if c.Presence != Reported {
		return c.Presence <= Cleared && c == ContextSummary{Presence: c.Presence}
	}
	return c.Epoch >= 1 && c.Epoch <= maxInteger && c.Phase.Valid() &&
		(c.Source == "" || c.Source.Valid()) &&
		(c.Code == "" || bounded(c.Code, codeLimit))
}
