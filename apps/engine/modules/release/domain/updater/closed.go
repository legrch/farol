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
type ClosedCommand struct{ *closedState }

// A copied command must not reopen an already spent launch.
type closedState struct {
	step      closedStep
	desktop   release.HelperSelfIdentity
	prior     string
	admitted  Closure
	operation release.Operation
	helper    release.HelperSelfIdentity
}

type closedStep uint8

const (
	stopped closedStep = iota
	requested
	claiming
	inspecting
	observing
	waitingForQuit
	closedAdmitted
	launching
	transferring
	awaitingExit
)

func RequestClosedUpdate() *ClosedCommand { return &ClosedCommand{&closedState{step: requested}} }

func (c *ClosedCommand) Route(engine EnginePresence) ClosedRoute {
	if c == nil || c.closedState == nil || c.step != requested {
		return NoRoute
	}
	if engine == EngineAbsent {
		return c.ClaimIfVacant()
	}
	c.step = stopped
	if engine == EngineRunning {
		return SendToEngine
	}
	return NoRoute
}

// ClaimIfVacant selects a single nonblocking local claim as the initial
// observation of the profile owner. It asserts no absence. Only the owner
// holding that claim may supply the evidence required by MaySettleLocally.
// A prior probe (including an unknown result) or send consumes this choice.
func (c *ClosedCommand) ClaimIfVacant() ClosedRoute {
	if c == nil || c.closedState == nil || c.step != requested {
		return NoRoute
	}
	c.step = claiming
	return ClaimProfile
}

// BeginInspection spends the local route before calling any physical reader.
func (c *ClosedCommand) BeginInspection() bool {
	if c == nil || c.closedState == nil || c.step != claiming {
		return false
	}
	c.step = inspecting
	return true
}

// AbandonLocal invalidates a local admission when a later recovery or
// observation fails. A copy cannot then start a helper or obtain a new route.
func (c *ClosedCommand) AbandonLocal() {
	if c != nil && c.closedState != nil {
		switch c.step {
		case inspecting, observing, waitingForQuit, closedAdmitted:
			c.step = stopped
		}
	}
}

// ClosedOwnership records observations made under the profile lifetime lock,
// then the profile promotion lease and independent installation slot claim. Neither replaces the delivery claim
// taken inside Settle. A previous helper may outlive its engine.
type ClosedOwnership struct {
	ProfileHeld, PromotionHeld, SlotHeld   bool
	Engine                                 EnginePresence
	PreviousWriterGone, PreviousHelperGone bool
}

func (c *ClosedCommand) MaySettleLocally(o ClosedOwnership) bool {
	if c == nil || c.closedState == nil || c.step != inspecting {
		return false
	}
	c.step = stopped
	if !o.ProfileHeld || !o.PromotionHeld || !o.SlotHeld || o.Engine != EngineAbsent || !o.PreviousWriterGone || !o.PreviousHelperGone {
		return false
	}
	c.step = observing
	return true
}

// RequestQuit spends the sole Quit of this explicit operation on the
// measured desktop. The already-closed route never asks for one.
func (c *ClosedCommand) RequestQuit(desktop release.HelperSelfIdentity, previousReceipt string) bool {
	if c == nil || c.closedState == nil || c.step != observing {
		return false
	}
	c.step = waitingForQuit
	c.desktop, c.prior = desktop, previousReceipt
	return desktop.PID > 1 && desktop.ProcessStart != ""
}

// AdmitClosure requires either fresh evidence from the original desktop,
// or two matching observations of a cleanly closed profile. An empty
// Quit recipient never excuses a missing predecessor identity.
func (c *ClosedCommand) AdmitClosure(desktop release.HelperSelfIdentity, first, last Closure) bool {
	if c == nil || c.closedState == nil {
		return false
	}
	step := c.step
	c.step = stopped
	if !last.confirmed() {
		return false
	}
	switch step {
	case waitingForQuit:
		if c.desktop.PID <= 1 || c.desktop.ProcessStart == "" || desktop != c.desktop || last.Desktop != c.desktop || last.Receipt.LastQuitSHA256 == c.prior {
			return false
		}
	case observing:
		if desktop != (release.HelperSelfIdentity{}) || first != last {
			return false
		}
	default:
		return false
	}
	c.admitted = last
	c.step = closedAdmitted
	return true
}

// Admission lends a value for building the request. It cannot consume,
// renew or replace the accepted predecessor.
func (c *ClosedCommand) Admission() (Closure, bool) {
	if c == nil || c.closedState == nil || c.step != closedAdmitted {
		return Closure{}, false
	}
	return c.admitted, true
}

// BeginHandoff consumes admission before touching a launcher. A failed
// start cannot spend it again, including through another copy of the command.
func (c *ClosedCommand) BeginHandoff() (Closure, bool) {
	if c == nil || c.closedState == nil || c.step != closedAdmitted {
		return Closure{}, false
	}
	c.step = launching
	return c.admitted, true
}

// AllowSend checks the fresh observation against the original admission
// before the first byte goes to the measured helper. No second send follows.
func (c *ClosedCommand) AllowSend(op release.Operation, helper release.HelperSelfIdentity, current Closure) bool {
	if c == nil || c.closedState == nil || c.step != launching {
		return false
	}
	c.step = stopped
	if current != c.admitted || helper.PID <= 1 || helper.ProcessStart == "" || !ID(op.ID) ||
		op.Source.Version == "" || op.Source.BuildID == "" || op.Source.Digest == "" ||
		op.Target.Version == "" || op.Target.BuildID == "" || op.Target.Digest == "" || op.Source == op.Target {
		return false
	}
	c.operation, c.helper = op, helper
	c.step = transferring
	return true
}

// EndHandoff runs even after a lost response. Only a confirmed transfer
// permits a subsequent observation to establish success.
func (c *ClosedCommand) EndHandoff(continued bool) bool {
	if c == nil || c.closedState == nil || (c.step != launching && c.step != transferring) {
		return false
	}
	ok := continued && c.step == transferring
	c.step = stopped
	if ok {
		c.step = awaitingExit
	}
	return ok
}

// Closure describes the same profile before and after the exchange. Receipt
// and process identities have already passed the native reader's validation.
type Closure struct {
	Receipt                            release.HelperPredecessor
	Desktop                            release.HelperSelfIdentity
	MarkerAbsent, Drained, ProcessGone bool
}

// Confirms requires the complete proof of the same offline desktop lifetime.
func (c Closure) Confirms(first Closure) bool { return c == first && c.confirmed() }

func (c Closure) confirmed() bool {
	r := c.Receipt
	return c.Desktop.PID > 1 && c.Desktop.ProcessStart != "" && c.MarkerAbsent && c.Drained && c.ProcessGone && r.Kind == "confirmed_closed" && r.StartedAt != "" && r.LastQuitSHA256 != "" && r.StateIdentity.Device != "" && r.StateIdentity.Inode != ""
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

// Verified consumes the result once. False after a possible effect means
// unknown, including when both observations refer to another closed lifetime.
func (c *ClosedCommand) Verified(r ClosedResult) bool {
	if c == nil || c.closedState == nil || c.step != awaitingExit {
		return false
	}
	c.step = stopped
	l := r.Launch
	return r.Operation == c.operation && r.Before == c.admitted && r.After == c.admitted &&
		r.Original == c.helper && r.Exited == c.helper && l.PID != nil && int64(*l.PID) == c.helper.PID &&
		l.Decide() == Applied && l.OperationID == c.operation.ID && r.Installed == c.operation.Target
}
