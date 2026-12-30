package process

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
)

func TestProcessOutcomeKeepsClosedCodes(t *testing.T) {
	for name, tc := range map[string]struct {
		err                  error
		status, code, reason string
	}{
		"contract":      {&processct.Failure{Code: "PROCESS_HANDLE_MISMATCH", Outcome: "refused"}, "refused", "PROCESS_HANDLE_MISMATCH", ""},
		"contract-lost": {&processct.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Outcome: "outcome_unknown"}, "unknown", "PROCESS_OUTCOME_UNKNOWN", ""},
		"service":       {&processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "bogus"}, "refused", "PROCESS_NATIVE_REFUSED", "unclassified"},
		"authority":     {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED", ""},
		"raw":           {errors.New("raw /private"), "unknown", "PROCESS_OUTCOME_UNKNOWN", ""},
	} {
		out, err := refusal(tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code || out.NativeRefusalReason != tc.reason {
			t.Fatal(name, out, err)
		}
	}
	// The service refuses facts that contradict their state; the caller is told
	// what this adapter's own unknown outcome says.
	judged, own := ProcessOutcome(processct.ConnectorFailure(&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true})), ProcessOutcome(unknown())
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
