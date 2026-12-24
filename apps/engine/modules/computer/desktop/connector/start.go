package connector

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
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

// StartSession is the connector session as an in-process start owns it. It
// stands where the desktop's host bridge stands: it refuses before the session
// what the bridge refuses and keeps what the bridge keeps, so that an open or a
// close of unknown outcome is never asked again. It knows only the sessions it
// opened itself: every open and close of this backend goes through it.
type StartSession struct {
	Host Host
	// Publication is the acknowledged settings publication of one Computer
	// generation.
	Publication func(ctx context.Context, generation uint64) (domain.Publication, error)
	// LifecycleRoot is the folder the launch contract is written for.
	LifecycleRoot string
	// NewID names one close, which the journal of an original stop takes as a UUID
	// alone.
	NewID func() string

	// closes makes a second close wait for the one under way.
	closes sync.Mutex

	mutex sync.Mutex
	// pending: an open is being asked. blocked: an open or a close ended unknown,
	// which the owner's Stop alone can settle.
	pending, blocked bool
	current          *wire.ComputerConnectorBinding
	// closure is the last acknowledged close; one open after it consumes it.
	closure  *wire.ComputerConnectorClosed
	consumed bool
	// ended is why the last acknowledged close was asked.
	ended domain.SessionEnd
}

var _ capability.StartSession = (*StartSession)(nil)

// Acknowledged answers the publication in force at one Computer generation, for
// an open: a look, which the session's own lease checks again.
func Acknowledged(root *publication.Service) func(context.Context, uint64) (domain.Publication, error) {
	return func(ctx context.Context, generation uint64) (domain.Publication, error) {
		found, err := root.Published(ctx, publication.PublishedQuery{Generation: generation})
		if err != nil {
			return domain.Publication{}, err
		}
		return found.Publication, nil
	}
}

// unsent is an open that never reached the session: nothing was published, and
// there is no attempt to name.
func unsent(code string) error { return &domain.OpenError{Code: code} }

// Open asks the session once. What the session says published nothing is
// refused as if it was never sent; every other failure of an asked open is
// unknown, whatever class it carries, since a slot may be left behind it.
func (s *StartSession) Open(ctx context.Context, in capability.OpenRequest) (capability.Opened, error) {
	s.mutex.Lock()
	if s.pending || s.blocked || s.current != nil {
		s.mutex.Unlock()
		return capability.Opened{}, unsent(codeBusy)
	}
	s.pending = true
	s.mutex.Unlock()
	defer func() {
		s.mutex.Lock()
		defer s.mutex.Unlock()
		s.pending = false
	}()

	request, err := s.request(ctx, in)
	if err != nil {
		return capability.Opened{}, err
	}
	bounded, cancel := context.WithTimeout(ctx, openBound)
	defer cancel()
	opened, err := s.Host.Open(bounded, in.OperationID, request)

	s.mutex.Lock()
	defer s.mutex.Unlock()
	var unpublished *session.Unpublished
	switch {
	case errors.As(err, &unpublished):
		var classified interface{ Code() string }
		if errors.As(unpublished, &classified) {
			return capability.Opened{}, unsent(classified.Code())
		}
		return capability.Opened{}, unsent(codeRefused)
	case err != nil:
		s.blocked = true
		return capability.Opened{}, &domain.OpenError{Code: "connector_open_unconfirmed", Unknown: true}
	case opened.LaunchFile == nil || opened.LaunchSha256 == nil:
		s.blocked = true
		return capability.Opened{}, &domain.OpenError{Code: "connector_launch_unconfirmed", Unknown: true}
	}
	s.current = &opened.Endpoint.Binding
	return capability.Opened{LaunchFile: *opened.LaunchFile, LaunchSHA256: *opened.LaunchSha256}, nil
}

// LimitReached reports that the session has opened as often as its window
// admits, and when it opens again. Where it cannot be asked, or not within
// limitBound, the Open itself decides.
func (s *StartSession) LimitReached(ctx context.Context) (time.Time, bool) {
	bounded, cancel := context.WithTimeout(ctx, limitBound)
	defer cancel()
	out, err := s.Host.Sessions.OpenLimit(bounded, session.OpenLimitQuery{})
	if err != nil || !out.Reached {
		return time.Time{}, false
	}
	return out.Until, true
}

