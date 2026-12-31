package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// CPU ports only. These fixtures cannot qualify native ancestry, owner access,
// host terminal/drain, boot activation or an actual historical UI read.
type historyStore struct {
	memoryStore
	match               repo.HistoryMatch
	pages, finds, tails int
	hook                func()
	pageFault           string
}

func (s *historyStore) HistoryPage(_ context.Context, a repo.HistoryAnchor, owner string, offset uint32) (*repo.HistoryPage, error) {
	s.pages++
	if s.hook != nil {
		s.hook()
	}
	if a.HeadDigest != s.head.Digest || owner != "owner" {
		return nil, Refused
	}
	p := &repo.HistoryPage{Anchor: a, Offset: offset, Total: 1, Entries: []repo.HistoryMatch{}}
	if offset == 0 {
		p.Entries = append(p.Entries, s.match)
	}
	switch s.pageFault {
	case "nil":
		return nil, nil
	case "anchor":
		p.Anchor.HeadDigest[0]++
	case "offset":
		p.Offset++
	case "total":
		p.Total = journal.MaxRetainedResults + 1
	case "missing":
		p.Entries = nil
	case "duplicate":
		p.Total = 2
		p.Entries = append(p.Entries, s.match)
	}
	return p, nil
}

func (s *historyStore) HistoryFind(_ context.Context, a repo.HistoryAnchor, owner string, key repo.HistoryKey) (*repo.HistoryMatch, error) {
	s.finds++
	if s.hook != nil {
		s.hook()
	}
	if a.HeadDigest != s.head.Digest {
		return nil, Refused
	}
	if owner != "owner" || key.OperationID == "missing" {
		return nil, nil
	}
	v := s.match
	return &v, nil
}

func (s *historyStore) HistoryTail(_ context.Context, a repo.HistoryAnchor, owner, conversationID string) (*repo.HistoryMatch, error) {
	s.tails++
	if s.hook != nil {
		s.hook()
	}
	if a.HeadDigest != s.head.Digest {
		return nil, Refused
	}
	if owner != "owner" || conversationID == "missing" {
		return nil, nil
	}
	v := s.match
	return &v, nil
}

type historyAuthority struct {
	scope      capability.HistoryReadScope
	active     bool
	revision   uint64
	admissions int
}

type historyLease struct {
	owner    *historyAuthority
	revision uint64
}

func (a *historyAuthority) AdmitHistoryRead(context.Context) (capability.HistoryReadLease, error) {
	a.admissions++
	if !a.active {
		return nil, Refused
	}
	return &historyLease{a, a.revision}, nil
}

func (l *historyLease) WithCurrent(ctx context.Context, f func(capability.HistoryReadScope) error) error {
	if ctx.Err() != nil || !l.owner.active || l.owner.revision != l.revision {
		return Refused
	}
	return f(l.owner.scope)
}

type historyResults struct {
	want  storeport.ResultRead
	value storeport.RetainRequest
	reads int
	hook  func()
	fault string
}

func TestHistoryKnownFirstProvisioningHasOnlyAuthorizedEmptyCatalogue(t *testing.T) {
	ctx := context.Background()
	a := &historyAuthority{active: true, scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "fresh", OwnerID: "owner"}}
	r, err := NewEmptyHistoryReader(journal.Scope{ProfileID: "profile", BackendGeneration: "fresh"}, a)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.List(ctx, 0)
	if err != nil || p == nil || p.Total != 0 || p.Offset != 0 || p.Entries == nil || len(p.Entries) != 0 {
		t.Fatal("missing exact empty catalogue", err)
	}
	if p, err := r.List(ctx, 1); err == nil || p != nil {
		t.Fatal("invalid offset accepted")
	}
	if p, err := r.Read(ctx, repo.HistoryKey{BackendGeneration: "old", OperationID: "operation"}); err == nil || p != nil {
		t.Fatal("fresh reader fabricated history")
	}
	a.active = false
	if p, err := r.List(ctx, 0); err == nil || p != nil {
		t.Fatal("revoked empty catalogue exposed")
	}
	a.active, a.scope.BackendGeneration = true, "replacement"
	if p, err := r.List(ctx, 0); err == nil || p != nil {
		t.Fatal("replacement backend admitted")
	}
	if r, err := NewEmptyHistoryReader(journal.Scope{}, a); err == nil || r != nil {
		t.Fatal("invalid scope admitted")
	}
}

func (*historyResults) Retain(context.Context, storeport.RetainRequest) (*storeport.RetainReceipt, error) {
	panic("history cannot retain")
}

