package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Acknowledges reports that a Close result closed exactly the original binding.
// Anything else is no evidence that the connector stopped.
func Acknowledges(closed bool, acknowledged, original identity.Binding) bool {
	return closed && acknowledged == original
}

// CloseReceipt is what the session acknowledged of one close. Recovery is its
// word on what may be opened next, empty where it says nothing.
type CloseReceipt struct {
	Binding  identity.Binding
	Recovery string
}

// RecoveryRefusal says why a Close that did not settle recovery refuses the
// next step. Recovery is the receipt's own word; only "settled" refuses
// nothing, and an unknown operation stays an unknown outcome.
func RecoveryRefusal(recovery string) error {
	switch recovery {
	case "settled":
		return nil
	case "pending_operation":
		return domain.ErrConnectorRecoveryPending
	case "operation_unknown":
		return domain.ErrConnectorUnknown
	case "authority_unknown":
		return domain.ErrConnectorRecoveryAuthority
	}
	return domain.ErrConnectorRecovery
}

// SessionEnd is why Farol closed a connector session.
type SessionEnd string

const (
	EndedByOwner SessionEnd = "owner"
	EndedByQuit  SessionEnd = "quit"
	// EndedByChange: a change of the authority, a drain or a repair replaced it.
	EndedByChange SessionEnd = "change"
	// EndedByLoss: its transport was lost, or its start could not be kept.
	EndedByLoss SessionEnd = "lost"
)

// Session is the connector session of this run as others may name it: the open
// one, or the last one with why it was closed. The zero value is none. It
// carries no endpoint and no secret.
type Session struct {
	Binding identity.Binding
	// Open until its close is acknowledged: a close of unknown outcome leaves it.
	Open  bool
	Ended SessionEnd
}

// Closure is the acknowledgement of one close of the session. Closed is
// false where nothing was closed; the rest then says nothing.
type Closure struct {
	Closed  bool
	Binding identity.Binding
	// Recovery is the receipt's own word on what may be opened next.
	Recovery string
	// OperationID names this close and Digest is that of its reply, which the
	// original stop's journal compares.
	OperationID string
	Digest      string
}

// Process is the connector process as this process holds it.
type Process struct {
	Running    bool
	Unresolved bool
	Starting   bool
	// Ended: the end of the client was seen, while its group is still owned.
	Ended bool
	// Unrecorded: what is unresolved could not be recorded, so no Stop settles it.
	Unrecorded bool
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
	// Unmeasured are the folders that could not be measured. Their evidence
	// stays, and they hold nothing back.
	Unmeasured []string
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

// KeyBinding names the settings a window authorized for the credential write.
type KeyBinding struct {
	Revision   uint64
	ComputerID string
}

// KeyRecovery names a key change that can still be settled.
type KeyRecovery struct {
	Generation uint64
	Revision   uint64
	TunnelID   *string
}

// Same reports that both name one recovery, or that neither names any.
func (r *KeyRecovery) Same(other *KeyRecovery) bool {
	if r == nil || other == nil {
		return r == other
	}
	if r.Generation != other.Generation || r.Revision != other.Revision || (r.TunnelID == nil) != (other.TunnelID == nil) {
		return false
	}
	return r.TunnelID == nil || *r.TunnelID == *other.TunnelID
}

// CloseCommand closes the current slot. The caller has already validated the
// request's wire shape. Binding must equal the current slot's binding.
// OriginalStopParent names an original C7 Stop parent, or is empty. Ordinary
// is a Close without a reason, the only kind that may retain its participant;
// OwnerStop is a Close for an owner stop. OwnerID and ComputerID are recorded
// in the closed origin.
type CloseCommand struct {
	OperationID        string
	Binding            identity.Binding
	OriginalStopParent string
	Ordinary           bool
	OwnerStop          bool
	// ClientGone: nothing reads the endpoint's files again.
	ClientGone bool
	OwnerID    string
	ComputerID string
}

// Shaped reports a command within the limits of the values it names. No parent
// is an ordinary command.
func (c CloseCommand) Shaped() bool {
	return c.Binding.Valid() && (c.OriginalStopParent == "" || identity.ValidID(c.OriginalStopParent))
}
