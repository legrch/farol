package delegation

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
)

type selectorTestProfile struct{}

func (selectorTestProfile) Available(context.Context) error { return nil }
func (selectorTestProfile) SelectCodex(context.Context, port.ProfileTurn) (*Ingress, error) {
	return nil, errors.New("not selected here")
}
func (selectorTestProfile) Close(context.Context) error { return nil }

func TestNewSelectorNeedsAComposedSurfaceAndLifetime(t *testing.T) {
	composed, err := NewSurface[port.ProfileTurn](selectorTestProfile{}, map[string]*Ingress{})
	if err != nil {
		t.Fatal(err)
	}
	lifetime := profileTestNew(t).Service
	for _, surface := range []*Surface[port.ProfileTurn]{nil, {}} {
		selector, err := NewSelector(surface, nil, &sync.Mutex{})
		var failure *Failure
		if selector != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_OWNER_UNAVAILABLE" {
			t.Fatal(selector, err)
		}
	}
	selector, err := NewSelector(nil, lifetime, &sync.Mutex{})
	delegationTestFailure(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	if selector != nil {
		t.Fatal(selector)
	}
	if selector, err = NewSelector(composed, lifetime, &sync.Mutex{}); err != nil || selector == nil {
		t.Fatal(selector, err)
	}
}
