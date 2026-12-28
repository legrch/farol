package session

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The bounds of the desktop's own requests, and of what is composed beside
// them. A start waits with a context that no cancellation ends, so each call
// bounds itself and has to return when its context ends. The one exception is
// the publication effects gate: no context ends the wait for it, whether
// Publication takes it or the open does.
const (
	publishBound = 5 * time.Second
	openBound    = 5 * time.Second
	closeBound   = 6 * time.Second
	// limitBound is how long a start waits to ask whether the session admits
	// another Open: a repair asks before its halt, and a Stop waits for it.
	limitBound = time.Second
)

// The codes of what was refused before the session was asked, as the desktop's
// host bridge spells them.
const (
	codeBusy        = "connector_host_unavailable"
	codeInvalidOpen = "invalid_connector_open"
	codeRecovery    = "connector_recovery_unavailable"
	codeRefused     = "connector_open_refused_before_publication"
)

// errCloseUnconfirmed answers a close over an open or a close whose outcome is
// unknown: nothing is asked of the session again.
var errCloseUnconfirmed = errors.New("connector_close_unconfirmed")

// errStopAbsent refuses a close under an original stop where no session is
// open: nothing is sent.
var errStopAbsent = errors.New("connector_original_stop_absent")

// StartSessions is the Service's side of a start's session.
type StartSessions interface {
	Open(context.Context, OpenCommand) (*OpenResult, error)
	Close(context.Context, CloseCommand) (*CloseResult, error)
	Settle(context.Context, SettleCommand) (*SettleResult, error)
	OpenLimit(context.Context, OpenLimitQuery) (*OpenLimitResult, error)
}

// Starts is the connector session as an in-process start owns it. It stands
// where the desktop's host bridge stands: it refuses before the session what the
// bridge refuses and keeps what the bridge keeps, so that an open or a close of
// unknown outcome is never asked again. It knows only the sessions it opened
// itself: every open and close of this backend goes through it.
type Starts struct {
	Sessions StartSessions
	// Home supplies the identity and ledger a close records.
	Home client.ConnectorHome
	// Publication is the acknowledged settings publication of one Computer
	// generation.
	Publication func(ctx context.Context, generation uint64) (connector.Publication, error)
	// LifecycleRoot is the folder the launch contract is written for.
	LifecycleRoot string
	// NewID names one close, which the journal of an original stop takes as a UUID
	// alone.
	NewID   func() string
	Digests capability.CloseDigester
	// Unavailable builds the refusal of a close that names nothing the session
	// could close.
	Unavailable func() error
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	// Closes makes a second close wait for the one under way. State guards what
	// follows; it is never held over a call of the session.
	Closes, State client.ConnectorGate

	// pending: an open is being asked. blocked: an open or a close ended unknown,
	// which the owner's Stop alone can settle.
	pending, blocked bool
	current          *connector.Binding
	// closure is the last acknowledged close; one open after it consumes it.
	closure  *connector.CloseReceipt
	consumed bool
	// ended is why the last acknowledged close was asked.
	ended connector.SessionEnd
}

var _ capability.StartSession = (*Starts)(nil)

// unsent is an open that never reached the session: nothing was published, and
// there is no attempt to name.
func unsent(code string) error { return &connector.OpenError{Code: code} }

