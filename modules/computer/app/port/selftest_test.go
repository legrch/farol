package port

import (
	"errors"
	"fmt"
	"testing"
)

func TestSelfTestFailureNamesItsFirstFact(t *testing.T) {
	for _, c := range []struct {
		f    *SelfTestFailure
		want string
	}{
		{nil, "self-test effect failed"},
		{&SelfTestFailure{}, "self-test effect failed"},
		{&SelfTestFailure{Unsettled: true, Mutation: &SelfTestCode{Code: "M"}}, "self-test effect unsettled"},
		{&SelfTestFailure{Mutation: &SelfTestCode{Code: "M"}, Workspace: &SelfTestCode{Code: "W"}}, "M"},
		{&SelfTestFailure{Workspace: &SelfTestCode{Code: "W"}}, "W"},
	} {
		if got := c.f.Error(); got != c.want {
			t.Fatal(got, c.want)
		}
	}
}

func TestSelfTestShellFailureReportsItsCodeThroughAWrap(t *testing.T) {
	failure := &SelfTestShellFailure{Code: "PROCESS_INPUT_INVALID", Refused: true}
	var found *SelfTestShellFailure
	if failure.Error() != "PROCESS_INPUT_INVALID" || !errors.As(fmt.Errorf("check: %w", failure), &found) || found != failure || !found.Refused {
		t.Fatal(failure.Error(), found)
	}
}

func TestIntentRefusalReportsItsTextThroughAWrap(t *testing.T) {
	refusal := IntentRefusal("busy")
	var found IntentRefusal
	if refusal.Error() != "busy" || !errors.As(fmt.Errorf("promote: %w", refusal), &found) || found != refusal || !errors.Is(found, refusal) {
		t.Fatal(refusal.Error(), found)
	}
}
