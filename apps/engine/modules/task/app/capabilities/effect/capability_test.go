// These tests ask the capability as a service does, over the fixture's run.
package effect_test

import (
	"context"
	"testing"

	effectcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/tests/support/handofffixture"
)

type engine struct {
	*handofffixture.Engine
}

func start(t *testing.T) *engine { t.Helper(); return &engine{handofffixture.Start(t)} }
func (e *engine) run(g capabilityport.HandoffGrant) *engine {
	e.T.Helper()
	return &engine{e.Engine.Run(g)}
}
func (e *engine) restart() *engine { e.T.Helper(); return &engine{e.Engine.Restart()} }

// told is what the capability answered one call.
type told struct {
	TaskID  string
	Receipt task.Receipt
	Ended   bool
}

type oneCall struct {
	effects capabilityport.HandoffEffects
	by      capabilityport.HandoffParty
}

func (e *engine) call(caller capabilityport.HandoffCaller) oneCall {
	return oneCall{e.Effects, e.Party(caller)}
}

func (c oneCall) Create(ctx context.Context, creation capabilityport.HandoffCreation) (*told, error) {
	created, err := c.effects.Create(ctx, capabilityport.CreateParams{
		Party:    c.by,
		Creation: creation,
	})
	if err != nil {
		return nil, err
	}
	taskID, receipt := created.TaskID, created.Receipt
	return &told{
		TaskID:  taskID,
		Receipt: receipt,
	}, nil
}
func (c oneCall) Message(ctx context.Context, sent capabilityport.HandoffEffect) (*told, error) {
	receipt, err := c.effects.Follow(ctx, capabilityport.FollowParams{
		Party:  c.by,
		Effect: sent,
	})
	if err != nil {
		return nil, err
	}
	return &told{
		TaskID:  sent.TaskID,
		Receipt: receipt,
	}, nil
}
func (c oneCall) Continue(ctx context.Context, sent capabilityport.HandoffEffect) (*told, error) {
	sent.Action = task.Continue
	return c.Message(ctx, sent)
}
func (c oneCall) Stop(ctx context.Context, sent capabilityport.HandoffEffect) (*told, error) {
	stopped, err := c.effects.Stop(ctx, capabilityport.StopParams{
		Party:  c.by,
		Effect: sent,
	})
	if err != nil {
		return nil, err
	}
	return &told{
		TaskID:  sent.TaskID,
		Receipt: stopped.Receipt,
		Ended:   stopped.Ended,
	}, nil
}

func creating(operation string) capabilityport.HandoffCreation {
	return handofffixture.Creating(operation)
}
func following(taskID, dispatchID, operation string) capabilityport.HandoffEffect {
	return handofffixture.Following(task.Message, taskID, dispatchID, operation)
}
func stopping(taskID, dispatchID, operation string) capabilityport.HandoffEffect {
	return handofffixture.Stopping(taskID, dispatchID, operation)
}

func (*engine) Launched() {}

func TestNewNeedsEveryPort(t *testing.T) {
	e := start(t)
	whole := effectcap.Deps{
		Origin:      e.Grant.Origin,
		Journal:     e.Records,
		Lifetime:    e.Served,
		Access:      e.Access,
		Observation: e.Observation,
		Revisions:   e,
		IDs:         id.Random{},
		Clock:       e,
		Budget:      handofffixture.Deadlines(),
		Launches:    e,
		Projects:    e.Agency,
	}
	if c, err := effectcap.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*effectcap.Deps){
		"origin": func(d *effectcap.Deps) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"projects":    func(d *effectcap.Deps) { d.Projects = nil },
		"journal":     func(d *effectcap.Deps) { d.Journal = nil },
		"lifetime":    func(d *effectcap.Deps) { d.Lifetime = nil },
		"access":      func(d *effectcap.Deps) { d.Access = nil },
		"observation": func(d *effectcap.Deps) { d.Observation = nil },
		"revisions":   func(d *effectcap.Deps) { d.Revisions = nil },
		"ids":         func(d *effectcap.Deps) { d.IDs = nil },
		"clock":       func(d *effectcap.Deps) { d.Clock = nil },
		"budget":      func(d *effectcap.Deps) { d.Budget = nil },
		"launched":    func(d *effectcap.Deps) { d.Launches = nil },
	} {
		d := whole
		missing(&d)
		if c, err := effectcap.New(d); c != nil || err != domain.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
