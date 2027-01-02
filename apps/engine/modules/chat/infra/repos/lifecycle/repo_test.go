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
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/pkg/profile"
)

// All tests in this file are cheap storage-protocol fixtures, NOT native FS,
// atomic rename, cross-process locking, power-loss, race or boot qualification.
type physicalFixture struct {
	claim        bool
	leased       bool
	raw          []byte
	creates      int
	replaces     int
	reads        int
	closes       int
	createFault  bool
	replaceFault bool
	closeFault   bool
	hook         func()
}
type fixtureStorage struct {
	root *physicalFixture
}

func claimFixture(t *testing.T, p *physicalFixture) (*Repo, error) {
	t.Helper()
	if p.claim {
		return nil, failure(Refused, false)
	}
	p.claim, p.leased = true, true
	return newOwner("profile", Limits{
		Bytes:   1024 * 1024,
		Records: 256,
	}, &fixtureStorage{root: p}, fixtureRoot), nil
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

var fixtureRoot = journal.Root{
	Device:   11,
	Inode:    23,
	OwnerUID: 501,
}

var scope = journal.Scope{
	ProfileID:         "profile",
	BackendGeneration: "backend",
}

const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func binding() turn.TurnBinding {
	return turn.TurnBinding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         7,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    3,
	}
}
func admissionWrite(t *testing.T) repoport.JournalWrite {
	t.Helper()
	b := binding()
	q, _ := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	s, err := q.Admit(identity(b), digest)
	if err != nil {
		t.Fatal(err)
	}
	return repoport.JournalWrite{
		Scope:    scope,
		Revision: 1,
		Entry: repoport.JournalEntry{
			Binding:      b,
			Kind:         "admit",
			IntentDigest: digest,
			After:        s,
		},
	}
}
func initial(t *testing.T) (*Repo, *physicalFixture) {
	t.Helper()
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := r.OpenJournal(context.Background(), scope)
	if err != nil || h.Scope != scope || h.Revision != 0 {
		t.Fatal(h, err)
	}
	return r, p
}

