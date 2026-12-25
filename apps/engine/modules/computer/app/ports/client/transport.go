package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ConnectorTransport is the socket endpoint one connector Open starts. The
// endpoint of a failed start is still a transport: its Endpoint is the zero
// endpoint, it serves nothing, its Close settles whatever the start left, and
// its PublishLaunch refuses. A repeated Close asks nothing of the endpoint again: it awaits the
// one close and answers how that went. PublishLaunch hands the one original
// launch publication to the endpoint and returns the published file and its
// digest; a failure after the endpoint was published is an unknown outcome for
// the caller. Retire removes the files of a closed endpoint; its caller has
// proven that nobody reads them again, and what cannot be removed stays.
type ConnectorTransport interface {
	Endpoint() connector.Endpoint
	Close(context.Context) error
	Retire()
	PublishLaunch(context.Context, []byte) (string, string, error)
}
