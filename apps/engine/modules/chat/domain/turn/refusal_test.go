package turn

import "testing"

// The words are a contract with the host; renaming one is a wire change.
func TestRefusalWords(t *testing.T) {
	for code, word := range map[Code]string{
		ProviderBusy: "FAROL_PROVIDER_BUSY", ProviderClosed: "FAROL_PROVIDER_CLOSED",
		ContinuationRequired: "FAROL_CONTINUATION_REQUIRED", ContinuationForeign: "FAROL_CONTINUATION_FOREIGN",
		ContinuationMissing: "FAROL_CONTINUATION_NOT_FOUND", ContinuationInvalid: "FAROL_CONTINUATION_INVALID",
		OutputState: "FAROL_CONTINUATION_STATE_INVALID", OutputIdentity: "FAROL_CONTINUATION_IDENTITY_INVALID",
		OutputBinding: "FAROL_CONTINUATION_BINDING_INVALID", OutputInput: "FAROL_CONTINUATION_INPUT_INVALID",
		OutputCardinality: "FAROL_CONTINUATION_CARDINALITY_INVALID", OutputCall: "FAROL_CONTINUATION_CALL_INVALID",
		OutputValue: "FAROL_CONTINUATION_OUTPUT_INVALID", OutputReplay: "FAROL_CONTINUATION_REPLAY_INVALID",
		AlreadySubmitted: "FAROL_TURN_ALREADY_SUBMITTED", IntentConflict: "FAROL_TURN_INTENT_CONFLICT",
		StateUnknown: "FAROL_TURN_STATE_UNKNOWN", JournalUnavailable: "FAROL_TURN_JOURNAL_UNAVAILABLE",
		TurnState: "FAROL_TURN_STATE_INVALID", TurnExpired: "FAROL_TURN_EXPIRED",
		HostLost: "FAROL_HOST_DELIVERY_LOST", SummaryBusy: "FAROL_COMPACTION_TURN_ACTIVE",
		ThreadBusy: "ROUTE_B_THREAD_BUSY", CallState: "FAROL_TOOL_CALL_STATE_INVALID",
		StreamInvalid: "FAROL_PROVIDER_STREAM_INVALID", ResultInvalid: "FAROL_PROVIDER_RESULT_INVALID",
	} {
		if code.Error() != word {
			t.Error(code, word)
		}
	}
}
