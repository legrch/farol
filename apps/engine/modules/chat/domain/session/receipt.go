package session

// Outcome is what the records say of a summary.
type Outcome string

const (
	// ReceiptNotSubmitted: the summary certainly never left.
	ReceiptNotSubmitted Outcome = "not_submitted"
	// ReceiptCompleted: the summary came back.
	ReceiptCompleted Outcome = "completed"
)

// SummaryAsk names one summary.
type SummaryAsk struct {
	Binding Binding
	Request Request
}

// SummaryReceipt is what is known of a summary. Content and Summarizer are JSON
// values as they were kept; the compaction judges them.
type SummaryReceipt struct {
	Outcome             Outcome
	ProviderOperationID string
	SourceCursor        string
	Content             any
	Summarizer          any
}
