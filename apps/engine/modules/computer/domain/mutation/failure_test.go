package mutation

import "testing"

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
		if got := NativeFailure(in); got != (Failure{Code: want, Source: "native-workspace"}) {
			t.Errorf("%q mapped to %+v, want %s", in, got, want)
		}
	}
}
