package check

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestTheClickAndTheIntentAreSeparateFacts(t *testing.T) {
	for _, row := range []struct {
		phase, event            string
		intended, notDispatched bool
		state                   operation.State
		code                    string
	}{
		{"not_attempted", "CHATGPT_TASK_CANCELLED", false, false, operation.FailedBeforeSubmit, "CHATGPT_TASK_CANCELLED"},
		{"not_attempted", "CHATGPT_TASK_CANCELLED", true, false, operation.FailedBeforeSubmit, "CHATGPT_TASK_CANCELLED"},
		{"awaiting_acknowledgement", "CHATGPT_TASK_CANCELLED", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_CANCELLED"},
		{"not_attempted", "throw", false, false, operation.FailedBeforeSubmit, "CHATGPT_SUBMIT_UNAVAILABLE"},
		{"not_attempted", "document", false, false, operation.FailedBeforeSubmit, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"},
		{"not_attempted", "throw", true, false, operation.FailedBeforeSubmit, "CHATGPT_SUBMIT_UNAVAILABLE"},
		{"awaiting_acknowledgement", "throw", true, true, operation.FailedBeforeSubmit, "CHATGPT_SUBMIT_UNAVAILABLE"},
		{"awaiting_acknowledgement", "document", true, true, operation.FailedBeforeSubmit, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"},
		{"awaiting_acknowledgement", "throw", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_ERROR"},
		{"awaiting_acknowledgement", "document", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_PAGE_LOST"},
		{"submitted", "throw", true, true, operation.OutcomeUnknown, "CHATGPT_TASK_ERROR"},
		{"submitted", "document", true, true, operation.OutcomeUnknown, "CHATGPT_TASK_PAGE_LOST"},
		{"submitted", "throw", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_ERROR"},
		{"submitted", "document", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_PAGE_LOST"},
		{"submitted", "click", true, false, operation.SendRequested, ""},
		{"submitted", "CHATGPT_SUBMIT_UNAVAILABLE", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_ERROR"},
		{"awaiting_acknowledgement", "CHATGPT_SUBMIT_UNAVAILABLE", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_ERROR"},
		{"not_attempted", "CHATGPT_SIGN_IN_REQUIRED", false, false, operation.NotAuthenticated, "CHATGPT_SIGN_IN_REQUIRED"},
		{"submitted", "CHATGPT_SIGN_IN_REQUIRED", true, false, operation.OutcomeUnknown, "CHATGPT_TASK_PAGE_LOST"},
	} {
		got, cause, err := Judge(Page{Phase: row.phase, Event: row.event, NotDispatched: row.notDispatched}, row.intended)
		if err != nil || got.State != row.state || got.Code != row.code || cause != "" {
			t.Fatal(row, got, cause, err)
		}
	}
}

func TestWhatThePageShowed(t *testing.T) {
	for _, code := range []string{"CHATGPT_TASK_IN_PROGRESS",
		"CHATGPT_PAGE_UNREACHABLE",
		"CHATGPT_UI_UNRECOGNIZED",
		"CHATGPT_COMPOSER_UNAVAILABLE",
		"CHATGPT_SUBMIT_UNAVAILABLE",
		"CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT",
		"CHATGPT_APP_TARGET_INVALID",
		"CHATGPT_APP_SELECTION_MISSING",
		"CHATGPT_APP_SELECTION_AMBIGUOUS",
		"CHATGPT_APP_SELECTION_CONFLICT",
		"CHATGPT_APP_SELECTION_LOST",
		"CHATGPT_COMPOSER_DRAFT_PRESENT",
		"CHATGPT_TEMPORARY_CHAT_REQUIRED",
		"CHATGPT_INSTANT_MODEL_REQUIRED",
		"CHATGPT_ATTACHMENT_CONTROL_UNAVAILABLE",
		"CHATGPT_ATTACHMENT_UPLOAD_FAILED",
		"CHATGPT_ATTACHMENT_UPLOAD_TIMEOUT"} {
		got, _, err := Judge(Page{Phase: "submitted", Event: code}, true)
		if err != nil || got.State != operation.OutcomeUnknown || got.Code != "CHATGPT_TASK_ERROR" {
			t.Fatal(code, got, err)
		}
		for _, intended := range []bool{false, true} {
			got, _, err := Judge(Page{Phase: "not_attempted", Event: code}, intended)
			if err != nil || got.State != operation.FailedBeforeSubmit || got.Code != code {
				t.Fatal(code, intended, got, err)
			}
		}
	}
	for _, code := range []string{"CHATGPT_TASK_PAGE_LOST",
		"CHATGPT_TASK_ERROR",
		"CHATGPT_USAGE_LIMITED",
		"CHATGPT_TASK_OUTPUT_CHANGED",
		"CHATGPT_TASK_TIMEOUT"} {
		if _, _, err := Judge(Page{Phase: "not_attempted", Event: code}, true); err != operation.ErrTransition {
			t.Fatal(code, err)
		}
		got, _, err := Judge(Page{Phase: "submitted", Event: code, Deltas: 2, Characters: 9}, true)
		if err != nil || got != (operation.Result{State: operation.OutcomeUnknown, Code: code, Deltas: 2, Characters: 9}) {
			t.Fatal(code, got, err)
		}
	}
}

func TestOnlyTheWindowShowsTheConnectionCause(t *testing.T) {
	for _, row := range []struct{ event, refusal, cause string }{
		{"session", "", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
		{"throw", "CHATGPT_TASK_JOURNAL_TRANSITION", "CHATGPT_TASK_JOURNAL_FAILED"},
		{"throw", "CONNECTION_CHECK_RUNTIME_NOT_RUNNING", "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"},
		{"throw", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
	} {
		got, cause, err := Judge(Page{Phase: "not_attempted", Event: row.event, IntentRefusal: row.refusal}, false)
		if err != nil || cause != row.cause || got.State != operation.FailedBeforeSubmit || got.Code != "CHATGPT_SUBMIT_UNAVAILABLE" {
			t.Fatal(row, got, cause, err)
		}
	}
}

func TestContradictionsAndUnsafeCountsGiveNoResult(t *testing.T) {
	for _, page := range []Page{
		{}, {Phase: "submitted", Event: "other"},
		{Phase: "submitted", Event: "click", Characters: 1},
		{Phase: "submitted", Event: "click", NotDispatched: true},
		{Phase: "submitted", Event: "click", Deltas: 1},
		{Phase: "submitted", Event: "CHATGPT_TASK_ERROR", Characters: operation.MaxInteger + 1},
		{Phase: "submitted", Event: "CHATGPT_TASK_ERROR", Characters: 1, Deltas: -1},
		{Phase: "submitted", Event: "throw", IntentRefusal: "NO"},
		{Phase: "not_attempted", Event: "session"},
		{Phase: "not_attempted", Event: "throw", Characters: 1},
		{Phase: "awaiting_acknowledgement", Event: "document", NotDispatched: true, Deltas: 1},
	} {
		if got, cause, err := Judge(page, true); err == nil || got != (operation.Result{}) || cause != "" {
			t.Fatal(page, got, cause, err)
		}
	}
	if _, _, err := Judge(Page{Phase: "submitted", Event: "click"}, false); err == nil {
		t.Fatal("click without intent")
	}
}
