package owner

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestStopAnswersForTheNamedCommand(t *testing.T) {
	c := &commands{}
	result, err := serve(c).Stop(t.Context(), &computerv1.OwnedCommandStop{CommandId: "original"})
	if err != nil || result.CommandId != "original" || !result.Ended || c.stopped.OperationID != "original" || c.stopped.Client != identity.ChatGPT {
		t.Fatal(result, err)
	}
}

func TestStopRejectsAnyOtherPresentClient(t *testing.T) {
	for _, client := range []string{"", "chatgpt", "other"} {
		c := &commands{}
		out, err := serve(c).Stop(t.Context(), &computerv1.OwnedCommandStop{
			CommandId: "original",
			Client:    &client,
		})
		if commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" || out != nil || c.stopped.OperationID != "" {
			t.Fatal(client, out, err)
		}
	}
}
