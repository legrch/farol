package intent

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// facadeDouble is a labelled contract double of the published Facade. Its
// capabilities are empty values: they carry no live owner.
type facadeDouble struct {
	admit, promote, withdraw error
	absent                   bool
	admitted                 conversation.Binding
	digest                   string
	input                    conversation.Input
	owner, promoted          *conversation.ReadIntent
	authorize                conversation.SendAuthorization
	handle                   *conversation.Handle
	// held answers that many stages before the ordinary reply, in order.
	held   []error
	stages int
}

func (f *facadeDouble) AdmitReadIntent(_ context.Context, b conversation.Binding, digest string) (*conversation.ReadIntent, error) {
	f.admitted, f.digest = b, digest
	if f.admit != nil || f.absent {
		return nil, f.admit
	}
	f.owner = &conversation.ReadIntent{}
	return f.owner, nil
}
func (f *facadeDouble) StageReadIntent(_ context.Context, owner *conversation.ReadIntent, in conversation.Input, authorize conversation.SendAuthorization) (*conversation.Handle, error) {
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
	f.handle = &conversation.Handle{}
	return f.handle, nil
}
func (f *facadeDouble) WithdrawReadIntent(_ context.Context, owner *conversation.ReadIntent) error {
	f.promoted = owner
	return f.withdraw
}

var binding = peer.IntentBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}

var chatForm = conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}

func gate() conversation.AccountGate { return &sync.Mutex{} }

func TestAdmitKeepsTheExactOwnerOfThePublishedFacade(t *testing.T) {
	ctx := context.Background()
	facade := &facadeDouble{}
	chat := New(nil, nil, gate)
	chat.facade = facade
	got, err := chat.Admit(ctx, binding, "digest")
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
		if got, err := chat.Admit(ctx, binding, "digest"); got != nil || err != c.admit {
			t.Fatal(got, err)
		}
	}
}

func TestPortBindingKeepsEveryField(t *testing.T) {
	if chatBinding(binding) != chatForm || portBinding(chatForm) != binding {
		t.Fatal("binding changed")
	}
}
