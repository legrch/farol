package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/pkg/profile"
)

// All tests in this file are cheap storage-protocol fixtures, NOT native FS,
// atomic rename, cross-process locking, power-loss, race or boot qualification.
type physicalFixture struct {
	claim                                 bool
	leased                                bool
	raw                                   []byte
	creates, replaces, reads, closes      int
	createFault, replaceFault, closeFault bool
	hook                                  func()
}
type fixtureStorage struct{ root *physicalFixture }

func claimFixture(t *testing.T, p *physicalFixture) (*Repository, error) {
	t.Helper()
	if p.claim {
		return nil, failure(Refused, false)
	}
	p.claim, p.leased = true, true
	return newOwner("profile", Limits{Bytes: 1024 * 1024, Records: 256}, &fixtureStorage{root: p}, fixtureRoot), nil
}
func (f *fixtureStorage) read(max int) ([]byte, error) {
	f.root.reads++
	if len(f.root.raw) == 0 || len(f.root.raw) > max {
		return nil, errors.New("fixture read failed")
	}
	return append([]byte(nil), f.root.raw...), nil
}
func (f *fixtureStorage) create(_ context.Context, raw []byte) error {
	p := f.root
	p.creates++
	if p.raw != nil {
		return failure(Refused, false)
	}
	p.raw = append([]byte(nil), raw...)
	if p.createFault {
		return failure(Unknown, true)
	}
	return nil
}
func (f *fixtureStorage) replace(_ context.Context, raw []byte, expected [32]byte, readLimit int) error {
	p := f.root
	if len(p.raw) > readLimit || sha256.Sum256(p.raw) != expected {
		return failure(Refused, false)
	}
	p.replaces++
	p.raw = append([]byte(nil), raw...)
	if p.hook != nil {
		p.hook()
	}
	if p.replaceFault {
		return failure(Unknown, true)
	}
	return nil
}
func (f *fixtureStorage) close() error {
	f.root.closes++
	if f.root.closeFault {
		return errors.New("fixture close unknown")
	}
	f.root.leased = false
	return nil
}

var fixtureRoot = journal.Root{Device: 11, Inode: 23, OwnerUID: 501}

var scope = journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}

