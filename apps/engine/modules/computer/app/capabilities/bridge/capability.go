// Package bridge owns the connector session as an in-process start owns it. It
// stands where the desktop's host bridge stands: it refuses before the session what the
// bridge refuses and keeps what the bridge keeps, so that an open or a close of
// unknown outcome is never asked again. It knows only the sessions it opened
// itself: every open and close of this backend goes through it.
package bridge

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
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

// Deps are what the bridge is composed of.
type Deps struct {
	Sessions capabilityport.StartSessions
	// Home supplies the identity and ledger a close records.
	Home clientport.ConnectorHome
	// Publication is the acknowledged settings publication of one Computer
	// generation.
	Publication func(ctx context.Context, generation uint64) (identity.Publication, error)
	// LifecycleRoot is the folder the launch contract is written for.
	LifecycleRoot string
	// NewID names one close, which the journal of an original stop takes as a UUID
	// alone.
	NewID   func() string
	Digests capabilityport.CloseDigester
	// Unavailable builds the refusal of a close that names nothing the session
	// could close.
	Unavailable func() error
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	// Closes makes a second close wait for the one under way. State guards what
	// follows; it is never held over a call of the session.
	// Closes and State are gates of one connector owner. Trusted root supplies distinct
	// ones with synchronous, no-IO Lock/Unlock; never share one with Store or guard.
	Closes gate.Gate
	State  gate.Gate
}

// Capability is one bridge over the session of this backend.
type Capability struct {
	Deps

	// pending: an open is being asked. blocked: an open or a close ended unknown,
	// which the owner's Stop alone can settle.
	pending bool
	blocked bool
	current *identity.Binding
	// closure is the last acknowledged close; one open after it consumes it.
	closure  *connector.CloseReceipt
	consumed bool
	// ended is why the last acknowledged close was asked.
	ended connector.SessionEnd
}

// New composes the bridge. Nothing is asked.
func New(d Deps) *Capability {
	return &Capability{Deps: d}
}

var _ capabilityport.StartSession = (*Capability)(nil)

// unsent is an open that never reached the session: nothing was published, and
// there is no attempt to name.
func unsent(code string) error {
	return &domain.OpenError{Code: code}
}
