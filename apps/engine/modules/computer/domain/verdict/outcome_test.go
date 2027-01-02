package verdict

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

func (r recordedVerdict) check(t *testing.T, got Verdict, coded bool, of any) {
	t.Helper()
	got, strange := Recordable(got, coded)
	code := ""
	if r.Code != nil {
		code = *r.Code
	}
	if got.Outcome != r.Outcome || got.Code != code || strange != (r.Unmapped == 1) {
		in, _ := json.Marshal(of)
		t.Errorf("%s: %s %q %v, the desktop said %s %q %d", in, got.Outcome, got.Code, strange, r.Outcome, code, r.Unmapped)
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
		each.check(t, got, got.Code != "", map[string]any{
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
		"OPERATION_SYNC_THROW": Unknown,
		Unmapped:               Unknown,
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
	for _, code := range []string{providerError, Unmapped, outcomeUnknown, resultUnconfirmed, "OPERATION_SYNC_THROW",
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
			if want == Done && strings.HasPrefix(value, `{"error"`) {
				want = Unknown
			}
			if got := answered("general.update", []byte(value), false); got.Outcome != want {
				t.Error(value, got, want)
			}
		}
	}
}

// Unconfirmed evidence outweighs whatever else an answer asserts.
func TestUnconfirmedEvidenceOutweighsAContradiction(t *testing.T) {
	for code, listed := range outcomes {
		if listed != Unknown {
			continue
		}
		quoted := string(fields.Marshal(code))
		for _, status := range []string{Done, Refused, Failed, Pending, Unknown} {
			for _, shape := range []string{`{"ok":false,"error":%,"status":"S"}`, `{"ok":true,"error":{"kind":"refused","code":%},"status":"S"}`,
				`{"status":"S","evidence":{"state":%}}`, `{"status":"S","data":{"outcome":%}}`} {
				value := strings.Replace(strings.Replace(shape, "%", quoted, 1), `"S"`, `"`+status+`"`, 1)
				if got := answered("general.update", []byte(value), false); got.Outcome != Unknown {
					t.Error(value, got)
				}
			}
		}
	}
	for _, value := range []string{`{"status":"done","connectorAttempt":{"outcome":"unknown"}}`, `{"status":"done","connectorSetup":{"state":"outcome_unknown"}}`} {
		if got := answered("general.update", []byte(value), false); got.Outcome != Unknown {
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
			outcome: Done,
			code:    "CHATGPT_SEND_REQUESTED",
		},
		{
			kind:    "chatgpt.run-deep-test",
			value:   deep("failed_before_submit", `"CHATGPT_APP_SELECTION_LOST"`),
			outcome: Refused,
			code:    "CHATGPT_APP_SELECTION_LOST",
		},
		{
			kind:    "chatgpt.run-deep-test",
			value:   deep("outcome_unknown", `"CHATGPT_APP_SELECTION_LOST"`),
			outcome: Unknown,
			code:    "CHATGPT_APP_SELECTION_LOST",
		},
		{
			value:   `{"status":"outcome_unknown","reason":"helper_lifetime_unknown"}`,
			outcome: Unknown,
			code:    "helper_lifetime_unknown",
		},
		{value: `{"ok":true,"code":"helper_lifetime_unknown"}`, outcome: Unknown, code: "helper_lifetime_unknown"},
		{
			value:   `{"status":"refused","code":"PROCESS_PREPARATION_DEADLINE"}`,
			outcome: Refused,
			code:    "PROCESS_PREPARATION_DEADLINE",
		},
		{
			value:   `{"status":"unknown","code":"PROCESS_PREPARATION_DEADLINE"}`,
			outcome: Unknown,
			code:    "PROCESS_PREPARATION_DEADLINE",
		},
		{value: `{"status":"refused","code":"OPERATION_FAILED"}`, outcome: Refused, code: "OPERATION_FAILED"},
		{value: `{"ok":false,"error":"UPDATE_NETWORK_FAILURE"}`, outcome: Failed, code: "UPDATE_NETWORK_FAILURE"},
		{value: `{"ok":false,"error":"?"}`, outcome: Unknown, code: Unmapped},
		{kind: "computer_shell_read", value: `{"status":"ok","data":{"state":"running"}}`, outcome: Done},
		{kind: "computer_shell_cancel", value: `{"status":"ok","data":{"status":"requested"}}`, outcome: Done},
		{value: `{"status":"ok","data":{"state":"running"}}`, outcome: Pending},
		{
			kind:    "computer_shell_read",
			value:   `{"status":"ok","code":"PROCESS_OUTCOME_UNKNOWN","data":{"state":"running"}}`,
			outcome: Unknown,
			code:    "PROCESS_OUTCOME_UNKNOWN",
		},
		{
			value:    `{"kind":"completed","code":"PHYSICAL_SEND_ACKNOWLEDGED"}`,
			rejected: true,
			outcome:  Unknown,
			code:     "PHYSICAL_SEND_ACKNOWLEDGED",
		},
		{value: `{}`, rejected: true, outcome: Unknown, code: outcomeUnknown},
		{
			value:    `{"code":"CONNECTOR_STOP_UNCONFIRMED"}`,
			rejected: true,
			outcome:  Unknown,
			code:     "CONNECTOR_STOP_UNCONFIRMED",
		},
		{
			value:    `{"code":"COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED","state":"outcome_unknown"}`,
			rejected: true,
			outcome:  Unknown,
			code:     "COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED",
		},
		{
			value:    `{"code":"COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED","state":"outcome_unknown"}`,
			rejected: true,
			outcome:  Unknown,
			code:     "COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED",
		},
		{
			value:    `{"code":"COMPUTER_MCP_LIFECYCLE_UNVERIFIED","state":"outcome_unknown"}`,
			rejected: true,
			outcome:  Unknown,
			code:     "COMPUTER_MCP_LIFECYCLE_UNVERIFIED",
		},
		{value: `{"status":0}`, outcome: Unknown, code: Unmapped},
		{value: `{"status":999}`, outcome: Unknown, code: Unmapped},
		{value: `{"status":200.5}`, outcome: Unknown, code: Unmapped},
		{value: `{"status":"?"}`, outcome: Unknown, code: Unmapped},
		{value: `{"status":503}`, outcome: Failed, code: "HTTP_OPERATION_FAILED"},
		{value: `{"status":403}`, outcome: Refused, code: "HTTP_OPERATION_REJECTED"},
		{value: `{"status":"accepted"}`, outcome: Pending},
		{value: `{"status":"refused","error":"SETUP_INCOMPLETE"}`, outcome: Refused, code: "SETUP_INCOMPLETE"},
		{value: `{"ok":true,"evidence":{"state":"running"}}`, outcome: Pending},
		{value: `{"ok":true}`, outcome: Done},
		{value: `{"status":"incomplete"}`, outcome: Unknown},
		{value: `{"status":"queued"}`, outcome: Pending},
		{value: `{"outcome":"response.completed","status":"in_progress"}`, outcome: Pending},
		{value: `{"outcome":"response.completed","status":"completed"}`, outcome: Done},
		{value: `{"phase":"settling"}`, outcome: Pending},
		{value: `{"status":"?","ok":true}`, outcome: Unknown, code: Unmapped},
		{value: `{"status":"refused","error":{"kind":"?"}}`, outcome: Unknown, code: Unmapped},
		{value: `{"error":"?"}`, outcome: Unknown, code: Unmapped},
		{value: `{"ok":false}`, outcome: Unknown, code: resultUnconfirmed},
		{value: `{"code":"backend_child_closed"}`, outcome: Unknown, code: "backend_child_closed"},
		{value: `{"code":"backend_requested_clean_exit"}`, outcome: Done, code: "backend_requested_clean_exit"},
		{
			value:   `{"code":"backend_requested_clean_exit","state":"pending"}`,
			outcome: Pending,
			code:    "backend_requested_clean_exit",
		},
		{
			value:   `{"code":"backend_requested_clean_exit","state":"outcome_unknown"}`,
			outcome: Unknown,
			code:    "backend_requested_clean_exit",
		},
		{value: `{"outcome":"SAFE_TO_APPLY"}`, outcome: Unknown},
		{value: `{"ok":false,"error":{"name":"AbortError"}}`, outcome: Unknown, code: "unconfirmed"},
		{value: `{"ok":false,"error":{"code":"ABORT_ERR","name":"AbortError"}}`, outcome: Unknown, code: "unconfirmed"},
		{value: `{"error":{"code":"ENOENT"}}`, outcome: Failed, code: "OPERATION_IO_FAILED"},
		{value: `{"code":"EACCES"}`, outcome: Failed, code: "OPERATION_IO_FAILED"},
		{value: `{"error":"EPERM"}`, outcome: Failed, code: "OPERATION_IO_FAILED"},
		{value: `{"code":"ECONNREFUSED"}`, outcome: Unknown, code: "unreachable"},
		{value: `{"code":"ECONNRESET"}`, outcome: Unknown, code: "transport_closed"},
		{value: `{"error":{"code":"EPIPE"}}`, outcome: Unknown, code: "transport_closed"},
		{value: `{"error":"ETIMEDOUT"}`, outcome: Unknown, code: "timeout"},
		{kind: "connection.health", value: `null`, outcome: Unknown, code: outcomeUnknown},
		{kind: "connection.health", value: `false`, outcome: Failed, code: "CONNECTION_HEALTH_FAILED"},
	} {
		kind := each.kind
		if kind == "" {
			kind = "general.update"
		}
		if got := answered(kind, []byte(each.value), each.rejected); got != (Verdict{each.outcome, each.code}) {
			t.Error(each.value, got, each.outcome, each.code)
		}
	}
}

// A code that says unknown or pending outweighs the outcome stated beside it.
func TestAStatedOutcomeYieldsToAnUncertainCode(t *testing.T) {
	for code, want := range map[string]string{
		"backend_child_closed":         Unknown,
		"PROCESS_COMPLETION_PENDING":   Pending,
		"backend_requested_clean_exit": Done,
	} {
		if got, strange := Recordable(Verdict{Done, code}, true); got != (Verdict{want, code}) || strange {
			t.Error(code, got, strange)
		}
	}
}

// The client's polling state is about its polls and says nothing about the
// action that reports it.
func TestAPollingStateIsNoOutcomeOfTheAction(t *testing.T) {
	for _, state := range []string{"recent", "stale", "no_success", "unknown", "?"} {
		value := `{"ok":true,"evidence":{"kind":"connector.polling","state":"` + state + `"}}`
		if got := answered("connector.save-and-connect", []byte(value), false); got != (Verdict{Done, ""}) {
			t.Error(state, got)
		}
	}
	value := `{"ok":false,"code":"CONNECTION_CHECK_OUTCOME_UNKNOWN","evidence":{"kind":"connector.polling","state":"recent"}}`
	if got := answered("connector.save-and-connect", []byte(value), false); got != (Verdict{Unknown, "CONNECTION_CHECK_OUTCOME_UNKNOWN"}) {
		t.Error(value, got)
	}
}

// A connection check is now an ordinary action: its answer says how it ended.
func TestAConnectionCheckEndsAsAnyActionDoes(t *testing.T) {
	for value, want := range map[string]Verdict{
		`{"ok":true}`: {Done, ""},
		`{"ok":false,"code":"CONNECTION_CHECK_OUTCOME_UNKNOWN"}`:     {Unknown, "CONNECTION_CHECK_OUTCOME_UNKNOWN"},
		`{"ok":false,"code":"CONNECTION_CHECK_RUNTIME_NOT_RUNNING"}`: {Refused, "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"},
	} {
		if got := answered("connector.test-connection", []byte(value), false); got != want {
			t.Error(value, got, want)
		}
	}
}
