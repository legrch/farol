package browser

import "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"

type Reply interface{ browserReply() }

type PreparedReply struct {
	Saved     bool
	Readiness string
	Binding   turn.Binding
	Code      string
}

type VerifiedReply struct{ Verification SendVerification }

type SentReply struct {
	Binding                      turn.Binding
	VerificationID, Status, Code string
}

type CancelledReply struct {
	Binding      turn.Binding
	Status, Code string
}

type DisposedReply struct {
	Lease     turn.Reservation
	Confirmed bool
	Code      string
}

func (PreparedReply) browserReply() {}

func (VerifiedReply) browserReply() {}

func (SentReply) browserReply() {}

// The reply to ObserveCommand is the observation page itself. The adapter bounds
// Events before it takes its own copy of them. Root must not mutate a reply
// concurrently with returning it.
func (ObserveResponse) browserReply() {}

func (CancelledReply) browserReply() {}

func (DisposedReply) browserReply() {}
