package process

import (
	"errors"
	"reflect"
	"testing"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestBoundaryDTOsContainNoExecutionOrAuthoritySelector(t *testing.T) {
	for _, value := range []any{StartRequest{}, ReadRequest{}, CancelRequest{}} {
		shape := reflect.TypeOf(value)
		for i := 0; i < shape.NumField(); i++ {
			switch shape.Field(i).Name {
			case "Executable", "Args", "Environment", "Root", "TaskID", "ParticipantID", "Generation", "Lease", "Deadline":
				t.Fatal("request can select execution/authority", shape)
			}
		}
	}
	if _, err := New(nil); err == nil {
		t.Fatal("nil owner accepted")
	}
}
func TestUnknownRefusedAndNativeDetailsRemainDistinct(t *testing.T) {
	for _, input := range []struct {
		err           error
		code, outcome string
	}{
		{&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}, "PROCESS_OUTCOME_UNKNOWN", "outcome_unknown"},
		{&processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED"}, "PROCESS_NATIVE_REFUSED", "refused"},
		{authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "AUTHORITY_EXPIRED", "refused"},
		{authority.Fail("raw /private/owned-path", "host"), "PROCESS_UNAVAILABLE", "outcome_unknown"},
		{errors.New("raw host detail /private/owned-path"), "PROCESS_UNAVAILABLE", "outcome_unknown"},
	} {
		err := failure(input.err)
		var out *Failure
		if !errors.As(err, &out) || out.Code != input.code || out.Outcome != input.outcome || out.Retry != "never" {
			t.Fatal(out)
		}
	}
}

func TestNativeRefusalDiagnosticContractMapping(t *testing.T) {
	for _, reason := range []string{"admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity", "cwd_fence", "directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified", "future", "/private/fixture token=secret", ""} {
		want := reason
		if reason == "future" || reason == "" || reason == "/private/fixture token=secret" {
			want = "unclassified"
		}
		var got *Failure
		errors.As(failure(&processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: processdomain.NativeRefusalReason(reason)}), &got)
		if got.Code != "PROCESS_NATIVE_REFUSED" || got.Outcome != "refused" || got.Retry != "never" || got.NativeRefusalReason != want {
			t.Fatalf("mapping lost: %#v", got)
		}
		if NativeRefusalReason("PROCESS_OUTCOME_UNKNOWN", reason) != "" {
			t.Fatal("unknown effect acquired refusal reason")
		}
	}
}

func TestNewRefusesATypedNilService(t *testing.T) {
	contract, err := New((*processsvc.Service)(nil))
	var failure *Failure
	if contract != nil || !errors.As(err, &failure) || *failure != (Failure{Code: "PROCESS_UNAVAILABLE", Outcome: "refused", Retry: "never"}) {
		t.Fatal("typed nil service accepted", contract, err)
	}
}

func TestNewRefusesAnAbsentService(t *testing.T) {
	contract, err := New(nil)
	var failure *Failure
	if contract != nil || !errors.As(err, &failure) || *failure != (Failure{Code: "PROCESS_UNAVAILABLE", Outcome: "refused", Retry: "never"}) {
		t.Fatal("absent service accepted", contract, err)
	}
}
