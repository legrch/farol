package observation_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestASweepFindsNothingInAnEmptyJournalAndWaitsForTheTurnstile(t *testing.T) {
	e := handofffixture.Start(t)
	if out, err := e.Observation.Sweep(context.Background(), "", nil); err != nil || out != (capability.HandoffSwept{}) {
		t.Fatal(out, err)
	}
	release, err := e.Served.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	kept := e.Grant
	if out, err := e.Observation.Sweep(context.Background(), "after", &kept); err != nil || out != (capability.HandoffSwept{Unfinished: true, Last: "after", Grant: &kept}) {
		t.Fatal(out, err)
	}
}
