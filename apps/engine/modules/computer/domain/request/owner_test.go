package request

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestTheChangeOfACommandOfTheAuthority(t *testing.T) {
	revision, generation := uint64(2), uint64(3)
	for name, row := range map[string]struct {
		change  authority.Change
		refused bool
		pinned  bool
	}{
		"a rename": {authority.Change{
			Kind:       "rename",
			Input:      []byte(`{"name":"A"}`),
			Revision:   &revision,
			Generation: &generation,
		}, false, true},
		"a reduction is not pinned": {authority.Change{
			Kind:       "commands",
			Input:      []byte(`{"commands":"none"}`),
			ReduceOnly: true,
			Generation: &generation,
		}, false, false},
		"only commands reduce": {authority.Change{
			Kind:       "rename",
			Input:      []byte(`{"name":"A"}`),
			ReduceOnly: true,
		}, true, false},
		"not the authority's": {authority.Change{
			Kind:  "general",
			Input: []byte(`{}`),
		}, true, false},
		"no change": {authority.Change{
			Kind:  "rename",
			Input: []byte(`{}`),
		}, true, false},
		"a route is forgotten by one": {authority.Change{
			Kind:  "clearCodexRoute",
			Input: []byte(`{}`),
		}, false, false},
	} {
		owned, err := Owned(row.change, "")
		if row.refused {
			if !errors.Is(err, domain.ErrPolicyInput) || owned.Formed() {
				t.Error(name, err)
			}
			continue
		}
		if err != nil || !owned.Formed() || owned.Kind != row.change.Kind || owned.Revision != row.change.Revision ||
			(owned.Generation != nil) != row.pinned {
			t.Errorf("%s: %+v %v", name, owned, err)
		}
	}
}

func TestAForgottenRouteMovesTheRevision(t *testing.T) {
	forgotten := RouteForgotten()
	if forgotten.Kind != "clearCodexRoute" || forgotten.Edit == nil || !forgotten.Supersedes {
		t.Fatalf("%+v", forgotten)
	}
}
