package client

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// ModelResolver maps the configured policy and one request to a detached
// capture for the confirmed account.
type ModelResolver interface {
	Resolve(policy selection.TaskPolicy, requested selection.ModelRequest, profiles []selection.BrowserProfile, accountID string) (*selection.Capture, error)
}

// BrowserModel is one account-scoped model mapping retained from a capture.
// Recheck judges the same capture and source at a later instant.
type BrowserModel interface {
	Resolved() selection.Resolved
	Recheck(nowMillis uint64) error
}

// BrowserModels maps a capture to the account-scoped model policy.
type BrowserModels interface {
	Correlate(capture selection.Capture, approval account.Approval, observation approval.AccountObservation, nowMillis uint64) (BrowserModel, error)
}
