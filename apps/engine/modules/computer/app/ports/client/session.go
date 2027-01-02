package client

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// ErrNoLaunch means the local client has no launch it may use.
var ErrNoLaunch = errors.New("no local launch is available")

// MemberEntry is how a process that serves a connector reaches it: the launch
// file the engine published and one connection to the endpoint it names.
//
// Every error of MemberEntry and Member is classified by failure.Of, and none
// of them carries the endpoint's token. Refused and Unavailable mean that
// nothing was done; anything else is Unknown.
type MemberEntry interface {
	// Load reads one launch file. It refuses a file that is not private to this
	// user or not of the closed shape.
	Load(file string) (MemberLaunch, error)
	// Open makes one connection and its handshake. There is no reconnect.
	Open(context.Context, connector.Endpoint) (Member, error)
}

// MemberLaunch is one accepted launch file.
type MemberLaunch struct {
	// Client is chosen by the trusted opener. Zero uses the command default.
	Client        identity.Client
	Opened        connector.Opened
	LifecycleRoot string
	// SHA256 is the digest of the file's bytes, with which the member joins.
	SHA256 string
}

// Member is one connector connection as a member of the launch root.
//
// A call is Unknown from the moment its first byte may have been written: a
// context that ends before that refuses it, after that leaves it Unknown. No
// call is ever sent twice.
type Member interface {
	// Join is the first call of the connection.
	Join(ctx context.Context, digest string) error
	// Observe waits, as long as the engine holds it, to hear of a Stop. asked
	// is called when the question is out, and not where it never got out.
	Observe(ctx context.Context, asked func()) (stopping bool, err error)
	// Call asks one method. A nil error means that the engine answered; the
	// answer carries what it said, which may itself be a refusal or unknown.
	Call(context.Context, MemberCall) (MemberAnswer, error)
	// Leave is the last call of the connection, sent once; only a leave that the
	// engine refused as COMPUTER_MCP_MEMBER_BUSY may be sent again. It waits
	// until every call sent before it is answered. effectsUnresolved is also
	// taken as true when an effect of this connection has no known outcome;
	// unresolved is what the engine was told.
	Leave(ctx context.Context, effectsUnresolved bool) (unresolved bool, err error)
	// Capabilities are the methods the engine said it serves on this connection.
	Capabilities() []string
	// Done is closed when the connection has ended, for whatever reason, and
	// before any call hears of it.
	Done() <-chan struct{}
	// Close ends the connection and leaves every unanswered call Unknown. It
	// cancels nothing that the engine already does.
	Close() error
}

// MemberCall is one method and its body. OperationID names an effect and is
// empty for every other method.
type MemberCall struct {
	Method      string
	OperationID string
	Body        []byte
	// Withdrawn, where set and closed, withdraws a request that was not written
	// yet: it is refused as cancelled. It has no effect afterwards.
	Withdrawn <-chan struct{}
	// After, where set, holds the request back until it is closed, for no longer
	// than a request waits for one that is being written.
	After <-chan struct{}
	// Placed, where set, is called when the request has its place: whatever is
	// asked from then on reaches the engine after it. It must not wait or use the
	// connection. A request that is not sent has none.
	Placed func()
	// Arrived, where set, is called when the outcome of a request that was sent
	// is here: for one request after the other, in the order the outcomes came,
	// and before its Call returns. It must not wait or use the connection.
	Arrived func()
}

// MemberAnswer is what the engine answered. Status is ok, unavailable,
// unsupported, refused or unknown.
type MemberAnswer struct {
	Status              string
	Code                string
	RefusalReason       string
	NativeRefusalReason string
	Data                []byte
}
