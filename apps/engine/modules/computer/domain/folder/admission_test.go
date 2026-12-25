package folder

import "testing"

func TestTheAgentIsNamedFirst(t *testing.T) {
	for _, one := range []struct {
		agent, connector bool
		want             string
	}{
		{false, false, ""},
		{true, false, CodeAgent},
		{false, true, CodeConnector},
		{true, true, CodeAgent},
	} {
		if got := Admission(one.agent, one.connector); got != one.want {
			t.Error(one.agent, one.connector, got)
		}
	}
}
