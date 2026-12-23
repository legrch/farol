package operation

import "testing"

const unsent = `{"operationId":"` + one + `","beforeDispatch":true,"result":{"state":"failed_before_submit","code":"CHATGPT_SUBMIT_UNAVAILABLE","deltaCount":"0","observedCharacters":"0","attachmentCount":"0","totalBytes":"0"}}`

const finished = `{"operationId":"` + one + `","beforeDispatch":false,"result":{"state":"completed","deltaCount":"2","observedCharacters":"9007199254740991","attachmentCount":"4","totalBytes":"7","stagingCleanup":"removed"}}`

func TestAResultIsRetainedAsGiven(t *testing.T) {
	h := started(t, private(t))
	h.record("chat.operation.prepare", previews)
	h.refused("chat.operation.retain", finished, "CHATGPT_TASK_JOURNAL_TRANSITION")
	h.intent(key)
	held := h.record("chat.operation.retain", finished)
	result := held.Result
	if held.Phase != "result_retained" || result == nil || result.State != "completed" || result.Code != nil ||
		result.DeltaCount != "2" || result.ObservedCharacters != "9007199254740991" || result.AttachmentCount != "4" ||
		result.TotalBytes != "7" || *result.StagingCleanup != "removed" {
		t.Fatal(held, result)
	}
}

func TestAStopBeforeTheIntentIsRetainedAndACountPastTheRecordIsRefused(t *testing.T) {
	h := started(t, private(t))
	h.record("chat.operation.prepare", previews)
	held := h.record("chat.operation.retain", unsent)
	if held.Phase != "result_retained" || *held.Result.Code != "CHATGPT_SUBMIT_UNAVAILABLE" {
		t.Fatal(held)
	}
	huge := `{"operationId":"` + one + `","beforeDispatch":false,"result":{"state":"completed","deltaCount":"18446744073709551615","observedCharacters":"0","attachmentCount":"0","totalBytes":"0"}}`
	h.refused("chat.operation.retain", huge, "CHATGPT_TASK_JOURNAL_FAILED")
}
