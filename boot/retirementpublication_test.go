package boot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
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
		Outcomes: settingsOutcomes{}, Clock: p.ingress.publicationClock(), NewID: desktop.NewID})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &NativeRuntime{ingress: p.ingress, retirement: &nativeRetirement{}, settingsDelivery: owner}
	body, err := json.Marshal(wire.CoreRetirementPrepare{HandoffId: "original-handoff"})
	if err != nil {
		t.Fatal(err)
	}
	prepare := runtime.retirementMethods()["core.retirement.prepare"].Handle
	outcome, err := prepare(context.Background(), desktop.Request{OperationID: "original-prepare", Body: body})
	if err != nil || outcome == nil || outcome.Status == "ok" || !p.ingress.rootState().Retiring() || p.ingress.rootState().Active() {
		t.Fatal("failed prepare did not permanently close publication", outcome, err)
	}
	if _, err := owner.Observe(context.Background(), delivery.ObserveCommand{}); !errors.Is(err, delivery.ErrEffectUnsettled) || !runtime.retirement.attempted {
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
