package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/transport/desktop"
)

// Real ingress owner with controlled persistence and Chat/Task fixtures. No
// native root, socket, child, browser or provider operation is launched.
func TestRetirementPublicationCannotReopenThroughFreshWithdrawal(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	if err := p.ingress.freezeForRetirement(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, revision := p.store.updates, p.store.revision
	d, err := p.ingress.Deactivate(context.Background(), "pump-stop-withdrawal")
	if err != nil {
		t.Fatal("negative pump withdrawal refused", err)
	}
	result, err := p.ingress.Publish(context.Background(), "late-settings-publication", wire.ComputerAuthorityPublishRequest{
		Fence: d.Fence, ExpectedStoreRevision: d.StoreRevision, SettingsRevision: "2", Approval: p.approval, TaskCurrentSettings: p.sourceFacts(t, &p.metadata, nil),
	})
	if result != nil || err == nil || p.store.updates != before || p.store.revision != revision || p.ingress.rootState().Active() {
		t.Fatal("retired owner accepted publication or changed persisted approval", result, err)
	}
	if _, err := p.read(); err == nil {
		t.Fatal("retired Task source disclosed")
	}
}

type retirementPublicationStore struct {
	*taskPublicationStore
	entered chan struct{}
	release chan struct{}
}

func (s *retirementPublicationStore) UpdateApproval(ctx context.Context, revision uint64, approval authority.Approval) error {
	close(s.entered)
	<-s.release
	return s.taskPublicationStore.UpdateApproval(ctx, revision, approval)
}

func TestRetirementPublicationJoinsOriginalInflightBeforeFreezing(t *testing.T) {
	p := newTaskPublicationFixture(t)
	d, err := p.ingress.Deactivate(context.Background(), "original-withdrawal")
	if err != nil {
		t.Fatal(err)
	}
	store := &retirementPublicationStore{taskPublicationStore: p.store, entered: make(chan struct{}), release: make(chan struct{})}
	p.ingress.store = store
	published := make(chan error, 1)
	go func() {
		_, err := p.ingress.Publish(context.Background(), "original-publication", wire.ComputerAuthorityPublishRequest{
			Fence: d.Fence, ExpectedStoreRevision: d.StoreRevision, SettingsRevision: "1", Approval: p.approval,
		})
		published <- err
	}()
	<-store.entered
	retired := make(chan error, 1)
	go func() { retired <- p.ingress.freezeForRetirement(context.Background()) }()
	select {
	case err := <-retired:
		close(store.release)
		<-published
		t.Fatal("retirement returned before original publication IO settled", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(store.release)
	if err := <-published; err != nil {
		t.Fatal(err)
	}
	if err := <-retired; err != nil {
		t.Fatal(err)
	}
	if p.store.updates != 1 || p.ingress.rootState().Active() {
		t.Fatal("original effect or negative closure lost")
	}
	latest, err := p.ingress.Deactivate(context.Background(), "late-negative")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ingress.Publish(context.Background(), "late-publication", wire.ComputerAuthorityPublishRequest{
		Fence: latest.Fence, ExpectedStoreRevision: latest.StoreRevision, SettingsRevision: "2", Approval: p.approval,
	}); err == nil || p.store.updates != 1 {
		t.Fatal("publication reopened after drain", err)
	}
}

func TestRetirementPublicationNeverCleansUnknownOrCancelledOwner(t *testing.T) {
	for _, fault := range []string{"unknown", "cancelled"} {
		t.Run(fault, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			p.publish(t, &p.metadata)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if fault == "unknown" {
				p.ingress.poison()
			} else {
				cancel()
			}
			if p.ingress.freezeForRetirement(ctx) == nil {
				t.Fatal("uncertain retirement accepted")
			}
			if !p.ingress.rootState().Retiring() || p.ingress.rootState().Active() {
				t.Fatal("failure reopened owner")
			}
		})
	}
}

func TestRetirementPublicationPrepareClosesBeforeLaterSnapshotFailure(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	// The one storage read fails, so the original freeze keeps that answer.
	store := deliveryLoadFault{&deliveryStoreFixture{}, errors.New("controlled unsettled Settings snapshot")}
	owner, err := delivery.NewDelivery(delivery.DeliveryDependencies{Gate: new(sync.Mutex), ServiceGate: new(sync.Mutex), Store: store,
		Outcomes: settingsdesktop.Outcomes{}, Clock: p.ingress.publicationClock(), NewID: desktop.NewID})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &nativeRuntime{owners: owners{ingress: p.ingress, settingsDelivery: owner}}
	runtime.retirement = (&chatArea{freeze: runtime.freezeForRetirement, release: runtime.closeCodexRead}).retirement()
	body, err := json.Marshal(wire.CoreRetirementPrepare{HandoffId: "original-handoff"})
	if err != nil {
		t.Fatal(err)
	}
	prepare := runtime.retirementMethods()["core.retirement.prepare"].Handle
	outcome, err := prepare(context.Background(), desktop.Request{OperationID: "original-prepare", Body: body})
	if err != nil || outcome == nil || outcome.Status == "ok" || !p.ingress.rootState().Retiring() || p.ingress.rootState().Active() {
		t.Fatal("failed prepare did not permanently close publication", outcome, err)
	}
	if _, err := owner.Observe(context.Background(), delivery.ObserveCommand{}); !errors.Is(err, delivery.ErrEffectUnsettled) {
		t.Fatal("original snapshot failure was not retained")
	}
	d, err := p.ingress.Deactivate(context.Background(), "pump-stop-after-failed-prepare")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.ingress.Publish(context.Background(), "publication-after-failed-prepare", wire.ComputerAuthorityPublishRequest{
		Fence: d.Fence, ExpectedStoreRevision: d.StoreRevision, SettingsRevision: "2", Approval: p.approval,
	}); err == nil {
		t.Fatal("failed prepare reopened publication")
	}
	outcome, err = prepare(context.Background(), desktop.Request{OperationID: "later-prepare", Body: body})
	if err != nil || outcome == nil || outcome.Status != "refused" {
		t.Fatal("failed original prepare became retryable", outcome, err)
	}
	if ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "original-handoff", ReceiptDigest: strings.Repeat("a", 64)}); ack.Status != "refused" || ack.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("failed prepare left something to acknowledge", ack)
	}
}

