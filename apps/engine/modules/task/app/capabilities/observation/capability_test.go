package observation_test

import (
	"context"
	"testing"

	observationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// engine is a run whose tasks are started through the effects of the fixture.
type engine struct {
	*handofffixture.Engine
}

func start(t *testing.T) *engine   { t.Helper(); return &engine{handofffixture.Start(t)} }
func (e *engine) restart() *engine { e.T.Helper(); return &engine{e.Engine.Restart()} }

// started is what a create answered.
type started struct {
	TaskID  string
	Receipt task.Receipt
}

type oneCall struct {
	effects capabilityport.HandoffEffects
	by      capabilityport.HandoffParty
}

func (e *engine) call(caller capabilityport.HandoffCaller) oneCall {
	return oneCall{e.Effects, e.Party(caller)}
}

func (c oneCall) Create(ctx context.Context, creation capabilityport.HandoffCreation) (*started, error) {
	created, err := c.effects.Create(ctx, capabilityport.CreateParams{
		Party:    c.by,
		Creation: creation,
	})
	if err != nil {
		return nil, err
	}
	taskID, receipt := created.TaskID, created.Receipt
	return &started{taskID, receipt}, nil
}

func creating(operation string) capabilityport.HandoffCreation {
	return handofffixture.Creating(operation)
}

// looked is one look of the reader that must not fail.
func looked(t *testing.T, e *engine, after string, kept *capabilityport.HandoffGrant) capabilityport.HandoffSwept {
	t.Helper()
	out, err := e.Observation.Sweep(context.Background(), capabilityport.SweepParams{
		After: after,
		Kept:  kept,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func unfinished(t *testing.T, e *engine) bool {
	t.Helper()
	return looked(t, e, "", nil).Unfinished
}

func TestNewNeedsEveryPort(t *testing.T) {
	e := handofffixture.Start(t)
	whole := observationcap.Deps{
		Origin:   e.Grant.Origin,
		Journal:  e.Records,
		Lifetime: e.Served,
		Access:   e.Access,
		Grants:   e.Saved,
		Clock:    e,
	}
	if c, err := observationcap.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*observationcap.Deps){
		"origin": func(d *observationcap.Deps) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"journal":  func(d *observationcap.Deps) { d.Journal = nil },
		"lifetime": func(d *observationcap.Deps) { d.Lifetime = nil },
		"access":   func(d *observationcap.Deps) { d.Access = nil },
		"grants":   func(d *observationcap.Deps) { d.Grants = nil },
		"clock":    func(d *observationcap.Deps) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if c, err := observationcap.New(d); c != nil || err != domain.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