// request is the open as the session takes it, or the refusal that sends
// nothing. An open that is sent consumes the last closure, which a recovery
// needs settled, unused and exactly its own.
func (s *StartSession) request(ctx context.Context, in capability.OpenRequest) (wire.ComputerConnectorOpen, error) {
	none := wire.ComputerConnectorOpen{}
	publishing, cancel := context.WithTimeout(ctx, publishBound)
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
	out := wire.ComputerConnectorOpen{Publication: PublicationToWire(current), RuntimeId: in.RuntimeID,
		ConnectorGeneration: strconv.FormatUint(in.ConnectorGeneration, 10), LaunchDigest: in.IntentDigest,
		ChallengeSha256: &challenge, LifecycleRoot: &root}
	if in.RecoveryFrom != nil {
		from := BindingToWire(*in.RecoveryFrom)
		out.RecoveryFrom = &from
	}
	// The session takes its request's shape as given.
	if desktop.ValidateValue("ComputerConnectorOpen", out) != nil {
		return none, unsent(codeInvalidOpen)
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if out.RecoveryFrom != nil && (s.consumed || s.closure == nil || s.closure.Recovery == nil ||
		*s.closure.Recovery != "settled" || s.closure.Binding != *out.RecoveryFrom) {
		return none, unsent(codeRecovery)
	}
	if s.closure != nil {
		s.consumed = true
	}
	return out, nil
}

// Binding is the open session's. A close that ended unknown leaves it: the
// session is not known to be closed.
func (s *StartSession) Binding() (domain.Binding, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.current == nil {
		return domain.Binding{}, false
	}
	return BindingFromWire(*s.current), true
}

// Last is the open session, or the last one whose close was acknowledged with
// why it was closed.
func (s *StartSession) Last() domain.Session {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	switch {
	case s.current != nil:
		return domain.Session{Binding: BindingFromWire(*s.current), Open: true}
	case s.closure != nil:
		return domain.Session{Binding: BindingFromWire(s.closure.Binding), Ended: s.ended}
	}
	return domain.Session{}
}

// Close closes the session within its own bound, so that a second close does not
// wait for this one without a limit. Under an original stop nothing is asked
// unless a session is open. The owner's Stop over an open or a close that ended
// unknown settles the session instead.
func (s *StartSession) Close(ctx context.Context, order capability.CloseOrder) (capability.SessionClosure, error) {
	s.closes.Lock()
	defer s.closes.Unlock()
	if order.OriginalStopParent != "" {
		s.mutex.Lock()
		unknown, open := s.pending || s.blocked, s.current != nil
		s.mutex.Unlock()
		switch {
		case unknown:
			return capability.SessionClosure{}, errCloseUnconfirmed
		case !open:
			return capability.SessionClosure{}, errStopAbsent
		}
	} else if order.Ended == domain.EndedByOwner {
		s.mutex.Lock()
		unknown := s.blocked && !s.pending
		s.mutex.Unlock()
		if unknown {
			return capability.SessionClosure{}, s.settle(ctx, order.ClientGone)
		}
	}
	return s.close(ctx, order)
}

// settle lets go of what an open or a close left unknown, where the session can
// prove that nothing of it is live. No session is named afterwards, and no
// recovery starts from it.
func (s *StartSession) settle(ctx context.Context, clientGone bool) error {
	bounded, cancel := context.WithTimeout(ctx, closeBound)
	defer cancel()
	if _, err := s.Host.Sessions.Settle(bounded, session.SettleCommand{ClientGone: clientGone}); err != nil {
		return errCloseUnconfirmed
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.blocked, s.current, s.closure, s.consumed, s.ended = false, nil, nil, false, ""
	return nil
}

// close asks the session for one close of what was opened here.
func (s *StartSession) close(ctx context.Context, order capability.CloseOrder) (capability.SessionClosure, error) {
	none := capability.SessionClosure{}
	// A close under way needs no mark of its own: closes admits one at a time,
	// and the session stays current, which refuses an open, until it ends.
	s.mutex.Lock()
	current, unknown := s.current, s.pending || s.blocked
	s.mutex.Unlock()
	switch {
	case unknown:
		return none, errCloseUnconfirmed
	case current == nil:
		return none, nil
	}
	request := wire.ComputerConnectorClose{Binding: *current}
	if order.Ended == domain.EndedByOwner {
		reason := "owner_stop"
		request.Reason = &reason
	}
	if parent := order.OriginalStopParent; parent != "" {
		request.OriginalStopParent = &parent
	}
	digest, operation := "", s.NewID()
	bounded, cancel := context.WithTimeout(ctx, closeBound)
	defer cancel()
	closed, err := s.Host.close(bounded, operation, request, order.ClientGone)
	if err == nil {
		digest, err = closedDigest(closed)
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err != nil {
		s.blocked = true
		return none, err
	}
	s.current, s.closure, s.consumed, s.ended = nil, closed, false, order.Ended
	out := capability.SessionClosure{Closed: true, Binding: BindingFromWire(closed.Binding),
		OperationID: operation, Digest: digest}
	if closed.Recovery != nil {
		out.Recovery = *closed.Recovery
	}
	return out, nil
}
