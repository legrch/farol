// Package retirement is the Chat desktop adapter for the clean retirement of
// one backend. Each action lives in its own file; this file only names the
// methods.
package retirement

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/transport/desktop"
)

// Retirement is the consumer-owned view of the one retirement of a backend.
type Retirement interface {
	Prepare(context.Context, app.PrepareCommand) (*app.PrepareResult, error)
	Acknowledge(context.Context, app.RetirementAcknowledgeCommand) (*app.RetirementAcknowledgeResult, error)
}

// Methods exposes the two retirement steps. Both are concurrent: preparing
// drains owners that still need replies from the desktop.
func Methods(owner Retirement) map[string]desktop.Method {
	return map[string]desktop.Method{"core.retirement.prepare": prepare(owner), "core.retirement.ack": acknowledge(owner)}
}
