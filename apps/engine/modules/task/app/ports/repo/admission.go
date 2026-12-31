package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CurrentTaskAdmission is selected by trusted composition for this coding task
// before native execution. It must not derive permission from request IDs,
// backend generation, call IDs, Journal.Progress, or an ambient latest task.
//
// WithCurrent calls inspect once with an independent value synchronously under
// the lifecycle owner's gate. nil means absent/revoked; an error means unavailable.
// Entry and callback perform no IO: no native measurements, journal/provider
// reads, status polling or Computer calls. Callbacks must not mutate/reenter an
// owner. Computer qualifies native state first, then enters this owner; no
// Task-held path may acquire Computer. Completion/revoke invalidates under this
// gate, releases it, then performs a separate Computer update. Unsettled
// persistence/revocation must fence positive admission before any possible
// effect and cannot restore it from a cached snapshot or after restart.
//
// This is a required owner port, not a new grant issuer or lifecycle engine.
// infra/repos/task owns the concrete lifecycle projection. Production still
// requires a qualified durable AdmissionJournal and exclusive composition.
// Ordinary Chat turns require the Chat owner's separate contract.
type CurrentTaskAdmission interface {
	WithCurrent(context.Context, func(*task.CurrentBinding) error) error
}

// AdmissionJournal extends the existing Task journal with an atomic revoke CAS.
// Invalidate compares the complete task revision and admission binding, changes
// only admission state to revoked, retains Pending/provider evidence/operations,
// and increments revision. A failure may follow publication and never allows a
// retry or positive admission. No method may acquire Computer or call providers.
type AdmissionJournal interface {
	Journal
	Invalidate(context.Context, Snapshot) error
	// Fenced and Unreadable answer from memory, without waiting for a writer or
	// doing IO, and never turn false again. Fenced means nothing more can be
	// published; Unreadable means a read of the retained state has failed.
	Fenced() bool
	Unreadable() bool
	// List names every retained task and changes nothing.
	List(context.Context) ([]ProfileTask, error)
	// RejectUnstarted compares the snapshot and verifies empty create lineage
	// in the same write that closes the pending admission.
	RejectUnstarted(context.Context, Snapshot) error
	// Release compares the owner's exact selection and records only its time.
	Release(ctx context.Context, owner string, target task.Release, at uint64) (uint64, error)
}

// SelectedJournal is one immutable trusted route on the task's owning journal.
// Production NewOwned uses this SAME object for Task state and current admission;
// boot must not substitute a cache, request-selected owner or another journal.
type SelectedJournal interface {
	TurnJournal
	CurrentTaskAdmission
	// Selection is the route's trusted selection; request IDs cannot select
	// another admission or turn.
	Selection() task.CurrentBinding
	// Fence closes this route in memory synchronously, without IO, after an
	// unknown effect or persistence result. It cannot reopen through reads.
	Fence()
	// Sendable is asked before a provider effect or a delivery to the parent,
	// after the parent wait. It reads memory only and waits for no lock. It
	// refuses once another turn holds the route or the journal can no longer
	// publish and, for every action but a delivery or an admitted cancellation,
	// once the route was fenced or admission withdrawn.
	Sendable(task.Action) error
	// Revoke invalidates before durable IO; callers perform any separate
	// Computer update only after this method releases the owner gate.
	Revoke(context.Context) error
}
