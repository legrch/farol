package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

// Process is the connector process as this process holds it.
type Process struct {
	Running, Unresolved, Starting bool
	// Recovering: what starts is the recovery of a lost connector.
	Recovering bool
	// Runtime names the running tunnel, empty where none runs.
	Runtime string
	// Session is that of the running or starting connector, or the last one of
	// this run.
	Session Session
	// KeepsStopping: the lost connector is no longer started again by itself.
	KeepsStopping bool
	// Restarts are the starts of a lost connector that count against its limit.
	Restarts Restarts
}

// LaunchWithdrawal is what became of the approved folders at a launch. Status and
// Code are the withdrawal's own.
type LaunchWithdrawal struct {
	Status RecordStatus
	Code   string
	// Settled says no vanished folder kept its evidence: a connector may start.
	Settled bool
	// Drifts are the folders that no longer compare with their saved pair, in
	// their saved order.
	Drifts []folder.Drift
	// Vanished counts the folders found gone and Withdrawn says they lost their
	// evidence.
	Vanished  int
	Withdrawn bool
}

// StopRecord says whether the settings took the owner's Stop. The zero value
// says that the Stop was not the owner's.
type StopRecord uint8

const (
	StopSaved StopRecord = iota + 1
	// StopUnsaved: the settings may still name a connection to give back.
	StopUnsaved
	// StopRefused: nothing was stopped or saved, but he asked.
	StopRefused
)

// KeyRecovery names a key change that can still be settled.
type KeyRecovery struct {
	Generation, Revision uint64
	TunnelID             *string
}
