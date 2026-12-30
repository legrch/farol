package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
	if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, errFrozen) {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, errFrozen) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "send-result"); !errors.Is(err, errFrozen) {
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
	applyOK(t, s, h, change{Action: actionAcknowledge, ResultID: "cancel"})
	applyOK(t, s, h, change{Action: actionSettle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: "cancel", Sequence: 14, Confirmed: true}})
	applyOK(t, s, h, change{Action: actionRelease, Reservation: b.Reservation})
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
	applyOK(t, s, h, change{Action: actionAccept, Binding: b})
	applyOK(t, s, h, change{Action: actionDelta, Binding: b, Sequence: 1})
	if err := historical(context.Background(), h, RequestComputer, b, "new-call"); !errors.Is(err, errFrozen) {
		t.Fatal("new Computer effect after freeze", err)
	}
}

// Pure service regression: a committed intent is not evidence of physical Send.
// All browser/journal/result ports are in-memory fixtures.
func TestFreezeBeforePhysicalSendRetainsKnownNotSent(t *testing.T) {
	t.Run("freeze during journal write", freezeDuringIntentWriteStopsTheBrowserBeforeHandoff)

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
						if err != errFrozen || called {
							t.Fatal("frozen dispatch capability admitted callback", err)
						}
						if _, err := current.AccountSnapshot(ctx); err != errFrozen {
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
			if err := c.Send(ctx, 100); err != errFrozen || len(browser.sent) != 0 {
				t.Fatal("frozen Send was retried", err)
			}
		})
	}
}

func freezeDuringIntentWriteStopsTheBrowserBeforeHandoff(t *testing.T) {
	for _, kind := range []string{"reserve", "dispatch"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s, b, j, results := conversationOwner(t)
			c, err := For(s).Create(ctx, input("1"))
			if err != nil {
				t.Fatal(err)
			}
			j.hook = func(w repo.JournalWrite) {
				if w.Entry.Kind == kind {
					if err := freezeOn(s, ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			_, err = prepareOn(s, ctx, 100)
			if kind == "reserve" {
				if err != Unavailable || len(b.prepares) != 0 || results.calls != 0 {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if err := c.Send(ctx, 100); err != nil || results.calls != 1 {
					t.Fatal(err)
				}
			}
			view := queueView(t, s, c)
			if !view.HasResult || !view.Unsent() || len(b.verifies)+len(b.sent) != 0 || s.pending != nil || s.unknown {
				t.Fatal("frozen intent reached the browser or lost its known outcome", view)
			}
		})
	}
}
