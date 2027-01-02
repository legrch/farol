package model

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"

	"github.com/legrch/netgex/rpc"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type owner struct {
	calls int
}

func (o *owner) Rollback(context.Context, modelsvc.RollbackCommand) (*modelsvc.RollbackResult, error) {
	o.calls++
	return &modelsvc.RollbackResult{
		Status:    "done",
		Selection: true,
	}, nil
}

func TestEmptyEffect(t *testing.T) {
	server := connect.NewServer()
	var service owner
	New(&service).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, taskv1connect.ModelServiceRollbackProcedure)
	if err != nil {
		t.Fatal(err)
	}
	spent := ""
	claim := func(id string) error {
		if id == spent {
			return fence.ErrReused
		}
		spent = id
		return nil
	}
	const name = "task.model.rollback"
	method := Methods(opened, claim)[name]
	if !wire.RequiresOperationID(name) || !method.Concurrent {
		t.Fatal("missing effect fence")
	}
	for _, tc := range []struct {
		id     string
		body   string
		status string
	}{
		{"", "{}", "refused"}, {"path", `{"path":"/other"}`, "refused"}, {"first", "{}", "ok"}, {"first", "{}", "unknown"},
	} {
		got, err := method.Handle(t.Context(), envelope.Request{
			OperationID: tc.id,
			Body:        json.RawMessage(tc.body),
		})
		if err != nil || got == nil || got.Status != tc.status {
			t.Fatalf("%s: %+v %v", tc.body, got, err)
		}
		if got.Status == "ok" && wire.Validate("TaskModelRolledBack", got.Data) != nil {
			t.Fatalf("invalid receipt %s", got.Data)
		}
	}
	if service.calls != 1 {
		t.Fatal(service.calls)
	}
	lost := errors.New("lost")
	if out, err := unanswered(lost); out != nil || err != lost {
		t.Fatal(out, err)
	}
}
