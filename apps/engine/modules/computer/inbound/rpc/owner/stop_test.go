package owner

import (
	"testing"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func TestStopAnswersForTheNamedCommand(t *testing.T) {
	c := &commands{}
	result, err := serve(c).Stop(t.Context(), &computerv1.OwnedCommandStop{CommandId: "original"})
	if err != nil || result.CommandId != "original" || !result.Ended || c.stopped != "original" {
		t.Fatal(result, err)
	}
}
