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
	got, err := f.service().InspectProfile(context.Background(), InspectProfileQuery{StateDirectory: "/state"})
	if err != nil || *got != (InspectProfileResult{
		ComputerID:    "s",
		SavedSettings: true,
	}) || !slices.Equal(f.calls, []string{"newer", "saved", "recorded"}) {
		t.Fatal(got, err, f.calls)
	}
	f = &fake{
		recorded: "r",
		saved:    "s",
	}
	if got, err := f.service().InspectProfile(context.Background(), InspectProfileQuery{StateDirectory: "/state"}); got != nil || err != domain.ErrProfileComputer {
		t.Fatal(got, err)
	}
}
