package process

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/pkg/envelope"
)

func TestProcessOutcomeKeepsClosedCodes(t *testing.T) {
	for name, tc := range map[string]struct {
		err                  error
		status, code, reason string
	}{
		"refused":   {&processdomain.Failure{Code: "PROCESS_HANDLE_MISMATCH"}, "refused", "PROCESS_HANDLE_MISMATCH", ""},
		"lost":      {&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}, "unknown", "PROCESS_OUTCOME_UNKNOWN", ""},
		"service":   {&processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "bogus"}, "refused", "PROCESS_NATIVE_REFUSED", "unclassified"},
		"authority": {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED", ""},
		"raw":       {errors.New("raw /private"), "unknown", "PROCESS_OUTCOME_UNKNOWN", ""},
	} {
		out, err := refusal(tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code || out.NativeRefusalReason != tc.reason {
			t.Fatal(name, out, err)
		}
	}
	// The service refuses facts that contradict their state; the caller is told
	// what this adapter's own unknown outcome says.
	judged, own := ProcessOutcome(&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}), ProcessOutcome(unknown())
	if !reflect.DeepEqual(judged, own) || own.Status != "unknown" {
		t.Fatal(judged, own)
	}
	if out, err := refusal(errRequest); err != nil || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
	if out, err := refusal(ended(&struct{}{})); out != nil || err != context.Canceled {
		t.Fatal(out, err)
	}
}

// What the desktop receives for every kind of failure a command ends with.
func TestRefusalKeepsWhatTheDesktopReceives(t *testing.T) {
	_, nothing := ProcessResult(slotStub{}.Execution(), nil, nil)
	for name, tc := range map[string]struct {
		err  error
		want envelope.Outcome
	}{
		"native refusal with a reason":    {&processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: processdomain.RefusalCwdFence}, envelope.Outcome{Status: "refused", Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "cwd_fence"}},
		"native refusal without a reason": {&processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED"}, envelope.Outcome{Status: "refused", Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "unclassified"}},
		"plain refusal":                   {&processdomain.Failure{Code: "PROCESS_HANDLE_MISMATCH", NativeRefusalReason: processdomain.RefusalCwdFence}, envelope.Outcome{Status: "refused", Code: "PROCESS_HANDLE_MISMATCH"}},
		"unknown outcome":                 {&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}, envelope.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}},
		"authority failure":               {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), envelope.Outcome{Status: "refused", Code: "AUTHORITY_EXPIRED"}},
		"unmarked error":                  {errors.New("raw /private"), envelope.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}},
		"nil result":                      {nothing, envelope.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}},
	} {
		out, err := refusal(tc.err)
		if err != nil || out == nil || !reflect.DeepEqual(*out, tc.want) {
			t.Error(name, out, err)
		}
	}
}
