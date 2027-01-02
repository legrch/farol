package intent

import (
	"context"
	"errors"
	"sync"
	"testing"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// facadeDouble is a labelled contract double of the published Facade. Its
// capabilities are empty values: they carry no live owner.
type facadeDouble struct {
	admit     error
	promote   error
	withdraw  error
	absent    bool
	admitted  conversationpeer.Binding
	digest    string
	input     conversationpeer.Input
	owner     *conversationpeer.ReadIntent
	promoted  *conversationpeer.ReadIntent
	authorize conversationpeer.SendAuthorization
	handle    *conversationpeer.Handle
	// held answers that many stages before the ordinary reply, in order.
	held   []error
	stages int
}

func (f *facadeDouble) AdmitReadIntent(_ context.Context, b conversationpeer.Binding, digest string) (*conversationpeer.ReadIntent, error) {
	f.admitted, f.digest = b, digest
	if f.admit != nil || f.absent {
		return nil, f.admit
	}
	f.owner = &conversationpeer.ReadIntent{}
	return f.owner, nil
}
func (f *facadeDouble) StageReadIntent(_ context.Context, owner *conversationpeer.ReadIntent, in conversationpeer.Input, authorize conversationpeer.SendAuthorization) (*conversationpeer.Handle, error) {
	f.promoted, f.input, f.authorize = owner, in, authorize
	f.stages++
	if len(f.held) > 0 {
		held := f.held[0]
		f.held = f.held[1:]
		return nil, held
	}
	if f.promote != nil || f.absent {
		return nil, f.promote
	}
	f.handle = &conversationpeer.Handle{}
	return f.handle, nil
}
func (f *facadeDouble) WithdrawReadIntent(_ context.Context, owner *conversationpeer.ReadIntent) error {
	f.promoted = owner
	return f.withdraw
}

var binding = intent.Binding{
	ProfileID:         "profile",
	BackendGeneration: "backend",
	OwnerID:           "owner",
	SessionID:         "session",
	TaskID:            "task",
	TaskEpoch:         1,
	ParticipantID:     "participant",
	TurnID:            "turn",
	OperationID:       "operation",
	TurnGeneration:    2,
}

var chatForm = conversationpeer.Binding{
	ProfileID:         "profile",
	BackendGeneration: "backend",
	OwnerID:           "owner",
	SessionID:         "session",
	TaskID:            "task",
	TaskEpoch:         1,
	ParticipantID:     "participant",
	TurnID:            "turn",
	OperationID:       "operation",
	TurnGeneration:    2,
}

func gate() conversationpeer.AccountGate { return &sync.Mutex{} }

func TestAdmitKeepsTheExactOwnerOfThePublishedFacade(t *testing.T) {
	ctx := context.Background()
	facade := &facadeDouble{}
	chat := New(nil, nil, gate)
	chat.facade = facade
	got, err := chat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  "digest",
	})
	if err != nil || facade.admitted != chatForm || facade.digest != "digest" {
		t.Fatal(err, facade.admitted)
	}
	if current, err := got.Current(); current != nil || err == nil {
		t.Fatal("an empty capability became a current admission", current, err)
	}
	if err := got.Withdraw(ctx); err != nil || facade.promoted != facade.owner {
		t.Fatal("another owner withdrawn", err)
	}
	failure := errors.New("chat")
	for _, c := range []facadeDouble{{admit: failure}, {absent: true}} {
		chat.facade = &c
		if got, err := chat.Admit(ctx, peerport.AdmitParams{
			Binding: binding,
			Digest:  "digest",
		}); got != nil || err != c.admit {
			t.Fatal(got, err)
		}
	}
}

func TestPortBindingKeepsEveryField(t *testing.T) {
	if chatBinding(binding) != chatForm || portBinding(chatForm) != binding {
		t.Fatal("binding changed")
	}
}

type retainedTurn struct {
	id     string
	given  conversationpeer.Binding
	live   *conversationpeer.Handle
	before func(context.Context) error
	err    error
}

func (r *retainedTurn) Retain(_ context.Context, id string, binding conversationpeer.Binding, live *conversationpeer.Handle, before func(context.Context) error) error {
	r.id, r.given, r.live, r.before = id, binding, live, before
	return r.err
}

func TestRegisterReportsTheIdentityChatKept(t *testing.T) {
	turns := new(retainedTurn)
	live := new(conversationpeer.Handle)
	refused := errors.New("publication withdrawn")
	err := Register(turns)(t.Context(), "turn", conversationpeer.Binding{TurnGeneration: 2}, live, func(context.Context) error { return refused })
	if err != nil || turns.id != "turn" || turns.given.TurnGeneration != 2 || turns.live != live || turns.before(t.Context()) != refused {
		t.Fatal(turns.id, turns.given, turns.live)
	}
}

func TestRegisterPropagatesRefusal(t *testing.T) {
	refused := errors.New("retention refused")
	err := Register(&retainedTurn{err: refused})(t.Context(), "turn", conversationpeer.Binding{}, nil, nil)
	if err != refused {
		t.Fatal(err)
	}
}