// P10b pin. After retirement every root entry that publishes, admits, renews,
// binds a conversation or withdraws for continuity refuses before its claim
// and any Store effect. Deactivate still withdraws, a repeated freeze
// withdraws again and succeeds, and connector publication IO still holds the
// effects gate without consulting retirement.
func TestRetirementPublicationRefusesEveryEffectBeforeItsClaim(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	receipt := p.publish(t, nil)
	if err := p.ingress.freezeForRetirement(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := p.ingress.Deactivate(ctx, "withdraw-retired")
	if err != nil {
		t.Fatal("negative withdrawal after retirement", err)
	}
	claims, updates, admits := operationClaims(p.ingress), p.store.updates, p.store.admits
	if _, err := p.ingress.Publish(ctx, "publish-retired", wire.ComputerAuthorityPublishRequest{Fence: d.Fence, ExpectedStoreRevision: d.StoreRevision, SettingsRevision: "9", Approval: p.approval}); err == nil {
		t.Fatal("retired Publish")
	}
	if _, err := p.ingress.Admit(ctx, "admit-retired", wire.ChatComputerAdmissionRequest{Publication: *receipt, SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{p.metadata.WorkspaceId}}); err == nil {
		t.Fatal("retired Admit")
	}
	if err := p.ingress.refreshCurrentApproval(ctx); err == nil {
		t.Fatal("retired renewal")
	}
	binding := conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"}
	if _, err := p.ingress.bindConversation(ctx, "bind-retired", binding, nil, nil); err == nil {
		t.Fatal("retired conversation binding")
	}
	if operationClaims(p.ingress) != claims || p.store.updates != updates || p.store.admits != admits || p.ingress.rootState().Active() {
		t.Fatal("a retired entry claimed or reached the Store")
	}
	revision := p.ingress.rootState().Revision()
	if err := p.ingress.freezeForRetirement(ctx); err != nil || p.ingress.rootState().Revision() != revision+1 || !p.ingress.rootState().Retiring() {
		t.Fatal("repeated freeze", err, p.ingress.rootState().Revision())
	}
	held := false
	if err := (&computerConnector{root: p.ingress}).HoldPublication(func() error { held = true; return nil }); err != nil || !held {
		t.Fatal("connector publication IO after retirement", err)
	}
	original := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	planned := journal.Receipt{EffectID: "withdraw-effect", Digest: strings.Repeat("a", 64)}
	access := &continuityReadFixture{original: original, planned: planned}
	root := withClaims(&ComputerIngress{store: access})
	if err := root.freezeForRetirement(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := root.withdrawForContinuity(ctx, original, planned); err == nil || access.checks != 0 || operationClaims(root) != 0 {
		t.Fatal("retired continuity withdrawal read the Store or claimed", err)
	}
}

// Both routes await a reciprocal desktop capability, so both stay concurrent. A
// malformed request or one without an operation identity claims nothing.
func TestRetirementRoutesAreConcurrentAndRefuseMalformedRequestsUnclaimed(t *testing.T) {
	freezes := 0
	runtime := &nativeRuntime{owners: owners{retirement: chathandoff.NewRetirement(chathandoff.RetirementDependencies{Gate: new(sync.Mutex), Freeze: func(context.Context) (repo.CleanRetirement, error) {
		freezes++
		return nil, errors.New("controlled unfrozen owner")
	}})}}
	methods := runtime.retirementMethods()
	if len(methods) != 2 {
		t.Fatal("retirement routes", len(methods))
	}
	for name, body := range map[string]string{
		"core.retirement.prepare": `{"handoffId":"handoff-1"}`,
		"core.retirement.ack":     `{"handoffId":"handoff-1","receiptDigest":"` + strings.Repeat("a", 64) + `"}`,
	} {
		method := methods[name]
		if !method.Concurrent {
			t.Fatal(name, "is serialized")
		}
		for _, request := range []desktop.Request{
			{Body: []byte(body)},
			{OperationID: "operation", Body: []byte(`{}`)},
			{OperationID: "operation", Body: []byte(body[:len(body)-1] + `,"handoffId":"handoff-2"}`)},
			{OperationID: "operation", Body: []byte(body[:len(body)-1] + `,"extra":true}`)},
		} {
			out, err := method.Handle(context.Background(), request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, string(request.Body), out, err)
			}
		}
	}
	if freezes != 0 {
		t.Fatal("a malformed request reached the freeze")
	}
	// The one attempt is still unclaimed: a well-formed prepare reaches it.
	if out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"}); out.Status != "unknown" || freezes != 1 {
		t.Fatal("a malformed request claimed the retirement", out, freezes)
	}
}

