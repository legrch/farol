package update

// maximumDeadline is the largest integer every host clock holds exactly.
const maximumDeadline int64 = 1<<53 - 1

type ReceiptStatus string

const (
	ReceiptAccepted ReceiptStatus = "accepted"
	ReceiptSkipped  ReceiptStatus = "skipped"
	ReceiptBlocked  ReceiptStatus = "blocked"
	ReceiptUnknown  ReceiptStatus = "unknown"
)

// Receipt ends an apply on normal Quit. Accepted is the helper's readiness,
// never installed success, and it does not relaunch.
type Receipt struct {
	Status ReceiptStatus
	Code   string
}

type QuitStatus string

const (
	QuitIdle    QuitStatus = "idle"
	QuitPending QuitStatus = "pending"
	QuitSettled QuitStatus = "settled"
)

// Admissible reports whether the request has the closed shape of a normal Quit.
// Another one is answered for itself and claims nothing.
func (r QuitRequest) Admissible() bool {
	return r.Kind == OrdinaryQuit && r.DeadlineAt >= 0 && r.DeadlineAt <= maximumDeadline
}

// QuitState is the one normal Quit attempt of a lifetime.
type QuitState struct {
	Status     QuitStatus
	DeadlineAt int64
	Receipt    Receipt
}

// Quit returns the normal Quit state.
func (s State) Quit() QuitState { return s.quit }

// applyOnQuit claims the one attempt. Repeated requests join it and neither
// extend its deadline nor send anything again.
func (t *turn) applyOnQuit(ticket ticket, request QuitRequest, eligibility Eligibility) {
	answer := func(receipt Receipt) {
		t.complete(Completion{Call: ticket.call, Command: ApplyOnQuit, Receipt: receipt})
	}
	if !request.Admissible() {
		answer(Receipt{ReceiptBlocked, "UPDATE_QUIT_REQUEST_INVALID"})
		return
	}
	switch t.quit.Status {
	case QuitSettled:
		answer(t.quit.Receipt)
		return
	case QuitPending:
		t.quitters = append(t.quitters, ticket.call)
		return
	}
	wasClosed := t.closed
	t.quit = QuitState{Status: QuitPending, DeadlineAt: request.DeadlineAt}
	t.quitters = append(t.quitters, ticket.call)
	if receipt := t.quitRefusal(wasClosed, eligibility); receipt.Status != "" {
		t.settle(receipt)
		return
	}
	t.begin(quitting, internal(ApplyOnQuit))
	if !t.now.Read {
		t.endQuit(Receipt{ReceiptBlocked, "UPDATE_QUIT_CLOCK_UNREADABLE"})
		return
	}
	if t.now.Milliseconds >= request.DeadlineAt {
		t.endQuit(Receipt{ReceiptSkipped, "UPDATE_QUIT_DEADLINE_EXPIRED"})
		return
	}
	// No download, retained record rewrite or acknowledgement belongs here. A
	// Later postpones an explicit restart; the confirmed Quit consent still
	// selects the retained package.
	t.lane.sent = true
	t.send(Effect{Kind: ApplyQuitting, Package: t.ready, DeadlineAt: request.DeadlineAt})
}

// quitRefusal is why this Quit installs nothing, or the zero receipt.
func (t *turn) quitRefusal(wasClosed bool, eligibility Eligibility) Receipt {
	if wasClosed || !t.initialized || t.lane.busy || t.write.wait.ID != 0 {
		return Receipt{ReceiptSkipped, "UPDATE_QUIT_OWNER_UNAVAILABLE"}
	}
	switch eligibility {
	case Eligible:
	case RequiresRelaunch:
		return Receipt{ReceiptSkipped, "UPDATE_QUIT_INSTALL_REQUIRES_RELAUNCH"}
	default:
		return Receipt{ReceiptBlocked, "UPDATE_QUIT_ELIGIBILITY_UNCONFIRMED"}
	}
	if receipt := t.consent(); receipt.Status != "" {
		return receipt
	}
	if receipt := t.quitView(); receipt.Status != "" {
		return receipt
	}
	if !t.ports.ApplyOnQuit {
		return Receipt{ReceiptBlocked, "UPDATE_QUIT_APPLY_UNSUPPORTED"}
	}
	return Receipt{}
}

// consent is the zero receipt when installing on Quit is confirmed and chosen.
func (t *turn) consent() Receipt {
	// The unified choice supersedes the separate Quit checkbox.
	if t.ports.ReadAutomatic && t.automatic.Status != Confirmed {
		return Receipt{ReceiptStatus(t.automatic.Status), t.automatic.Code}
	}
	preference := t.onQuit
	if t.automatic.Status == Confirmed && t.automatic.Scope == DownloadAndInstall {
		preference = t.automatic
	}
	if preference.Status != Confirmed {
		return Receipt{ReceiptStatus(preference.Status), preference.Code}
	}
	if !preference.Enabled {
		return Receipt{ReceiptSkipped, "UPDATE_QUIT_NOT_OPTED_IN"}
	}
	return Receipt{}
}

// quitView is the zero receipt when the view holds a retained, unblocked
// package.
func (t *turn) quitView() Receipt {
	view := t.view
	blocked := func(code string) Receipt {
		if Unresolved(code) {
			return Receipt{ReceiptUnknown, code}
		}
		return Receipt{ReceiptBlocked, code}
	}
	switch {
	case view.Phase == Failed && view.RecoveryRequired:
		return blocked(view.Code)
	case view.Phase == Recovery:
		return Receipt{ReceiptBlocked, "UPDATE_RECOVERY_REQUIRED"}
	case view.Phase != Ready || !t.retained:
		return Receipt{ReceiptSkipped, "UPDATE_PACKAGE_NOT_READY"}
	case view.BlockedBy != "":
		return blocked(view.BlockedBy)
	default:
		return Receipt{}
	}
}

func (t *turn) quitAnswered(answer Answer) {
	handoff, _ := answer.(Handoff)
	status := understood(handoff)
	// Before the application exits only an exact answer counts.
	if status == Accepted && handoff.Code != "" || status != Accepted && !wellFormed(handoff.Code) {
		status = ""
	}
	switch status {
	case Accepted:
		t.view = View{Phase: Applying, Version: t.ready.Version}
		t.endQuit(Receipt{Status: ReceiptAccepted})
	case Blocked:
		t.view.Phase, t.view.Version = Ready, t.ready.Version
		t.view.Deferred, t.view.BlockedBy = true, handoff.Code
		t.endQuit(Receipt{ReceiptBlocked, handoff.Code})
	case Unknown:
		t.view = failedView(handoff.Code, true)
		t.endQuit(Receipt{ReceiptUnknown, handoff.Code})
	default:
		t.view = failedView(handoffUnknown, true)
		t.endQuit(Receipt{ReceiptUnknown, handoffUnknown})
	}
}

func (t *turn) endQuit(receipt Receipt) {
	t.finish(false)
	t.settle(receipt)
}

func (t *turn) settle(receipt Receipt) {
	t.quit.Status, t.quit.Receipt = QuitSettled, receipt
	for _, call := range t.quitters {
		t.complete(Completion{Call: call, Command: ApplyOnQuit, Receipt: receipt})
	}
	t.quitters = nil
}
