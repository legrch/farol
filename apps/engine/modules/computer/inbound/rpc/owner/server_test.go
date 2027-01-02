package owner

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type commands struct {
	rows    []process.OwnedCommand
	stopped string
	err     error
}

func (c *commands) Owned() ([]process.OwnedCommand, error) { return c.rows, c.err }
func (c *commands) StopOwned(_ context.Context, id string) (bool, error) {
	c.stopped = id
	return true, c.err
}

func serve(c *commands) *Server {
	return New(ownersvc.New(ownersvc.Deps{
		Commands:    c,
		Valid:       envelope.ValidID,
		WithTimeout: context.WithTimeout,
	}))
}

func TestServerOpensOnlyOwnerCallsAndClassifiesFailures(t *testing.T) {
	c := &commands{err: &domain.ProcessFailure{Code: "PROCESS_UNAVAILABLE"}}
	server := connect.NewServer()
	serve(c).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.OwnerServiceListProcedure, computerv1connect.OwnerServiceStopProcedure)
	if err != nil {
		t.Fatal(err)
	}
	methods := Methods(opened)
	list, stop := methods["computer.owner.list"], methods["computer.owner.stop"]
	if len(methods) != 2 || !list.Shared || !stop.Concurrent {
		t.Fatal(methods)
	}
	out, err := stop.Handle(t.Context(), envelope.Request{
		RequestID:   "request",
		OperationID: "press",
		Body:        []byte(`{"commandId":"original"}`),
	})
	if err != nil || out.Status != "refused" || out.Code != "PROCESS_UNAVAILABLE" || c.stopped != "original" {
		t.Fatal(out, err)
	}
	c.err = &domain.ProcessFailure{
		Code:    "PROCESS_OUTCOME_UNKNOWN",
		Unknown: true,
	}
	out, err = list.Handle(t.Context(), envelope.Request{
		RequestID: "request",
		Body:      []byte("{}"),
	})
	if err != nil || out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal(out, err)
	}
}
