package conversation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

type accountClock struct {
	now uint64
}

func (c *accountClock) NowMillis() uint64 { return c.now }

func TestAccountGrantIsCurrentOnlyForItsScopeApprovalAndPrincipal(t *testing.T) {
	ctx := context.Background()
	scope := AccountScope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
	}
	seen := AccountSnapshot{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("c", 64),
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
	account, err := NewAccount(scope, &sync.Mutex{}, &accountClock{now: 1})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := account.Approve(ctx, "approval", 0, seen)
	if err != nil || grant == nil {
		t.Fatal(grant, err)
	}
	inspected := 0
	inspect := func() error { inspected++; return nil }
	if err := grant.WithCurrent(ctx, scope, "approval", seen, inspect); err != nil || inspected != 1 {
		t.Fatal(err, inspected)
	}
	other := scope
	other.SessionID = "other"
	changed := seen
	changed.PrincipalKey = strings.Repeat("d", 64)
	for name, call := range map[string]func() error{
		"scope":     func() error { return grant.WithCurrent(ctx, other, "approval", seen, inspect) },
		"approval":  func() error { return grant.WithCurrent(ctx, scope, "other", seen, inspect) },
		"principal": func() error { return grant.WithCurrent(ctx, scope, "approval", changed, inspect) },
		"inspect":   func() error { return grant.WithCurrent(ctx, scope, "approval", seen, nil) },
		"nil": func() error {
			return (*AccountGrant)(nil).WithCurrent(ctx, scope, "approval", seen, inspect)
		},
	} {
		if err := call(); err == nil || inspected != 1 {
			t.Fatal(name, err, inspected)
		}
	}
	if revision, err := account.Revoke(ctx, 1); err != nil || revision != 2 {
		t.Fatal(revision, err)
	}
	if err := grant.WithCurrent(ctx, scope, "approval", seen, inspect); err == nil || inspected != 1 {
		t.Fatal("revoked grant inspected", err)
	}
}

// A policy refusal is typed so a consumer can tell it from an unknown outcome.
func TestAccountRefusalsAreKnown(t *testing.T) {
	ctx := context.Background()
	scope := AccountScope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
	}
	seen := AccountSnapshot{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("c", 64),
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
	account, err := NewAccount(scope, &sync.Mutex{}, &accountClock{now: 100})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := account.Approve(ctx, "approval", 0, seen)
	var refusal AccountRefusal
	if grant != nil || !errors.As(err, &refusal) || refusal.Error() != string(domain.ErrApprovalStale) {
		t.Fatal(grant, err)
	}
	if opened, err := NewAccount(AccountScope{}, &sync.Mutex{}, &accountClock{}); opened != nil || !errors.Is(err, domain.ErrApprovalInvalid) {
		t.Fatal(opened, err)
	}
	var missing *Account
	if grant, err := missing.Approve(ctx, "approval", 0, seen); grant != nil || err == nil {
		t.Fatal(grant, err)
	}
	if _, err := missing.Revoke(ctx, 1); err == nil {
		t.Fatal("missing owner revoked")
	}
}

// A consumer can name these values without their constructors.
func TestZeroAccountAndGrantRefuse(t *testing.T) {
	ctx := context.Background()
	grant, err := (&Account{}).Approve(ctx, "approval", 0, AccountSnapshot{})
	var refusal AccountRefusal
	if grant != nil || !errors.As(err, &refusal) || string(refusal) != string(domain.ErrApprovalInvalid) {
		t.Fatal(grant, err)
	}
	if revision, err := (&Account{}).Revoke(ctx, 1); revision != 0 || !errors.Is(err, domain.ErrApprovalInvalid) {
		t.Fatal(revision, err)
	}
	if err := (&AccountGrant{}).WithCurrent(ctx, AccountScope{}, "approval", AccountSnapshot{}, func() error { return nil }); !errors.Is(err, domain.ErrApprovalInvalid) {
		t.Fatal(err)
	}
}
