// Package process owns one selected process operation, not a task lifecycle.
// It has two roots. Service is the engine of ONE selected process: it
// prepares, dispatches, outputs, stops, waits for and captures that one child
// and nothing else, so the engine owns the name Service. Connector is the
// connector process operations of one root (Start, Shell, Read, Cancel,
// Retain, Audit and Drain): it admits each attempt on the root's shared
// operation ledger and gives it its own Service. The two share one package,
// so the engine's verbs differ from the Connector's.
package process

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/modules/computer/domain/process"
)

// The launch types live in the launch ports and the domain; these names stay for
// the process owners and the content-pinned producers that use them.
type (
	Execution       = capability.Execution
	Seal            = processdomain.Seal
	SpawnRequest    = client.Spawn
	Prepared        = client.Prepared
	RootState       = processdomain.RootState
	Cleanup         = processdomain.Cleanup
	SupervisorState = processdomain.SupervisorState
	Window          = client.Window
	Observation     = processdomain.Observation
	CancelStatus    = client.CancelStatus
	CancelReceipt   = client.CancelReceipt
	Child           = client.Child
	Invocation      = processdomain.Invocation
	Selected        = client.Selected
	PolicyBound     = client.PolicyBound
)

const (
	RootRunning       = processdomain.RootRunning
	RootExited        = processdomain.RootExited
	CleanupPending    = processdomain.CleanupPending
	CleanupConfirmed  = processdomain.CleanupConfirmed
	CleanupUnverified = processdomain.CleanupUnverified
	SupervisorRunning = processdomain.SupervisorRunning
	SupervisorExited  = processdomain.SupervisorExited
	SupervisorUnknown = processdomain.SupervisorUnknown
	CancelRequested   = client.CancelRequested
	AlreadyTerminal   = client.AlreadyTerminal
	CancelUnknown     = client.CancelUnknown
)

type Gate interface {
	Lock()
	Unlock()
}

// The launch intent and its reservation live in the domain and the journal
// port, which the repository that publishes them shares.
type (
	Intent             = processdomain.Intent
	ReservationStatus  = repo.ReservationStatus
	ReservationReceipt = repo.ProcessReceipt
	Reservation        = repo.ProcessReservation
)

const (
	Reserved = repo.Reserved
	Existing = repo.Existing
)

// ChildCompletion is an optional internal notification from the SAME child.
// It waits for the existing lifecycle owner, without another OS wait, lookup,
// probe, signal or polling. Success is not terminal, drained-output or cleanup
// proof and grants no READ admission, disclosure, renewal or recovery authority.
type ChildCompletion interface {
	WaitForCompletion(context.Context) error
}

// NativeFailure classifies a one-attempt boundary result without disclosing OS
// errors/paths. Unknown is irreversible here; it never authorizes another effect.
type NativeFailure struct {
	Reason  NativeRefusalReason
	Unknown bool
	// FilesystemUnsupported is a measured pre-start class mismatch, not an OS message.
	FilesystemUnsupported bool
}

func (e *NativeFailure) Error() string { return "PROCESS_NATIVE_UNAVAILABLE" }

// Scope comes from the trusted selected runtime producer, never a request. It
// is correlation/policy context, not admission or native qualification proof.
type Scope struct {
	RuntimeID, WorkspaceID, Root, Cwd string
	RootIdentity                      authority.RootIdentity
	Write                             bool
}

// InvocationPreparer constructs one immutable launch without process/provider
// effects, journal publication or authority renewal. IO (if needed for read-only
// preparation) runs outside owner callbacks. No unapproved executor fallback.
type InvocationPreparer interface {
	Scope() Scope
	Prepare(context.Context, Invocation) (Selected, error)
}
