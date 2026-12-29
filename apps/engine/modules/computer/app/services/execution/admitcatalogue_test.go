package execution_test

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestEmptyCatalogueCurrentOwnerChangesWinAfterAdmission(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(fixture)
	}{
		{"participant", "COMPUTER_PARTICIPANT_NOT_FOUND", func(f fixture) { f.access.RevokeParticipant("main") }},
		{"approval", "COMPUTER_APPROVAL_NOT_FOUND", func(f fixture) { f.access.RevokeApproval("computer") }},
		{"turn", "AUTHORITY_TASK_MISMATCH", func(f fixture) { f.tasks.update(func(b *authority.Binding) { b.TurnID = "other" }) }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) { a := f.ceiling.Approval.Clone(); a.Generation++; f.access.PutApproval(a) }},
		{"expiry", "AUTHORITY_EXPIRED", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.ExpiresAt = f.clock.Now().Add(-time.Millisecond)
			f.access.PutApproval(a)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := emptyFixture(t)
			lease, err := admitCatalogue(f.service, context.Background())
			if err != nil {
				t.Fatal(err)
			}
			test.change(f)
			refused(t, observe(lease), test.code)
		})
	}
	f := emptyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	value, err := admitCatalogue(f.service, ctx)
	if value != nil {
		t.Fatal("cancelled observation admitted")
	}
	refused(t, err, "WORKSPACE_REQUEST_CANCELLED")
}
