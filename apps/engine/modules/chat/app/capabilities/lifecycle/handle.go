package lifecycle

import (
	"context"
	"math"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// handle is minted only by this owner's actual successful admission. Its fields
// are private; historical DTOs, body IDs and an unrelated owner cannot forge it.
// The same handle is captured by inbound/peers/admission for every subsequent phase.
type handle struct {
	owner                                          *Capability
	fixed                                          turn.TurnBinding
	digest                                         string
	quiescence                                     turn.QuiescenceEvidence
	ackRevision, settledRevision, releasedRevision uint64
	target                                         conversation.Target
	conversation                                   *liveConversation
	verification                                   browser.SendVerification
	prompt                                         string
	output                                         output.State
	frames                                         *stream.Buffer
	observing                                      bool
	sourceSequence                                 uint64
	closed                                         bool // protected by owner's gate; monotonic membership withdrawal
	retirementCancel                               bool // retirement owns this cancellation's acknowledgement
	readWithdrawal                                 bool // exact bare-read withdrawal intent, never a promoted turn
	readPromoted                                   bool // known promotion receipt; ordinary Create is not promotion replay
	sendAuthorization                              capability.SendAuthorization
	retained                                       *store.RetainReceipt
	staged                                         *stagedConversation // protected by owner's gate
	// Why an admitted conversation turn is not queued: Busy while its creator is
	// still queueing it, then that creator's error. Unavailable again for a turn
	// that left the queue because no browser was given its preparation. Protected
	// by owner's gate.
	unqueued error
	// A later Follow took this never queued turn's place, so it may not be
	// queued any more. Protected by owner's gate.
	replaced bool
}

var _ capability.ReadTurn = (*handle)(nil)

// stagedConversation is a promotion its consumer has not confirmed: the turn is
// still a bare admission, outside the queue, and nothing about it is journaled.
type stagedConversation struct {
	conversation *liveConversation
	digest       string
	frames       *stream.Buffer
}

func (h *handle) Binding() turn.TurnBinding {
	if h == nil {
		return turn.TurnBinding{}
	}
	return h.fixed
}

// WithCurrent only reads live memory under the owner's actual gate. No journal
// read, browser effect or Computer reacquisition occurs at entry or in this path.
func (h *handle) WithCurrent(ctx context.Context, inspect func(*capability.CurrentTurn) error) error {
	if h == nil || h.owner == nil || ctx == nil || inspect == nil {
		return domainlifecycle.Invalid
	}
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	s := h.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	if s.handles[h.fixed.OperationID] != h {
		return domainlifecycle.Mismatch
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return domainlifecycle.Unsettled
	}
	persistence := capability.Committed
	if s.unknown || s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		persistence = capability.UnknownCommit
	} else if s.pending != nil || s.retiring {
		persistence = capability.PendingCommit
	}
	var current *capability.CurrentTurn
	// Unknown and pending closure cannot be converted into settled absence.
	if !h.closed || persistence != capability.Committed || view.Phase == turn.Unknown {
		current = &capability.CurrentTurn{Binding: h.fixed, Turn: view, Persistence: persistence}
	}
	if err := inspect(current); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	return nil
}

// replays reports whether an admission asks for exactly this handle's turn. The
// owner's gate is held.
func (h *handle) replays(binding turn.TurnBinding, digest string, c *liveConversation) bool {
	return h.fixed == binding && h.digest == digest && h.conversation != nil && h.target == c.target &&
		(h.sendAuthorization == nil) == (c.sendAuthorization == nil)
}

// responses writes the answer of this turn into frames.
func (h *handle) responses(frames *stream.Buffer) stream.Responses {
	return stream.Responses{OperationID: h.fixed.OperationID, Model: h.target.Selection.Alias, Buffer: frames, Frame: h.frame}
}

func (h *handle) frame(event stream.ResponseEvent) ([]byte, error) {
	bytes, err := h.owner.deps.Codec.Frame(event)
	if err != nil {
		return nil, domainlifecycle.Invalid
	}
	return bytes, nil
}
