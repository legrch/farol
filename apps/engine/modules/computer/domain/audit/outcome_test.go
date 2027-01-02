package audit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

// fixture reads one file of what the desktop's own rules answered before they
// moved here.
func fixture(t *testing.T, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil || json.Unmarshal(raw, out) != nil {
		t.Fatal(name, err)
	}
}

type recordedVerdict struct {
	Outcome  string
	Code     *string
	Unmapped int
}

func (r recordedVerdict) check(t *testing.T, got verdict, coded bool, of any) {
	t.Helper()
	got, strange := recordable(got, coded)
	code := ""
	if r.Code != nil {
		code = *r.Code
	}
	if got.outcome != r.Outcome || got.code != code || strange != (r.Unmapped == 1) {
		in, _ := json.Marshal(of)
		t.Errorf("%s: %s %q %v, the desktop said %s %q %d", in, got.outcome, got.code, strange, r.Outcome, code, r.Unmapped)
	}
}

func TestAnAnswerEndsAnOperationAsTheDesktopSaid(t *testing.T) {
	var recorded struct {
		Thrown  recordedVerdict
		Answers []struct {
			recordedVerdict
			Kind     string
			Value    json.RawMessage
			Rejected bool
		}
	}
	fixture(t, "desktop-answers.json", &recorded)
	if len(recorded.Answers) < 800 {
		t.Fatal(len(recorded.Answers))
	}
	for _, each := range recorded.Answers {
		got := answered(each.Kind, each.Value, each.Rejected)
		each.check(t, got, got.code != "", map[string]any{
			"kind":     each.Kind,
			"value":    each.Value,
			"rejected": each.Rejected,
		})
	}
	got := coded("OPERATION_SYNC_THROW")
	recorded.Thrown.check(t, got, true, "thrown")
}

func TestACodeSaysWhatItsListSays(t *testing.T) {
	for code, want := range map[string]string{
		"server_error":         outcomes["server_error"],
		"OPERATION_SYNC_THROW": unknown,
		unmapped:               unknown,
		"not a code":           "",
	} {
		if outcomes[code] != want {
			t.Error(code, outcomes[code])
		}
	}
	for code := range systemCodes {
		if outcomes[systemCodes[code]] == "" {
			t.Error("a system code outside the vocabulary", code)
		}
	}
	for _, code := range []string{providerError, unmapped, outcomeUnknown, resultUnconfirmed, "OPERATION_SYNC_THROW",
		"CONNECTION_HEALTH_FAILED", "CHATGPT_SEND_REQUESTED", "HTTP_OPERATION_FAILED", "HTTP_OPERATION_REJECTED"} {
		if outcomes[code] == "" {
			t.Error("a code of the rules outside the vocabulary", code)
		}
	}
}

// Every code of the vocabulary says the same wherever an answer holds it. A
// success beside an error member proves nothing.
func TestACodeEndsAnOperationTheSameInEveryShape(t *testing.T) {
	shapes := []string{`{"error":%}`, `{"error":{"code":%}}`, `{"error":{"kind":%}}`, `{"kind":%}`, `{"outcome":%}`,
		`{"code":%}`, `{"evidence":{"code":%}}`, `{"data":{"phase":%}}`, `{"data":{"failure":{"code":%}}}`}
	for code, listed := range outcomes {
		for _, shape := range shapes {
			value := strings.Replace(shape, "%", string(fields.Marshal(code)), 1)
			want := listed
			if want == done && strings.HasPrefix(value, `{"error"`) {
				want = unknown
			}
			if got := answered("general.update", []byte(value), false); got.outcome != want {
				t.Error(value, got, want)
			}
		}
	}
}

// Unconfirmed evidence outweighs whatever else an answer asserts.
func TestUnconfirmedEvidenceOutweighsAContradiction(t *testing.T) {
	for code, listed := range outcomes {
		if listed != unknown {
			continue
		}
		quoted := string(fields.Marshal(code))
		for _, status := range []string{done, refused, failed, pending, unknown} {
			for _, shape := range []string{`{"ok":false,"error":%,"status":"S"}`, `{"ok":true,"error":{"kind":"refused","code":%},"status":"S"}`,
				`{"status":"S","evidence":{"state":%}}`, `{"status":"S","data":{"outcome":%}}`} {
				value := strings.Replace(strings.Replace(shape, "%", quoted, 1), `"S"`, `"`+status+`"`, 1)
				if got := answered("general.update", []byte(value), false); got.outcome != unknown {
					t.Error(value, got)
				}
			}
		}
	}
	for _, value := range []string{`{"status":"done","connectorAttempt":{"outcome":"unknown"}}`, `{"status":"done","connectorSetup":{"state":"outcome_unknown"}}`} {
		if got := answered("general.update", []byte(value), false); got.outcome != unknown {
			t.Error(value, got)
		}
	}
}

