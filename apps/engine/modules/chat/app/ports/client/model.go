package client

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// BrowserModel is one account-scoped model mapping retained from a capture.
// Recheck judges the same capture and source at a later instant.
type BrowserModel interface {
	Resolved() selection.Resolved
	Recheck(nowMillis uint64) error
}

// BrowserModels maps a capture to the account-scoped model policy.
type BrowserModels interface {
	Correlate(CorrelateParams) (BrowserModel, error)
}

type CorrelateParams struct {
	Capture     selection.Capture
	Approval    account.Approval
	Observation approval.AccountObservation
	NowMillis   uint64
}