// The status read is serialized and carries no operation. The close claims its
// one attempt only for a well formed request with an operation identity, and
// keeps it when the drain is unconfirmed.
func TestFreshRoutesClaimOnlyAWellFormedClose(t *testing.T) {
	runtime := &nativeRuntime{owners: owners{fresh: &fresh.Session{}, historicalProcessUnknown: true}}
	runtime.session = (&chatArea{owned: &runtime.owners, drain: runtime.drainSession}).session()
	methods := runtime.freshSessionMethods()
	status, closing := methods["core.fresh.status"], methods["core.fresh.close"]
	if len(methods) != 2 || status.Concurrent || !closing.Concurrent {
		t.Fatal("fresh routes", len(methods), status.Concurrent, closing.Concurrent)
	}
	for _, request := range []desktop.Request{{OperationID: "operation", Body: []byte(`{}`)}, {Body: []byte(`{"extra":true}`)}} {
		out, err := status.Handle(context.Background(), request)
		if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal("status admitted", out, err)
		}
	}
	out, err := status.Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
	if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != `{"interruptedCommand":true}` {
		t.Fatal("status", out, err)
	}
	refused := func(request desktop.Request) {
		t.Helper()
		out, err := closing.Handle(context.Background(), request)
		if err != nil || out.Status != "refused" || out.Code != "FRESH_SESSION_CLOSE_REFUSED" || out.Data != nil {
			t.Fatal("close admitted", string(request.Body), out, err)
		}
	}
	refused(desktop.Request{Body: []byte(`{}`)})
	refused(desktop.Request{OperationID: "operation", Body: []byte(`{"extra":true}`)})
	// No claim is held, so the drain stops at its first check.
	out, err = closing.Handle(context.Background(), desktop.Request{OperationID: "operation", Body: []byte(`{}`)})
	if err != nil || out.Status != "unknown" || out.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" || out.Data != nil {
		t.Fatal("unconfirmed drain", out, err)
	}
	refused(desktop.Request{OperationID: "later", Body: []byte(`{}`)})
	refused(desktop.Request{OperationID: "later", Body: []byte(`{}`)})
	// A new method map is the same one attempt.
	closing = runtime.freshSessionMethods()["core.fresh.close"]
	refused(desktop.Request{OperationID: "rebuilt", Body: []byte(`{}`)})
}

