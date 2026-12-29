package registry

import (
	"slices"
	"testing"
)

func TestReportOrder(t *testing.T) {
	i, r, u := Report{PageActivity, "idle"}, Report{PageActivity, "running"}, Report{PageActivity, "outcome_unknown"}
	o, f := Report{Window, "opened"}, Report{Window, "failed"}
	a, b := Report{Conversation, "https://chatgpt.com/c/one"}, Report{Conversation, ""}
	c, d := Report{Cancellation, "cancelled"}, Report{Cancellation, "outcome_unknown"}
	for _, tc := range []struct{ in, want []Report }{
		{[]Report{i, r, i, i}, []Report{r, i}},
		{[]Report{r, i, u}, []Report{u}},
		{[]Report{o, f, o, o}, []Report{f, o}},
		{[]Report{f, o, f}, []Report{f}},
		{[]Report{i, o, c, r, f}, []Report{i, o, c, r, f}},
		{[]Report{a, c, i, d, b}, []Report{c, i, d, b}},
		{[]Report{i, c, i, d, i, r}, []Report{i, c, i, d, r}},
	} {
		var got []Report
		for _, item := range tc.in {
			got = item.Append(got)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatal(tc.in, got)
		}
	}
}

func TestRepeatedFactOfOneAdmission(t *testing.T) {
	state, err := (Registry{}).AdmitOwner("a", "s", "t")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []Report{{Window, "failed"}, {Window, "opened"}, {PageActivity, "running"}, {PageActivity, "idle"}, {PageActivity, "outcome_unknown"}, {Conversation, "https://chatgpt.com/c/one"}, {Conversation, ""}} {
		state, err = item.Apply(state, Ticket{"a", "t"})
		if err != nil {
			t.Fatal(err)
		}
		again, err := item.Apply(state, Ticket{"a", "t"})
		if err != nil || again.Revision() != state.Revision() || !slices.Equal(again.Stored().Tasks, state.Stored().Tasks) {
			t.Fatal(item, err)
		}
		if _, err = item.Apply(state, Ticket{"a", "old"}); err != ErrStale {
			t.Fatal(err)
		}
	}
}

func TestPageValidity(t *testing.T) {
	bad := "invalid"
	for _, page := range []Page{{Conversation: &bad}, {Activity: "invalid"}, {Activity: ActivityRunning, Before: ActivityUnknown}, {Activity: ActivityIdle, Before: ActivityIdle}} {
		if page.Valid() {
			t.Fatal(page)
		}
	}
}
