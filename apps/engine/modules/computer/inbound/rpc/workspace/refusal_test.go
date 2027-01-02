package workspace

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAClassifiedRefusalCarriesOnlyTheSafePair(t *testing.T) {
	for _, tc := range []struct {
		stage  string
		reason string
		want   bool
	}{
		{"policy", "policy_denied", true},
		{"target", "link_not_supported", true},
		{"policy", "unsafe_root", false},
		{"target", "/private/path", false},
	} {
		out := reading.classified(nil, &domain.WorkspaceFailure{
			Code:   "WORKSPACE_PATH_REFUSED",
			Source: "native-workspace",
			Retry:  "never",
			Stage:  tc.stage,
			Reason: tc.reason,
		})
		var result wire.ComputerReadRefusal
		if out == nil || out.code != "WORKSPACE_PATH_REFUSED" || json.Unmarshal(out.data, &result) != nil || wire.Validate("ComputerReadRefusal", out.data) != nil {
			t.Fatalf("invalid refusal: %+v", out)
		}
		if (result.Stage != nil) != tc.want || (result.Reason != nil) != tc.want || result.Retry != "never" {
			t.Fatalf("wrong diagnostic: %+v", result)
		}
		if tc.want && (*result.Stage != tc.stage || *result.Reason != tc.reason) {
			t.Fatalf("wrong values: %+v", result)
		}
	}
}

func TestOnlyADecidedFailureIsARefusal(t *testing.T) {
	var absent *domain.WorkspaceFailure
	for name, err := range map[string]error{
		"another error": errors.New("no answer"),
		"no failure":    absent,
		"may be repeated": &domain.WorkspaceFailure{
			Code:   "AUTHORITY_TASK_MISMATCH",
			Source: "task-grant",
			Retry:  "later",
		},
		"outside the wire": &domain.WorkspaceFailure{
			Code:   "AUTHORITY_TASK_MISMATCH",
			Source: "elsewhere",
			Retry:  "never",
		},
	} {
		if out := reading.classified(nil, err); out != nil {
			t.Errorf("%s became %+v", name, out)
		}
	}
}