// Open asks the session once. What the session says published nothing is
// refused as if it was never sent; every other failure of an asked open is
// unknown, whatever class it carries, since a slot may be left behind it.
func (s *Starts) Open(ctx context.Context, in capability.OpenRequest) (capability.Opened, error) {
	s.State.Lock()
	if s.pending || s.blocked || s.current != nil {
		s.State.Unlock()
		return capability.Opened{}, unsent(codeBusy)
	}
	s.pending = true
	s.State.Unlock()
	defer func() {
		s.State.Lock()
		defer s.State.Unlock()
		s.pending = false
	}()

	request, err := s.request(ctx, in)
	if err != nil {
		return capability.Opened{}, err
	}
	bounded, cancel := s.WithTimeout(ctx, openBound)
	defer cancel()
	opened, err := s.Sessions.Open(bounded, request)

	s.State.Lock()
	defer s.State.Unlock()
	var unpublished *Unpublished
	switch {
	case errors.As(err, &unpublished):
		var classified interface{ Code() string }
		if errors.As(unpublished, &classified) {
			return capability.Opened{}, unsent(classified.Code())
		}
		return capability.Opened{}, unsent(codeRefused)
	case err != nil:
		s.blocked = true
		return capability.Opened{}, &connector.OpenError{Code: "connector_open_unconfirmed", Unknown: true}
	case opened.Opened.LaunchFile == nil || opened.Opened.LaunchSHA256 == nil:
		s.blocked = true
		return capability.Opened{}, &connector.OpenError{Code: "connector_launch_unconfirmed", Unknown: true}
	}
	s.current = &opened.Opened.Endpoint.Binding
	return capability.Opened{LaunchFile: *opened.Opened.LaunchFile, LaunchSHA256: *opened.Opened.LaunchSHA256}, nil
}

// LimitReached reports that the session has opened as often as its window
// admits, and when it opens again. Where it cannot be asked, or not within
// limitBound, the Open itself decides.
func (s *Starts) LimitReached(ctx context.Context) (time.Time, bool) {
	bounded, cancel := s.WithTimeout(ctx, limitBound)
	defer cancel()
	out, err := s.Sessions.OpenLimit(bounded, OpenLimitQuery{})
	if err != nil || !out.Reached {
		return time.Time{}, false
	}
	return out.Until, true
}

// request is the open as the session takes it, or the refusal that sends
// nothing. An open that is sent consumes the last closure, which a recovery
// needs settled, unused and exactly its own.
func (s *Starts) request(ctx context.Context, in capability.OpenRequest) (OpenCommand, error) {
	none := OpenCommand{}
	publishing, cancel := s.WithTimeout(ctx, publishBound)
	defer cancel()
	current, err := s.Publication(publishing, in.ComputerGeneration)
	if err != nil {
		var classified interface{ Code() string }
		if errors.As(err, &classified) {
			return none, unsent(classified.Code())
		}
		return none, unsent(err.Error())
	}
	root, challenge := s.LifecycleRoot, in.ChallengeSHA256
	out := OpenCommand{OperationID: in.OperationID, Publication: current, RuntimeID: in.RuntimeID,
		ConnectorGeneration: strconv.FormatUint(in.ConnectorGeneration, 10), LaunchDigest: in.IntentDigest,
		Challenge: &challenge, LifecycleRoot: &root, RecoveryFrom: in.RecoveryFrom}
	// The session takes its request's shape as given.
	if !out.shaped() {
		return none, unsent(codeInvalidOpen)
	}
	s.State.Lock()
	defer s.State.Unlock()
	if out.RecoveryFrom != nil && (s.consumed || s.closure == nil || s.closure.Recovery != "settled" ||
		s.closure.Binding != *out.RecoveryFrom) {
		return none, unsent(codeRecovery)
	}
	if s.closure != nil {
		s.consumed = true
	}
	return out, nil
}

// Binding is the open session's. A close that ended unknown leaves it: the
// session is not known to be closed.
func (s *Starts) Binding() (connector.Binding, bool) {
	s.State.Lock()
	defer s.State.Unlock()
	if s.current == nil {
		return connector.Binding{}, false
	}
	return *s.current, true
}

// Last is the open session, or the last one whose close was acknowledged with
// why it was closed.
func (s *Starts) Last() connector.Session {
	s.State.Lock()
	defer s.State.Unlock()
	switch {
	case s.current != nil:
		return connector.Session{Binding: *s.current, Open: true}
	case s.closure != nil:
		return connector.Session{Binding: s.closure.Binding, Ended: s.ended}
	}
	return connector.Session{}
}

