package delegation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

type selectorTestProfile struct{ name string }

func (selectorTestProfile) Available(context.Context) error { return nil }
func (selectorTestProfile) SelectCodex(context.Context, capability.ProfileTurn) (*Ingress, error) {
	return nil, errSelection
}
func (selectorTestProfile) Close(context.Context) error { return nil }

func TestNewSelectorNeedsAComposedSurfaceAndLifetime(t *testing.T) {
	profile := selectorTestProfile{"own"}
	composed, err := NewSurface[capability.ProfileTurn](profile, map[string]*Ingress{})
	if err != nil {
		t.Fatal(err)
	}
	lifetime := profileTestNew(t).Service
	for _, surface := range []*Surface[capability.ProfileTurn]{nil, {}} {
		selector, err := NewSelector(surface, profile, nil)
		if selector != nil {
			t.Fatal(selector)
		}
		delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	selector, err := NewSelector(nil, profile, lifetime)
	delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	if selector != nil {
		t.Fatal(selector)
	}
	// An empty surface, or one over another profile, is refused beside a valid lifetime.
	for _, surface := range []*Surface[capability.ProfileTurn]{{}, {profile: selectorTestProfile{"other"}}} {
		selector, err = NewSelector(surface, profile, lifetime)
		delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
		if selector != nil {
			t.Fatal(selector)
		}
	}
	if selector, err = NewSelector(composed, profile, lifetime); err != nil || selector == nil {
		t.Fatal(selector, err)
	}

	if id, err := selector.Handle(context.Background(), capability.ProfileTurn{}, nil); id != "" || !errors.Is(err, errSelection) {
		t.Fatal(id, err)
	}
}

var errSelection = errors.New("not selected here")
