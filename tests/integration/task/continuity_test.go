package task_test

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// Test-only synthetic Go access owner. No live native process or Mac setup.
type continuityReadFixture struct {
	accessrepo.Held
	original string
	planned  journal.Receipt
	checks   int
	statuses int
}

func (f *continuityReadFixture) TransitionEffectSnapshot(_ context.Context, id string, phase journal.Phase, receipt journal.Receipt) (accessrepo.Status, error) {
	f.checks++
	if id != f.original || phase != journal.WithdrawIntent || receipt != f.planned {
		return accessrepo.Status{}, workspacect.StoreUnavailable()
	}
	return accessrepo.Status{Revision: 5, Generation: 3, ApprovalPresent: true}, nil
}

func (f *continuityReadFixture) Status(context.Context) (accessrepo.Status, error) {
	f.statuses++
	return accessrepo.Status{}, workspacect.StoreUnavailable() // ordinary WAL-fenced read
}

// withdrawForContinuity is the root's native withdrawal as the trusted
// continuity owner reaches it; no desktop method is registered.
func (s *ComputerIngress) withdrawForContinuity(ctx context.Context, original string, planned journal.Receipt) (journal.Receipt, error) {
	out, err := s.root.WithdrawForContinuity(ctx, publication.WithdrawForContinuityCommand{Original: original, Planned: planned})
	if err != nil {
		return journal.Receipt{}, err
	}
	return out.Receipt, nil
}

// P10b pin. After retirement every root entry that publishes, admits, renews
// or withdraws for continuity refuses before its claim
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
	if _, err := p.ingress.Publish(ctx, "publish-retired", publishing{withdrawn: *d, SettingsRevision: "9", Approval: p.approval}); err == nil {
		t.Fatal("retired Publish")
	}
	if _, err := p.ingress.Admit(ctx, "admit-retired", readIntentAdmission{Publication: *receipt, SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{p.metadata.WorkspaceID}}); err == nil {
		t.Fatal("retired Admit")
	}
	if _, err := p.ingress.root.Refresh(ctx, publication.RefreshCommand{Attached: true}); err == nil {
		t.Fatal("retired renewal")
	}
	if operationClaims(p.ingress) != claims || p.store.updates != updates || p.store.admits != admits || p.ingress.rootState().Active() {
		t.Fatal("a retired entry claimed or reached the Store")
	}
	revision := p.ingress.rootState().Revision()
	if err := p.ingress.freezeForRetirement(ctx); err != nil || p.ingress.rootState().Revision() != revision+1 || !p.ingress.rootState().Retiring() {
		t.Fatal("repeated freeze", err, p.ingress.rootState().Revision())
	}
	held := false
	if err := (publication.Session[*container.ConnectorParts]{Publications: p.ingress.root}).HoldPublication(func() error { held = true; return nil }); err != nil || !held {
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
