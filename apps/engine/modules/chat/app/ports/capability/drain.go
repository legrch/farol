package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Run refuses new work before release starts and gives every caller the
// result of the one release. It also ends what belongs to the run itself and to
// no module.
type Run interface {
	Close(release func() error) error
	// CancelLifetime cancels the shared context of the run. A close does it
	// after the history reads are revoked and the commands of local Claude were
	// asked to stop, and before any owner is released.
	CancelLifetime(context.Context) error
	// CloseProfile lets go of the qualified profile, the last to be released.
	CloseProfile(context.Context) error
}

// Listener hears the outcome after the run closes.
type Listener interface {
	Stopped(error)
}

// ChatOwners end what the owners of Chat hold. Every method is answered, also
// for an owner that this run never made.
type ChatOwners interface {
	// RevokeHistory revokes the authority to read the saved history. It goes
	// first: in a close while the lifetime is still live, and in a retirement
	// before any retirement IO, which releases its gate before the capture takes
	// the handoff gate, so the two are never locked in reverse order.
	RevokeHistory(context.Context) error
	// FreezeAdmissions takes no further admission.
	FreezeAdmissions(context.Context) error
	// RetireJournal retires the Chat journal and returns the clean retirement.
	RetireJournal(context.Context) (repoport.CleanRetirement, error)
	// QuiesceBrowser ends the browser's polling.
	QuiesceBrowser(context.Context) error
	// SealContexts takes no further recovery or removal of the contexts, and
	// joins those under way: no write follows it.
	SealContexts(context.Context) error
	// CloseTabs releases the contexts and the live tasks. They go once all work
	// of the run is joined, and before the claim and the profile, which a
	// successor takes first.
	CloseTabs(context.Context) error
	// CloseResults closes the durable result store of Chat.
	CloseResults(context.Context) error
	// CloseJournal closes the Chat journal.
	CloseJournal(context.Context) error
	// CloseHandoffStore and CloseFreshSession give up Chat's root, held by the
	// handoff repository or by a fresh session. A successor takes it after the
	// profile's access store and before the settings mutations.
	CloseHandoffStore(context.Context) error
	CloseFreshSession(context.Context) error
}

// ComputerOwners end what the owners of Computer hold. Every method is answered,
// also for an owner that this run never made.
type ComputerOwners interface {
	// SealGuide and CloseGuide end what Farol starts and checks by itself. It is
	// sealed before the connection is closed, so that nothing is started any
	// more, and closed after.
	SealGuide(context.Context) error
	CloseGuide(context.Context) error
	// WithdrawLocalCommands takes no further command of local Claude and stops
	// those under way. It ends with its context. Their ends are collected only
	// while the lifetime is live.
	WithdrawLocalCommands(context.Context) error
	// StopLocalConnector ends the connector before withdrawal. The process
	// ledger owns any late proof.
	StopLocalConnector(context.Context) error
	// CloseConnection ends what Farol does by itself with the connection. It
	// stops no connector: the tunnel ends with its own owner.
	CloseConnection(context.Context) error
	// StopSettingsWork ends what a start or a publication would write to the
	// settings document, before anything is frozen.
	StopSettingsWork(context.Context) error
	// RetireSettings ends the waits for the settings document.
	RetireSettings(context.Context) error
	// WithdrawPublication withdraws what this run published to the host. A close
	// withdraws it before it waits for the end of the handoff, so a handoff that
	// ends slowly is never waited for under a live one.
	WithdrawPublication(context.Context) error
	// FreezePublication joins all original publication and admission IO and then
	// closes its owner for good, before any retirement snapshot; a later
	// negative withdrawal stays possible, never a publication.
	FreezePublication(context.Context) error
	// FreezeDelivery freezes the delivery of settings to the host.
	FreezeDelivery(context.Context) error
	// DrainProcesses drains the commands under way.
	DrainProcesses(context.Context) error
	// RetireMutations retires the edits and commands on record.
	RetireMutations(context.Context) error
	// ShutdownConnector shuts down the connector of this run.
	ShutdownConnector(context.Context) error
	// CloseTunnel closes the tunnel client of this run. Closing it joins its
	// calls.
	CloseTunnel(context.Context) error
	// CloseStore lets go of the profile's access store, which the next core
	// takes before it settles what this one left unknown.
	CloseStore(context.Context) error
	// CloseMutationStore gives up the settings mutations, which a successor
	// takes after the store and after Chat's root.
	CloseMutationStore(context.Context) error
}

// TaskOwners end the handoff of tasks. Every method is answered, also for an
// owner that this run never made.
type TaskOwners interface {
	// SettleHandoff asks the handoff to take no more calls.
	SettleHandoff(context.Context) error
	// RetireHandoff ends the handoff, which joins its calls, ends its lifetime
	// and lets go of the scratch, and tells every asker what the first end came
	// to. A retirement retires it first, for Task's clients and every handoff
	// call must be joined before Chat retirement can snapshot or publish any
	// receipt.
	RetireHandoff(context.Context) error
}
