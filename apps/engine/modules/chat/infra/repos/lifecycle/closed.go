package lifecycle

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// ClosedInspection is metadata for a canonical, currently empty journal. The
// normal inspection refuses retirement; the interrupted variant copies it.
// It is diagnostic data, never recovery, admission, clean
// retirement or permission to repeat an unknown operation. Incarnations includes
// only the recorded generation history, not an inventory of the profile.
type ClosedInspection struct {
	Scope          journal.Scope
	Root           journal.Root
	SnapshotDigest [32]byte
	Version        int
	Revision       uint64
	Incarnations   []string
	Retirement     *journal.RetirementWrite `json:"-"`
}

// Reuse the existing canonical decoder and inspection policy, then copy the
// actual empty retirement write. Never reconstruct a receipt from diagnostics.
func interruptedRetirementInspectionMetadata(raw []byte, root Root, scope journal.Scope, limits Limits) (ClosedInspection, error) {
	value, err := inspectRecord(raw, root, limits)
	if err != nil {
		return ClosedInspection{}, err
	}
	if value.Scope != scope || value.WriteCount != 0 || value.TurnCount != 0 || value.PlanCount != 0 || value.Retirement == nil || value.Retirement.TurnCount != 0 {
		return ClosedInspection{}, failure(Refused, false)
	}
	record, err := decode(raw, limits)
	if err != nil {
		return ClosedInspection{}, failure(Invalid, false)
	}
	w := record.Retirement
	if w == nil || w.Scope != scope || w.Root != value.Root || w.PreviousRevision != 0 || w.Revision != 1 || w.Turns == nil || len(w.Turns) != 0 {
		return ClosedInspection{}, failure(Refused, false)
	}
	retirement := journal.CopyRetirement(*w)
	return ClosedInspection{Scope: value.Scope, Root: value.Root, SnapshotDigest: value.SnapshotDigest,
		Version: value.Version, Revision: w.Revision, Incarnations: append([]string(nil), value.Incarnations...), Retirement: &retirement}, nil
}

func copyClosedInspection(value ClosedInspection) ClosedInspection {
	value.Incarnations = append([]string(nil), value.Incarnations...)
	if value.Retirement != nil {
		w := journal.CopyRetirement(*value.Retirement)
		value.Retirement = &w
	}
	return value
}

// WithClosedInspection retains the EXISTING claim lock through inspect and the
// final recheck. It creates, writes, deletes and syncs nothing. Callers may nest
// results and handoff inspections inside inspect to retain all three claims.
// Callback metadata is provisional until this function returns nil, and conveys
// no ongoing lock after return. The callback must not mutate inspected storage.
// Limits cannot exceed the existing boot budget (1 MiB, 4096 records).
func WithClosedInspection(ctx context.Context, root Root, scope journal.Scope, limits Limits, inspect func(ClosedInspection) error) error {
	if ctx == nil || ctx.Err() != nil {
		return failure(Cancelled, false)
	}
	if inspect == nil || !opaque.Valid(root.ProfileID) || !opaque.Valid(scope.BackendGeneration) || scope.ProfileID != root.ProfileID || !validLimits(limits) || limits.Bytes > 1024*1024 || limits.Records > 4096 {
		return failure(Invalid, false)
	}
	return withClosedInspection(ctx, root, scope, limits, inspect)
}

func closedInspectionMetadata(value *Inspection, scope journal.Scope) (ClosedInspection, error) {
	if value == nil || value.Scope != scope || value.WriteCount != 0 || value.TurnCount != 0 || value.PlanCount != 0 || value.Retirement != nil {
		return ClosedInspection{}, failure(Refused, false)
	}
	return ClosedInspection{Scope: value.Scope, Root: value.Root, SnapshotDigest: value.SnapshotDigest,
		Version: value.Version, Incarnations: append([]string(nil), value.Incarnations...)}, nil
}

func closedInspectionCallback(ctx context.Context, value ClosedInspection, recheck func() error, inspect func(ClosedInspection) error) error {
	if ctx.Err() != nil {
		return failure(Cancelled, false)
	}
	value = copyClosedInspection(value)
	callbackErr := inspect(value)
	// Even a failed callback must recheck before releasing the claim. A changed
	// observation wins over the callback error; neither authorizes a retry.
	if err := recheck(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return failure(Cancelled, false)
	}
	return callbackErr
}
