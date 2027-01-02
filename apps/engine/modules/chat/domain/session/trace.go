package session

// The traces a compaction leaves beside its session: the content of a summary
// until its checkpoint, how far the request for it came, and which
// conversation was committed to detach.

import "github.com/legrch/farol/apps/engine/kernel/domain/codec"

// Summary is validated content waiting for its checkpoint.
type Summary struct {
	OperationID         string
	Binding             Binding
	ProviderOperationID string
	SourceCursor        string
	Content             Content
}

// Receipt answers a kept summary. The route alias is no observed model or
// effort, so both stay null.
func (s Summary) Receipt(boundary string) SummaryReceipt {
	return SummaryReceipt{
		Outcome:             ReceiptCompleted,
		ProviderOperationID: s.ProviderOperationID,
		SourceCursor:        s.SourceCursor,
		Content:             s.Content.Value(),
		Summarizer: codec.Object{
			{
				Name:  "engine",
				Value: "current_chatgpt",
			}, {
				Name:  "provider",
				Value: "chatgpt-web",
			},
			{
				Name:  "observedModel",
				Value: nil,
			}, {
				Name:  "observedEffort",
				Value: nil,
			},
			{
				Name:  "providerOperationId",
				Value: s.ProviderOperationID,
			},
			{
				Name:  "sourceBoundary",
				Value: boundary,
			}, {
				Name:  "sourceCursor",
				Value: s.SourceCursor,
			},
		},
	}
}

// Progress is how far a summary request has come.
type Progress string

const (
	// Prepared: nothing can have reached the conversation.
	Prepared     Progress = "prepared"
	PossibleSend Progress = "possible_send"
	SentUnknown  Progress = "outcome_unknown"
)

// Attempt is the durable trace of one summary request.
type Attempt struct {
	OperationID     string
	Binding         Binding
	Source          Source
	SourceBoundary  string
	Phase           Progress
	ConversationURL *string
	TurnUserID      *string
	TurnAssistantID *string
}

// Retirement proves which conversation an operation committed to detach.
type Retirement struct {
	OperationID  string
	Binding      Binding
	Epoch        int64
	SourceCursor string
}

// TaskBinding is a task's stored context by the binding its session names, or
// its key alone when that session cannot say.
type TaskBinding struct {
	Readable bool
	// Unstored: there is no session record and no summary request, as a
	// compaction that ended before its session was stored leaves a context.
	Unstored bool
	Binding  Binding
	Key      string
}

// Inventory is the live tasks of the task registry. Its zero value says the
// registry was not loaded, and then nothing is known to be an orphan.
type Inventory struct {
	Loaded bool
	Tasks  []string
}

// Swept is what one sweep of closed tasks did: the tasks whose context it
// deleted, the directories whose owner it could not tell, and the tasks it
// could not delete.
type Swept struct {
	Deleted    []string
	Unreadable int
	Failed     []string
}
