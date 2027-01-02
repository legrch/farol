package task_test

import (
	"context"
	"testing"
	"time"

	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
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
	result, err := p.ingress.Publish(context.Background(), "late-settings-publication", publishing{
		withdrawn:        *d,
		SettingsRevision: "2",
		Approval:         p.grant,
		Facts:            p.sourceFacts(t, &p.metadata),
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

func (s *retirementPublicationStore) UpdateApproval(ctx context.Context, p repoport.ApprovalParams) error {
	close(s.entered)
	<-s.release
	return s.taskPublicationStore.UpdateApproval(ctx, p)
}

func TestRetirementPublicationJoinsOriginalInflightBeforeFreezing(t *testing.T) {
	p := newTaskPublicationFixture(t)
	d, err := p.ingress.Deactivate(context.Background(), "original-withdrawal")
	if err != nil {
		t.Fatal(err)
	}
	store := &retirementPublicationStore{
		taskPublicationStore: p.store,
		entered:              make(chan struct{}),
		release:              make(chan struct{}),
	}
	p.ingress.store = store
	published := make(chan error, 1)
	go func() {
		_, err := p.ingress.Publish(context.Background(), "original-publication", publishing{
			withdrawn:        *d,
			SettingsRevision: "1",
			Approval:         p.grant,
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
	if _, err := p.ingress.Publish(context.Background(), "late-publication", publishing{
		withdrawn:        *latest,
		SettingsRevision: "2",
		Approval:         p.grant,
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

// P10b pin. After retirement every root entry that publishes, admits or renews
// refuses before its claim and any Store effect. Deactivate still withdraws, a repeated freeze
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
	if _, err := p.ingress.Publish(ctx, "publish-retired", publishing{
		withdrawn:        *d,
		SettingsRevision: "9",
		Approval:         p.grant,
	}); err == nil {
		t.Fatal("retired Publish")
	}
	if _, err := p.ingress.Admit(ctx, "admit-retired", readIntentAdmission{
		Publication:  *receipt,
		SessionId:    "session",
		TaskId:       "task",
		TurnId:       "turn",
		WorkspaceIds: []string{p.metadata.WorkspaceID},
	}); err == nil {
		t.Fatal("retired Admit")
	}
	if err := p.ingress.root.Refresh(ctx); err == nil {
		t.Fatal("retired renewal")
	}
	if operationClaims(p.ingress) != claims || operationClaimed(p.ingress, "admit-retired") || p.store.updates != updates || p.store.admits != admits || p.ingress.rootState().Active() {
		t.Fatal("a retired entry claimed or reached the Store")
	}
	revision := p.ingress.rootState().Revision()
	if err := p.ingress.freezeForRetirement(ctx); err != nil || p.ingress.rootState().Revision() != revision+1 || !p.ingress.rootState().Retiring() {
		t.Fatal("repeated freeze", err, p.ingress.rootState().Revision())
	}
	held := false
	if err := (publicationcap.Session[*connectorParts]{Publications: p.ingress.root}).HoldPublication(func() error { held = true; return nil }); err != nil || !held {
		t.Fatal("connector publication IO after retirement", err)
	}
}
