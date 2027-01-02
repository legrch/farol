package profile

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// An inspection checks no arguments and no HOME, and opens nothing.
func TestInspectOnlyReads(t *testing.T) {
	f := &fake{saved: "s"}
	got, err := f.service().Inspect(context.Background(), InspectQuery{StateDirectory: "/state"})
	if err != nil || *got != (InspectResult{
		ComputerID:    "s",
		SavedSettings: true,
	}) || !slices.Equal(f.calls, []string{"newer", "saved", "recorded"}) {
		t.Fatal(got, err, f.calls)
	}
	f = &fake{
		recorded: "r",
		saved:    "s",
	}
	if got, err := f.service().Inspect(context.Background(), InspectQuery{StateDirectory: "/state"}); got != nil || err != domain.ErrProfileComputer {
		t.Fatal(got, err)
	}
}
