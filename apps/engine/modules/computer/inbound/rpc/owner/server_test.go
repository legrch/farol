package owner

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	systemclock "github.com/legrch/farol/pkg/clock"

	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type commands struct {
	rows    []process.OwnedCommand
	stopped capabilityport.StopOwnedParams
	err     error
}

func (c *commands) Owned() ([]process.OwnedCommand, error) {
	return c.rows, c.err
}

func (c *commands) StopOwned(_ context.Context, params capabilityport.StopOwnedParams) (bool, error) {
	c.stopped = params
	return true, c.err
}

func serve(c *commands) *Server {
	return New(ownersvc.New(ownersvc.Deps{
		Commands:  c,
		Deadlines: systemclock.System{},
	}))
}

func ownerMethods(t *testing.T, c *commands) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	serve(c).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.OwnerServiceListProcedure, computerv1connect.OwnerServiceStopProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func TestServerOpensOnlyOwnerCallsAndClassifiesFailures(t *testing.T) {
	c := &commands{err: &domain.ProcessFailure{Code: "PROCESS_UNAVAILABLE"}}
	methods := ownerMethods(t, c)
	list, stop := methods["computer.owner.list"], methods["computer.owner.stop"]
	if len(methods) != 2 || !list.Shared || !stop.Concurrent {
		t.Fatal(methods)
	}
	out, err := stop.Handle(t.Context(), envelope.Request{
		RequestID:   "request",
		OperationID: "press",
		Body:        []byte(`{"commandId":"original"}`),
	})
	if err != nil || out.Status != "refused" || out.Code != "PROCESS_UNAVAILABLE" || c.stopped.OperationID != "original" {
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

func TestOwnerWireKeepsOriginalBytesAndQualifiesLocalStops(t *testing.T) {
	row := process.OwnedCommand{
		Client:      identity.ChatGPT,
		OperationID: "original",
		StartedAt:   42,
		State:       process.OwnedRunning,
		CanStop:     true,
	}
	c := &commands{rows: []process.OwnedCommand{row}}
	methods := ownerMethods(t, c)
	list := methods["computer.owner.list"]
	stop := methods["computer.owner.stop"]
	out, err := list.Handle(t.Context(), envelope.Request{
		RequestID: "list",
		Body:      []byte("{}"),
	})
	if err != nil || string(out.Data) != `{"commands":[{"commandId":"original","startedAt":"42","state":"running","canStop":true}],"more":false}` {
		t.Fatal(out, err)
	}
	press := envelope.Request{
		RequestID:   "request",
		OperationID: "press",
		Body:        []byte(`{"commandId":"original"}`),
	}
	out, err = stop.Handle(t.Context(), press)
	if err != nil || string(out.Data) != `{"commandId":"original","ended":true}` || c.stopped.OperationID != "original" || c.stopped.Client != identity.ChatGPT {
		t.Fatal(out, err)
	}
	c.stopped = capabilityport.StopOwnedParams{}
	press.Body = []byte(`{"commandId":"original","client":"claude-local"}`)
	out, err = stop.Handle(t.Context(), press)
	if err != nil || string(out.Data) != `{"commandId":"original","ended":true,"client":"claude-local"}` || c.stopped.OperationID != "original" || c.stopped.Client != identity.ClaudeLocal {
		t.Fatal(out, err)
	}
}
