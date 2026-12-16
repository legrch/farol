package port

import "testing"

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
