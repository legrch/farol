package intent

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
)

func TestFixtureReplacesTheGrantOfOneAccount(t *testing.T) {
	ctx := context.Background()
	account := opened(t, binding)
	scope := accountScope(chatForm)
	owner, err := conversation.NewAccount(scope, gate(), clock{})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := owner.Approve(ctx, "installed", 0, conversation.AccountSnapshot{State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis})
	if err != nil {
		t.Fatal(err)
	}
	FixtureOf(account).Install(owner, grant, "installed")
	inspected := 0
	disclose := func() error {
		current, err := account.Guard(ctx, sendDouble{seen: &seen, inspected: &inspected})
		if err != nil {
			return err
		}
		return current.WithCurrent(ctx, func(*authority.Binding) error { return nil })
	}
	if err := disclose(); err != nil || inspected != 1 {
		t.Fatal(err)
	}
	FixtureOf(account).Select("unapproved")
	if err := disclose(); err == nil || inspected != 1 {
		t.Fatal("unapproved ID reached the Send", err)
	}
	FixtureOf(account).Drop()
	if err := disclose(); err == nil || err.Error() != "chat_account_unavailable" {
		t.Fatal(err)
	}
}
