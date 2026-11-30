package mutation

import "time"

// Retention values approved by the owner on 2026-11-27 (doc 39). Settled
// history is kept for exactly the replay floor: a repeated Shell operationId
// is observed, never started again, for at least this long after the last
// write. Unfinished and UNKNOWN groups expire later, with an audit copy.
const (
	retentionSettled = 7 * 24 * time.Hour
	retentionUnknown = 30 * 24 * time.Hour
	retentionOverdue = 14 * 24 * time.Hour
	retentionGroups  = 256
	retentionBytes   = 4 << 20
	retentionBatch   = 512

	// The old builds refuse a store above these walls (freshInventoryMaxFiles
	// and freshInventoryBytes). They guard rollback headroom and the start's
	// unknown flag; they never authorize a deletion.
	retentionWallNames = 4096
	retentionWallBytes = 64 << 20
)

// retentionPolicy holds the pass values. Zero fields take the approved value;
// bounded() also enforces the floors, so no caller can shorten them.
type retentionPolicy struct {
	// settled is the age a settled group must exceed, and the replay floor.
	settled time.Duration
	// unknown is the age at which a protected group expires.
	unknown time.Duration
	// overdue starts a pass for any prunable group older than it.
	overdue time.Duration
	// groups and bytes start a pass once that much is prunable.
	groups int
	bytes  int64
	// batch bounds the groups one pass may select, never above 512.
	batch int
}

func defaultRetentionPolicy() retentionPolicy {
	return retentionPolicy{
		settled: retentionSettled, unknown: retentionUnknown, overdue: retentionOverdue,
		groups: retentionGroups, bytes: retentionBytes, batch: retentionBatch,
	}
}

// bounded returns the policy with unset fields defaulted and the two floors
// applied: settled never below 7 days, unknown never below 30 days or below
// settled. The trigger thresholds and the size walls only decide when a pass
// starts; none of them can lower an age.
func (p retentionPolicy) bounded() retentionPolicy {
	d := defaultRetentionPolicy()
	p.settled = max(p.settled, d.settled)
	p.unknown = max(p.unknown, d.unknown, p.settled)
	if p.overdue <= 0 {
		p.overdue = d.overdue
	}
	if p.groups <= 0 {
		p.groups = d.groups
	}
	if p.bytes <= 0 {
		p.bytes = d.bytes
	}
	if p.batch <= 0 {
		p.batch = d.batch
	}
	p.batch = min(p.batch, d.batch)
	return p
}
