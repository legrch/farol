package updater

import release "github.com/legrch/farol/apps/engine/modules/release/domain"

// EnginePresence is an observation of the profile owner. An unavailable
// socket or a timeout leaves it unknown.
type EnginePresence uint8

const (
	EngineUnknown EnginePresence = iota
	EngineRunning
	EngineAbsent
)

type ClosedRoute uint8

const (
	NoRoute ClosedRoute = iota
	SendToEngine
	ClaimProfile
)

// ClosedCommand belongs to one explicit request, serialized by its caller.
// Choosing a route spends the request before any transport or lock call.
// An unanswered send cannot turn into a second attempt by a local updater.
type ClosedCommand struct {
	step    closedStep
	desktop release.HelperSelfIdentity
	prior   string
}

type closedStep uint8

const (
	stopped closedStep = iota
	requested
	claiming
	observing
	waitingForQuit
)

func RequestClosedUpdate() *ClosedCommand { return &ClosedCommand{step: requested} }

func (c *ClosedCommand) Route(engine EnginePresence) ClosedRoute {
	if c.step != requested {
		return NoRoute
	}
	c.step = stopped
	switch engine {
	case EngineRunning:
		return SendToEngine
	case EngineAbsent:
		c.step = claiming
		return ClaimProfile
	default:
		return NoRoute
	}
}

// ClosedOwnership records observations made under the profile lifetime lock,
// then the common installation lease. Neither replaces the delivery claim
// taken inside Settle. A previous helper may outlive its engine.
type ClosedOwnership struct {
	ProfileHeld, PromotionHeld             bool
	Engine                                 EnginePresence
	PreviousWriterGone, PreviousHelperGone bool
}

func (c *ClosedCommand) MaySettleLocally(o ClosedOwnership) bool {
	if c.step != claiming {
		return false
	}
	c.step = stopped
	if !o.ProfileHeld || !o.PromotionHeld || o.Engine != EngineAbsent || !o.PreviousWriterGone || !o.PreviousHelperGone {
		return false
	}
	c.step = observing
	return true
}

// RequestQuit spends the sole Quit of this explicit operation on the
// measured desktop. The already-closed route never asks for one.
func (c *ClosedCommand) RequestQuit(desktop release.HelperSelfIdentity, previousReceipt string) bool {
	if c.step != observing {
		return false
	}
	c.step = waitingForQuit
	c.desktop, c.prior = desktop, previousReceipt
	return desktop.PID > 1 && desktop.ProcessStart != ""
}

// AdmitClosure requires either fresh evidence from the original desktop,
// or two matching observations of a cleanly closed profile.
func (c *ClosedCommand) AdmitClosure(desktop release.HelperSelfIdentity, first, last Closure) bool {
	step := c.step
	c.step = stopped
	if !last.confirmed() {
		return false
	}
	if step == waitingForQuit {
		return c.desktop.PID > 1 && c.desktop.ProcessStart != "" && desktop == c.desktop && last.Desktop == c.desktop && last.Receipt.LastQuitSHA256 != c.prior
	}
	return step == observing && desktop == (release.HelperSelfIdentity{}) && first == last
}

// Closure describes the same profile before and after the exchange. Receipt
// and process identities have already passed the native reader's validation.
type Closure struct {
	Receipt                            release.HelperPredecessor
	Desktop                            release.HelperSelfIdentity
	MarkerAbsent, Drained, ProcessGone bool
}

func (c Closure) confirmed() bool {
	r := c.Receipt
	return c.MarkerAbsent && c.Drained && c.ProcessGone && r.Kind == "confirmed_closed" && r.StartedAt != "" && r.LastQuitSHA256 != "" && r.StateIdentity.Device != "" && r.StateIdentity.Inode != ""
}

// Operation and Installed are admitted build values, never raw request data.
// ClosedResult compares the original helper's observed exit, a fresh slot
// measurement and a second observation of the same closed lifetime.
// A continuation frame alone proves none of them.
type ClosedResult struct {
	Operation        release.Operation
	Original, Exited release.HelperSelfIdentity
	Launch           Launch
	Installed        release.Build
	Before, After    Closure
}

func (r ClosedResult) Verified() bool {
	op, l := r.Operation, r.Launch
	return l.PID != nil && l.Decide() == Applied && l.OperationID == op.ID &&
		r.Original.ProcessStart != "" && r.Original == r.Exited && int64(*l.PID) == r.Original.PID &&
		op.Source.Version != "" && op.Source.BuildID != "" && op.Source.Digest != "" &&
		op.Target.Version != "" && op.Target.BuildID != "" && op.Target.Digest != "" && op.Source != op.Target && r.Installed == op.Target &&
		r.Before.confirmed() && r.After == r.Before
}
