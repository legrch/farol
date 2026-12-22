package intent

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
)

func TestPromotionMapsTheSendAndItsHandle(t *testing.T) {
	f := newFixture()
	in := promotion()
	got, err := f.adapter.Promote(context.Background(), "promote", in)
	want := wire.ChatHandle{HandleId: "handle", Binding: wire.ChatTurnBinding{ProfileId: "profile", BackendGeneration: "backend", OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "1", ParticipantId: "participant", TurnId: "turn", OperationId: "admit", TurnGeneration: "2"}}
	if err != nil || *got != want {
		t.Fatal(got, err)
	}
	c := f.owner.promote
	if c.OperationID != "promote" || c.Invalid || c.Receipt != held || c.Promotion != (peer.IntentPromotion{Prompt: "prompt", Selection: capture.Selection, Resolution: capture.Resolution, Required: capture.Required}) {
		t.Fatalf("%+v", c)
	}
	in.Prompt = ""
	_, _ = f.adapter.Promote(context.Background(), "promote", in)
	if !f.owner.promote.Invalid {
		t.Fatal("invalid request accepted")
	}
}
