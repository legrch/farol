package handoff

import (
	"context"
)

// OpenJournal selects the one way a start opens its journal. A start that names
// a host lifetime and claimed no session takes part in the handoff. A fresh
// session, and a legacy or test launch without an exact host lifetime, create
// only the strict journal and receive no retirement or successor capability.
// A failure is never answered by the other way.
func OpenJournal(ctx context.Context, fresh bool, hostLifetimeID string, strict, throughHandoff func(context.Context) error) error {
	if !fresh && hostLifetimeID != "" {
		return throughHandoff(ctx)
	}
	return strict(ctx)
}
