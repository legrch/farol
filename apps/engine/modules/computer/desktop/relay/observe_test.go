package relay

import (
	"context"
	"errors"
	"strings"
	"testing"

	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestObserveMapsTheRetainedAttempt(t *testing.T) {
	var failure error
	crossed := false
	o := &owner{observe: func(q relaysvc.ObserveQuery) (*relaysvc.ObserveResult, error) {
		if q.Handle != "handle" || q.CallID != "call" {
			t.Error(q)
		}
		if failure != nil {
			return nil, failure
		}
		attempted, answered := written(mutationct.Write{RelativePath: "note.md", Content: "test"})
		answered.Response.Publication = "memory_only"
		if crossed {
			answered.Response.CallID = "other"
		}
		return &relaysvc.ObserveResult{Operation: attempted, Outcome: answered}, nil
	}}
	a := New(o, host)
	in := wire.ChatComputerMutationRead{HandleId: "handle", CallId: "call"}
	out, err := a.Observe(context.Background(), in)
	if err != nil || out.HandleId != "handle" || out.CallId != "call" || out.Result.Publication != "memory_only" || out.Result.OperationId != "operation" {
		t.Fatal(out, err)
	}
	method := a.Methods()["chat.computer.mutation.read"]
	if result, err := method.Handle(context.Background(), request("", in)); err != nil || result.Status != "ok" {
		t.Fatal(result, err)
	}
	calls := o.calls
	if result, err := method.Handle(context.Background(), request("new-effect", in)); err != nil || result.Status == "ok" || o.calls != calls {
		t.Fatal("observation took an operation", result, err)
	}
	crossed = true
	if out, err := a.Observe(context.Background(), in); out != nil || err == nil || err.Error() != "chat_computer_mutation_result_crossed" {
		t.Fatal(out, err)
	}
	failure = errors.New("unavailable")
	if _, err := method.Handle(context.Background(), request("", in)); err != failure {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	calls = o.calls
	for _, err := range []error{second(a.Observe(cancelled, in)), second(a.Observe(nil, in)), second(a.Observe(context.Background(), wire.ChatComputerMutationRead{})), second(New(nil, host).Observe(context.Background(), in))} {
		if err == nil || !strings.HasPrefix(err.Error(), "COMPUTER_INVALID_REQUEST") {
			t.Fatal(err)
		}
	}
	if o.calls != calls {
		t.Fatal("reached the owner")
	}
}

func second[T any](_ T, err error) error { return err }