// lostHandoffStore publishes and then loses the reply.
type lostHandoffStore struct {
	*nativeReadHandoffStore
	fences int
}

func (s *lostHandoffStore) Publish(ctx context.Context, expected [32]byte, record handoff.Record) (*repo.HandoffHead, error) {
	if _, err := s.nativeReadHandoffStore.Publish(ctx, expected, record); err != nil {
		return nil, err
	}
	return nil, errors.New("publication reply lost")
}

func (s *lostHandoffStore) Fence(context.Context) error {
	s.fences++
	return nil
}

// refusingRetirementJournal loses the retirement publication of the journal.
type refusingRetirementJournal struct{ *nativeReadRetirementJournal }

func (j refusingRetirementJournal) Retire(context.Context, domainjournal.RetirementWrite) (*domainjournal.RetirementReceipt, error) {
	j.retireCalls++
	return nil, errors.New("retirement reply lost")
}

// A publication whose reply is lost is unknown, fenced and never published
// again: the one prepare stays claimed and nothing can be acknowledged.
func TestRetirementLostPublicationStaysUnknownAndIsNeverRetried(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	journal, store := nativeReadEmptyRetirement(t, f)
	lost := &lostHandoffStore{nativeReadHandoffStore: store}
	service, err := chathandoff.New(lost)
	if err != nil {
		t.Fatal(err)
	}
	f.run.retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead, handoffs: service, binding: nativeReadBinding(f)}).retirement()
	out := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "lost-handoff"})
	if out.Status != "unknown" || out.Code != "CHAT_HANDOFF_UNKNOWN" || out.Data != nil {
		t.Fatal("lost publication", out)
	}
	if journal.retireCalls != 1 || store.publishes != 1 || lost.fences != 1 {
		t.Fatal("lost publication was kept or repeated", journal.retireCalls, store.publishes, lost.fences)
	}
	out = retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "second-handoff"})
	if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("second prepare", out)
	}
	digest := fmt.Sprintf("%x", store.head.Record.Publication.ReceiptDigest)
	out = retirementCall(t, f.run, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "lost-handoff", ReceiptDigest: digest})
	if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("unpublished ACK", out)
	}
	if journal.retireCalls != 1 || store.publishes != 1 {
		t.Fatal("unknown publication was retried", journal.retireCalls, store.publishes)
	}
}

