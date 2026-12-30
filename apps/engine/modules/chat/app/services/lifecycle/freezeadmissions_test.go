package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestFreezeRefusesNewEffectsButAllowsOriginalReplyAndCleanup(t *testing.T) {
	s, j, browser := retiringOwner(t)
	h := admit(t, s, "1")
	b := prepared(t, s, h)
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	before := j.count()
	if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, Frozen) {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, Frozen) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "send-result"); !errors.Is(err, Frozen) {
		t.Fatal(err)
	}
	if j.count() != before {
		t.Fatal("frozen effect wrote intent")
	}
	if _, sends := browser.counts(); sends != 0 {
		t.Fatal("frozen Send executed")
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "cancel"})
	applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: "cancel", Sequence: 14, Confirmed: true}})
	applyOK(t, s, h, Change{Action: Release, Reservation: b.Reservation})
	if _, err := retired(s, context.Background()); err != nil {
		t.Fatal(err)
	}

	s, _, browser = retiringOwner(t)
	h = admit(t, s, "1")
	b = prepared(t, s, h)
	browser.sendHook = func(client.SendRequest) {
		if err := freezeOn(s, context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "result"); err != nil {
		t.Fatal("original Send settlement blocked", err)
	}
	applyOK(t, s, h, Change{Action: Accept, Binding: b})
	applyOK(t, s, h, Change{Action: Delta, Binding: b, Sequence: 1})
	if _, err := applyOn(s, context.Background(), h, Change{Action: RequestComputer, Binding: b, CallID: "new-call"}); !errors.Is(err, Frozen) {
		t.Fatal("new Computer effect after freeze", err)
	}
}

// Pure service regression: a committed intent is not evidence of physical Send.
// All browser/journal/result ports are in-memory fixtures.
func TestFreezeBeforePhysicalSendRetainsKnownNotSent(t *testing.T) {
	for _, boundary := range []string{"unguarded-verification", "guarded-verification", "before-final-guard", "after-final-guard"} {
		t.Run(boundary, func(t *testing.T) {
			s, browser, _, _ := conversationOwner(t)
			ctx := context.Background()
			freeze := func() {
				t.Helper()
				if err := freezeOn(s, ctx); err != nil {
					t.Fatal(err)
				}
			}
			var c *Conversation
			var err error
			if boundary == "unguarded-verification" {
				c, err = createOn(s, ctx, input("1"))
			} else {
				c, err = promoteAuthorized(ctx, s, admit(t, s, "1"), input("1"), sendAuthorizationFunc(func(ctx context.Context, current capability.SendCurrent) error {
					if boundary == "before-final-guard" {
						freeze()
					}
					called := false
					err := current.WithCurrent(ctx, func(turn.TurnBinding) error { called = true; return nil })
					if boundary == "before-final-guard" {
						if err != Frozen || called {
							t.Fatal("frozen dispatch capability admitted callback", err)
						}
						if _, err := current.AccountSnapshot(ctx); err != Frozen {
							t.Fatal("frozen dispatch capability exposed account snapshot", err)
						}
					}
					if boundary == "after-final-guard" {
						freeze()
					}
					return err
				}))
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepareOn(s, ctx, 100); err != nil {
				t.Fatal(err)
			}
			if boundary == "unguarded-verification" || boundary == "guarded-verification" {
				browser.verifyHook = func(*domainbrowser.SendVerification) { freeze() }
			}
			if err := c.Send(ctx, 100); err != nil {
				t.Fatal("known pre-Send freeze failed to settle", err)
			}
			if len(browser.sent) != 0 {
				t.Fatal("physical Send started after admissions froze")
			}
			result, err := c.Result(ctx)
			if err != nil || result == nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known no-Send result lost", result, err)
			}
			if err := c.Send(ctx, 100); err != Frozen || len(browser.sent) != 0 {
				t.Fatal("frozen Send was retried", err)
			}
		})
	}
}
