package conversation

// ContextStage is where a task's context continuity stands, as the file's
// "phase" word. It is state, not the outcome of an operation.
type ContextStage string

const (
	ContextActive      ContextStage = "active"
	ContextQuiescing   ContextStage = "quiescing"
	ContextRequested   ContextStage = "checkpoint_requested"
	ContextValidated   ContextStage = "validated"
	ContextStored      ContextStage = "durably_stored"
	ContextOffered     ContextStage = "handoff_offered"
	ContextConfirmed   ContextStage = "host_context_confirmed"
	ContextRetired     ContextStage = "old_epoch_retired"
	ContextBlocked     ContextStage = "blocked"
	ContextUnconfirmed ContextStage = "outcome_unknown"
)

func (p ContextStage) valid() bool {
	switch p {
	case ContextActive, ContextQuiescing, ContextRequested, ContextValidated, ContextStored,
		ContextOffered, ContextConfirmed, ContextRetired, ContextBlocked, ContextUnconfirmed:
		return true
	}
	return false
}

// Source is empty when the summary names none.
type Source string

const (
	SourceAgent   Source = "retained_agent"
	SourceHistory Source = "canonical_history"
)

// ContextSummary is what a task shows of its context continuity.
type ContextSummary struct {
	Presence Presence
	Epoch    uint64
	Phase    ContextStage
	Source   Source
	Code     string
}

func (c ContextSummary) valid() bool {
	if c.Presence != Reported {
		return c.Presence <= Cleared && c == ContextSummary{Presence: c.Presence}
	}
	return c.Epoch >= 1 && c.Epoch <= maxInteger && c.Phase.valid() &&
		(c.Source == "" || c.Source == SourceAgent || c.Source == SourceHistory) &&
		(c.Code == "" || bounded(c.Code, codeLimit))
}
