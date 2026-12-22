package consent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/modules/chat/app/port"
)

var original = port.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}

// current is one dispatch capability: a snapshot and the exact live binding.
type current struct {
	trace    *[]string
	live     port.TurnBinding
	snapshot error
}

func (c current) AccountSnapshot(context.Context) (port.AccountObservation, error) {
	*c.trace = append(*c.trace, "snapshot")
	return observation, c.snapshot
}

func (c current) WithCurrent(_ context.Context, inspect func(port.TurnBinding) error) error {
	*c.trace = append(*c.trace, "chat+")
	defer func() { *c.trace = append(*c.trace, "chat-") }()
	return inspect(c.live)
}

func consented(t *testing.T, trace *[]string, principal string, model *consent.Model) *consent.Conversation {
	t.Helper()
	a := approval
	a.PrincipalKey = principal
	c, err := consent.New(&port.ApprovedAccount{Grant: grant{trace: trace, approval: a}, ApprovalID: "approval"}, original, "principal", model)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAuthorizeReadsTheSnapshotThenNestsAccountAndChat(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	c := consented(t, &trace, "principal", capture(t, m, &clock{now: 1}))
	trace = trace[:0]
	if err := c.Authorize(context.Background(), current{trace: &trace, live: original}); err != nil {
		t.Fatal(err)
	}
	// The snapshot precedes the account gate; the final model check runs inside
	// the Chat guard.
	if got := strings.Join(trace, " "); got != "snapshot account+ correlate chat+ recheck chat- account-" {
		t.Fatal("lock order", got)
	}
}

func TestAuthorizeFollowsOnlyTheSameConversation(t *testing.T) {
	trace := []string{}
	c := consented(t, &trace, "principal", nil)
	successor := original
	successor.TurnGeneration, successor.OperationID, successor.TurnID = 2, "next", "turn-2"
	if err := c.Authorize(context.Background(), current{trace: &trace, live: successor}); err != nil {
		t.Fatal("successor turn", err)
	}
	for name, cross := range map[string]func(*port.TurnBinding){
		"profile":     func(b *port.TurnBinding) { b.ProfileID = "other" },
		"backend":     func(b *port.TurnBinding) { b.BackendGeneration = "other" },
		"owner":       func(b *port.TurnBinding) { b.OwnerID = "other" },
		"session":     func(b *port.TurnBinding) { b.SessionID = "other" },
		"task":        func(b *port.TurnBinding) { b.TaskID = "other" },
		"epoch":       func(b *port.TurnBinding) { b.TaskEpoch = 2 },
		"participant": func(b *port.TurnBinding) { b.ParticipantID = "other" },
		"generation":  func(b *port.TurnBinding) { b.TurnGeneration = 1 },
		"operation":   func(b *port.TurnBinding) { b.OperationID = original.OperationID },
	} {
		live := successor
		cross(&live)
		if err := c.Authorize(context.Background(), current{trace: &trace, live: live}); err == nil || err.Error() != "chat_account_conversation_crossed" {
			t.Fatal(name, err)
		}
	}
}

func TestNewAndAuthorizeRefuseWhatTheyCannotBind(t *testing.T) {
	trace := []string{}
	account := &port.ApprovedAccount{Grant: grant{trace: &trace}, ApprovalID: "approval"}
	zeroEpoch, zeroGeneration := original, original
	zeroEpoch.TaskEpoch, zeroGeneration.TurnGeneration = 0, 0
	for name, call := range map[string]func() (*consent.Conversation, error){
		"account": func() (*consent.Conversation, error) { return consent.New(nil, original, "principal", nil) },
		"grant": func() (*consent.Conversation, error) {
			return consent.New(&port.ApprovedAccount{ApprovalID: "approval"}, original, "principal", nil)
		},
		"approval": func() (*consent.Conversation, error) {
			return consent.New(&port.ApprovedAccount{Grant: grant{}}, original, "principal", nil)
		},
		"selected":   func() (*consent.Conversation, error) { return consent.New(account, original, "", nil) },
		"epoch":      func() (*consent.Conversation, error) { return consent.New(account, zeroEpoch, "principal", nil) },
		"generation": func() (*consent.Conversation, error) { return consent.New(account, zeroGeneration, "principal", nil) },
	} {
		if c, err := call(); c != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
			t.Fatal(name, c, err)
		}
	}
	c := consented(t, &trace, "principal", nil)
	live := current{trace: &trace, live: original}
	for name, authorize := range map[string]func() error{
		"receiver":   func() error { return (*consent.Conversation)(nil).Authorize(context.Background(), live) },
		"context":    func() error { return c.Authorize(nil, live) },
		"capability": func() error { return c.Authorize(context.Background(), nil) },
		"empty":      func() error { return (&consent.Conversation{}).Authorize(context.Background(), live) },
	} {
		if err := authorize(); err == nil || err.Error() != "chat_account_authorization_invalid" {
			t.Fatal(name, err)
		}
	}
	if len(trace) != 0 {
		t.Fatal("a refused capability reached an owner", trace)
	}
	if err := c.Authorize(context.Background(), current{trace: &trace, snapshot: errors.New("gone")}); err == nil || err.Error() != "chat_account_unavailable" {
		t.Fatal(err)
	}
	crossed := consented(t, &trace, "another-account", nil)
	trace = trace[:0]
	if err := crossed.Authorize(context.Background(), live); err == nil || err.Error() != "chat_account_selection_crossed" || strings.Contains(strings.Join(trace, " "), "chat+") {
		t.Fatal("another account entered the Chat guard", err, trace)
	}
}
