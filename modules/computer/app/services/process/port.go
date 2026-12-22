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
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/modules/computer/domain/process"
)

// The launch types live in the launch ports and the domain; these names stay for
// the process owners and the content-pinned producers that use them.
type (
	Execution       = capability.Execution
	Seal            = client.Seal
	SpawnRequest    = client.Spawn
	Prepared        = client.Prepared
	RootState       = client.RootState
	Cleanup         = client.Cleanup
	SupervisorState = client.SupervisorState
	Window          = client.Window
	Observation     = client.Observation
	CancelStatus    = client.CancelStatus
	CancelReceipt   = client.CancelReceipt
	Child           = client.Child
	Invocation      = processdomain.Invocation
	Selected        = client.Selected
	PolicyBound     = client.PolicyBound
)

const (
	RootRunning       = client.RootRunning
	RootExited        = client.RootExited
	CleanupPending    = client.CleanupPending
	CleanupConfirmed  = client.CleanupConfirmed
	CleanupUnverified = client.CleanupUnverified
	SupervisorRunning = client.SupervisorRunning
	SupervisorExited  = client.SupervisorExited
	SupervisorUnknown = client.SupervisorUnknown
	CancelRequested   = client.CancelRequested
	AlreadyTerminal   = client.AlreadyTerminal
	CancelUnknown     = client.CancelUnknown
)

type Gate interface {
	Lock()
	Unlock()
}

type Intent struct {
	OperationID string
	Binding     peer.TaskBinding
	Seal        Seal
	Deadline    time.Time
}

type ReservationStatus string

const (
	Reserved ReservationStatus = "reserved"
	Existing ReservationStatus = "existing"
)

type ReservationReceipt struct {
	Status ReservationStatus
	Intent Intent
}

// Reserve atomically publishes the exact intent before effects. Existing is
// observation only, including after restart. Nil/error/mismatched ACK is unknown.
// The root journal owner supplies this port; this module does not add a journal.
type Reservation interface {
	Reserve(context.Context, Intent) (*ReservationReceipt, error)
}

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
