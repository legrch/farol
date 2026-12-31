package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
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
// app/capabilities/admission owns the concrete lifecycle projection. Production
// still requires a qualified durable AdmissionJournal and exclusive composition.
// Ordinary Chat turns require the Chat owner's separate contract.
type CurrentTaskAdmission interface {
	WithCurrent(context.Context, func(*task.CurrentBinding) error) error
}

// SelectedJournal is one immutable trusted route on the task's owning journal.
// An effect turn uses this SAME object for Task state and current admission;
// boot must not substitute a cache, request-selected owner or another journal.
type SelectedJournal interface {
	repo.TurnJournal
	CurrentTaskAdmission
	// Selection is the route's trusted selection; request IDs cannot select
	// another admission or turn.
	Selection() task.CurrentBinding
	// Fence closes this route in memory synchronously, without IO, after an
	// unknown effect or persistence result. It cannot reopen through reads.
	Fence()
	// Sendable is asked before a provider effect or a delivery to the parent,
	// after the parent wait. It reads memory only and waits for no writer. It
	// refuses once another turn holds the route or the journal can no longer
	// publish and, for every action but a delivery or an admitted cancellation,
	// once the route was fenced or admission withdrawn.
	Sendable(task.Action) error
	// Revoke invalidates before durable IO; callers perform any separate
	// Computer update only after this method releases the owner gate.
	Revoke(context.Context) error
}
