package turn

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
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
	capability.Turns
	asked []any
	err   error
}

func (o *owner) ask(values ...any) { o.asked = values }

func (o *owner) Create(_ context.Context, asked capability.NewTurn) (string, turn.TurnBinding, error) {
	o.ask("create", asked)
	return "handle", binding, o.err
}

func (o *owner) Start(_ context.Context, asked capability.TurnStart) (*capability.StartedTurn, error) {
	o.ask("start", asked)
	return &capability.StartedTurn{Handle: "handle", Binding: binding}, o.err
}

func (o *owner) Send(_ context.Context, handle string) (bool, error) {
	o.ask("send", handle)
	return true, o.err
}

func (o *owner) Observe(_ context.Context, handle string, deadline uint64) error {
	o.ask("observe", handle, deadline)
	return o.err
}

func (o *owner) Read(_ context.Context, handle string) (turn.TurnBinding, domainconversation.Result, error) {
	o.ask("read", handle)
	return binding, domainconversation.Result{ResultID: "result"}, o.err
}

func (o *owner) ReadEvents(_ context.Context, handle string, after uint64) ([]stream.Frame, error) {
	o.ask("events", handle, after)
	return []stream.Frame{{Sequence: 8}}, o.err
}

func (o *owner) State(_ context.Context, handle string) (turn.TurnBinding, domainconversation.State, error) {
	o.ask("state", handle)
	return binding, domainconversation.State{Phase: "queued"}, o.err
}

func (o *owner) Acknowledge(_ context.Context, handle, result string) error {
	o.ask("acknowledge", handle, result)
	return o.err
}

func (o *owner) AcknowledgeFrame(_ context.Context, handle string, sequence uint64) (stream.AckStatus, error) {
	o.ask("frame", handle, sequence)
	return "taken", o.err
}

// passes holds one use case to its call of the owner: the values arrive, the
// answer comes back, and a failure is returned as it is, without a result.
func passes[R any](t *testing.T, use func(*Service, context.Context) (*R, error), asked []any, want *R) {
	t.Helper()
	o := &owner{}
	s, err := New(Dependencies{Turns: o})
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

func TestAServiceNeedsTheTurns(t *testing.T) {
	if s, err := New(Dependencies{}); s != nil || err != errDependencies {
		t.Fatal(s, err)
	}
}
