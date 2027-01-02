package intent

import "testing"

func TestAPromotionNamesTheRetainedTurn(t *testing.T) {
	out, err := New(&recorded{}).Promote(ctx, PromoteRequest{
		Receipt: receipt,
		Capture: capture,
		Prompt:  "prompt",
	})
	if err != nil || *out != (PromoteResponse{
		HandleID: "handle",
		Binding: Binding{
			TaskID:         "task",
			TaskEpoch:      1,
			TurnGeneration: 2,
		},
	}) {
		t.Fatal(out, err)
	}
}
