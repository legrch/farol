package turn

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var (
	errOwner = errors.New("owner failed")
	binding  = turn.TurnBinding{TurnID: "turn"}
)

// owner is the live turns as the service asks them. It keeps what it was asked
// and answers every question with its error beside a value.
type owner struct {
	// Retaining is no use case of the service.
	capabilityport.Turns
	asked []any
	err   error
}

func (o *owner) ask(values ...any) { o.asked = values }

func (o *owner) Create(_ context.Context, asked capabilityport.NewTurn) (*capabilityport.CreateResult, error) {
	o.ask("create", asked)
	return &capabilityport.CreateResult{
		Handle:  "handle",
		Binding: binding,
	}, o.err
}

func (o *owner) Start(_ context.Context, asked capabilityport.TurnStart) (*capabilityport.StartedTurn, error) {
	o.ask("start", asked)
	return &capabilityport.StartedTurn{
		Handle:  "handle",
		Binding: binding,
	}, o.err
}

func (o *owner) Send(_ context.Context, handle string) (bool, error) {
	o.ask("send", handle)
	return true, o.err
}

func (o *owner) Observe(_ context.Context, params capabilityport.ObserveParams) error {
	o.ask("observe", params.Handle, params.DeadlineMillis)
	return o.err
}

func (o *owner) Read(_ context.Context, handle string) (*capabilityport.ReadResult, error) {
	o.ask("read", handle)
	return &capabilityport.ReadResult{
		Binding: binding,
		Result:  conversation.Result{ResultID: "result"},
	}, o.err
}

func (o *owner) ReadEvents(_ context.Context, params capabilityport.ReadEventsParams) ([]stream.Frame, error) {
	o.ask("events", params.Handle, params.After)
	return []stream.Frame{{Sequence: 8}}, o.err
}

func (o *owner) State(_ context.Context, handle string) (*capabilityport.StateResult, error) {
	o.ask("state", handle)
	return &capabilityport.StateResult{
		Binding: binding,
		State:   conversation.State{Phase: "queued"},
	}, o.err
}

func (o *owner) Acknowledge(_ context.Context, params capabilityport.AcknowledgeParams) error {
	o.ask("acknowledge", params.Handle, params.ResultID)
	return o.err
}

func (o *owner) AcknowledgeFrame(_ context.Context, params capabilityport.AcknowledgeFrameParams) (stream.AckStatus, error) {
	o.ask("frame", params.Handle, params.Sequence)
	return "taken", o.err
}

// passes holds one use case to its call of the owner: the values arrive, the
// answer comes back, and a failure is returned as it is, without a result.
func passes[R any](t *testing.T, use func(*Service, context.Context) (*R, error), asked []any, want *R) {
	t.Helper()
	o := &owner{}
	s, err := New(Deps{Turns: o})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := use(s, context.Background()); err != nil || !reflect.DeepEqual(out, want) || !reflect.DeepEqual(o.asked, asked) {
		t.Fatal(out, err, o.asked)
	}
	o.err = errOwner
	if out, err := use(s, context.Background()); out != nil || err != errOwner {
		t.Fatal(out, err)
	}
}

func passesError(t *testing.T, use func(*Service, context.Context) error, asked []any) {
	t.Helper()
	o := &owner{}
	s, err := New(Deps{Turns: o})
	if err != nil {
		t.Fatal(err)
	}
	if err := use(s, context.Background()); err != nil || !reflect.DeepEqual(o.asked, asked) {
		t.Fatal(err, o.asked)
	}
	o.err = errOwner
	if err := use(s, context.Background()); err != errOwner {
		t.Fatal(err)
	}
}

func TestAServiceNeedsTheTurns(t *testing.T) {
	if s, err := New(Deps{}); s != nil || err != errDependencies {
		t.Fatal(s, err)
	}
}
