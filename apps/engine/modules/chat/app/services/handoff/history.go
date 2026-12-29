package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// HistoryOrigin is minted only by a known successful Consume. It is not a live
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
	Key                    repo.HistoryKey
	Binding                turn.TurnBinding
	ResultID               string
	ProviderConversationID string
}
type HistoryListing struct {
	Offset, Total uint32
	Entries       []HistorySummary
}

// HistorySelection is what one backend start composes its history from.
type HistorySelection struct {
	// Retiring reports a start with a retirement owner, Fresh one with a new
	// session, and StoreMode how its stores opened.
	Retiring, Fresh bool
	StoreMode       domainhandoff.StoreMode
	// The compositions: the reader authority, one of the two readers, and the
	// retired archive.
	Authority, Empty, Recorded, Archive func() error
}

// ComposeHistory composes history only for a start that can have one: with a
// retirement owner or a fresh session. A first provisioning or a fresh session
// has no earlier session and reads the empty history; every other start reads
// what the retirement owner recorded. The authority precedes the reader and the
// reader precedes the archive, and the first failure ends it.
func ComposeHistory(cmd HistorySelection) error {
	if !cmd.Retiring && !cmd.Fresh {
		return nil
	}
	if err := cmd.Authority(); err != nil {
		return err
	}
	reader := cmd.Recorded
	if cmd.Fresh || cmd.StoreMode == domainhandoff.StoreCreate {
		reader = cmd.Empty
	}
	if err := reader(); err != nil {
		return err
	}
	return cmd.Archive()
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

func historyScope(ctx context.Context, lease capability.HistoryReadLease) (capability.HistoryReadScope, error) {
	var scope capability.HistoryReadScope
	if ctx == nil || lease == nil {
		return scope, Invalid
	}
	calls := 0
	err := lease.WithCurrent(ctx, func(current capability.HistoryReadScope) error {
		calls++
		if calls != 1 || !opaque.Valid(current.ProfileID) || !opaque.Valid(current.BackendGeneration) || !opaque.Valid(current.OwnerID) {
			return Refused
		}
		scope = current
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return capability.HistoryReadScope{}, Refused
	}
	return scope, nil
}

func (r *HistoryReader) admit(ctx context.Context) (capability.HistoryReadLease, capability.HistoryReadScope, error) {
	if r == nil || ctx == nil || ctx.Err() != nil {
		return nil, capability.HistoryReadScope{}, Invalid
	}
	lease, err := r.deps.Authority.AdmitHistoryRead(ctx)
	if err != nil {
		return nil, capability.HistoryReadScope{}, err
	}
	scope, err := historyScope(ctx, lease)
	if err != nil || scope.ProfileID != r.scope.ProfileID || scope.BackendGeneration != r.scope.BackendGeneration {
		return nil, capability.HistoryReadScope{}, Refused
	}
	return lease, scope, nil
}

// Caller holds the service's dedicated guard. A later publication invalidates
// the old read origin even if an incorrectly composed authority stays active.
func (r *HistoryReader) available(ctx context.Context) error {
	s := r.origin.owner
	if err := s.check(ctx); err != nil {
		return err
	}
	if s.knownHead != r.origin.anchor.HeadDigest {
		return Refused
	}
	return nil
}
func (r *HistoryReader) current(ctx context.Context, lease capability.HistoryReadLease, expected capability.HistoryReadScope) error {
	if r.origin == nil {
		now, err := historyScope(ctx, lease)
		if err != nil || now != expected {
			return Refused
		}
		return nil
	}
	r.origin.owner.guard.Lock()
	defer r.origin.owner.guard.Unlock()
	return r.currentLocked(ctx, lease, expected)
}

// Check after any wait for the handoff gate. Lock order is handoff then reader;
// authority callbacks only copy scope and must not reenter either owner. No IO
// occurs under the reader's callback, and a gate wait never renews a stale lease.
func (r *HistoryReader) currentLocked(ctx context.Context, lease capability.HistoryReadLease, expected capability.HistoryReadScope) error {
	now, err := historyScope(ctx, lease)
	if err != nil || now != expected {
		return Refused
	}
	return r.available(ctx)
}

func (r *HistoryReader) match(v repo.HistoryMatch, scope capability.HistoryReadScope) bool {
	b := v.Origin.Binding
	current := r.origin.anchor.Consumption.NextBinding
	return v.Anchor == r.origin.anchor && b.Valid() && opaque.Valid(v.Origin.HandoffID) && v.Origin.ReceiptDigest != ([32]byte{}) &&
		b.ProfileID == scope.ProfileID && b.BackendGeneration != scope.BackendGeneration && b.BuildID == current.BuildID && b.ParentRoot == current.ParentRoot && b.ChatRoot == current.ChatRoot &&
		v.Turn.Binding.OwnerID == scope.OwnerID && domainhandoff.CompletedRetained(v.Turn, journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, b.ChatRoot, v.PreviousRevision)
}

func (r *HistoryReader) List(ctx context.Context, offset uint32) (*HistoryListing, error) {
	if offset > journal.MaxRetainedResults {
		return nil, Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.origin == nil {
		if offset != 0 {
			return nil, Invalid
		}
		if err := r.current(ctx, lease, scope); err != nil {
			return nil, err
		}
		return &HistoryListing{Entries: []HistorySummary{}}, nil
	}
	s := r.origin.owner
	s.guard.Lock()
	err = r.currentLocked(ctx, lease, scope)
	var page *repo.HistoryPage
	if err == nil {
		page, err = r.store.HistoryPage(ctx, r.origin.anchor, scope.OwnerID, offset)
	}
	s.guard.Unlock()
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if page == nil || page.Anchor != r.origin.anchor || page.Offset != offset || page.Total > journal.MaxRetainedResults || offset > page.Total || page.Entries == nil || len(page.Entries) != int(min(uint32(repo.HistoryPageSize), page.Total-offset)) {
		return nil, Refused
	}
	out := &HistoryListing{Offset: offset, Total: page.Total, Entries: make([]HistorySummary, 0, len(page.Entries))}
	seen := make(map[repo.HistoryKey]bool, len(page.Entries))
	for _, v := range page.Entries {
		key := repo.HistoryKey{BackendGeneration: v.Turn.Binding.BackendGeneration, OperationID: v.Turn.Binding.OperationID}
		if !r.match(v, scope) || seen[key] {
			return nil, Refused
		}
		seen[key] = true
		out.Entries = append(out.Entries, HistorySummary{Key: key, Binding: v.Turn.Binding, ResultID: v.Turn.Snapshot.Result.ID, ProviderConversationID: v.Turn.Snapshot.Binding.Document.ConversationID})
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *HistoryReader) Read(ctx context.Context, key repo.HistoryKey) (*domainconversation.Result, error) {
	if !opaque.Valid(key.BackendGeneration) || !opaque.Valid(key.OperationID) {
		return nil, Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.origin == nil || key.BackendGeneration == scope.BackendGeneration {
		return nil, Refused
	}
	s := r.origin.owner
	s.guard.Lock()
	err = r.currentLocked(ctx, lease, scope)
	var match *repo.HistoryMatch
	if err == nil {
		match, err = r.store.HistoryFind(ctx, r.origin.anchor, scope.OwnerID, key)
	}
	s.guard.Unlock()
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if match == nil {
		return nil, Refused
	}
	v := *match
	if !r.match(v, scope) || v.Turn.Binding.BackendGeneration != key.BackendGeneration || v.Turn.Binding.OperationID != key.OperationID {
		return nil, Refused
	}
	retained, err := r.readRetained(ctx, lease, scope, v)
	if err != nil {
		return nil, err
	}
	c := retained.Conversation
	out := &domainconversation.Result{Binding: retained.Binding, ResultID: retained.Result.ID, ProviderConversationID: c.ProviderConversationID, ProviderUserTurnID: c.ProviderUserTurnID, ProviderReplyID: c.ProviderReplyID, Requested: c.Requested, Observed: c.Observed, Evidence: c.Evidence, Text: string(retained.Payload), Phase: string(v.Turn.Snapshot.Phase), Outcome: string(retained.Result.Outcome), Code: retained.Result.Code, Complete: true, Acknowledged: true}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}

// Latest selects a completed retained predecessor for the current reader owner
// and one exact provider CID. It returns the existing history reference only:
// durable payload/anchors still require Read, and fresh Send admission must
// independently verify current controls and the live provider tail.
func (r *HistoryReader) Latest(ctx context.Context, conversationID string) (*HistorySummary, error) {
	if !opaque.Valid(conversationID) {
		return nil, Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.origin == nil {
		if err := r.current(ctx, lease, scope); err != nil {
			return nil, err
		}
		return nil, nil
	}
	s := r.origin.owner
	s.guard.Lock()
	err = r.currentLocked(ctx, lease, scope)
	var match *repo.HistoryMatch
	if err == nil {
		match, err = r.store.HistoryTail(ctx, r.origin.anchor, scope.OwnerID, conversationID)
	}
	s.guard.Unlock()
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	var out *HistorySummary
	if match != nil {
		v := *match
		if !r.match(v, scope) || v.Turn.Snapshot.Binding.Document.ConversationID != conversationID {
			return nil, Refused
		}
		out = &HistorySummary{Key: repo.HistoryKey{BackendGeneration: v.Turn.Binding.BackendGeneration, OperationID: v.Turn.Binding.OperationID}, Binding: v.Turn.Binding, ResultID: v.Turn.Snapshot.Result.ID, ProviderConversationID: conversationID}
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}

// readRetained is shared by Read and predecessor minting. The caller has
// validated the match and current lease after selection. Keep result binding,
// payload and conversation verification identical for both read surfaces.
func (r *HistoryReader) readRetained(ctx context.Context, lease capability.HistoryReadLease, scope capability.HistoryReadScope, v repo.HistoryMatch) (*store.RetainRequest, error) {
	read := store.ResultRead{Binding: v.Turn.Binding, Result: v.Turn.Snapshot.Result, Publication: v.Turn.ResultPublication}
	retained, err := r.deps.Results.Read(ctx, read)
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if retained == nil || retained.Binding != read.Binding || retained.Result != read.Result || len(retained.Payload) > r.deps.ResultBytesLimit || !retained.Conversation.Valid(retained.Result, retained.Payload) || !retained.Conversation.Complete || retained.Conversation.ProviderConversationID != v.Turn.Snapshot.Binding.Document.ConversationID {
		return nil, Refused
	}
	return retained, nil
}
