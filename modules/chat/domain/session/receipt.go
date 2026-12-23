package session

// Outcome is what one outside effect of a compaction said about itself.
type Outcome string

const (
	// ReceiptNotSubmitted: the summary certainly never left.
	ReceiptNotSubmitted Outcome = "not_submitted"
	// ReceiptCompleted: the summary came back.
	ReceiptCompleted Outcome = "completed"
	// ReceiptReady: the host can take the handoff.
	ReceiptReady Outcome = "ready"
	// ReceiptAwaiting: the host has the handoff and has not confirmed it.
	ReceiptAwaiting Outcome = "awaiting_confirmation"
	// ReceiptNotOffered: the handoff certainly never reached the host.
	ReceiptNotOffered Outcome = "not_offered"
	// ReceiptConfirmed: the host has the context.
	ReceiptConfirmed Outcome = "confirmed"
	// ReceiptRetired: the source of the old epoch is retired.
	ReceiptRetired Outcome = "retired"
	ReceiptBlocked Outcome = "blocked"
	// ReceiptUnknown: the effect may or may not have happened.
	ReceiptUnknown Outcome = "outcome_unknown"
)

// Receipt answers a handoff or a retirement. Code says why it is blocked or
// unknown, and HostContextRef names a confirmation.
type Receipt struct {
	Outcome        Outcome
	Code           string
	HostContextRef string
}

// SummaryAsk is one summary to ask for, or to observe.
type SummaryAsk struct {
	Binding            Binding
	Epoch              int64
	Request            Request
	ParentCheckpointID *string
}

// SummaryReceipt is what the summarizer said. Content and Summarizer are JSON
// values as they arrived; they are judged here, not by the summarizer. A nil
// Summarizer is one that was not named.
type SummaryReceipt struct {
	Outcome             Outcome
	Code                string
	ProviderOperationID string
	SourceCursor        string
	Content             any
	Summarizer          any
}

// RetirementAsk names the source of one epoch to retire.
type RetirementAsk struct {
	Binding     Binding
	Epoch       int64
	OperationID string
}
