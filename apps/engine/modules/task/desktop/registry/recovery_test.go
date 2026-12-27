package registry

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
)

// contexts is a labelled double of what keeps the tasks' conversations.
type contexts struct{ err error }

func (c *contexts) Recover(_ context.Context, tasks []string, _ bool) (client.ContextRecovery, error) {
	shown := map[string]registry.ContextSummary{}
	for _, task := range tasks {
		shown[task] = registry.ContextSummary{Presence: registry.Reported, Epoch: 2, Phase: registry.ContextActive}
	}
	return client.ContextRecovery{Restored: true, Shown: shown}, c.err
}

func (c *contexts) Delete(context.Context, string) error { return c.err }

// keeping serves the methods over a registry that has contexts.
func keeping(t *testing.T, kept *contexts) host {
	t.Helper()
	directory := private(t)
	repository, err := registryrepo.New(filepath.Join(directory, "live-tasks"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := lease.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	service := owner.New(owner.Dependencies{Repository: repository, Lease: held, Clock: clock.System{}, IDs: id.Random{},
		Log: silent{}, Gate: &sync.Mutex{}, Contexts: kept})
	h := host{t, service, Methods(service)}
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
	kept.err = errors.New("no store")
	h.refused("task.context.recover", `{}`, "TASK_STATE_UNAVAILABLE")
}

func TestDeleteSaysWhetherTheContextIsGone(t *testing.T) {
	kept := &contexts{}
	h := keeping(t, kept)
	h.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	task := h.admit()
	h.refused("task.context.delete", `{"taskId":"`+task+`"}`, "TASK_OPERATION_IN_PROGRESS")
	for _, want := range []string{"deleted", "failed"} {
		var got wire.TaskContextDeletion
		h.ok("task.context.delete", `{"taskId":"gone"}`, "TaskContextDeletion", &got)
		if got.Status != want {
			t.Fatal(got.Status, want)
		}
		kept.err = errors.New("disk")
	}
	for _, body := range []string{`{}`, `{"taskId":""}`, `{"taskId":"gone","unknown":1}`} {
		h.refused("task.context.delete", body, "invalid_ingress_request")
	}
	if out := h.call("task.context.delete", "", `{"taskId":"gone"}`); out.Code != "invalid_ingress_request" {
		t.Fatal(out.Code)
	}
}
