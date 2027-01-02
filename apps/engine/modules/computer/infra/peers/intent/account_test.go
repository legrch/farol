package intent

import (
	"context"
	"errors"
	"strings"
	"testing"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

type clock struct{}

func (clock) NowMillis() uint64 { return 1 }

// sendDouble is one dispatch capability with its verified account facts.
type sendDouble struct {
	seen      *peerport.IntentObservation
	err       error
	inspected *int
}

func (s sendDouble) AccountSnapshot(context.Context) (*peerport.IntentObservation, error) {
	return s.seen, s.err
}
func (s sendDouble) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	*s.inspected++
	return inspect(&authority.Binding{TurnID: "turn"})
}

var seen = peerport.IntentObservation{
	State:            "observed",
	Source:           "provider-session-v1",
	PrincipalKey:     strings.Repeat("c", 64),
	ObservedAtMillis: 1,
	ExpiresAtMillis:  100,
}

func opened(t *testing.T, b intent.Binding) peerport.IntentAccount {
	t.Helper()
	chat := New(nil, nil, gate)
	chat.facade = &facadeDouble{}
	owner, err := chat.Admit(context.Background(), peerport.AdmitParams{
		Binding: b,
		Digest:  "digest",
	})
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
	send := sendDouble{
		seen:      &seen,
		inspected: &inspected,
	}
	if current, err := account.Guard(ctx, send); current != nil || err.Error() != "chat_account_unavailable" {
		t.Fatal("guard without a grant", current, err)
	}
	if err := account.Approve(ctx, peerport.ApproveParams{
		ApprovalID: "approval",
		Revision:   0,
		Seen:       seen,
	}); err != nil {
		t.Fatal(err)
	}
	current, err := account.Guard(ctx, send)
	if err != nil {
		t.Fatal(err)
	}
	bound := 0
	if err := current.WithCurrent(ctx, func(*authority.Binding) error { bound++; return nil }); err != nil || bound != 1 || inspected != 1 {
		t.Fatal(err, bound)
	}
	if err := current.WithCurrent(ctx, nil); err == nil || inspected != 1 {
		t.Fatal(err)
	}
	other := seen
	other.PrincipalKey = strings.Repeat("d", 64)
	crossed, err := account.Guard(ctx, sendDouble{
		seen:      &other,
		inspected: &inspected,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := crossed.WithCurrent(ctx, func(*authority.Binding) error { return nil }); err == nil || inspected != 1 {
		t.Fatal("another principal reached the Send", err)
	}
	for _, bad := range []peerport.IntentSend{nil, sendDouble{err: errors.New("x")}, sendDouble{}} {
		if current, err := account.Guard(ctx, bad); current != nil || err.Error() != "chat_account_unavailable" {
			t.Fatal(current, err)
		}
	}
	if revision, err := revokeGrant(ctx, account); revision != 2 || err != nil {
		t.Fatal(revision, err)
	}
	if err := current.WithCurrent(ctx, func(*authority.Binding) error { return nil }); err == nil || inspected != 1 {
		t.Fatal("revoked grant reached the Send", err)
	}
}

// A policy refusal stays a known refusal; a failed owner does not.
func TestAccountApprovalRefusalIsKnown(t *testing.T) {
	ctx := context.Background()
	account := opened(t, binding)
	stale := seen
	stale.ExpiresAtMillis = 1
	err := account.Approve(ctx, peerport.ApproveParams{
		ApprovalID: "approval",
		Revision:   0,
		Seen:       stale,
	})
	var refusal domain.IntentRefusal
	if !errors.As(err, &refusal) || refusal.Error() == "" {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err = account.Approve(cancelled, peerport.ApproveParams{
		ApprovalID: "approval",
		Revision:   0,
		Seen:       seen,
	})
	if !errors.As(err, &refusal) || refusal != "CHAT_ACCOUNT_APPROVAL_CANCELLED" {
		t.Fatal(err)
	}
}

func TestAccountNeedsACompleteScope(t *testing.T) {
	chat := New(nil, nil, gate)
	chat.facade = &facadeDouble{}
	owner, err := chat.Admit(context.Background(), peerport.AdmitParams{
		Binding: intent.Binding{},
		Digest:  "digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	if account, err := owner.Account(clock{}); account != nil || err == nil {
		t.Fatal(account, err)
	}
}

// revokeGrant withdraws the grant at Chat's own owner of it.
func revokeGrant(ctx context.Context, opened peerport.IntentAccount) (uint64, error) {
	return opened.(*account).owner.Revoke(ctx, 1)
}

// Only the approval in force, for its own scope and under its own ID, lets a
// Send through.
func TestAccountGuardsOnlyTheApprovalInForce(t *testing.T) {
	ctx := context.Background()
	a := opened(t, binding).(*account)
	scope := accountScope(chatForm)
	owner, err := conversationpeer.NewAccount(scope, gate(), clock{})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := owner.Approve(ctx, "installed", 0, conversationpeer.AccountSnapshot{
		State:            seen.State,
		Source:           seen.Source,
		PrincipalKey:     seen.PrincipalKey,
		ObservedAtMillis: seen.ObservedAtMillis,
		ExpiresAtMillis:  seen.ExpiresAtMillis,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.owner, a.grant, a.approvalID = owner, grant, "installed"
	inspected := 0
	disclose := func() error {
		current, err := a.Guard(ctx, sendDouble{
			seen:      &seen,
			inspected: &inspected,
		})
		if err != nil {
			return err
		}
		return current.WithCurrent(ctx, func(*authority.Binding) error { return nil })
	}
	if err := disclose(); err != nil || inspected != 1 {
		t.Fatal(err)
	}
	a.scope.SessionID = "other-session"
	if err := disclose(); err == nil || inspected != 1 {
		t.Fatal("another session reached the Send", err)
	}
	a.scope = scope
	a.approvalID = "unapproved"
	if err := disclose(); err == nil || inspected != 1 {
		t.Fatal("unapproved ID reached the Send", err)
	}
	a.approvalID = "installed"
	if _, err := owner.Approve(ctx, "replacement", 1, conversationpeer.AccountSnapshot{
		State:            seen.State,
		Source:           seen.Source,
		PrincipalKey:     seen.PrincipalKey,
		ObservedAtMillis: seen.ObservedAtMillis,
		ExpiresAtMillis:  seen.ExpiresAtMillis,
	}); err != nil {
		t.Fatal(err)
	}
	if err := disclose(); err == nil || inspected != 1 {
		t.Fatal("a replaced approval reached the Send", err)
	}
	a.grant = nil
	if err := disclose(); err == nil || err.Error() != "chat_account_unavailable" {
		t.Fatal(err)
	}
}
