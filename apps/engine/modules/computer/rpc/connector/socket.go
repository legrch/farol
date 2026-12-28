package connector

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/socket"
)

// ErrUnavailable is every refusal of a connector's endpoint.
var ErrUnavailable = errors.New("COMPUTER_CONNECTOR_UNAVAILABLE")

// socketOf is what the connector decides about the listener of one binding: its
// names, the shape of its endpoint and of the hello, and its refusal.
func socketOf(binding wire.ComputerConnectorBinding) socket.Endpoint {
	return socket.Endpoint{
		BuildID: binding.BuildId, ProfileID: binding.ProfileId, Generation: binding.BackendGeneration,
		Root: "farol-mcp-", Socket: "computer.sock", Launch: "computer-go-launch.json",
		Valid: func(path, token string) bool {
			return envelope.ValidateValue("ComputerConnectorEndpoint", wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: path, Token: token}) == nil
		},
		Greet: func(raw []byte) (string, []byte, bool) {
			var hello wire.ComputerConnectorHello
			if wire.Validate("ComputerConnectorHello", raw) != nil || json.Unmarshal(raw, &hello) != nil || hello.Binding != binding {
				return "", nil, false
			}
			reply, err := json.Marshal(binding)
			return hello.Token, reply, err == nil
		},
		Unavailable: ErrUnavailable,
	}
}

// Listen starts connector endpoints that serve published methods alone, each
// connection as members makes it; nil serves every connection the same.
func Listen(published socket.Published, members socket.Sessions) func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error) {
	return func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (client.ConnectorTransport, error) {
		listener, err := socket.Listen(ctx, socketOf(binding), published, methods, members)
		return Listener{binding: bindingFromWire(binding), listener: listener}, err
	}
}

func bindingFromWire(b wire.ComputerConnectorBinding) domain.Binding {
	return domain.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration}
}

// Listener presents the shared listener as a domain endpoint. It wraps a nil
// listener too, so the endpoint of a failed start still answers.
type Listener struct {
	binding  domain.Binding
	listener *socket.Listener
}

// Endpoint of a failed start is the zero endpoint, which no Open accepts.
func (l Listener) Endpoint() domain.Endpoint {
	if l.listener == nil {
		return domain.Endpoint{}
	}
	path, token := l.listener.Address()
	return domain.Endpoint{Binding: l.binding, SocketPath: path, Token: token}
}

// Close of a failed start has nothing to settle and says so.
func (l Listener) Close(ctx context.Context) error {
	if l.listener == nil {
		return ErrUnavailable
	}
	return l.listener.Close(ctx)
}

// Retire removes a closed listener's private files.
func (l Listener) Retire() { l.listener.Retire() }

// PublishLaunch hands the one original launch publication to the wrapped
// listener. A failed start has no listener and refuses it.
func (l Listener) PublishLaunch(ctx context.Context, data []byte) (string, string, error) {
	if l.listener == nil {
		return "", "", ErrUnavailable
	}
	return l.listener.PublishLaunch(ctx, data)
}

// IDs mints the fresh identifiers of an Open.
type IDs struct{}

// NewID is one host-protocol identifier.
func (IDs) NewID() (string, error) { return envelope.NewID() }
