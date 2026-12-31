package container

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"testing"

	handoffowner "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/memoryresults"
)

// These memory ports supply labelled CPU persistence for a real empty Chat
// lifecycle and handoff capability. They establish no native journal/host proof.
type nativeReadRetirementJournal struct {
	chatComputerJournal
	root        journal.Root
	retireCalls int
}

func (j *nativeReadRetirementJournal) OpenFresh(_ context.Context, scope journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: scope, Root: j.root}, nil
}

func (j *nativeReadRetirementJournal) Retire(_ context.Context, write journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	j.retireCalls++
	return &journal.RetirementReceipt{Write: journal.CopyRetirement(write), PublicationDigest: [32]byte{1}}, nil
}

type nativeReadHandoffStore struct {
	guard     sync.Mutex
	head      handoff.Head
	publishes int
}

// No case here reads history through the memory store.
func (*nativeReadHandoffStore) HistoryPage(context.Context, repo.HistoryAnchor, string, uint32) (*repo.HistoryPage, error) {
	return nil, handoff.Refused
}

func (*nativeReadHandoffStore) HistoryFind(context.Context, repo.HistoryAnchor, string, handoff.HistoryKey) (*repo.HistoryMatch, error) {
	return nil, handoff.Refused
}

func (s *nativeReadHandoffStore) Guard() owner.Gate { return &s.guard }

func (s *nativeReadHandoffStore) Fence(context.Context) error { return nil }

func (s *nativeReadHandoffStore) Digest(record handoff.Record) ([32]byte, error) {
	if err := record.Validate(); err != nil {
		return [32]byte{}, err
	}
	raw, err := json.Marshal(record)
	return sha256.Sum256(raw), err
}

func (s *nativeReadHandoffStore) Load(context.Context) (*handoff.Head, error) {
	if s.head.Record == nil {
		return &handoff.Head{}, nil
	}
	record := handoff.CopyRecord(*s.head.Record)
	return &handoff.Head{Record: &record, Digest: s.head.Digest, EmptyRetirementChain: s.head.EmptyRetirementChain}, nil
}

func (s *nativeReadHandoffStore) Publish(ctx context.Context, expected [32]byte, record handoff.Record) (*handoff.Head, error) {
	if ctx.Err() != nil || expected != s.head.Digest {
		return nil, handoff.Refused
	}
	if err := record.ValidateTransition(s.head.Record, expected); err != nil {
		return nil, err
	}
	digest, err := s.Digest(record)
	if err != nil {
		return nil, err
	}
	copy := handoff.CopyRecord(record)
	emptyChain := (s.head.Record == nil || s.head.EmptyRetirementChain) && len(record.Receipt.Write.Turns) == 0
	s.head = handoff.Head{Record: &copy, Digest: digest, EmptyRetirementChain: emptyChain}
	s.publishes++
	return s.Load(ctx)
}

// Prepare is never reached: these fixtures record no terminal.
func (s *nativeReadHandoffStore) Prepare(context.Context, [32]byte, handoff.Record) (repo.HandoffPreparation, error) {
	return nil, handoff.Refused
}

func nativeReadEmptyRetirement(t *testing.T, f *handoffRun) (*nativeReadRetirementJournal, *nativeReadHandoffStore) {
	t.Helper()
	ctx := context.Background()
	peer := f.source.publication.ingress.peer
	scope := journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}
	root := journal.Root{Device: 1, Inode: 3, OwnerUID: 501}
	journal := &nativeReadRetirementJournal{root: root}
	physical, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := memoryresults.New(ctx, root, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().lifecycle, err = chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: &sync.Mutex{}, Journal: journal, Browser: physical, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, Codec: chatcodec.Codec{}})
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().browser, err = BrowserExchange(ctx, peer)
	if err != nil {
		t.Fatal(err)
	}
	store := &nativeReadHandoffStore{}
	service, err := handoffowner.New(store)
	if err != nil {
		t.Fatal(err)
	}
	f.run.computer().ingress = f.source.publication.ingress
	f.run.chat().retirement = (&chatArea{freeze: f.run.ending().Retire, release: f.run.ending().Handoff, handoffs: service, binding: nativeReadBinding(f)}).retirement()
	return journal, store
}

// nativeReadBinding is the binding of the CPU handoff of f's backend.
func nativeReadBinding(f *handoffRun) handoff.Binding {
	peer := f.source.publication.ingress.peer
	return handoff.Binding{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration, BuildID: "cpu-build", HostLifetimeID: "cpu-host", ChildLaunchID: "cpu-child", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
}

// nativeReadPublished is a backend that has published its retirement over a
// handoff of its own, with what it published.
func nativeReadPublished(t *testing.T) (*handoffRun, *nativeReadHandoffStore, wire.CoreRetirementPrepared) {
	t.Helper()
	f := composeHandoff(t, nil)
	_, store := nativeReadEmptyRetirement(t, f)
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-exact"})
	var publication wire.CoreRetirementPrepared
	if prepared.Status != "ok" || json.Unmarshal(prepared.Data, &publication) != nil {
		t.Fatal("CPU retirement not published", prepared)
	}
	return f, store, publication
}