// The answers the desktop's own tests named, as it hands them over.
func TestTheAnswersTheDesktopNamedStaySo(t *testing.T) {
	const operation = `"operationId":"44444444-4444-4444-8444-444444444444"`
	deep := func(state, code string) string {
		return `{"ok":true,"evidence":{"kind":"chatgpt.deep-test-result",` + operation + `,"state":"` + state + `","code":` + code + `}}`
	}
	for _, each := range []struct {
		kind     string
		value    string
		outcome  string
		code     string
		rejected bool
	}{
		{
			kind:    "chatgpt.run-connection-test",
			value:   deep("send_requested", "null"),
			outcome: done,
			code:    "CHATGPT_SEND_REQUESTED",
		},
		{
			kind:    "chatgpt.run-deep-test",
			value:   deep("failed_before_submit", `"CHATGPT_APP_SELECTION_LOST"`),
			outcome: refused,
			code:    "CHATGPT_APP_SELECTION_LOST",
		},
		{
			kind:    "chatgpt.run-deep-test",
			value:   deep("outcome_unknown", `"CHATGPT_APP_SELECTION_LOST"`),
			outcome: unknown,
			code:    "CHATGPT_APP_SELECTION_LOST",
		},
		{
			value:   `{"status":"outcome_unknown","reason":"helper_lifetime_unknown"}`,
			outcome: unknown,
			code:    "helper_lifetime_unknown",
		},
		{value: `{"ok":true,"code":"helper_lifetime_unknown"}`, outcome: unknown, code: "helper_lifetime_unknown"},
		{
			value:   `{"status":"refused","code":"PROCESS_PREPARATION_DEADLINE"}`,
			outcome: refused,
			code:    "PROCESS_PREPARATION_DEADLINE",
		},
		{
			value:   `{"status":"unknown","code":"PROCESS_PREPARATION_DEADLINE"}`,
			outcome: unknown,
			code:    "PROCESS_PREPARATION_DEADLINE",
		},
		{value: `{"status":"refused","code":"OPERATION_FAILED"}`, outcome: refused, code: "OPERATION_FAILED"},
		{value: `{"ok":false,"error":"UPDATE_NETWORK_FAILURE"}`, outcome: failed, code: "UPDATE_NETWORK_FAILURE"},
		{value: `{"ok":false,"error":"?"}`, outcome: unknown, code: unmapped},
		{kind: "computer_shell_read", value: `{"status":"ok","data":{"state":"running"}}`, outcome: done},
		{kind: "computer_shell_cancel", value: `{"status":"ok","data":{"status":"requested"}}`, outcome: done},
		{value: `{"status":"ok","data":{"state":"running"}}`, outcome: pending},
		{
			kind:    "computer_shell_read",
			value:   `{"status":"ok","code":"PROCESS_OUTCOME_UNKNOWN","data":{"state":"running"}}`,
			outcome: unknown,
			code:    "PROCESS_OUTCOME_UNKNOWN",
		},
		{
			value:    `{"kind":"completed","code":"PHYSICAL_SEND_ACKNOWLEDGED"}`,
			rejected: true,
			outcome:  unknown,
			code:     "PHYSICAL_SEND_ACKNOWLEDGED",
		},
		{value: `{}`, rejected: true, outcome: unknown, code: outcomeUnknown},
		{
			value:    `{"code":"CONNECTOR_STOP_UNCONFIRMED"}`,
			rejected: true,
			outcome:  unknown,
			code:     "CONNECTOR_STOP_UNCONFIRMED",
		},
		{
			value:    `{"code":"COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED","state":"outcome_unknown"}`,
			rejected: true,
			outcome:  unknown,
			code:     "COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED",
		},
		{
			value:    `{"code":"COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED","state":"outcome_unknown"}`,
			rejected: true,
			outcome:  unknown,
			code:     "COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED",
		},
		{
			value:    `{"code":"COMPUTER_MCP_LIFECYCLE_UNVERIFIED","state":"outcome_unknown"}`,
			rejected: true,
			outcome:  unknown,
			code:     "COMPUTER_MCP_LIFECYCLE_UNVERIFIED",
		},
		{value: `{"status":0}`, outcome: unknown, code: unmapped},
		{value: `{"status":999}`, outcome: unknown, code: unmapped},
		{value: `{"status":200.5}`, outcome: unknown, code: unmapped},
		{value: `{"status":"?"}`, outcome: unknown, code: unmapped},
		{value: `{"status":503}`, outcome: failed, code: "HTTP_OPERATION_FAILED"},
		{value: `{"status":403}`, outcome: refused, code: "HTTP_OPERATION_REJECTED"},
		{value: `{"status":"accepted"}`, outcome: pending},
		{value: `{"status":"refused","error":"SETUP_INCOMPLETE"}`, outcome: refused, code: "SETUP_INCOMPLETE"},
		{value: `{"ok":true,"evidence":{"state":"running"}}`, outcome: pending},
		{value: `{"ok":true}`, outcome: done},
		{value: `{"status":"incomplete"}`, outcome: unknown},
		{value: `{"status":"queued"}`, outcome: pending},
		{value: `{"outcome":"response.completed","status":"in_progress"}`, outcome: pending},
		{value: `{"outcome":"response.completed","status":"completed"}`, outcome: done},
		{value: `{"phase":"settling"}`, outcome: pending},
		{value: `{"status":"?","ok":true}`, outcome: unknown, code: unmapped},
		{value: `{"status":"refused","error":{"kind":"?"}}`, outcome: unknown, code: unmapped},
		{value: `{"error":"?"}`, outcome: unknown, code: unmapped},
		{value: `{"ok":false}`, outcome: unknown, code: resultUnconfirmed},
		{value: `{"code":"backend_child_closed"}`, outcome: unknown, code: "backend_child_closed"},
		{value: `{"code":"backend_requested_clean_exit"}`, outcome: done, code: "backend_requested_clean_exit"},
		{
			value:   `{"code":"backend_requested_clean_exit","state":"pending"}`,
			outcome: pending,
			code:    "backend_requested_clean_exit",
		},
		{
			value:   `{"code":"backend_requested_clean_exit","state":"outcome_unknown"}`,
			outcome: unknown,
			code:    "backend_requested_clean_exit",
		},
		{value: `{"outcome":"SAFE_TO_APPLY"}`, outcome: unknown},
		{value: `{"ok":false,"error":{"name":"AbortError"}}`, outcome: unknown, code: "unconfirmed"},
		{value: `{"ok":false,"error":{"code":"ABORT_ERR","name":"AbortError"}}`, outcome: unknown, code: "unconfirmed"},
		{value: `{"error":{"code":"ENOENT"}}`, outcome: failed, code: "OPERATION_IO_FAILED"},
		{value: `{"code":"EACCES"}`, outcome: failed, code: "OPERATION_IO_FAILED"},
		{value: `{"error":"EPERM"}`, outcome: failed, code: "OPERATION_IO_FAILED"},
		{value: `{"code":"ECONNREFUSED"}`, outcome: unknown, code: "unreachable"},
		{value: `{"code":"ECONNRESET"}`, outcome: unknown, code: "transport_closed"},
		{value: `{"error":{"code":"EPIPE"}}`, outcome: unknown, code: "transport_closed"},
		{value: `{"error":"ETIMEDOUT"}`, outcome: unknown, code: "timeout"},
		{kind: "connection.health", value: `null`, outcome: unknown, code: outcomeUnknown},
		{kind: "connection.health", value: `false`, outcome: failed, code: "CONNECTION_HEALTH_FAILED"},
	} {
		kind := each.kind
		if kind == "" {
			kind = "general.update"
		}
		if got := answered(kind, []byte(each.value), each.rejected); got != (verdict{each.outcome, each.code}) {
			t.Error(each.value, got, each.outcome, each.code)
		}
	}
}

