package delegation

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

type selectorTestProfile struct{ name string }

func (selectorTestProfile) Available(context.Context) error { return nil }
func (selectorTestProfile) SelectCodex(context.Context, capability.ProfileTurn) (*Ingress, error) {
	return nil, errors.New("not selected here")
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
		selector, err := NewSelector(surface, profile, nil, &sync.Mutex{})
		var failure *Failure
		if selector != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_OWNER_UNAVAILABLE" {
			t.Fatal(selector, err)
		}
	}
	selector, err := NewSelector(nil, profile, lifetime, &sync.Mutex{})
	delegationTestFailure(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	if selector != nil {
		t.Fatal(selector)
	}
	// An empty surface, or one over another profile, is refused beside a valid lifetime.
	for _, surface := range []*Surface[capability.ProfileTurn]{{}, {profile: selectorTestProfile{"other"}}} {
		selector, err = NewSelector(surface, profile, lifetime, &sync.Mutex{})
		delegationTestFailure(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
		if selector != nil {
			t.Fatal(selector)
		}
	}
	if selector, err = NewSelector(composed, profile, lifetime, &sync.Mutex{}); err != nil || selector == nil {
		t.Fatal(selector, err)
	}
}
