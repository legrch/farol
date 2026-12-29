package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestViews(t *testing.T) {
	store := newMemory()
	if view, found := Shown(context.Background(), store, binding); found {
		t.Fatal(view)
	}
	s := session.New(binding)
	s.Phase, s.BlockedCode = session.OutcomeUnknown, ptr("SUMMARY_SUBMISSION_UNRESOLVED")
	s.LastCompletedRequest = &session.Request{Source: session.CanonicalHistory}
	store.sessions[binding] = s
	want := View{Epoch: s.Epoch, Phase: session.OutcomeUnknown, Source: session.CanonicalHistory, Code: "SUMMARY_SUBMISSION_UNRESOLVED"}
	if view, found := Shown(context.Background(), store, binding); !found || view != want {
		t.Fatal(view)
	}
	s.Phase = session.Active
	if view := ViewOf(s); view.Code != "" {
		t.Fatal("an active session shows no code", view)
	}
	for text, code := range map[string]string{
		"CONTEXT_SESSION_CORRUPT": "CONTEXT_SESSION_CORRUPT", "open x: denied": stateUnreadable,
	} {
		view, found := Shown(context.Background(), broken{store, errors.New(text)}, binding)
		if !found || view != (View{Epoch: 1, Phase: session.Blocked, Code: code}) {
			t.Fatal(view)
		}
	}
}

// broken is a store that cannot be read.
type broken struct {
	*memory
	err error
}

func (b broken) Load(context.Context, session.Binding) (session.Session, bool, error) {
	return session.Session{}, false, b.err
}
