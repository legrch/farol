package task

import (
	"os"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

const address = "https://chatgpt.com/c/12345678-abcd"

func finished(id, page string) string {
	return `{"operationId":"` + id + `","state":"completed","deltaCount":"3","observedCharacters":"42"` + page + `}`
}

func (h host) finished(body string) wire.ChatTaskFinished {
	h.t.Helper()
	var answer wire.ChatTaskFinished
	h.ok("chat.task.finish", body, "ChatTaskFinished", &answer)
	return answer
}

func granted(t *testing.T, state string) (host, wire.ChatTaskSubmitted) {
	t.Helper()
	h := started(t, state)
	h.prepared(one)
	got := h.submitted(one)
	if !got.Granted {
		t.Fatal(got)
	}
	return h, got
}

func TestAFinishedTaskLeavesItsConversationAndItsResult(t *testing.T) {
	state := private(t)
	h, sent := granted(t, state)
	got := h.finished(finished(one, `,"page":{"routed":true,"address":"`+address+`"}`))
	if !got.Removed || got.Saved == nil || got.Saved.View != "retained" || got.SavedFailure != nil || got.RecordFailure != nil {
		t.Fatal(got)
	}
	if _, err := os.Lstat(sent.Send.Files[0].StagedPath); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	record := got.Record
	if record == nil || record.OperationId != one || record.Phase != "result_retained" || record.Result == nil {
		t.Fatal(record)
	}
	// Go counts what it staged; the desktop is not asked.
	if held := record.Result; held.State != "completed" || held.Code != nil || held.DeltaCount != "3" || held.ObservedCharacters != "42" ||
		held.AttachmentCount != "1" || held.TotalBytes != "7" || *held.StagingCleanup != "removed" {
		t.Fatal(held)
	}
	if held := h.record(); held.Phase != "result_retained" {
		t.Fatal(held)
	}
	h.failed("chat.task.finish", finished(one, ""), "refused", "CHATGPT_TASK_JOURNAL_FAILED")
	h.failed("chat.task.finish", finished(other, ""), "refused", "CHATGPT_TASK_JOURNAL_FAILED")
}

// An address the next start would not open and a page the desktop may not name
// leave the conversation as it is; the result is kept all the same.
func TestAConversationThatIsNotKeptDoesNotLoseTheResult(t *testing.T) {
	for page, failure := range map[string]string{
		`,"page":{"routed":true,"address":"https://example.com/c/1"}`: "refused",
		"": "",
	} {
		h, _ := granted(t, private(t))
		got := h.finished(finished(one, page))
		told := ""
		if got.SavedFailure != nil {
			told = *got.SavedFailure
		}
		if told != failure || got.Saved != nil || got.Record == nil || got.RecordFailure != nil {
			t.Fatal(page, got)
		}
	}
}

func TestAResultThatIsNotKeptIsSaid(t *testing.T) {
	h, _ := granted(t, private(t))
	body := `{"operationId":"` + one + `","state":"completed","deltaCount":"18446744073709551615","observedCharacters":"0"}`
	got := h.finished(body)
	if got.Record != nil || got.RecordFailure == nil || *got.RecordFailure != "refused" || !got.Removed {
		t.Fatal(got)
	}
	if held := h.record(); held.Phase != "dispatch_intent" {
		t.Fatal(held)
	}
}

// The save of a task that sent nothing is done and writes nothing.
func TestATaskThatSentNothingKeepsNoConversation(t *testing.T) {
	state := private(t)
	h, _ := granted(t, state)
	got := h.finished(`{"operationId":"` + one + `","state":"failed_before_submit","code":"CHATGPT_SUBMIT_UNAVAILABLE","deltaCount":"0","observedCharacters":"0","page":{"routed":true}}`)
	if got.Saved == nil || got.Saved.View != "new" || got.Saved.Continuity != "not_observed" || got.Record == nil {
		t.Fatal(got)
	}
	if _, err := os.Lstat(filepath.Join(state, "chatgpt-conversation", "chatgpt-conversation.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	h.failed("chat.task.finish", `{"operationId":"`+one+`","state":"send_requested","deltaCount":"0","observedCharacters":"0"}`, "refused", "invalid_ingress_request")
}
