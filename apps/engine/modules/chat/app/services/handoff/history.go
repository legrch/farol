package handoff

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type HistoryDependencies struct {
	Authority        capability.HistoryReadAuthority
	Results          store.DurableResults
	ResultBytesLimit int
}

type HistoryReader struct {
	origin capability.HandoffHistory
	scope  journal.Scope
	deps   HistoryDependencies
}

// HistorySummary is an original completed result reference. It contains no
// payload, physical publication, live handle, admission or provider command.
type HistorySummary struct {
	Key                    domainhandoff.HistoryKey
	Binding                turn.TurnBinding
	ResultID               string
	ProviderConversationID string
}

func NewHistoryReader(origin capability.HandoffHistory, deps HistoryDependencies) (*HistoryReader, error) {
	if origin == nil || origin.Anchor().HeadDigest == ([32]byte{}) || deps.Authority == nil || deps.Results == nil || deps.ResultBytesLimit < 1 || deps.ResultBytesLimit > journal.MaxResultRecordBytes {
		return nil, domainhandoff.Invalid
	}
	return &HistoryReader{origin: origin, scope: origin.Scope(), deps: deps}, nil
}

// NewEmptyHistoryReader is only for trusted known-first provisioning. It cannot
// inspect storage or be upgraded to a successor reader. An open failure must
// never fall back to this constructor. Current-lifetime answers remain live
// conversation results; this catalogue contains consumed ancestors only.
func NewEmptyHistoryReader(scope journal.Scope, authority capability.HistoryReadAuthority) (*HistoryReader, error) {
	if !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) || authority == nil {
		return nil, domainhandoff.Invalid
	}
	return &HistoryReader{scope: scope, deps: HistoryDependencies{Authority: authority}}, nil
}
