package mutation

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"
)

func TestNativeFailureNeverTurnsAnUnprovedEffectIntoARefusal(t *testing.T) {
	for in, want := range map[string]string{
		"WORKSPACE_RACE_DETECTED":       "WORKSPACE_MUTATION_CONFLICT",
		"WORKSPACE_REQUEST_CANCELLED":   "WORKSPACE_MUTATION_CANCELLED",
		"WORKSPACE_HELPER_FAILED":       "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		"WORKSPACE_PATH_REFUSED":        "WORKSPACE_PATH_REFUSED",
		"AUTHORITY_EXPIRED":             "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		"":                              "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		"SOMETHING_FROM_A_LATER_HELPER": "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
	} {
		if got := NativeFailure(in); got != (Failure{
			Code:   want,
			Source: "native-workspace",
		}) {
			t.Errorf("%q mapped to %+v, want %s", in, got, want)
		}
	}
}

// The recorded answers name every code a failed record may hold, and the tests
// of their readers walk them: a new code fails here until it is recorded.
func TestEveryCodeOfAFailedRecordIsRecorded(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/stored-edit-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]string
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	stored := slices.DeleteFunc(slices.Concat(nativeCodes, authorityCodes), func(code string) bool {
		return code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
	})
	slices.Sort(stored)
	if listed := slices.Sorted(maps.Keys(recorded)); !slices.Equal(listed, stored) {
		t.Errorf("recorded %v, can be stored %v", listed, stored)
	}
}
