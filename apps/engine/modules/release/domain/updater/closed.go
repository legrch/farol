package updater

import (
	"slices"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// ClosedCommand belongs to one explicit request, serialized by its caller. Its
// steps go one way: preflight, at most one Quit, one claim of the profile, one
// helper. A step that failed is spent, and so is every later one.
type ClosedCommand struct{ *closedState }

// A copied command must not reopen an already spent launch.
type closedState struct {
	step      closedStep
	unsettled bool
	// unaccounted stays: no later step proves what became of an exclusion.
	unaccounted bool
	quit        QuitRequest
	closed      Closure
	admitted    Closure
	operation   release.Operation
	helper      release.HelperSelfIdentity
}

type closedStep uint8

const (
	stopped closedStep = iota
	requested
	preflight
	waitingForQuit
	quitConfirmed
	claiming
	inspecting
	observing
	closedAdmitted
	launching
	transferring
	awaitingExit
	awaitingRefusal
)

func RequestClosedUpdate() *ClosedCommand { return &ClosedCommand{&closedState{step: requested}} }

// take moves from one of the given steps to the next one. From any other step it
// changes nothing.
func (c *ClosedCommand) take(next closedStep, from ...closedStep) bool {
	if c == nil || c.closedState == nil || !slices.Contains(from, c.step) {
		return false
	}
	c.step = next
	return true
}

// BeginPreflight spends the request before anything is opened.
func (c *ClosedCommand) BeginPreflight() bool { return c.take(preflight, requested) }

// QuitRequest is what was measured before the only Quit: the promotion lease and
// a complete preflight, the desktop with the start in its marker, and the digest
// of the quit receipt that was there, empty for none.
type QuitRequest struct {
	PromotionHeld, Checked     bool
	Desktop                    release.HelperSelfIdentity
	StartedAt, PreviousReceipt string
}

// RequestQuit spends the only Quit of the command. From here until the closure of
// that desktop is confirmed nobody can tell what became of the request.
func (c *ClosedCommand) RequestQuit(r QuitRequest) bool {
	if !c.take(stopped, preflight) || !r.PromotionHeld || !r.Checked || r.Desktop.PID <= 1 || r.Desktop.ProcessStart == "" || r.StartedAt == "" {
		return false
	}
	c.step, c.unsettled, c.quit = waitingForQuit, true, r
	return true
}

// ConfirmQuit takes the closure of the desktop that was asked, and of the same
// lifetime, with a receipt that was not there before.
func (c *ClosedCommand) ConfirmQuit(closure Closure) bool {
	if !c.take(stopped, waitingForQuit) || !closure.confirmed() || closure.Desktop != c.quit.Desktop ||
		closure.Receipt.StartedAt != c.quit.StartedAt || closure.Receipt.LastQuitSHA256 == c.quit.PreviousReceipt {
		return false
	}
	c.step, c.unsettled, c.closed = quitConfirmed, false, closure
	return true
}

// ClaimIfVacant allows the claim of the profile, after the Quit or without one.
// It asserts no absence: only the owner of that claim supplies the evidence that
// MaySettleLocally requires.
func (c *ClosedCommand) ClaimIfVacant() bool { return c.take(claiming, preflight, quitConfirmed) }

// Unsettled is whether the command may have changed something that it cannot
// account for. A failure is a refusal only while this is false.
func (c *ClosedCommand) Unsettled() bool {
	return c != nil && c.closedState != nil && (c.unsettled || c.unaccounted)
}

// Unaccount records that an exclusion may have been left behind, or was not
// certainly taken away. The command is unknown from here on, whatever follows.
func (c *ClosedCommand) Unaccount() {
	if c != nil && c.closedState != nil {
		c.unaccounted = true
	}
}

// BeginInspection spends the local route before calling any physical reader.
func (c *ClosedCommand) BeginInspection() bool {
	return c.take(inspecting, claiming)
}

// AbandonLocal invalidates a local admission when a later recovery or
// observation fails. A copy cannot then start a helper or obtain a new route.
func (c *ClosedCommand) AbandonLocal() {
	c.take(stopped, preflight, waitingForQuit, quitConfirmed, claiming, inspecting, observing, closedAdmitted)
}

// ClosedOwnership records observations made under the profile promotion lease,
// then the profile lifetime lock and the independent installation slot claim. The
// lifetime lock excludes a running engine. None replaces the delivery claim taken
// inside Settle. A previous helper may outlive its engine.
type ClosedOwnership struct {
	ProfileHeld, PromotionHeld, SlotHeld   bool
	PreviousWriterGone, PreviousHelperGone bool
}

// MaySettleLocally is the last admission before the first write. The profile is
// closed, and where a desktop was asked to quit it is that desktop which closed it.
func (c *ClosedCommand) MaySettleLocally(o ClosedOwnership, current Closure) bool {
	if !c.take(stopped, inspecting) || !o.ProfileHeld || !o.PromotionHeld || !o.SlotHeld || !o.PreviousWriterGone || !o.PreviousHelperGone || !current.confirmed() {
		return false
	}
	// The process start is a text in the zone of its reading: the marker may have
	// another one than this command measured. The receipt names the lifetime.
	if c.closed != (Closure{}) && (current.Desktop.PID != c.closed.Desktop.PID || current.Receipt != c.closed.Receipt) {
		return false
	}
	c.step, c.unsettled, c.closed = observing, true, current
	return true
}

// AdmitClosure requires that the profile is still closed as it was before the
// first write.
func (c *ClosedCommand) AdmitClosure(last Closure) bool {
	if !c.take(stopped, observing) || !last.Confirms(c.closed) {
		return false
	}
	c.step, c.admitted = closedAdmitted, last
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
	if !c.take(launching, closedAdmitted) {
		return Closure{}, false
	}
	return c.admitted, true
}

// AllowSend checks the fresh observation against the original admission
// before the first byte goes to the measured helper. No second send follows.
func (c *ClosedCommand) AllowSend(op release.Operation, helper release.HelperSelfIdentity, current Closure) bool {
	if !c.take(stopped, launching) {
		return false
	}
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
	if continued && c.take(awaitingExit, transferring) {
		return true
	}
	if !c.take(awaitingRefusal, transferring) {
		c.take(stopped, launching)
	}
	return false
}

// HelperRefused accepts the original helper's own proof that it refused before
// any effect. It is the only end of a failed handoff that is not unknown.
func (c *ClosedCommand) HelperRefused(l Launch) bool {
	if !c.take(stopped, awaitingRefusal) || l.Decide() != RefusedBeforeMutation || l.OperationID != c.operation.ID || int64(*l.PID) != c.helper.PID {
		return false
	}
	c.unsettled = false
	return true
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
	if !c.take(stopped, awaitingExit) {
		return false
	}
	l := r.Launch
	return r.Operation == c.operation && r.Before == c.admitted && r.After == c.admitted &&
		r.Original == c.helper && r.Exited == c.helper && l.PID != nil && int64(*l.PID) == c.helper.PID &&
		l.Decide() == Applied && l.OperationID == c.operation.ID && r.Installed == c.operation.Target
}
