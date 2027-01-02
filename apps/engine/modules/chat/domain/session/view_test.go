package session

import "testing"

func TestViews(t *testing.T) {
	code := "SUMMARY_SUBMISSION_UNRESOLVED"
	s := New(Binding{})
	s.phase, s.blockedCode = OutcomeUnknown, &code
	s.lastCompletedRequest = &Request{Source: CanonicalHistory}
	open := s
	open.operation = &Operation{Request: Request{Source: RetainedAgent}}
	for name, c := range map[string]struct {
		got  View
		want View
	}{
		"the last completed source": {s.View(), View{
			Epoch:  1,
			Phase:  OutcomeUnknown,
			Source: CanonicalHistory,
			Code:   code,
		}},
		"the open source": {open.View(), View{
			Epoch:  1,
			Phase:  OutcomeUnknown,
			Source: RetainedAgent,
			Code:   code,
		}},
		"none": {New(Binding{}).View(), View{
			Epoch: 1,
			Phase: Active,
		}},
		"a code of the context": {Unreadable("CONTEXT_SESSION_CORRUPT"), View{
			Epoch: 1,
			Phase: Blocked,
			Code:  "CONTEXT_SESSION_CORRUPT",
		}},
		"another error": {Unreadable("open x: denied"), View{
			Epoch: 1,
			Phase: Blocked,
			Code:  StateUnreadable,
		}},
	} {
		if c.got != c.want {
			t.Error(name, c.got)
		}
	}
	s.phase = Active
	if view := s.View(); view.Code != "" {
		t.Fatal("an active session shows no code", view)
	}
}