// A code that says unknown or pending outweighs the outcome stated beside it.
func TestAStatedOutcomeYieldsToAnUncertainCode(t *testing.T) {
	for code, want := range map[string]string{
		"backend_child_closed":         unknown,
		"PROCESS_COMPLETION_PENDING":   pending,
		"backend_requested_clean_exit": done,
	} {
		if got, strange := recordable(verdict{done, code}, true); got != (verdict{want, code}) || strange {
			t.Error(code, got, strange)
		}
	}
}

// The client's polling state is about its polls and says nothing about the
// action that reports it.
func TestAPollingStateIsNoOutcomeOfTheAction(t *testing.T) {
	for _, state := range []string{"recent", "stale", "no_success", "unknown", "?"} {
		value := `{"ok":true,"evidence":{"kind":"connector.polling","state":"` + state + `"}}`
		if got := answered("connector.save-and-connect", []byte(value), false); got != (verdict{done, ""}) {
			t.Error(state, got)
		}
	}
	value := `{"ok":false,"code":"CONNECTION_CHECK_OUTCOME_UNKNOWN","evidence":{"kind":"connector.polling","state":"recent"}}`
	if got := answered("connector.save-and-connect", []byte(value), false); got != (verdict{unknown, "CONNECTION_CHECK_OUTCOME_UNKNOWN"}) {
		t.Error(value, got)
	}
}

// A connection check is now an ordinary action: its answer says how it ended.
func TestAConnectionCheckEndsAsAnyActionDoes(t *testing.T) {
	for value, want := range map[string]verdict{
		`{"ok":true}`: {done, ""},
		`{"ok":false,"code":"CONNECTION_CHECK_OUTCOME_UNKNOWN"}`:     {unknown, "CONNECTION_CHECK_OUTCOME_UNKNOWN"},
		`{"ok":false,"code":"CONNECTION_CHECK_RUNTIME_NOT_RUNNING"}`: {refused, "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"},
	} {
		if got := answered("connector.test-connection", []byte(value), false); got != want {
			t.Error(value, got, want)
		}
	}
}
