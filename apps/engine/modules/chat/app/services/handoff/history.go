package handoff

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// HistoryOrigin is minted only by a known successful consume. It is not a live
// conversation or execution capability. Trusted boot must not expose a reader
// until the exact paired journal successor and other startup owners open.
type HistoryOrigin struct {
	owner  *Service
	anchor repo.HistoryAnchor
}

type HistoryDependencies struct {
	Authority        capability.HistoryReadAuthority
	Results          store.DurableResults
	ResultBytesLimit int
}

type HistoryReader struct {
	origin *HistoryOrigin
	scope  journal.Scope
	deps   HistoryDependencies
	store  repo.HandoffHistoryStore
}

// HistorySummary is an original completed result reference. It contains no
// payload, physical publication, live handle, admission or provider command.
type HistorySummary struct {
	Key                    domainhandoff.HistoryKey
	Binding                turn.TurnBinding
	ResultID               string
	ProviderConversationID string
}

func NewHistoryReader(origin *HistoryOrigin, deps HistoryDependencies) (*HistoryReader, error) {
	if origin == nil || origin.owner == nil || origin.owner.guard == nil || origin.anchor.HeadDigest == ([32]byte{}) || deps.Authority == nil || deps.Results == nil || deps.ResultBytesLimit < 1 || deps.ResultBytesLimit > journal.MaxResultRecordBytes {
		return nil, Invalid
	}
	return &HistoryReader{origin: origin, scope: origin.anchor.Consumption.Next, deps: deps, store: origin.owner.store}, nil
}

// NewEmptyHistoryReader is only for trusted known-first provisioning. It cannot
// inspect storage or be upgraded to a successor reader. An open failure must
// never fall back to this constructor. Current-lifetime answers remain live
// conversation results; this catalogue contains consumed ancestors only.
func NewEmptyHistoryReader(scope journal.Scope, authority capability.HistoryReadAuthority) (*HistoryReader, error) {
	if !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) || authority == nil {
		return nil, Invalid
	}
	return &HistoryReader{scope: scope, deps: HistoryDependencies{Authority: authority}}, nil
}
