package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Listening is the listener of one binding's endpoint as its transport asks it.
// That of a failed start has no address and refuses what needs one.
type Listening interface {
	Address() (path, token string)
	Close(context.Context) error
	Retire()
	PublishLaunch(context.Context, []byte) (string, string, error)
}

// Transport presents a listener as the endpoint of its binding.
type Transport struct {
	binding computerwire.Binding
	Listening
}

var _ client.ConnectorTransport = Transport{}

// Transports starts each binding's listener through listen and answers it as
// that binding's transport. The transport of a failed start is answered beside
// the error. M is what the listener serves, which the transport never reads.
func Transports[L Listening, M any](listen func(context.Context, wire.ComputerConnectorBinding, M) (L, error)) func(context.Context, wire.ComputerConnectorBinding, M) (client.ConnectorTransport, error) {
	return func(ctx context.Context, binding wire.ComputerConnectorBinding, methods M) (client.ConnectorTransport, error) {
		listener, err := listen(ctx, binding, methods)
		return transportOf(binding, listener), err
	}
}

// transportOf is the transport of the listener started for binding, also of one
// whose start failed.
func transportOf(binding wire.ComputerConnectorBinding, listening Listening) Transport {
	return Transport{binding: bindingFromWire(binding), Listening: listening}
}

// Endpoint of a failed start is the zero endpoint, which no Open accepts.
func (t Transport) Endpoint() connector.Endpoint {
	path, token := t.Address()
	if path == "" {
		return connector.Endpoint{}
	}
	return connector.Endpoint{Binding: t.binding, SocketPath: path, Token: token}
}
