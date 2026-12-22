package boot

import (
	"maps"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/accountapproval"
	"github.com/legrch/farol/modules/chat/app/services/modelselection"
	"github.com/legrch/farol/modules/chat/app/services/start"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/modelruntime"
	"github.com/legrch/farol/modules/chat/infra/responses"
	"github.com/legrch/farol/transport/desktop"
)

// ChatIngress is the desktop surface of one Chat owner: the conversation
// adapter, which owns the handle registry, and the caller-tool ingress over it.
type ChatIngress struct {
	*turndesktop.Ingress
	caller *turndesktop.Caller
}

func NewChatIngress(facade *conversation.Facade, peer wire.Context, owner string) (*ChatIngress, error) {
	starts := start.New(start.Dependencies{
		Resolver: modelselection.Resolver{Digests: intent.SHA256{}},
		Owners:   accountapproval.Owners{Gate: func() chatport.Gate { return gate.New() }},
		Models:   modelruntime.Browser{},
		NewID:    desktop.NewID,
	})
	conversations, err := turndesktop.New(turndesktop.Config{Facade: facade, Peer: peer, Owner: owner, Starts: starts, Clock: browserClock{}})
	if err != nil {
		return nil, err
	}
	return &ChatIngress{Ingress: conversations, caller: turndesktop.NewCaller(conversations, responses.Encode)}, nil
}

// Methods adds the caller-tool methods to the conversation methods.
func (s *ChatIngress) Methods() map[string]desktop.Method {
	methods := s.caller.Methods()
	maps.Copy(methods, s.Ingress.Methods())
	return methods
}
