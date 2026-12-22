package intent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	intentdomain "github.com/legrch/farol/modules/computer/domain/intent"
)

type clock struct{}

func (clock) NowMillis() uint64 { return 1 }

// sendDouble is one dispatch capability with its verified account facts.
type sendDouble struct {
	seen      *port.IntentObservation
	err       error
	inspected *int
}

func (s sendDouble) AccountSnapshot(context.Context) (*port.IntentObservation, error) {
	return s.seen, s.err
}
func (s sendDouble) WithCurrent(_ context.Context, inspect func(*port.TaskBinding) error) error {
	*s.inspected++
	return inspect(&port.TaskBinding{TurnID: "turn"})
}

var seen = port.IntentObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100}

func opened(t *testing.T, b port.IntentBinding) port.IntentAccount {
	t.Helper()
	chat := New(nil, nil, gate)
	chat.facade = &facadeDouble{}
	owner, err := chat.Admit(context.Background(), b, "digest")
	if err != nil {
		t.Fatal(err)
	}
	account, err := owner.Account(clock{})
	if err != nil {
		t.Fatal(err)
	}
	return account
}

func TestAccountGuardsOnlyTheApprovedPrincipal(t *testing.T) {
	ctx := context.Background()
	account := opened(t, binding)
	inspected := 0
	send := sendDouble{seen: &seen, inspected: &inspected}
	if current, err := account.Guard(ctx, send); current != nil || err.Error() != "chat_account_unavailable" {
		t.Fatal("guard without a grant", current, err)
	}
	if err := account.Approve(ctx, "approval", 0, seen); err != nil {
		t.Fatal(err)
	}
	current, err := account.Guard(ctx, send)
	if err != nil {
		t.Fatal(err)
	}
	bound := 0
	if err := current.WithCurrent(ctx, func(*port.TaskBinding) error { bound++; return nil }); err != nil || bound != 1 || inspected != 1 {
		t.Fatal(err, bound)
	}
	if err := current.WithCurrent(ctx, nil); err == nil || inspected != 1 {
		t.Fatal(err)
	}
	other := seen
	other.PrincipalKey = strings.Repeat("d", 64)
	crossed, err := account.Guard(ctx, sendDouble{seen: &other, inspected: &inspected})
	if err != nil {
		t.Fatal(err)
	}
	if err := crossed.WithCurrent(ctx, func(*port.TaskBinding) error { return nil }); err == nil || inspected != 1 {
		t.Fatal("another principal reached the Send", err)
	}
	for _, bad := range []port.IntentSend{nil, sendDouble{err: errors.New("x")}, sendDouble{}} {
		if current, err := account.Guard(ctx, bad); current != nil || err.Error() != "chat_account_unavailable" {
			t.Fatal(current, err)
		}
	}
	if revision, err := account.Revoke(ctx, 1); revision != 2 || err != nil {
		t.Fatal(revision, err)
	}
	if err := current.WithCurrent(ctx, func(*port.TaskBinding) error { return nil }); err == nil || inspected != 1 {
		t.Fatal("revoked grant reached the Send", err)
	}
}

// A policy refusal stays a known refusal; a failed owner does not.
func TestAccountApprovalRefusalIsKnown(t *testing.T) {
	ctx := context.Background()
	account := opened(t, binding)
	stale := seen
	stale.ExpiresAtMillis = 1
	err := account.Approve(ctx, "approval", 0, stale)
	var refusal intentdomain.Refusal
	if !errors.As(err, &refusal) || refusal.Error() == "" {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err = account.Approve(cancelled, "approval", 0, seen)
	if !errors.As(err, &refusal) || refusal != "CHAT_ACCOUNT_APPROVAL_CANCELLED" {
		t.Fatal(err)
	}
}

func TestAccountNeedsACompleteScope(t *testing.T) {
	chat := New(nil, nil, gate)
	chat.facade = &facadeDouble{}
	owner, err := chat.Admit(context.Background(), port.IntentBinding{}, "digest")
	if err != nil {
		t.Fatal(err)
	}
	if account, err := owner.Account(clock{}); account != nil || err == nil {
		t.Fatal(account, err)
	}
}