const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func binding() turn.TurnBinding {
	return turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 3}
}
func admissionWrite(t *testing.T) repo.JournalWrite {
	t.Helper()
	b := binding()
	q, _ := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	s, err := q.Admit(identity(b), digest)
	if err != nil {
		t.Fatal(err)
	}
	return repo.JournalWrite{Scope: scope, Revision: 1, Entry: repo.JournalEntry{Binding: b, Kind: "admit", IntentDigest: digest, After: s}}
}
func fresh(t *testing.T) (*Repository, *physicalFixture) {
	t.Helper()
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := r.OpenFresh(context.Background(), scope)
	if err != nil || h.Scope != scope || h.Revision != 0 {
		t.Fatal(h, err)
	}
	return r, p
}
func TestExactKnownCASAndRepositoryCopiesHaveOneOwner(t *testing.T) {
	r, p := fresh(t)
	copy := *r
	w := admissionWrite(t)
	receipt, err := copy.Commit(context.Background(), w)
	if err != nil || receipt.Write != w || p.replaces != 1 {
		t.Fatal(receipt, err)
	}
	if _, err := r.Commit(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 1 {
		t.Fatal("duplicate replay", err)
	}
	if _, err := copy.Commit(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 1 {
		t.Fatal("copy escaped sticky owner", err)
	}
}
func TestExistingClaimBlocksAllNewIncarnationsIncludingEmptyAndUnknown(t *testing.T) {
	for _, fault := range []bool{false, true} {
		p := &physicalFixture{createFault: fault}
		r, err := claimFixture(t, p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.OpenFresh(context.Background(), scope)
		if fault && !errors.Is(err, Unknown) {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if newer, err := claimFixture(t, p); newer != nil || !errors.Is(err, Refused) {
			t.Fatal("new incarnation bypassed retained physical claim", newer, err)
		}
		if !p.claim || p.closes != 1 {
			t.Fatal("close retired persistent claim")
		}
	}
}
func TestScopeChangeCannotClaimOrCommitAnotherBackend(t *testing.T) {
	r, p := fresh(t)
	other := scope
	other.BackendGeneration = "new-backend"
	if _, err := r.OpenFresh(context.Background(), other); !errors.Is(err, Refused) || p.creates != 1 {
		t.Fatal("rebound scope", err)
	}
	r, p = fresh(t)
	w := admissionWrite(t)
	w.Scope = other
	if _, err := r.Commit(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 0 {
		t.Fatal("cross-scope append", err)
	}
}
func TestPublicationBeforeLostReplyAndCancelledReplyStayUnknown(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		r, p := fresh(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if cancelled {
			p.hook = cancel
		} else {
			p.replaceFault = true
		}
		w := admissionWrite(t)
		receipt, err := r.Commit(ctx, w)
		if receipt != nil || !errors.Is(err, Unknown) || p.replaces != 1 {
			t.Fatal("uncertain publication became known", receipt, err)
		}
		var classified *Failure
		if !errors.As(err, &classified) || !classified.OutcomeUnknown {
			t.Fatal("lost uncertainty", err)
		}
		if _, err := r.Commit(context.Background(), w); !errors.Is(err, Unknown) || p.replaces != 1 {
			t.Fatal("mutation retried", err)
		}
		retained, err := decode(p.raw, r.owner.limits)
		if err != nil || len(retained.Writes) != 1 {
			t.Fatal("publication evidence discarded", err)
		}
	}
}
func TestExternalBytesAndMetadataBoundsRefuseBeforePublication(t *testing.T) {
	r, p := fresh(t)
	p.raw = append(p.raw, ' ')
	if _, err := r.Commit(context.Background(), admissionWrite(t)); !errors.Is(err, Unavailable) || p.replaces != 0 {
		t.Fatal("external replacement accepted", err)
	}
	r, p = fresh(t)
	r.owner.limits.Records = 1
	w := admissionWrite(t)
	if _, err := r.Commit(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	q, _ := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	q.Admit(identity(binding()), digest)
	after, _ := q.Enqueue(identity(binding()))
	next := repo.JournalWrite{Scope: scope, PreviousRevision: 1, Revision: 2, Entry: repo.JournalEntry{Binding: binding(), Kind: "enqueue", Before: w.Entry.After, After: after}}
	if _, err := r.Commit(context.Background(), next); !errors.Is(err, Refused) || p.replaces != 1 {
		t.Fatal("record budget evicted evidence", err)
	}
	r, p = fresh(t)
	r.owner.limits.Bytes = len(p.raw)
	if _, err := r.Commit(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 0 {
		t.Fatal("byte budget violated", err)
	}
}
func TestCloseDoesNotMaskUnknownDescriptorCleanup(t *testing.T) {
	r, p := fresh(t)
	p.closeFault = true
	if err := r.Close(); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	if err := r.Close(); !errors.Is(err, Unavailable) || p.closes != 1 || !p.claim {
		t.Fatal("unknown close retried/masked", err)
	}
}
func TestRealOwnerPublishesHandleOnlyAfterAdapterKnownCommit(t *testing.T) {
	for _, lost := range []bool{false, true} {
		p := &physicalFixture{replaceFault: lost}
		r, err := claimFixture(t, p)
		if err != nil {
			t.Fatal(err)
		}
		s, err := app.New(context.Background(), scope, app.Dependencies{Gate: &sync.Mutex{}, Journal: r})
		if err != nil {
			t.Fatal(err)
		}
		h, err := admitOn(s, context.Background(), binding(), digest)
		if lost {
			if h != nil || !errors.Is(err, domainlifecycle.Unsettled) {
				t.Fatal("owner minted uncertain admission", h, err)
			}
			continue
		}
		if err != nil || h == nil {
			t.Fatal(h, err)
		}
		projection, err := admissioncap.New(h)
		if err != nil {
			t.Fatal(err)
		}
		if err = projection.WithCurrent(context.Background(), func(b *admissioncap.TaskBinding) error {
			if b == nil || b.TaskEpoch != 7 {
				t.Fatal("not actual current")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err = withdrawOn(s, context.Background(), h); err != nil {
			t.Fatal(err)
		}
		if err = projection.WithCurrent(context.Background(), func(b *admissioncap.TaskBinding) error {
			if b != nil {
				t.Fatal("terminal still current")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		record, err := decode(p.raw, r.owner.limits)
		if err != nil || len(record.Writes) != 3 || record.Writes[1].Entry.Kind != "cancel" || record.Writes[2].Entry.Kind != "acknowledge" {
			t.Fatal("actual lifecycle not recorded", err)
		}
	}
}
func TestCodecCanonicalClosedMetadataAndNoBodyFields(t *testing.T) {
	limits := Limits{Bytes: 1024 * 1024, Records: 256}
	value := record{Version: 2, Root: fixtureRoot, Scope: scope, Incarnations: []string{scope.BackendGeneration}, Writes: []repo.JournalWrite{admissionWrite(t)}}
	raw, err := encode(value, limits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(raw, limits); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{append(append([]byte(nil), raw...), []byte(" {}")...), append(append([]byte(nil), raw...), byte(' ')), []byte(strings.Replace(string(raw), "\"version\":2", "\"version\":2,\"version\":2", 1)), []byte(strings.Replace(string(raw), "\"version\":2", "\"version\":2,\"answer\":\"private answer\"", 1))} {
		if _, err := decode(bad, limits); err == nil {
			t.Fatal("ambiguous/unknown content accepted")
		}
	}
	var serialized map[string]any
	if json.Unmarshal(raw, &serialized) != nil || strings.Contains(string(raw), "private answer") || strings.Contains(string(raw), "Prompt") || strings.Contains(string(raw), "Payload") {
		t.Fatal("body field in metadata")
	}
	value.Writes[0].Entry.Binding.TaskEpoch++
	value.Writes[0].Entry.After.Identity.TaskID = "crossed"
	if _, err := encode(value, limits); err == nil {
		t.Fatal("identity mismatch accepted")
	}
}
func TestCheapConstructorValidationPerformsNoNativeIO(t *testing.T) {
	if r, err := New(nil, Root{}, Limits{}); r != nil || !errors.Is(err, Cancelled) {
		t.Fatal(r, err)
	}
	if r, err := New(context.Background(), Root{}, Limits{}); r != nil || !errors.Is(err, Invalid) {
		t.Fatal(r, err)
	}
}

// Browser/retention fixtures provide exact values only; no DOM/native IO occurs.
type exactBrowser struct{}

func (exactBrowser) Cancel(client.CancelRequest) (*client.CancelResponse, error) {
	panic("unused fixture")
}
func (exactBrowser) Dispose(client.DisposeRequest) (*client.DisposeResponse, error) {
	panic("unused fixture")
}

type exactResults struct {
	held map[string]store.RetainRequest
}

func (e *exactResults) Retain(_ context.Context, r store.RetainRequest) (*store.RetainReceipt, error) {
	if e.held == nil {
		e.held = map[string]store.RetainRequest{}
	}
	e.held[r.Binding.OperationID] = r
	return &store.RetainReceipt{Binding: r.Binding, Result: r.Result, Bytes: len(r.Payload), Conversation: r.Conversation, Publication: exactPublication()}, nil
}
func (e *exactResults) Read(_ context.Context, r store.ResultRead) (*store.RetainRequest, error) {
	held := e.held[r.Binding.OperationID]
	return &held, nil
}
func (*exactResults) Fence(context.Context) error { panic("unused fixture") }

func exactPublication() journal.ResultPublication {
	storage := fixtureRoot
	storage.Inode++
	return journal.ResultPublication{Version: 1, Root: fixtureRoot, StorageRoot: storage, Digest: [32]byte{1}, EncodedBytes: 1024}
}

// Earlier journals can contain Computer requests and resumptions that the
// live browser no longer issues. Build them with domain transitions, without
// exposing a second way to drive a live turn.
func storedCall(t *testing.T, unresolved bool) (*Repository, *physicalFixture) {
	t.Helper()
	r, p := fresh(t)
	q, err := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	if err != nil {
		t.Fatal(err)
	}
	id := identity(binding())
	must := func(v turn.Snapshot, err error) turn.Snapshot {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	var before turn.Snapshot
	var n uint64
	write := func(entry repo.JournalEntry, after turn.Snapshot) {
		t.Helper()
		entry.Binding, entry.Before, entry.After, entry.Closed = binding(), before, after, after.HasResult
		w := repo.JournalWrite{Scope: scope, PreviousRevision: n, Revision: n + 1, Entry: entry}
		if receipt, err := r.Commit(context.Background(), w); err != nil || receipt == nil || receipt.Write != w {
			t.Fatal(entry.Kind, err)
		}
		before, n = after, n+1
	}
	write(repo.JournalEntry{Kind: "admit", IntentDigest: digest}, must(q.Admit(id, digest)))
	write(repo.JournalEntry{Kind: "enqueue"}, must(q.Enqueue(id)))
	reservation, err := q.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	write(repo.JournalEntry{Kind: "reserve", Effect: "prepare"}, must(q.Snapshot(id)))
	write(repo.JournalEntry{Kind: "prepared"}, must(q.Bind(reservation, turn.Document{ViewID: "view", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: "conversation"})))
	b := before.Binding
	write(repo.JournalEntry{Kind: "dispatch", Effect: "send"}, must(q.Dispatch(b)))
	write(repo.JournalEntry{Kind: "send-settled"}, before)
	write(repo.JournalEntry{Kind: "accept"}, must(q.Accept(b)))
	write(repo.JournalEntry{Kind: "request-computer", CallID: "call"}, must(q.RequestComputer(b, "call")))
	result := turn.Result{ID: "failure", Outcome: turn.Failed, Code: "FAILED"}
	if !unresolved {
		write(repo.JournalEntry{Kind: "resolve-computer", CallID: "call"}, must(q.ResolveComputer(b, "call")))
		write(repo.JournalEntry{Kind: "await-owner"}, must(q.AwaitOwner(b)))
		write(repo.JournalEntry{Kind: "resume"}, must(q.Resume(b)))
		write(repo.JournalEntry{Kind: "delta"}, must(q.Delta(b, 1)))
		result = turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}
	}
	write(repo.JournalEntry{Kind: "finish", ResultPublication: exactPublication()}, must(q.Finish(b, result)))
	write(repo.JournalEntry{Kind: "acknowledge"}, must(q.Acknowledge(id, result.ID)))
	e := turn.QuiescenceEvidence{Binding: b, ResultID: result.ID, Sequence: 2, Confirmed: true}
	write(repo.JournalEntry{Kind: "settle", Quiescence: e}, must(q.Settle(e)))
	if err := q.Release(reservation); err != nil {
		t.Fatal(err)
	}
	write(repo.JournalEntry{Kind: "release"}, must(q.Snapshot(id)))
	return r, p
}

func TestHistoricalCallReplaysThroughSlotReleaseWithoutReopening(t *testing.T) {
	r, p := storedCall(t, false)
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil || len(stored.Writes) != 16 {
		t.Fatal("journal parity", len(stored.Writes), err)
	}
	// Validation reads can NEVER make an old journal fresh, even when all known
	// results have been acknowledged and slots released. Reopen requires qualified retirement.
	if _, err = r.OpenFresh(context.Background(), journal.Scope{ProfileID: "profile", BackendGeneration: "next"}); !errors.Is(err, Refused) {
		t.Fatal("implicit recovery invented", err)
	}
}

func TestMalformedTransitionsNeverPublishMetadata(t *testing.T) {
	for _, mutate := range []func(*repo.JournalWrite){
		func(w *repo.JournalWrite) { w.Revision = 2 },
		func(w *repo.JournalWrite) { w.PreviousRevision = 1 },
		func(w *repo.JournalWrite) { w.Entry.Kind = "unknown-kind" },
		func(w *repo.JournalWrite) { w.Entry.Effect = "eval" },
		func(w *repo.JournalWrite) { w.Entry.Closed = true },
		func(w *repo.JournalWrite) { w.Entry.CallID = "irrelevant" },
		func(w *repo.JournalWrite) { w.Entry.Binding.ParticipantID = "bad id" },
		func(w *repo.JournalWrite) { w.Entry.After.Phase = turn.Running },
	} {
		r, p := fresh(t)
		w := admissionWrite(t)
		mutate(&w)
		if _, err := r.Commit(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 0 {
			t.Fatal("invalid transition published", err)
		}
	}
}

func TestStickyFailureKeepsKnownRefusalSeparateFromUnknown(t *testing.T) {
	r, p := fresh(t)
	bad := admissionWrite(t)
	bad.Revision = 2
	firstErr := func() error { _, err := r.Commit(context.Background(), bad); return err }()
	_, again := r.Commit(context.Background(), admissionWrite(t))
	var f *Failure
	if firstErr != again || !errors.As(again, &f) || f.OutcomeUnknown || f.Code != Refused || p.replaces != 0 {
		t.Fatal("known refusal changed classification", firstErr, again)
	}
}

func admitOn(s *app.Capability, ctx context.Context, b turn.TurnBinding, digest string) (capability.ReadTurn, error) {
	return s.Admit(ctx, b, digest)
}

// pages keeps the route that each owner's browser was last asked to prepare.
type pages struct {
	client.Browser
	last browser.Binding
}

func (p *pages) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	reply, err := p.Browser.Prepare(r)
	if reply != nil {
		p.last = reply.Binding
	}
	return reply, err
}

var pagesOf = map[*app.Capability]*pages{}

func prepareOn(s *app.Capability, ctx context.Context, deadline uint64) (*browser.Binding, error) {
	if _, err := s.PrepareNext(ctx, deadline); err != nil {
		return nil, err
	}
	page := pagesOf[s].last
	return &page, nil
}

func createOn(s *app.Capability, ctx context.Context, input domainconversation.Input) (capability.LiveConversation, error) {
	return s.Create(ctx, input)
}

func followOn(s *app.Capability, ctx context.Context, previous capability.LiveConversation, input domainconversation.Input) (capability.LiveConversation, error) {
	return s.Follow(ctx, previous, input)
}

// promoteOn stages and confirms as a consumer with no check of its own left.
func promoteOn(s *app.Capability, ctx context.Context, h capability.ReadTurn, input domainconversation.Input) (capability.LiveConversation, error) {
	staged, err := h.Stage(ctx, input, func(ctx context.Context, current capability.SendCurrent) error {
		return current.WithCurrent(ctx, func(turn.TurnBinding) error { return nil })
	})
	if err != nil {
		return nil, err
	}
	if err := staged.Confirm(ctx, func() bool { return true }); err != nil {
		return nil, err
	}
	return staged, nil
}

func withdrawOn(_ *app.Capability, ctx context.Context, h capability.ReadTurn) error {
	return h.Withdraw(ctx)
}

func freezeOn(s *app.Capability, ctx context.Context) error {
	return s.FreezeAdmissions(ctx)
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capability.LiveConversation, resultID string) error {
	binding, _ := c.Admission()
	return c.AcknowledgeResult(ctx, binding, resultID)
}

func TestRootOfNamesEveryFieldAndDefaultsAreTheAcceptedBudgets(t *testing.T) {
	root := RootOf(profile.Root{Path: "/chat", ProfileID: "profile", Device: 11, Inode: 23, OwnerUID: 501, Mode: 0o700})
	if root != (Root{Path: "/chat", ProfileID: "profile", Device: 11, Inode: 23, OwnerUID: 501}) {
		t.Fatalf("journal root = %+v", root)
	}
	if limits := Defaults(); limits != (Limits{Bytes: 1048576, Records: 4096}) {
		t.Fatalf("journal limits = %+v", limits)
	}
}
