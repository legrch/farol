package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
)

// These authorization tests use the real facade/owner with in-memory ports.
type contractSendAuthorizationFunc = conversation.SendAuthorization

func TestFacadeCreateAuthorizedFinalHandleSendCannotBypass(t *testing.T) {
	for _, kind := range []string{"allow", "skip", "snapshot-only", "refuse", "late-refusal", "late-nil-callback", "late-nil-context", "late-nil-snapshot-context", "valid-snapshot"} {
		t.Run(kind, func(t *testing.T) {
			f, service, turns, b, i := sharedTurns(t)
			ctx := context.Background()
			calls := 0
			var retained *conversation.SendCurrent
			sentinel := errors.New("consumer refusal")
			admitted, err := f.AdmitReadIntent(ctx, i.Binding, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			h, err := f.StageReadIntent(ctx, admitted, i, contractSendAuthorizationFunc(func(ctx context.Context, current *conversation.SendCurrent) error {
				calls++
				retained = current
				if b.verifies != 1 || b.sends != 0 {
					t.Fatal("guard outside final Send boundary")
				}
				if kind == "skip" {
					return nil
				}
				if kind == "snapshot-only" {
					_, err := current.AccountSnapshot(ctx)
					return err
				}
				inspect := func(binding *conversation.Binding) error {
					if binding == nil || *binding != i.Binding {
						t.Fatal("binding mapping changed", binding)
					}
					if kind == "refuse" {
						return sentinel
					}
					return nil
				}
				if err := current.WithCurrent(ctx, inspect); err != nil {
					if err != sentinel {
						t.Fatal("consumer failure mapping changed", err)
					}
					return err
				}
				if kind == "valid-snapshot" {
					_, err := current.AccountSnapshot(ctx)
					return err
				}
				if kind == "late-refusal" {
					_ = current.WithCurrent(ctx, func(*conversation.Binding) error { return sentinel })
				}
				if kind == "late-nil-callback" {
					_ = current.WithCurrent(ctx, nil)
				}
				if kind == "late-nil-context" {
					_ = current.WithCurrent(nil, inspect)
				}
				if kind == "late-nil-snapshot-context" {
					_, _ = current.AccountSnapshot(nil)
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err := h.Confirm(ctx, func() bool { return true }); err != nil {
				t.Fatal(err)
			}
			mustRetain(t, turns, "handle", i.Binding, h, nil)
			if _, err := service.Next(ctx, turn.NextCommand{DeadlineMillis: 100}); err != nil {
				t.Fatal(err)
			}
			send := func() error {
				_, err := service.Send(ctx, turn.SendCommand{Handle: "handle", DeadlineMillis: 100})
				return err
			}
			if err := send(); err != nil || calls != 1 {
				t.Fatal("guarded Send failed", err)
			}
			called := false
			err = retained.WithCurrent(ctx, func(*conversation.Binding) error { called = true; return nil })
			assertConversationFailure(t, err, "CHAT_LIFECYCLE_UNAVAILABLE")
			if called {
				t.Fatal("expired final Send capability invoked callback")
			}
			if kind == "allow" || kind == "valid-snapshot" {
				if b.sends != 1 {
					t.Fatal("authorized Send missing")
				}
				return
			}
			read, err := service.Read(ctx, turn.ReadQuery{Handle: "handle"})
			if err != nil || read.Result.Code != "SEND_NOT_SENT" || read.Result.Outcome != "failed" || read.Result.Binding != toRetainBinding(i.Binding) || b.sends != 0 {
				t.Fatal("refusal lost classification", read, err)
			}
			if err := send(); err == nil || calls != 1 || b.sends != 0 {
				t.Fatal("refused Send retried", err)
			}
		})
	}
}

func TestFacadeAuthorizationTypedNilRefusedBeforeAdmission(t *testing.T) {
	for name, a := range map[string]conversation.SendAuthorization{"function": contractSendAuthorizationFunc(nil)} {
		t.Run(name, func(t *testing.T) {
			f, b, i := fixture(t)
			ctx := context.Background()
			r, err := f.AdmitReadIntent(ctx, i.Binding, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			if h, err := f.StageReadIntent(ctx, r, i, a); h != nil || err == nil || b.sends != 0 {
				t.Fatal("typed nil promotion guard admitted", h, err)
			} else {
				assertConversationFailure(t, err, "CHAT_LIFECYCLE_INVALID")
			}
		})
	}
}
