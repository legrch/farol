package conversation

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

type AgentPhase string

const (
	AgentRunning   AgentPhase = "running"
	AgentCompleted AgentPhase = "completed"
	AgentCancelled AgentPhase = "cancelled"
	AgentFailed    AgentPhase = "failed"
	AgentUnknown   AgentPhase = "outcome_unknown"
)

type Delivery string

const (
	DeliveryNone         Delivery = "not_applicable"
	DeliveryPending      Delivery = "pending"
	DeliveryAcknowledged Delivery = "acknowledged"
)

type Enforcement string

const (
	EnforcementNone     Enforcement = "not_applicable"
	EnforcementVerified Enforcement = "verified"
)

// Observation is empty for an Agent whose summary does not say.
type Observation string

const (
	ObservationCurrent     Observation = "current"
	ObservationUnavailable Observation = "unavailable"
)

// AgentSummary is what a task shows of its Agent. It has no field for the
// Agent's content.
type AgentSummary struct {
	Presence        Presence
	Binding         string
	Phase           AgentPhase
	WorkspaceID     string
	Delivery        Delivery
	Enforcement     Enforcement
	ResultAvailable bool
	Observation     Observation
}

// pending reports an Agent that still owes a result: it runs, or its parent has
// not acknowledged what it completed.
func (a AgentSummary) pending() bool {
	return a.Presence == Reported &&
		(a.Phase == AgentRunning || (a.Phase == AgentCompleted && a.Delivery != DeliveryAcknowledged))
}

// abandoned is what is left of an Agent that owes a result. No version runs one
// and nothing can take its result, so what became of it is not known. What says
// which assignment it was and where it ran is kept.
func (a AgentSummary) abandoned() AgentSummary {
	return AgentSummary{
		Presence:    Reported,
		Binding:     a.Binding,
		Phase:       AgentUnknown,
		WorkspaceID: a.WorkspaceID,
		Delivery:    DeliveryNone,
		Enforcement: EnforcementNone,
	}
}

func (a AgentSummary) valid() bool {
	if a.Presence != Reported {
		return a.Presence <= Cleared && a == AgentSummary{Presence: a.Presence}
	}
	return (a.Binding == "" || digest.Valid(a.Binding)) &&
		(a.Phase == AgentRunning || a.Phase == AgentCompleted || a.Phase == AgentCancelled ||
			a.Phase == AgentFailed || a.Phase == AgentUnknown) &&
		bounded(a.WorkspaceID, identifierLimit) &&
		(a.Delivery == DeliveryNone || a.Delivery == DeliveryPending || a.Delivery == DeliveryAcknowledged) &&
		(a.Enforcement == EnforcementNone || a.Enforcement == EnforcementVerified) &&
		(a.Observation == "" || a.Observation == ObservationCurrent || a.Observation == ObservationUnavailable)
}
