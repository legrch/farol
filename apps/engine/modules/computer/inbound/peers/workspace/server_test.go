package workspace

import "testing"

func TestFailureReportsOnlyTheCodeAndSource(t *testing.T) {
	failure := &Failure{
		Code:     "WORKSPACE_NOT_TEXT",
		Source:   "native-workspace",
		Retry:    "never",
		Excluded: true,
	}
	if got := failure.Error(); got != "WORKSPACE_NOT_TEXT (native-workspace)" {
		t.Fatal(got)
	}
}
