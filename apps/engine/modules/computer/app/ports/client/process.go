package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// The process launch port: what a trusted native producer of one selected
// process operation offers the process service, and what the service gives
// it. The process service and its infrastructure producers share these
// types; neither owns the other.

// Spawn is the one start attempt of a prepared launch.
type Spawn struct {
	Deadline time.Time
	// Check re-observes the selected current owners after native preparation and
	// immediately before the one start attempt, outside every app/owner gate.
	Check func(context.Context) error
}

// Prepared is a selected launch, never a lookup by body IDs. Spawn is one attempt.
// Its producer owns the exact child, output, deadline and cancellation request.
// It must not automatically signal again after a refused/unknown signal.
type Prepared interface {
	PolicyBound
	Seal() process.Seal
	Spawn(context.Context, Spawn) (Child, error)
}

type CancelReceipt struct {
	Handle string
	Status process.CancelStatus
}

// ChildInput writes once to the original live child. An error after
// handoff cannot prove that the command received no bytes.
type ChildInput interface {
	Input(context.Context, string, bool) error
}

type Child interface {
	Handle() string
	Read(context.Context, process.Window) (*process.Observation, error)
	Cancel(context.Context) (*CancelReceipt, error)
}

// Selected binds the prepared seal to an independent exact invocation copy.
// Seal/Invocation/Scope are pure immutable value observations, never native IO.
// Its digest covers runtime/session/model/admission, args/stdin and trusted
// executable/environment/root policy. It never persists command text itself.
type Selected interface {
	Prepared
	Invocation() process.Invocation
}

// PolicyBound is a pure comparison with the SAME current coherent authority
// snapshot. It runs under WithSnapshot and must perform no IO, evidence lookup,
// admission or renewal. A prepared restrictive profile cannot use another
// participant's broader policy just because cwd is still permitted.
type PolicyBound interface {
	MatchesPolicy(authority.Snapshot) bool
}

type ObservedWorkspace struct {
	WorkspaceID, Root string
	RootIdentity      authority.RootIdentity
}

// ObservationWorkspace is a trusted, fixed workspace selection, never a body
// path or mutable callback. Its producer re-observes the physical root using
// qualified no-follow semantics on EVERY call; saved approval metadata is not
// fresh physical proof. Calls run before owner gates and must not mutate,
// execute, renew admission, select another root or automatically retry failure.
type ObservationWorkspace interface {
	ObserveWorkspace(context.Context) (*ObservedWorkspace, error)
}

// ChildCompletion is an optional internal notification from the SAME child.
// It waits for the existing lifecycle owner, without another OS wait, lookup,
// probe, signal or polling. Success is not terminal, drained-output or cleanup
// proof and grants no READ admission, disclosure, renewal or recovery authority.
type ChildCompletion interface {
	WaitForCompletion(context.Context) error
}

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
	PolicyBound
	Scope() Scope
	Prepare(context.Context, process.Invocation) (Selected, error)
}

// Window is process.Window for the process package, whose bytes are pinned to
// its last qualification on a Mac. It goes with the next one.
type Window = process.Window
