package delegation

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/pkg/invocation"
)

func TestTaskWireFailureKeepsUncertaintyAndSanitizes(t *testing.T) {
	for _, tc := range []struct{ code, status string }{{"TASK_REQUEST_CANCELLED", "unknown"}, {"TASK_OUTCOME_UNKNOWN", "unknown"}, {"TASK_UNAVAILABLE", "unavailable"}, {"TASK_STATE_REFUSED", "refused"}, {"private\ntext", "unknown"}} {
		got, err := refusal(&Failure{Code: tc.code})
		if err != nil || got.Status != tc.status {
			t.Fatal(got, err)
		}
		if tc.code == "private\ntext" && got.Code != "TASK_OUTCOME_UNKNOWN" {
			t.Fatal("raw diagnostic escaped")
		}
	}
	if _, err := refusal(errors.New("private diagnostic")); err == nil {
		t.Fatal("unclassified failure invented a receipt")
	}
}

func TestTaskWireFailureClassifiesEveryAdmittedCode(t *testing.T) {
	refused := []string{"TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_NOT_FOUND", "TASK_OPERATION_CONFLICT", "TASK_PROJECT_BUSY", "TASK_STATE_REFUSED", "TASK_RUNTIME_INPUT_INVALID", "TASK_RUNTIME_IDENTITY_MISMATCH"}
	unavailable := []string{"TASK_UNAVAILABLE", "TASK_CAPABILITY_UNAVAILABLE", "TASK_RUNTIME_UNAVAILABLE", "TASK_RUNTIME_OWNER_UNAVAILABLE", "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE", "TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE", "TASK_RUNTIME_RESERVATION_UNAVAILABLE", "TASK_RUNTIME_PROVIDER_UNAVAILABLE", "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"}
	unknown := []string{"TASK_OUTCOME_UNKNOWN", "TASK_REQUEST_CANCELLED", "TASK_OBSERVATION_UNKNOWN", "TASK_RUNTIME_OUTCOME_UNKNOWN", "TASK_RUNTIME_RESERVATION_UNKNOWN", "TASK_NEW_CODE_9", strings.Repeat("A", 128)}
	for status, codes := range map[string][]string{"refused": refused, "unavailable": unavailable, "unknown": unknown} {
		for _, code := range codes {
			got, err := refusal(&Failure{Code: code})
			if err != nil || got.Status != status || got.Code != code || got.Data != nil {
				t.Fatal(code, status, got, err)
			}
		}
	}
	for _, code := range []string{"", strings.Repeat("A", 129), "task_unavailable", "TASK-UNAVAILABLE", "TASK UNAVAILABLE"} {
		got, err := refusal(&Failure{Code: code})
		if err != nil || got.Status != "unknown" || got.Code != "TASK_OUTCOME_UNKNOWN" {
			t.Fatal(code, got, err)
		}
	}
	wrapped, err := refusal(fmt.Errorf("wrapped: %w", &Failure{Code: "TASK_NOT_FOUND"}))
	if err != nil || wrapped.Status != "refused" || wrapped.Code != "TASK_NOT_FOUND" {
		t.Fatal(wrapped, err)
	}
}

func TestARequestAndAnAnswerThatDoNotFitAreToldApart(t *testing.T) {
	out, err := refusal(errRequest)
	if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
	// The method has run, so the pipe reports the outcome as unknown.
	if out, err := refusal(invocation.ErrAnswer); err == nil || out != nil {
		t.Fatal("invalid response published", out, err)
	}
}
