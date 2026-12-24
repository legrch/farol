// Package session is the Chat desktop adapter for one fresh session. Each action
// lives in its own file; this file names the methods and the guard's answer.
package session

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/transport/desktop"
)

// Closer is the consumer-owned view of the one drain of a fresh session.
type Closer interface {
	Close(context.Context, app.CloseCommand) (*app.CloseResult, error)
}

// Claim is the consumer-owned view of the session's claim on its files.
type Claim interface{ Verify() error }

// Admitted reports whether a fresh session may still be served: its lifetime is
// open and its claim still verifies. A closed lifetime is not asked for it.
func Admitted(closed func() bool, claim Claim) func() bool {
	return func() bool { return !closed() && claim.Verify() == nil }
}

// Methods exposes the session's two routes. interrupted reports that an earlier
// session left a command whose outcome is unknown.
func Methods(owner Closer, interrupted bool) map[string]desktop.Method {
	return map[string]desktop.Method{"core.fresh.status": status(interrupted), "core.fresh.close": closing(owner)}
}

// Unconfirmed answers every method of a fresh session whose claim is no longer
// confirmed, before and after its handler.
func Unconfirmed() *desktop.Outcome {
	return &desktop.Outcome{Status: "unknown", Code: "FRESH_SESSION_CLAIM_UNCONFIRMED"}
}
