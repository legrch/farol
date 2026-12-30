package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAvailableRefusesAbsentCancelledAndClosedLifetimes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if out, err := f.service.Available(ctx, AvailableQuery{}); out == nil || err != nil {
		t.Fatal(out, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	var absent *Service
	for name, refused := range map[string]func() (*AvailableResult, error){
		"cancelled": func() (*AvailableResult, error) { return f.service.Available(cancelled, AvailableQuery{}) },
		"context":   func() (*AvailableResult, error) { return f.service.Available(nil, AvailableQuery{}) },
		"absent":    func() (*AvailableResult, error) { return absent.Available(ctx, AvailableQuery{}) },
		"closed": func() (*AvailableResult, error) {
			f.closed.Store(true)
			return f.service.Available(ctx, AvailableQuery{})
		},
	} {
		if out, err := refused(); out != nil || err != task.ErrUnavailable {
			t.Fatal(name, out, err)
		}
	}
}
