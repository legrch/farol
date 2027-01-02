package log

import (
	"context"
	"testing"
)

func TestAJournalKnowsTheNamesOfTheWorkspaces(t *testing.T) {
	o := newOwner()
	o.scripted[methodLabels] = []reply{
		{
			status: "ok",
			data:   `{"workspaces":[{"id":"w","label":"Old"}]}`,
		}, {
			status: "refused",
			code:   "no",
		}, {
			status: "ok",
			data:   `{"workspaces":[]}`,
		},
	}
	j, _, _ := opened(t, o)
	if j.writer != "1700000000000-id-1" {
		t.Error(j.writer)
	}
	// A log that does not answer leaves the last names, one without the
	// workspace does not.
	for _, want := range []string{"Old", "", "Mine"} {
		if got := j.Label(context.Background(), "w"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
