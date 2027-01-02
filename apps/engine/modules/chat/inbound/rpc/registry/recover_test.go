package registry

import (
	"context"
	"errors"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/id"
)

// contexts is a labelled double of what keeps the tasks' conversations.
type contexts struct {
	err error
}

func (c *contexts) Recover(_ context.Context, params capabilityport.RecoverContextParams) (capabilityport.ContextRecovery, error) {
	shown := map[string]conversation.ContextSummary{}
	for _, task := range params.Tasks {
		shown[task] = conversation.ContextSummary{
			Presence: conversation.Reported,
			Epoch:    2,
			Phase:    session.Active,
		}
	}
	return capabilityport.ContextRecovery{
		Restored: true,
		Shown:    shown,
	}, c.err
}

func (c *contexts) Delete(context.Context, string) error { return c.err }

// keeping serves the methods over a registry that has contexts.
func keeping(t *testing.T, kept *contexts) host {
	t.Helper()
	directory := private(t)
	repository, err := registryrepo.New(directory)
	if err != nil {
		t.Fatal(err)
	}
	held, err := leaseclient.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	service := registrysvc.New(registrysvc.Deps{
		Setup:      taskSetup(func(context.Context) bool { return true }),
		Repository: repository,
		Lease:      held,
		Now:        clock.System{}.Now,
		IDs:        identityclient.New(id.Random{}.New),
		Log:        silent{},
		Gate:       &sync.Mutex{},
		Contexts:   kept,
	})
	h := host{t, service, methods(t, service)}
	t.Cleanup(h.stop)
	return h
}

func TestRecoverAnswersTheStateWithTheContexts(t *testing.T) {
	kept := &contexts{}
	h := keeping(t, kept)
	h.refused("task.context.recover", `{}`, "TASK_STATE_UNAVAILABLE")
	h.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	task := h.admit()
	var state wire.TaskRegistryState
	h.ok("task.context.recover", `{}`, "TaskRegistryState", &state)
	if len(state.Tasks) != 1 || state.Tasks[0].TaskId != task || state.Tasks[0].Context == nil || state.Tasks[0].Context.Epoch != "2" {
		t.Fatalf("%+v", state)
	}
	known, turn := h.first()
	h.exact("task.context.recover", `{}`, `{"revision":"2","tasks":[{"taskId":"`+known+`","sessionId":"`+state.Tasks[0].SessionId+`","turnId":"`+turn+
		`","label":"ChatGPT task 1","requestedModel":"Account default","requestedMode":"Account default","hasComputer":false,"pinned":false,"lifecycle":"idle","context":{"epoch":"2","phase":"active"}}]}`)
	kept.err = errors.New("no store")
	h.refused("task.context.recover", `{}`, "TASK_STATE_UNAVAILABLE")
}
