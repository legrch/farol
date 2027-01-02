package connector

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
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

// transport presents a listener as the endpoint of its binding.
type transport struct {
	binding identity.Binding
	Listening
}

var _ clientport.ConnectorTransport = transport{}

// Transports starts each binding's listener through listen and answers it as
// that binding's transport. The transport of a failed start is answered beside
// the error. M is what the listener serves, which the transport never reads.
func Transports[L Listening, M any](listen func(context.Context, wire.ComputerConnectorBinding, M) (L, error)) func(context.Context, wire.ComputerConnectorBinding, M) (clientport.ConnectorTransport, error) {
	return func(ctx context.Context, binding wire.ComputerConnectorBinding, methods M) (clientport.ConnectorTransport, error) {
		listener, err := listen(ctx, binding, methods)
		return transportOf(binding, listener), err
	}
}

// transportOf is the transport of the listener started for binding, also of one
// whose start failed.
func transportOf(binding wire.ComputerConnectorBinding, listening Listening) transport {
	return transport{
		binding:   bindingFromWire(binding),
		Listening: listening,
	}
}

// PublishLaunch preserves the file and digest when the listener reports them beside a failure.
func (t transport) PublishLaunch(ctx context.Context, data []byte) (*clientport.PublishLaunchResult, error) {
	file, digest, err := t.Listening.PublishLaunch(ctx, data)
	if err != nil && file == "" && digest == "" {
		return nil, err
	}
	return &clientport.PublishLaunchResult{
		File:   file,
		Digest: digest,
	}, err
}

// Endpoint of a failed start is the zero endpoint, which no Open accepts.
func (t transport) Endpoint() connector.Endpoint {
	path, token := t.Address()
	if path == "" {
		return connector.Endpoint{}
	}
	return connector.Endpoint{
		Binding:    t.binding,
		SocketPath: path,
		Token:      token,
	}
}