// Close closes the session within its own bound, so that a second close does not
// wait for this one without a limit. Under an original stop nothing is asked
// unless a session is open. The owner's Stop over an open or a close that ended
// unknown settles the session instead.
func (s *Starts) Close(ctx context.Context, order capability.CloseOrder) (capability.SessionClosure, error) {
	s.Closes.Lock()
	defer s.Closes.Unlock()
	if order.OriginalStopParent != "" {
		s.State.Lock()
		unknown, open := s.pending || s.blocked, s.current != nil
		s.State.Unlock()
		switch {
		case unknown:
			return capability.SessionClosure{}, errCloseUnconfirmed
		case !open:
			return capability.SessionClosure{}, errStopAbsent
		}
	} else if order.Ended == connector.EndedByOwner {
		s.State.Lock()
		unknown := s.blocked && !s.pending
		s.State.Unlock()
		if unknown {
			return capability.SessionClosure{}, s.settle(ctx, order.ClientGone)
		}
	}
	return s.close(ctx, order)
}

// settle lets go of what an open or a close left unknown, where the session can
// prove that nothing of it is live. No session is named afterwards, and no
// recovery starts from it.
func (s *Starts) settle(ctx context.Context, clientGone bool) error {
	bounded, cancel := s.WithTimeout(ctx, closeBound)
	defer cancel()
	if _, err := s.Sessions.Settle(bounded, SettleCommand{ClientGone: clientGone}); err != nil {
		return errCloseUnconfirmed
	}
	s.State.Lock()
	defer s.State.Unlock()
	s.blocked, s.current, s.closure, s.consumed, s.ended = false, nil, nil, false, ""
	return nil
}

// close asks the session for one close of what was opened here.
func (s *Starts) close(ctx context.Context, order capability.CloseOrder) (capability.SessionClosure, error) {
	none := capability.SessionClosure{}
	// A close under way needs no mark of its own: closes admits one at a time,
	// and the session stays current, which refuses an open, until it ends.
	s.State.Lock()
	current, unknown := s.current, s.pending || s.blocked
	s.State.Unlock()
	switch {
	case unknown:
		return none, errCloseUnconfirmed
	case current == nil:
		return none, nil
	}
	operation := s.NewID()
	closed, digest, err := s.acknowledged(ctx, operation, *current, order)

	s.State.Lock()
	defer s.State.Unlock()
	if err != nil {
		s.blocked = true
		return none, err
	}
	s.current, s.closure, s.consumed, s.ended = nil, &closed, false, order.Ended
	return capability.SessionClosure{Closed: true, Binding: closed.Binding, Recovery: closed.Recovery,
		OperationID: operation, Digest: digest}, nil
}

// acknowledged asks one close within its bound and answers its receipt. The
// session retains the receipt's digest as part of the close itself, so it is
// taken before the session answers.
func (s *Starts) acknowledged(ctx context.Context, operation string, current connector.Binding, order capability.CloseOrder) (connector.CloseReceipt, string, error) {
	id := s.Home.Identity()
	receipt, digest := connector.CloseReceipt{Binding: current}, ""
	byOwner := order.Ended == connector.EndedByOwner
	command := CloseCommand{OperationID: operation, Binding: current, OriginalStopParent: order.OriginalStopParent,
		Ordinary: !byOwner, OwnerStop: byOwner, ClientGone: order.ClientGone,
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, Ledger: s.Home.Ledger(),
		Acknowledge: func(recovery string) (_ string, err error) {
			receipt.Recovery = recovery
			digest, err = s.Digests.CloseDigest(receipt)
			return digest, err
		}}
	if !command.shaped() {
		return connector.CloseReceipt{}, "", s.Unavailable()
	}
	bounded, cancel := s.WithTimeout(ctx, closeBound)
	defer cancel()
	if _, err := s.Sessions.Close(bounded, command); err != nil {
		return connector.CloseReceipt{}, "", err
	}
	return receipt, digest, nil
}