func TestExistingClaimBlocksAllNewIncarnationsIncludingEmptyAndUnknown(t *testing.T) {
	for _, fault := range []bool{false, true} {
		p := &physicalFixture{createFault: fault}
		r, err := claimFixture(t, p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.OpenJournal(context.Background(), scope)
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
	r, p := initial(t)
	other := scope
	other.BackendGeneration = "new-backend"
	if _, err := r.OpenJournal(context.Background(), other); !errors.Is(err, Refused) || p.creates != 1 {
		t.Fatal("rebound scope", err)
	}
	r, p = initial(t)
	w := admissionWrite(t)
	w.Scope = other
	if _, err := r.CommitJournal(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 0 {
		t.Fatal("cross-scope append", err)
	}
}

func TestCloseDoesNotMaskUnknownDescriptorCleanup(t *testing.T) {
	r, p := initial(t)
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
		s, err := lifecyclecap.New(context.Background(), scope, lifecyclecap.Deps{
			Gate:             &sync.Mutex{},
			Journal:          r,
			ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := admitOn(s, context.Background(), binding(), digest)
		if lost {
			if h != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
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
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 256,
	}
	value := record{
		Version:      2,
		Root:         fixtureRoot,
		Scope:        scope,
		Incarnations: []string{scope.BackendGeneration},
		Writes:       []repoport.JournalWrite{admissionWrite(t)},
	}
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

// exactResults holds exact values only; no native IO occurs.
type exactResults struct {
	held map[string]repoport.RetainResultParams
}

func (e *exactResults) RetainResult(_ context.Context, r repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	if e.held == nil {
		e.held = map[string]repoport.RetainResultParams{}
	}
	e.held[r.Binding.OperationID] = r
	return &repoport.RetainReceipt{
		Binding:      r.Binding,
		Result:       r.Result,
		Bytes:        len(r.Payload),
		Conversation: r.Conversation,
		Publication:  exactPublication(),
	}, nil
}
func (e *exactResults) ReadResult(_ context.Context, r repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	held := e.held[r.Binding.OperationID]
	return &held, nil
}
func (*exactResults) FenceResults(context.Context) error { panic("unused fixture") }

func exactPublication() journal.ResultPublication {
	storage := fixtureRoot
	storage.Inode++
	return journal.ResultPublication{
		Version:      1,
		Root:         fixtureRoot,
		StorageRoot:  storage,
		Digest:       [32]byte{1},
		EncodedBytes: 1024,
	}
}

// Earlier journals can contain Computer requests and resumptions that the
// live browser no longer issues. Build them with domain transitions, without
// exposing a second way to drive a live turn.
func storedCall(t *testing.T, unresolved bool) (*Repo, *physicalFixture) {
	t.Helper()
	r, p := initial(t)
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
	write := func(entry repoport.JournalEntry, after turn.Snapshot) {
		t.Helper()
		entry.Binding, entry.Before, entry.After, entry.Closed = binding(), before, after, after.HasResult
		w := repoport.JournalWrite{
			Scope:            scope,
			PreviousRevision: n,
			Revision:         n + 1,
			Entry:            entry,
		}
		if receipt, err := r.CommitJournal(context.Background(), w); err != nil || receipt == nil || receipt.Write != w {
			t.Fatal(entry.Kind, err)
		}
		before, n = after, n+1
	}
	write(repoport.JournalEntry{
		Kind:         "admit",
		IntentDigest: digest,
	}, must(q.Admit(id, digest)))
	write(repoport.JournalEntry{Kind: "enqueue"}, must(q.Enqueue(id)))
	reservation, err := q.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	write(repoport.JournalEntry{
		Kind:   "reserve",
		Effect: "prepare",
	}, must(q.Snapshot(id)))
	write(repoport.JournalEntry{Kind: "prepared"}, must(q.Bind(reservation, turn.Document{
		ViewID:             "view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
		ConversationID:     "conversation",
	})))
	b := before.Binding
	write(repoport.JournalEntry{
		Kind:   "dispatch",
		Effect: "send",
	}, must(q.Dispatch(b)))
	write(repoport.JournalEntry{Kind: "send-settled"}, before)
	write(repoport.JournalEntry{Kind: "accept"}, must(q.Accept(b)))
	write(repoport.JournalEntry{
		Kind:   "request-computer",
		CallID: "call",
	}, must(q.RequestComputer(b, "call")))
	result := turn.Result{
		ID:      "failure",
		Outcome: turn.Failed,
		Code:    "FAILED",
	}
	if !unresolved {
		write(repoport.JournalEntry{
			Kind:   "resolve-computer",
			CallID: "call",
		}, must(q.ResolveComputer(b, "call")))
		write(repoport.JournalEntry{Kind: "await-owner"}, must(q.AwaitOwner(b)))
		write(repoport.JournalEntry{Kind: "resume"}, must(q.Resume(b)))
		write(repoport.JournalEntry{Kind: "delta"}, must(q.Delta(b, 1)))
		result = turn.Result{
			ID:      "result",
			Outcome: turn.Completed,
			Code:    "COMPLETED",
		}
	}
	write(repoport.JournalEntry{
		Kind:              "finish",
		ResultPublication: exactPublication(),
	}, must(q.Finish(b, result)))
	write(repoport.JournalEntry{Kind: "acknowledge"}, must(q.Acknowledge(id, result.ID)))
	e := turn.QuiescenceEvidence{
		Binding:   b,
		ResultID:  result.ID,
		Sequence:  2,
		Confirmed: true,
	}
	write(repoport.JournalEntry{
		Kind:       "settle",
		Quiescence: e,
	}, must(q.Settle(e)))
	if err := q.Release(reservation); err != nil {
		t.Fatal(err)
	}
	write(repoport.JournalEntry{Kind: "release"}, must(q.Snapshot(id)))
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
	if _, err = r.OpenJournal(context.Background(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "next",
	}); !errors.Is(err, Refused) {
		t.Fatal("implicit recovery invented", err)
	}
}

func TestMalformedTransitionsNeverPublishMetadata(t *testing.T) {
	for _, mutate := range []func(*repoport.JournalWrite){
		func(w *repoport.JournalWrite) { w.Revision = 2 },
		func(w *repoport.JournalWrite) { w.PreviousRevision = 1 },
		func(w *repoport.JournalWrite) { w.Entry.Kind = "unknown-kind" },
		func(w *repoport.JournalWrite) { w.Entry.Effect = "eval" },
		func(w *repoport.JournalWrite) { w.Entry.Closed = true },
		func(w *repoport.JournalWrite) { w.Entry.CallID = "irrelevant" },
		func(w *repoport.JournalWrite) { w.Entry.Binding.ParticipantID = "bad id" },
		func(w *repoport.JournalWrite) { w.Entry.After.Phase = turn.Running },
	} {
		r, p := initial(t)
		w := admissionWrite(t)
		mutate(&w)
		if _, err := r.CommitJournal(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 0 {
			t.Fatal("invalid transition published", err)
		}
	}
}

func admitOn(s *lifecyclecap.Capability, ctx context.Context, b turn.TurnBinding, digest string) (capabilityport.ReadTurn, error) {
	return s.Admit(ctx, capabilityport.AdmitParams{
		Binding: b,
		Digest:  digest,
	})
}

// pages keeps the route that each owner's browser was last asked to prepare.
type pages struct {
	clientport.Browser
	last turn.Binding
}

func (p *pages) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	reply, err := p.Browser.Prepare(r)
	if reply != nil {
		p.last = reply.Binding
	}
	return reply, err
}

var pagesOf = map[*lifecyclecap.Capability]*pages{}

func prepareOn(s *lifecyclecap.Capability, ctx context.Context, deadline uint64) (*turn.Binding, error) {
	if _, err := s.PrepareNext(ctx, deadline); err != nil {
		return nil, err
	}
	page := pagesOf[s].last
	return &page, nil
}

func createOn(s *lifecyclecap.Capability, ctx context.Context, input conversation.Input) (capabilityport.LiveConversation, error) {
	return s.Create(ctx, input)
}

func followOn(s *lifecyclecap.Capability, ctx context.Context, previous capabilityport.LiveConversation, input conversation.Input) (capabilityport.LiveConversation, error) {
	return s.Follow(ctx, capabilityport.FollowParams{
		Previous: previous,
		Input:    input,
	})
}

// promoteOn stages and confirms as a consumer with no check of its own left.
func promoteOn(s *lifecyclecap.Capability, ctx context.Context, h capabilityport.ReadTurn, input conversation.Input) (capabilityport.LiveConversation, error) {
	staged, err := h.Stage(ctx, capabilityport.StageParams{
		Input: input,
		Authorization: func(ctx context.Context, current capabilityport.SendCurrent) error {
			return current.WithCurrent(ctx, func(turn.TurnBinding) error { return nil })
		},
	})
	if err != nil {
		return nil, err
	}
	if err := staged.Confirm(ctx, func() bool { return true }); err != nil {
		return nil, err
	}
	return staged, nil
}

func withdrawOn(_ *lifecyclecap.Capability, ctx context.Context, h capabilityport.ReadTurn) error {
	return h.Withdraw(ctx)
}

func freezeOn(s *lifecyclecap.Capability, ctx context.Context) error {
	return s.FreezeAdmissions(ctx)
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capabilityport.LiveConversation, resultID string) error {
	return c.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  *c.Admission(),
		ResultID: resultID,
	})
}

func TestRootOfNamesEveryFieldAndDefaultsAreTheAcceptedBudgets(t *testing.T) {
	root := RootOf(profile.Root{
		Path:      "/chat",
		ProfileID: "profile",
		Device:    11,
		Inode:     23,
		OwnerUID:  501,
		Mode:      0o700,
	})
	if root != (Root{
		Path:      "/chat",
		ProfileID: "profile",
		Device:    11,
		Inode:     23,
		OwnerUID:  501,
	}) {
		t.Fatalf("journal root = %+v", root)
	}
	if limits := Defaults(); limits != (Limits{
		Bytes:   1048576,
		Records: 4096,
	}) {
		t.Fatalf("journal limits = %+v", limits)
	}
}
