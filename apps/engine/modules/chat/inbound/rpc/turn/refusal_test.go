package turn

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/pkg/envelope"
)

func TestARefusalRefusesOnlyItsOwn(t *testing.T) {
	out, err := refusal(fmt.Errorf("wrapped: %w", refused("chat_start_invalid")))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_invalid" || len(out.Data) != 0 {
		t.Fatal(out, err)
	}
	for _, unknown := range []error{errors.New("chat_start_unconfirmed"), context.Canceled, failure.New(failure.Refused, "CLASSIFIED")} {
		if out, err := refusal(unknown); out != nil || err != unknown {
			t.Fatal("unknown outcome was classified", out, err)
		}
	}
}

func TestAnUnknownHandleAndABusyReadHaveTheirOwnAnswers(t *testing.T) {
	want, _ := envelope.InvalidRequest()
	for _, answer := range []func(error) (*envelope.Outcome, error){refusal, unread} {
		for _, cause := range []error{turnsvc.ErrHandleRefused, dispatch.ErrNoTime} {
			if got, err := answer(cause); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatal(got, err)
			}
		}
	}
	busy := fmt.Errorf("held off: %w", capability.ErrBusy)
	if out, err := unread(busy); err != nil || out.Status != "refused" || out.Code != "CHAT_LIFECYCLE_BUSY" {
		t.Fatal(out, err)
	}
	// Busy is a refusal of reads only.
	for _, answer := range []func(error) (*envelope.Outcome, error){refusal, uncreated} {
		if out, err := answer(busy); out != nil || err != busy {
			t.Fatal(out, err)
		}
	}
}

// No failure of an admission is told apart, also not one that says of itself what
// it is.
func TestAFailedCreationStaysUnknown(t *testing.T) {
	for _, unknown := range []error{failure.New(failure.Refused, "CLASSIFIED"), turnsvc.ErrHandleRefused, turnsvc.ErrOperationRefused, refused("chat_start_invalid"), context.Canceled} {
		if out, err := uncreated(unknown); out != nil || err != unknown {
			t.Fatal(out, err)
		}
	}
}

func TestACallThatEndedEarlySaysNothing(t *testing.T) {
	if err := ended[struct{}](nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