// A lost journal retirement ends the sequence before any handoff publication.
func TestRetirementLostJournalRetirementPublishesNothing(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	journal, store := nativeReadEmptyRetirement(t, f)
	peer := f.source.publication.ingress.peer
	scope := domainjournal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}
	physical, err := browser.New(context.Background(), browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(context.Background(), scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat, err = chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: refusingRetirementJournal{journal}, Browser: physical, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ status, code string }{{"unknown", "NATIVE_RETIREMENT_UNKNOWN"}, {"refused", "CHAT_HANDOFF_REFUSED"}} {
		out := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "journal-handoff"})
		if out.Status != want.status || out.Code != want.code {
			t.Fatal("lost journal retirement", out)
		}
	}
	if journal.retireCalls != 1 || store.publishes != 0 || f.run.browser.State().Quiesced {
		t.Fatal("a later step ran or the retirement was retried", journal.retireCalls, store.publishes)
	}
}

// An unknown close of the original reader ends the sequence before the next
// owner is touched, although every later step would succeed.
func TestRetirementUnknownReaderCloseFreezesNothingElse(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	f.profiles.open = func() (*TaskProfile, error) {
		f.opens.Add(1)
		return f.source.publication.f.profile, task.ErrUnknown
	}
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
	journal, store := nativeReadEmptyRetirement(t, f)
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "unknown-reader"})
	if prepared.Status != "unknown" || prepared.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("unknown reader close", prepared)
	}
	if f.run.ingress.rootState().Retiring() || f.run.browser.State().Quiesced || journal.retireCalls != 0 || store.publishes != 0 {
		t.Fatal("a later owner was frozen after an unknown close", journal.retireCalls, store.publishes)
	}
}

// blockedSettingsStore holds the one read of a Settings freeze until release.
type blockedSettingsStore struct {
	*deliveryStoreFixture
	entered, release chan struct{}
}

func (s blockedSettingsStore) Load(context.Context) (delivery.Snapshot, error) {
	close(s.entered)
	<-s.release
	return delivery.Snapshot{}, errors.New("controlled unsettled Settings snapshot")
}

// Close takes no part in the retirement gate: it finishes while a prepare is
// still inside its freeze, and that prepare keeps the one attempt.
func TestRuntimeCloseDoesNotWaitForAPendingPrepare(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.publish(t, &p.metadata)
	store := blockedSettingsStore{&deliveryStoreFixture{}, make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(store.release) })
	defer release()
	owner, err := delivery.NewDelivery(delivery.DeliveryDependencies{Gate: new(sync.Mutex), ServiceGate: new(sync.Mutex), Store: store,
		Outcomes: settingsdesktop.Outcomes{}, Clock: p.ingress.publicationClock(), NewID: desktop.NewID})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &nativeRuntime{owners: owners{ingress: p.ingress, settingsDelivery: owner, handoffRepo: &handoffrepo.Repository{}}}
	runtime.retirement = (&chatArea{freeze: runtime.freezeForRetirement, release: runtime.closeCodexRead}).retirement()
	body, err := json.Marshal(wire.CoreRetirementPrepare{HandoffId: "original-handoff"})
	if err != nil {
		t.Fatal(err)
	}
	prepare := runtime.retirementMethods()["core.retirement.prepare"].Handle
	prepared := make(chan *desktop.Outcome, 1)
	go func() {
		out, err := prepare(context.Background(), desktop.Request{OperationID: "pending-prepare", Body: body})
		if err != nil {
			t.Error(err)
		}
		prepared <- out
	}()
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("prepare did not reach its freeze")
	}
	closed := make(chan error, 1)
	// The handoff repository of this fixture is unopened; only the return matters.
	go func() { closed <- runtime.Close() }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("close waited for the pending prepare")
	}
	select {
	case out := <-prepared:
		t.Fatal("prepare ended before its freeze", out)
	default:
	}
	release()
	if out := <-prepared; out == nil || out.Status == "ok" {
		t.Fatal("unsettled freeze published", out)
	}
}
