package turn

// CancelResult is what the page answered to a Cancel that may have clicked.
type CancelResult string

const (
	CancelConfirmed CancelResult = "cancelled"
	CancelUnknown   CancelResult = "outcome_unknown"
)

// Ticket names what a Cancel started on: the task and the admission that made
// it.
type Ticket struct {
	TaskID string
	TurnID string
}

// Valid reports whether the page gave a recognized cancellation answer.
func (r CancelResult) Valid() bool {
	return r == CancelConfirmed || r == CancelUnknown
}

// Cancellation is the answer a surviving page could not deliver to its engine.
type Cancellation struct {
	TaskID string
	TurnID string
	Result CancelResult
}

// Valid requires both the tab and the exact turn that received the click.
func (c Cancellation) Valid() bool {
	return c.TaskID != "" && c.TurnID != "" && c.Result.Valid()
}
