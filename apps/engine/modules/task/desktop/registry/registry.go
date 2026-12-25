// Package registry is the desktop adapter of the live tasks, the ChatGPT tabs:
// the task.registry.* methods over the one owner of their state. None of them is
// concurrent, so their answers leave in the order of the revisions they carry.
// The desktop app's task owner is their caller.
package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/pkg/envelope"
)

// Methods exposes the owner of the live tasks. Every change answers with the new
// revision and the changed task, or with a closed refusal.
func Methods(service *owner.Service) map[string]envelope.Method {
	return map[string]envelope.Method{
		"task.registry.open":      open(service),
		"task.registry.read":      read(service),
		"task.registry.admit":     admit(service),
		"task.registry.begin":     begin(service),
		"task.registry.launch":    launch(service),
		"task.registry.settle":    settle(service),
		"task.registry.cancel":    cancel(service),
		"task.registry.cancelled": cancelled(service),
		"task.registry.observe":   observe(service),
		"task.registry.edit":      edit(service),
		"task.registry.close":     remove(service),
		"task.registry.drain":     drain(service),
		"task.registry.steps":     judge(service),
	}
}

// effect is a method that may change the state. It carries an operation
// identity, which nothing here deduplicates: a lost answer is never resent. The
// body is strict JSON of the closed wire shape before it is decoded.
func effect[T any](shape string, handle func(context.Context, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body T
		if r.OperationID == "" || envelope.DecodeBody(r, shape, &body) != nil {
			return envelope.InvalidRequest()
		}
		return handle(ctx, body)
	}}
}
