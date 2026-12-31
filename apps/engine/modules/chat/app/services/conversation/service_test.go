package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

var (
	background = context.Background()
	stored     = conversation.Known{State: "retained", Continuity: "retained"}
	refused    = errors.New("refused")
)

// record is the saved conversation as a test sets its answers: it keeps what it
// was asked.
type record struct {
	asked []any
	err   error
}

func over(t *testing.T, held *record) *Service {
	t.Helper()
	s, err := New(Dependencies{Saved: held})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *record) Recover(_ context.Context, fixtureOrigin string) (*capability.SavedRecovery, error) {
	r.asked = []any{fixtureOrigin}
	if r.err != nil {
		return nil, r.err
	}
	return &capability.SavedRecovery{Known: stored, Address: "address", SetAside: true}, nil
}

func (r *record) Remove(context.Context) (*capability.SavedRemoval, error) {
	r.asked = []any{}
	if r.err != nil {
		return nil, r.err
	}
	return &capability.SavedRemoval{Known: stored, Dismissed: "id"}, nil
}

func (r *record) Retain(_ context.Context, id string, outcome conversation.Outcome, page conversation.Shown) (conversation.Known, error) {
	r.asked = []any{id, outcome, page.Routed, *page.Address}
	if r.err != nil {
		return conversation.Known{}, r.err
	}
	return stored, nil
}

func TestTheSavedConversationIsRequired(t *testing.T) {
	if s, err := New(Dependencies{}); s != nil || !errors.Is(err, errDependencies) {
		t.Fatal(s, err)
	}
}
