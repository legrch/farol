// These tests ask the capability as a service does, over the fixture's run.
package effect_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/tests/support/handofffixture"
)

type engine struct{ *handofffixture.Engine }

func start(t *testing.T) *engine { t.Helper(); return &engine{handofffixture.Start(t)} }
func (e *engine) run(g capability.HandoffGrant) *engine {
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
	effects capability.HandoffEffects
	by      capability.HandoffParty
}

func (e *engine) call(caller capability.HandoffCaller) oneCall {
	return oneCall{e.Effects, e.Party(caller)}
}

func (c oneCall) Create(ctx context.Context, creation capability.HandoffCreation) (*told, error) {
	taskID, receipt, err := c.effects.Create(ctx, c.by, creation)
	if err != nil {
		return nil, err
	}
	return &told{TaskID: taskID, Receipt: receipt}, nil
}
func (c oneCall) Message(ctx context.Context, sent capability.HandoffEffect) (*told, error) {
	receipt, err := c.effects.Follow(ctx, c.by, sent)
	if err != nil {
		return nil, err
	}
	return &told{TaskID: sent.TaskID, Receipt: receipt}, nil
}
func (c oneCall) Continue(ctx context.Context, sent capability.HandoffEffect) (*told, error) {
	sent.Action = task.Continue
	return c.Message(ctx, sent)
}
func (c oneCall) Stop(ctx context.Context, sent capability.HandoffEffect) (*told, error) {
	stopped, err := c.effects.Stop(ctx, c.by, sent)
	if err != nil {
		return nil, err
	}
	return &told{TaskID: sent.TaskID, Receipt: stopped.Receipt, Ended: stopped.Ended}, nil
}

func creating(operation string) capability.HandoffCreation { return handofffixture.Creating(operation) }
func following(taskID, dispatchID, operation string) capability.HandoffEffect {
	return handofffixture.Following(task.Message, taskID, dispatchID, operation)
}
func stopping(taskID, dispatchID, operation string) capability.HandoffEffect {
	return handofffixture.Stopping(taskID, dispatchID, operation)
}

func TestNewNeedsEveryPort(t *testing.T) {
	e := start(t)
	whole := effect.Dependencies{Origin: e.Grant.Origin, Journal: e.Records, Lifetime: e.Served, Access: e.Access, Observation: e.Observation,
		Revisions: e, IDs: id.Random{}, Clock: e, Budget: handofffixture.Deadlines(), Launched: func() {}, Projects: e.Agency, Agents: e.Agency}
	if c, err := effect.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*effect.Dependencies){
		"origin": func(d *effect.Dependencies) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"projects":    func(d *effect.Dependencies) { d.Projects = nil },
		"agents":      func(d *effect.Dependencies) { d.Agents = nil },
		"journal":     func(d *effect.Dependencies) { d.Journal = nil },
		"lifetime":    func(d *effect.Dependencies) { d.Lifetime = nil },
		"access":      func(d *effect.Dependencies) { d.Access = nil },
		"observation": func(d *effect.Dependencies) { d.Observation = nil },
		"revisions":   func(d *effect.Dependencies) { d.Revisions = nil },
		"ids":         func(d *effect.Dependencies) { d.IDs = nil },
		"clock":       func(d *effect.Dependencies) { d.Clock = nil },
		"budget":      func(d *effect.Dependencies) { d.Budget = nil },
		"launched":    func(d *effect.Dependencies) { d.Launched = nil },
	} {
		d := whole
		missing(&d)
		if c, err := effect.New(d); c != nil || err != task.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
