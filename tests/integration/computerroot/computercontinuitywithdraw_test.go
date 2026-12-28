package computerroot_test

import (
	"context"
	"testing"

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

func TestContinuityWithdrawalMustUseOriginalProtectedIntentNotOrdinaryStatus(t *testing.T) {
	ctx := context.Background()
	original := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	planned := journal.Receipt{EffectID: "withdraw-effect", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	access := &continuityReadFixture{original: original, planned: planned}
	ingress := withClaims(&ComputerIngress{store: access})
	fence, err := ingress.rootState().Withdraw()
	if err != nil || ingress.rootState().Activate(fence) != nil {
		t.Fatal("initial test activation failed")
	}
	if _, err := ingress.withdrawForContinuity(ctx, original, journal.Receipt{EffectID: "wrong", Digest: planned.Digest}); err == nil {
		t.Fatal("wrong WAL intent crossed native fence")
	}
	if !ingress.rootState().Active() {
		t.Fatal("wrong intent withdrew current authority")
	}
	ack, err := ingress.withdrawForContinuity(ctx, original, planned)
	if err != nil || ack.EffectID != planned.EffectID || ack.Digest == "" || access.statuses != 0 || ingress.rootState().Active() {
		t.Fatal("original intent not used or ordinary status observed", ack, err)
	}
	if _, err := ingress.withdrawForContinuity(ctx, original, planned); err == nil || access.checks != 3 {
		t.Fatal("original native withdrawal was replayed")
	}
}

// P10b pin. The continuity withdrawal acknowledgement digest is golden: the
// SHA-256 of the original intent, the planned receipt, the protected Store
// revision and generation and the fence revision the withdrawal reached. The
// withdrawal claims "continuity_" plus the original ID and leaves the fence
// withdrawn at that revision.
func TestContinuityWithdrawalAcknowledgementDigestIsGolden(t *testing.T) {
	original := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	planned := journal.Receipt{EffectID: "withdraw-effect", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	ingress := withClaims(&ComputerIngress{store: &continuityReadFixture{original: original, planned: planned}})
	ack, err := ingress.withdrawForContinuity(context.Background(), original, planned)
	want := journal.Receipt{EffectID: "withdraw-effect", Digest: "b3943f0f1439cbe1202bf61a91a98005304c6c15f8808cf640b020d42655c130"}
	if err != nil || ack != want || ingress.rootState().Revision() != 1 || ingress.rootState().Active() || !operationClaimed(ingress, "continuity_"+original) {
		t.Fatal("continuity acknowledgement", ack, err)
	}
}
