package conversation_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	consentcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	turncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

func sharedTurns(t *testing.T) (*conversationpeer.Server, *served, *conversationpeer.Turns, *tab, conversationpeer.Input) {
	t.Helper()
	_, _, input := fixture(t)
	b := &tab{}
	s, err := lifecyclecap.New(context.Background(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          &trail{},
		Browser:          b,
		Results:          &results{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	facade, service, turns := turnsOver(t, s)
	return facade, service, turns, b, input
}

type observedTurns interface {
	AcknowledgeTurn(context.Context, turnsvc.AcknowledgeTurnCommand) error
	AcknowledgeFrame(context.Context, turnsvc.AcknowledgeFrameCommand) (*turnsvc.AcknowledgeFrameResult, error)
	CreateTurn(context.Context, turnsvc.CreateTurnCommand) (*turnsvc.CreateTurnResult, error)
	ObserveTurn(context.Context, turnsvc.ObserveTurnCommand) error
	ReadTurn(context.Context, turnsvc.ReadTurnQuery) (*turnsvc.ReadTurnResult, error)
	ReadEvents(context.Context, turnsvc.ReadEventsQuery) (*turnsvc.ReadEventsResult, error)
	ReadTurnState(context.Context, turnsvc.ReadTurnStateQuery) (*turnsvc.ReadTurnStateResult, error)
}

type served struct {
	observedTurns
	live *turncap.Capability
}

// turnsOver is the facade and the service of the live turns of one Chat owner.
func turnsOver(t *testing.T, s *lifecyclecap.Capability) (*conversationpeer.Server, *served, *conversationpeer.Turns) {
	t.Helper()
	live, err := turncap.New(turncap.Deps{
		Conversations:     s,
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		Resolver:          selectioncap.New(),
		Owners:            approvalcap.Owners{},
		Consent:           consentcap.New(modelclient.Client{}),
		Clock:             systemclock.System{},
		IDs:               identityclient.New(envelope.NewID),
		Gate:              &sync.Mutex{},
		Pages:             &sync.Mutex{},
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := turnsvc.New(turnsvc.Deps{Turns: live})
	if err != nil {
		t.Fatal(err)
	}
	return conversationpeer.New(s), &served{
		observedTurns: service,
		live:          live,
	}, conversationpeer.NewTurns(live)
}

func mustPromote(t *testing.T, f *conversationpeer.Server, input conversationpeer.Input) *conversationpeer.Handle {
	t.Helper()
	ctx := context.Background()
	admitted, err := f.AdmitReadIntent(ctx, input.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	live, err := promote(ctx, f, admitted, input)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

func mustRetain(t *testing.T, turns *conversationpeer.Turns, id string, binding conversationpeer.Binding, live *conversationpeer.Handle, before func(context.Context) error) {
	t.Helper()
	if err := turns.Retain(context.Background(), id, binding, live, before); err != nil {
		t.Fatal(err)
	}
}

// A turn that the facade admitted is sent by the registry's owner, after its
// check.
func TestARetainedTurnIsTheOneTheRegistrySends(t *testing.T) {
	facade, service, turns, b, input := sharedTurns(t)
	ctx := context.Background()
	live := mustPromote(t, facade, input)
	checked := 0
	mustRetain(t, turns, "handle", input.Binding, live, func(context.Context) error { checked++; return nil })
	if _, err := service.live.Send(ctx, "handle"); err != nil || checked != 1 || b.sends != 1 {
		t.Fatal(err, checked, b.sends)
	}
}

func TestAnUnknownOrAbsentTurnIsRefused(t *testing.T) {
	_, service, turns, _, input := sharedTurns(t)
	ctx := context.Background()
	if _, err := service.ReadTurnState(ctx, turnsvc.ReadTurnStateQuery{Handle: "none"}); err == nil || err.Error() != "chat_handle_refused" {
		t.Fatal(err)
	}
	for _, absent := range []*conversationpeer.Handle{nil, {}} {
		if err := turns.Retain(ctx, "absent", input.Binding, absent, nil); err != capabilityport.ErrHandleRefused {
			t.Fatal(err)
		}
		if _, err := service.ReadTurnState(ctx, turnsvc.ReadTurnStateQuery{Handle: "absent"}); err != capabilityport.ErrHandleRefused {
			t.Fatal(err)
		}
	}
}

func TestCrossedConversationCannotPublishOrReplaceATurn(t *testing.T) {
	facade, service, turns, browser, input := sharedTurns(t)
	ctx := context.Background()
	other := input
	other.Binding.TaskID, other.Binding.TurnID, other.Binding.OperationID = "task-b", "turn-b", "operation-b"
	b := mustPromote(t, facade, other)
	a := mustPromote(t, facade, input)
	mustRetain(t, turns, "original", input.Binding, a, nil)
	for _, id := range []string{"original", "crossed"} {
		if err := turns.Retain(ctx, id, input.Binding, b, nil); err != capabilityport.ErrHandleRefused {
			t.Error("crossed registration succeeded", id)
		}
	}
	if got, err := service.ReadTurnState(ctx, turnsvc.ReadTurnStateQuery{Handle: "original"}); err != nil || got.State.Binding.TurnID != input.Binding.TurnID {
		t.Error("original entry lost", got, err)
	}
	if _, err := service.live.Send(ctx, "crossed"); err == nil || browser.sends != 0 {
		t.Error("send reached a conversation", err, browser.sends)
	}
	if frames, err := service.ReadEvents(ctx, turnsvc.ReadEventsQuery{Handle: "crossed"}); err != capabilityport.ErrHandleRefused || frames != nil {
		t.Error("read reached a conversation", frames, err)
	}
	if _, err := service.AcknowledgeFrame(ctx, turnsvc.AcknowledgeFrameCommand{
		Handle:   "crossed",
		Sequence: 1,
	}); err != capabilityport.ErrHandleRefused {
		t.Error("frame acknowledgement reached a conversation", err)
	}
	if err := service.AcknowledgeTurn(ctx, turnsvc.AcknowledgeTurnCommand{
		Handle:   "crossed",
		ResultID: "result",
	}); err != capabilityport.ErrHandleRefused {
		t.Error("result acknowledgement reached a conversation", err)
	}
}
