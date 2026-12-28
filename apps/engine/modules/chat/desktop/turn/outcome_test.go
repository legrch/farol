package turn

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestOutcomeRefusesOnlyItsOwnRefusals(t *testing.T) {
	out, err := outcome("Empty", wire.Empty{}, fmt.Errorf("wrapped: %w", refusal("chat_start_invalid")))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_invalid" || len(out.Data) != 0 {
		t.Fatal(out, err)
	}
	for _, unknown := range []error{errors.New("chat_start_unconfirmed"), context.Canceled} {
		if out, err := outcome("Empty", wire.Empty{}, unknown); out != nil || err != unknown {
			t.Fatal("unknown outcome was classified", out, err)
		}
	}
	if out, err := outcome("Empty", wire.Empty{}, nil); err != nil || out == nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
}

func TestAnUnknownHandleAndABusyReadHaveTheirOwnAnswers(t *testing.T) {
	for _, answer := range []func() (*envelope.Outcome, error){
		func() (*envelope.Outcome, error) { return outcome("Empty", wire.Empty{}, turnsvc.ErrHandleRefused) },
		func() (*envelope.Outcome, error) { return unread("ChatState", turnsvc.ErrHandleRefused) },
	} {
		got, err := answer()
		want, wantErr := envelope.InvalidRequest()
		if !reflect.DeepEqual(got, want) || err != wantErr {
			t.Fatal(got, err)
		}
	}
	if out, err := unread("ChatState", fmt.Errorf("held off: %w", capability.ErrBusy)); err != nil || out.Status != "refused" || out.Code != "CHAT_LIFECYCLE_BUSY" {
		t.Fatal(out, err)
	}
	// Busy is a refusal of reads only.
	if out, err := outcome("Empty", wire.Empty{}, capability.ErrBusy); out != nil || err != capability.ErrBusy {
		t.Fatal(out, err)
	}
}
