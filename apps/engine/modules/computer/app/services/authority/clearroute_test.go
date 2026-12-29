package authority

import (
	"context"
	"slices"
	"testing"
)

func TestClearRouteWritesAsTheOwner(t *testing.T) {
	s, w := recordsRoute(t)
	got, err := s.ClearRoute(context.Background(), ClearRouteCommand{})
	if err != nil || got.Status != Done || w.announced != nil || !slices.Equal(w.asked, []string{"status", "announce", "begin", "confirm", "clear"}) ||
		!slices.Equal(w.marked, []string{"announce", "clear"}) || len(w.commanded) != 0 {
		t.Fatal(got, err, w.asked, w.marked, w.commanded, w.announced)
	}
}

func TestAnInterruptedRouteWriteRetractsOnlyBeforeApply(t *testing.T) {
	for name, row := range map[string]struct {
		fail    string
		status  Status
		code    string
		unknown bool
	}{
		"refused":         {"idle", Refused, codeTransition, false},
		"unknown":         {"begin", Unknown, "HELD", true},
		"lost retraction": {"confirm", Unknown, codeUnconfirmed, true},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := recordsRoute(t)
			w.code = "HELD"
			w.failures[row.fail] = true
			w.failures["retract"] = row.fail == "confirm"
			got, err := s.ClearRoute(context.Background(), ClearRouteCommand{})
			if err != nil || got.Status != row.status || got.Code != row.code || w.unknown != row.unknown ||
				!slices.Equal(w.marked, []string{"announce", "retract"}) || len(w.commanded) != 0 {
				t.Fatal(got, err, w.asked, w.marked, w.unknown, w.commanded)
			}
		})
	}
}
