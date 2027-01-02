package connector_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAFailedOriginalStopWithdrawalNeverFallsBackToTheOrdinaryOne(t *testing.T) {
	for name, failure := range map[string]error{
		"failed":    authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"),
		"succeeded": nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			publish(t, f)
			f.journal.stopErr = failure
			if err := f.owner.WithdrawOriginalStop(ctx, "parent"); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			refused(t, f.owner.WithdrawOriginalStop(ctx, "parent"))
			refused(t, f.owner.Withdraw(ctx))
			refused(t, f.owner.Release(ctx))
			if want := []string{"parent " + f.launch.Participant.ParticipantID}; !slices.Equal(f.journal.stops, want) || f.journal.withdrawals.Load() != 0 {
				t.Fatal("withdrawals", f.journal.stops, f.journal.withdrawals.Load())
			}
		})
	}
}