func (*historyResults) Fence(context.Context) error { panic("history cannot publish a result fence") }

func (s *historyResults) Read(_ context.Context, q storeport.ResultRead) (*storeport.RetainRequest, error) {
	s.reads++
	if q != s.want {
		return nil, Refused
	}
	if s.hook != nil {
		s.hook()
	}
	if s.fault == "error" {
		return nil, errors.New("read failed")
	}
	if s.fault == "nil" {
		return nil, nil
	}
	v := s.value
	v.Payload = append([]byte(nil), v.Payload...)
	return &v, nil
}

func historyFixture(t *testing.T) (*HistoryReader, *historyStore, *historyAuthority, *historyResults, *successor) {
	t.Helper()
	ctx := context.Background()
	b := binding()
	receipt := completedReceipt(b)
	store := &historyStore{}
	s, err := New(store)
	if err != nil {
		t.Fatal(err)
	}
	p, err := captured(s, ctx, b, "handoff", &fixtureOrigin{receipt: receipt})
	if err != nil {
		t.Fatal(err)
	}
	ack, err := acked(s, ctx, handoff.ACK{Publication: *p})
	if err != nil {
		t.Fatal(err)
	}
	if err := observe(ctx, s, terminal(*p, ack)); err != nil {
		t.Fatal(err)
	}
	next, err := consumeOnce(s, ctx, *p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	store.match = repo.HistoryMatch{Anchor: next.History.anchor, Origin: *p, PreviousRevision: receipt.Write.PreviousRevision, Turn: receipt.Write.Turns[0]}
	a := &historyAuthority{scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "generation-2", OwnerID: "owner"}, active: true, revision: 1}
	selection := domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low"}
	facts := (domainselection.Facts{Model: domainselection.ControlFact{Value: "model", Literal: "Model", Source: domainselection.FactPublicControl}, ObservedAtMillis: 1}).Projection()
	metadata := conversation.Retained{ProviderConversationID: "provider-conversation", ProviderUserTurnID: "provider-user", ProviderReplyID: "provider-reply", Requested: selection, Observed: facts, Complete: true, Evidence: domainselection.Evidence{Requested: selection, Admitted: selection, Observed: facts, PinnedSource: "configured-pinned-scope", ResolutionSource: "unknown", AdmissionSource: "chat-policy", ObservationSource: "field-facts", EvidenceID: "verified"}}
	v := store.match.Turn
	results := &historyResults{want: storeport.ResultRead{Binding: v.Binding, Result: v.Snapshot.Result, Publication: v.ResultPublication}, value: storeport.RetainRequest{Binding: v.Binding, Result: v.Snapshot.Result, Conversation: metadata, Payload: []byte("Retained answer ☀")}}
	r, err := NewHistoryReader(next.History, HistoryDependencies{Authority: a, Results: results, ResultBytesLimit: 8192})
	if err != nil {
		t.Fatal(err)
	}
	return r, store, a, results, next
}

func historyKey() repo.HistoryKey {
	return repo.HistoryKey{BackendGeneration: "generation-1", OperationID: "operation"}
}

func TestHistoryReadConstructorAndSelectionRefuseWithoutIO(t *testing.T) {
	r, s, a, results, next := historyFixture(t)
	for _, origin := range []*HistoryOrigin{nil, {}} {
		if got, err := NewHistoryReader(origin, r.deps); err == nil || got != nil {
			t.Fatal("unminted origin accepted")
		}
	}
	if got, err := NewHistoryReader(next.History, HistoryDependencies{Authority: a, Results: results}); err == nil || got != nil {
		t.Fatal("missing byte limit")
	}
	for _, key := range []repo.HistoryKey{{}, {BackendGeneration: "generation-2", OperationID: "operation"}, {BackendGeneration: "bad id", OperationID: "operation"}} {
		if got, err := r.Read(context.Background(), key); err == nil || got != nil {
			t.Fatal("invalid selection accepted")
		}
	}
	if s.finds != 0 || results.reads != 0 {
		t.Fatal("invalid selection performed IO")
	}
	for _, field := range []string{"profile", "backend"} {
		a.scope = capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "generation-2", OwnerID: "owner"}
		if field == "profile" {
			a.scope.ProfileID = "other"
		} else {
			a.scope.BackendGeneration = "other"
		}
		if got, err := r.List(context.Background(), 0); err == nil || got != nil {
			t.Fatal("crossed current scope")
		}
	}
	if s.pages != 0 {
		t.Fatal("crossed current scope performed IO")
	}
}
