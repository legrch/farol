package admission

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestConsumerRejectionsRemainOriginalIncludingUnknown(t *testing.T) {
	for _, absent := range []bool{false, true} {
		t.Run(fmt.Sprintf("absent=%v", absent), func(t *testing.T) {
			f := selectedPeer()
			if absent {
				f.owner.absent()
			}
			f.owner.protocol(2, true)
			f.owner.after(errors.New("later source failure"))
			unknown := fmt.Errorf("retained uncertainty: %w",
				authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"))
			if got := f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
				return unknown
			}); got != unknown {
				t.Fatal("original consumer unknown replaced", got)
			}
		})
	}
}

func TestBrokenProtocolOrFailureAfterInspectionCannotBecomeSuccess(t *testing.T) {
	for _, calls := range []int{0, 2} {
		t.Run(fmt.Sprintf("calls=%d", calls), func(t *testing.T) {
			f := selectedPeer()
			f.owner.protocol(calls, true)
			inspected := 0
			requireFailure(t, f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
				inspected++
				return nil
			}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
			if inspected > 1 {
				t.Fatal("consumer was called twice")
			}
		})
	}
	t.Run("late owner failure", func(t *testing.T) {
		f := selectedPeer()
		f.owner.after(errors.New("private post-inspection failure"))
		requireFailure(t, f.peer.WithCurrent(context.Background(), func(*authority.Binding) error {
			return nil
		}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	})
}
