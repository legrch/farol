// Package check is the typed inbound adapter of the explicit connection check:
// the trusted host-pipe operations that claim, prepare, advance and observe one
// owner-clicked attempt. An explicit owner-clicked request is the sole source of
// the connection-check UUID. Every later phase is a separate RPC effect, while
// the original parent identity stays immutable. No RPC takes browser or native
// callbacks under the protected Go Store lock, and none ever Sends.
package check

import (
	"context"

	"connectrpc.com/connect/v2"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the consumer-owned view of the connection-check owner. The owner
// alone selects the original scope and sequences the short Go calls; the
// adapter only decodes the request and shapes the outcome.
type Owner interface {
	Claim(ctx context.Context, id, fingerprint string) (domain.Entry, bool, error)
	Prepare(ctx context.Context, id string, selected connectorsvc.ConnectionCheckSelection) (domain.Entry, string, error)
	Arm(ctx context.Context, id string) (domain.Entry, error)
	RetainSend(ctx context.Context, id string, knownSend bool) (domain.Entry, error)
	Confirm(ctx context.Context, id string) (domain.Entry, domain.AttachmentRecord, error)
	RefuseBeforeDispatch(ctx context.Context, id string) (domain.Entry, error)
	Observe(ctx context.Context, id string) (domain.Entry, error)
	ReceiptAvailable(ctx context.Context, id string) bool
}

// Server holds the one owner of the checks.
type Server struct{ owner Owner }

// New returns the server over owner. A nil owner has no check store behind it,
// so every well-formed request is refused as store-unavailable.
func New(owner Owner) *Server { return &Server{owner} }

// ForOwner returns the server over the concrete owner that boot holds, which is
// a nil pointer until composition assigns it. Storing a nil
// *ConnectionCheckOwner in the Owner interface would make the interface non-nil
// and send the request to a nil owner, so a nil pointer becomes a nil interface
// here and keeps the store-unavailable outcome.
func ForOwner(owner *connectorsvc.ConnectionCheckOwner) *Server {
	if owner == nil {
		return New(nil)
	}
	return New(owner)
}

// ready reports whether an owner stands behind the server.
func (s *Server) ready() bool { return s != nil && s.owner != nil }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterCheckServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. They are served one after
// another. Nothing deduplicates the operation ID of an effect.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.check.claim":   claiming.Effect(refusal),
		"computer.check.prepare": preparing.Effect(refusal),
		"computer.check.advance": advancing.Effect(refusal),
		"computer.check.observe": observing.Read(refusal),
	})
}
