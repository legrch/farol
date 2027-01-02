package session

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// owner records what reached the session.
type owner struct {
	commands    []sessionsvc.CloseCommand
	queries     []sessionsvc.AdmittedQuery
	reads       int
	interrupted bool
	admitted    bool
	err         error
}

func (o *owner) Status(context.Context, sessionsvc.StatusQuery) (*sessionsvc.StatusResult, error) {
	o.reads++
	if o.err != nil {
		return nil, o.err
	}
	return &sessionsvc.StatusResult{Interrupted: o.interrupted}, nil
}

// Close refuses a malformed request, as the session does.
func (o *owner) Close(_ context.Context, cmd sessionsvc.CloseCommand) (*sessionsvc.CloseResult, error) {
	o.commands = append(o.commands, cmd)
	if cmd.Malformed {
		return nil, sessionsvc.Refused
	}
	if o.err != nil {
		return nil, o.err
	}
	return &sessionsvc.CloseResult{}, nil
}

func (o *owner) Admitted(_ context.Context, query sessionsvc.AdmittedQuery) (*sessionsvc.AdmittedResult, error) {
	o.queries = append(o.queries, query)
	return &sessionsvc.AdmittedResult{Admitted: o.admitted}, o.err
}

// served are the methods over o, opened as boot does.
func served(t *testing.T, o *owner) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(o).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.SessionServiceStatusProcedure, chatv1connect.SessionServiceCloseProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened, o)
}

func TestMethodsKeepTheCloseConcurrent(t *testing.T) {
	methods := served(t, &owner{})
	if len(methods) != 2 || methods["core.fresh.status"].Concurrent || !methods["core.fresh.close"].Concurrent {
		t.Fatal("fresh routes", methods)
	}
}

func TestACallerThatLeftDoesNotReachTheSession(t *testing.T) {
	o := &owner{}
	gone, leave := context.WithCancel(t.Context())
	leave()
	out, err := served(t, o)["core.fresh.status"].Handle(gone, envelope.Request{Body: []byte(`{}`)})
	if out != nil || err == nil {
		t.Fatal("status", out, err)
	}
	out, err = served(t, o)["core.fresh.close"].Handle(gone, envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{}`),
	})
	if err != nil || out.Status != "unknown" || out.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("close", out, err)
	}
	if o.reads != 0 || o.commands != nil {
		t.Fatal("a caller that left reached the session", o.reads, o.commands)
	}
}

func TestAdmittedAsksTheSessionAboutTheLifetime(t *testing.T) {
	closed, o := false, &owner{admitted: true}
	admitted := Admitted(o, func() bool { return closed })
	if len(o.queries) != 0 || !admitted() {
		t.Fatal("open session", o.queries)
	}
	closed, o.admitted = true, false
	if admitted() || len(o.queries) != 2 || o.queries[0].Closed || !o.queries[1].Closed {
		t.Fatal("closed lifetime", o.queries)
	}
}
