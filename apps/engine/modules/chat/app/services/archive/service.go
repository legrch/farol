// Package archive exposes stored replies for explicit recovery inspection. It
// never grants a normal HistoryOrigin or interprets recorded outcome as success.
package archive

import (
	"context"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid     Code = "CHAT_ARCHIVE_INVALID"
	Refused     Code = "CHAT_ARCHIVE_REFUSED"
	Unavailable Code = "CHAT_ARCHIVE_UNAVAILABLE"
)

const Observation = "stored_unconfirmed"

type Deps struct {
	Authority capability.HistoryReadAuthority
	Store     repo.StoredReplyArchive
}

type Service struct {
	scope journal.Scope
	deps  Deps
}

// New performs no archive IO. A busy/corrupt/large old result namespace cannot
// prevent the independent Settings/read composition from starting.
func New(scope journal.Scope, deps Deps) (*Service, error) {
	if !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) || deps.Authority == nil || deps.Store == nil {
		return nil, Invalid
	}
	return &Service{scope: scope, deps: deps}, nil
}

func current(ctx context.Context, lease capability.HistoryReadLease) (capability.HistoryReadScope, error) {
	var scope capability.HistoryReadScope
	if ctx == nil || ctx.Err() != nil || lease == nil {
		return scope, Refused
	}
	calls := 0
	err := lease.WithCurrent(ctx, func(value capability.HistoryReadScope) error {
		calls++
		if calls != 1 || !opaque.Valid(value.ProfileID) || !opaque.Valid(value.BackendGeneration) || !opaque.Valid(value.OwnerID) {
			return Refused
		}
		scope = value
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return capability.HistoryReadScope{}, Refused
	}
	return scope, nil
}

func (s *Service) admit(ctx context.Context) (capability.HistoryReadLease, capability.HistoryReadScope, error) {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return nil, capability.HistoryReadScope{}, Unavailable
	}
	lease, err := s.deps.Authority.AdmitHistoryRead(ctx)
	if err != nil {
		return nil, capability.HistoryReadScope{}, Refused
	}
	scope, err := current(ctx, lease)
	if err != nil || scope.ProfileID != s.scope.ProfileID || scope.BackendGeneration != s.scope.BackendGeneration {
		return nil, capability.HistoryReadScope{}, Refused
	}
	return lease, scope, nil
}

func recheck(ctx context.Context, lease capability.HistoryReadLease, scope capability.HistoryReadScope) error {
	actual, err := current(ctx, lease)
	if err != nil || actual != scope {
		return Refused
	}
	return nil
}

func validSummary(v repo.ArchiveSummary) bool {
	if !digest.Valid(v.Key) || v.Digest == ([32]byte{}) || !opaque.Valid(v.ProfileID) || !opaque.Valid(v.OwnerID) || !opaque.Valid(v.BackendGeneration) || !opaque.Valid(v.OperationID) || !opaque.Valid(v.ResultID) || v.Bytes < 0 || v.Bytes > repo.ArchiveTextBytes || len(v.ConversationID) > 256 || !utf8.ValidString(v.ConversationID) {
		return false
	}
	for _, r := range v.ConversationID {
		if r <= 32 || r == 127 {
			return false
		}
	}
	switch v.RecordedOutcome {
	case "completed", "refused", "failed", "cancelled", "unknown":
		return true
	default:
		return false
	}
}

func summarize(v repo.ArchiveSummary) Summary {
	return Summary{Key: v.Key, BackendGeneration: v.BackendGeneration, OperationID: v.OperationID, ResultID: v.ResultID, ConversationID: v.ConversationID, RecordedOutcome: v.RecordedOutcome, Bytes: v.Bytes, Digest: v.Digest}
}
