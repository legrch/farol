// Package envelope is one desktop call and its answer: the request a method
// receives, the outcome it gives, how both are decoded and checked against the
// closed wire, and the sets of methods a composition joins.
package envelope

import (
	"context"
	"encoding/json"
)

// Request belongs to this adapter. Module adapters map it to independent contracts.
type Request struct {
	RequestID   string
	OperationID string
	Body        json.RawMessage
	// Ending is closed when the connection this call came over is being stopped.
	// Only a Settles method is given one.
	Ending <-chan struct{}
}
type Outcome struct {
	NativeRefusalReason string
	// RefusalReason is a closed explanation of a refused Code, never a
	// replacement for it: callers keep the code and its never-retry semantics.
	RefusalReason string
	Status        string
	Code          string
	Data          json.RawMessage
}

// WithRefusalReason attaches a closed explanation, derived from the outcome's
// own code, to a refused outcome only. Any other status, a nil outcome and an
// empty explanation are returned unchanged.
func (o *Outcome) WithRefusalReason(explain func(code string) string) *Outcome {
	if o != nil && o.Status == "refused" && explain != nil {
		if reason := explain(o.Code); reason != "" {
			o.RefusalReason = reason
		}
	}
	return o
}

// Lane is a numbering of its own beside the ordinary one: a read that waits long
// takes the lane's next place, and the calls sent meanwhile keep their sequence.
type Lane struct {
	// Name stands in the request ID, desktop-poll-<Name>:<nonce>:<place>. One
	// method of a server has it.
	Name string
	// Body is the wire shape a request must have to take a place.
	Body string
}

type Method struct {
	// Trusted boot opts in only for handlers that await a reciprocal desktop
	// capability. All existing owners remain serialized by default, and those
	// that wire.AnsweredInOrder names always: New refuses them otherwise, also
	// as Shared.
	Concurrent bool
	// Shared is a read that runs beside the other Shared calls of its
	// connection, up to sharedCalls of them; one past that waits for a place,
	// in the order sent. A call that runs alone, or carries an operation ID,
	// starts after the Shared calls sent before it have ended.
	Shared bool
	// Ahead is a waiting read that no call of its connection holds back: it is
	// served as soon as it arrives, before calls sent earlier that still wait
	// for their turn. In all else it is a Concurrent call. A connection that
	// has one is read beside its calls, so closing it must end a read under
	// way, as it does for a socket.
	Ahead bool
	// Lane is where the desktop also asks for a waiting read, zero for none.
	Lane Lane
	// Settles is a call that may wait long for another program. Once
	// Request.Ending is closed it ends that wait by itself, and a change among
	// them, which carries an operation ID, then answers what is known of it.
	Settles bool
	Handle  func(context.Context, Request) (*Outcome, error)
	// AfterReply is a trusted, nonblocking local delivery notification. True
	// means an OK frame was completely written, not received/acknowledged by
	// the peer or retained durably. It is never called for an uninvoked handler.
	AfterReply func(Request, bool)
	// PeerGone is called once when Serve stops reading the pipe: no request can
	// arrive and no answer the handlers wait for can come. It must not block.
	// Where a method has one, a reply that the closed pipe can no longer take
	// is dropped and is not Serve's failure.
	PeerGone func()
}
