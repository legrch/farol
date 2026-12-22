package turn

// The words a Codex host already reads for a Route B turn. This package is their
// one owner: an adapter writes them, with its own HTTP status, and decides
// nothing from their text.
const (
	ProviderBusy         Code = "FAROL_PROVIDER_BUSY"
	ProviderClosed       Code = "FAROL_PROVIDER_CLOSED"
	ContinuationRequired Code = "FAROL_CONTINUATION_REQUIRED"
	ContinuationForeign  Code = "FAROL_CONTINUATION_FOREIGN"
	ContinuationMissing  Code = "FAROL_CONTINUATION_NOT_FOUND"
	// ContinuationInvalid is what the host reads for a refused output; the
	// Output codes below say why, for diagnostics.
	ContinuationInvalid Code = "FAROL_CONTINUATION_INVALID"
	OutputState         Code = "FAROL_CONTINUATION_STATE_INVALID"
	OutputIdentity      Code = "FAROL_CONTINUATION_IDENTITY_INVALID"
	OutputBinding       Code = "FAROL_CONTINUATION_BINDING_INVALID"
	OutputInput         Code = "FAROL_CONTINUATION_INPUT_INVALID"
	OutputCardinality   Code = "FAROL_CONTINUATION_CARDINALITY_INVALID"
	OutputCall          Code = "FAROL_CONTINUATION_CALL_INVALID"
	OutputValue         Code = "FAROL_CONTINUATION_OUTPUT_INVALID"
	OutputReplay        Code = "FAROL_CONTINUATION_REPLAY_INVALID"
	AlreadySubmitted    Code = "FAROL_TURN_ALREADY_SUBMITTED"
	IntentConflict      Code = "FAROL_TURN_INTENT_CONFLICT"
	StateUnknown        Code = "FAROL_TURN_STATE_UNKNOWN"
	JournalUnavailable  Code = "FAROL_TURN_JOURNAL_UNAVAILABLE"
	TurnState           Code = "FAROL_TURN_STATE_INVALID"
	TurnExpired         Code = "FAROL_TURN_EXPIRED"
	HostLost            Code = "FAROL_HOST_DELIVERY_LOST"
	SummaryBusy         Code = "FAROL_COMPACTION_TURN_ACTIVE"
	ThreadBusy          Code = "ROUTE_B_THREAD_BUSY"
	CallState           Code = "FAROL_TOOL_CALL_STATE_INVALID"
	StreamInvalid       Code = "FAROL_PROVIDER_STREAM_INVALID"
	ResultInvalid       Code = "FAROL_PROVIDER_RESULT_INVALID"
)
