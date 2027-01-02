package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type sendAuthorizationFunc = capabilityport.SendAuthorization

func TestSendAuthorizationIsScopedToFinalKnownDispatch(t *testing.T) {
	testSendAuthorizationIsScopedToFinalKnownDispatch(t, false)
}

func TestCreateAuthorizationIsScopedToFinalKnownDispatch(t *testing.T) {
	testSendAuthorizationIsScopedToFinalKnownDispatch(t, true)
}

func testSendAuthorizationIsScopedToFinalKnownDispatch(t *testing.T, direct bool) {
	s, b, _, _ := conversationOwner(t)
	i := input("1")
	ctx := context.Background()
	var retained capabilityport.SendCurrent
	var h *handle
	authorize := sendAuthorizationFunc(func(ctx context.Context, current capabilityport.SendCurrent) error {
		retained = current
		if len(b.verifies) != 1 || len(b.sent) != 0 {
			t.Fatal("authorization outside final boundary")
		}
		if err := h.WithCurrent(ctx, func(value *capabilityport.CurrentTurn) error {
			if value == nil || value.Persistence != capabilityport.PendingCommit {
				t.Fatal("ordinary admission upgraded while dispatch pending")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return current.WithCurrent(ctx, func(binding turn.TurnBinding) error {
			if binding != h.fixed {
				t.Fatal("crossed dispatch owner")
			}
			return nil
		})
	})
	c, err := authorizedConversation(t, s, ctx, i, authorize, direct)
	if err != nil {
		t.Fatal(err)
	}
	h = c.handle
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, 100); err != nil || len(b.sent) != 1 || b.sent[0].Prompt != i.Prompt {
		t.Fatal("authorized Send", err)
	}
	called := false
	if err := retained.WithCurrent(ctx, func(turn.TurnBinding) error { called = true; return nil }); !errors.Is(err, domain.ErrLifecycleUnavailable) || called {
		t.Fatal("dispatch capability survived callback", err)
	}
	if err := h.WithCurrent(ctx, func(value *capabilityport.CurrentTurn) error {
		if value == nil || value.Persistence != capabilityport.Committed {
			t.Fatal("stale capability changed current projection")
		}
		return nil
	}); err != nil {
		t.Fatal("stale capability poisoned current owner", err)
	}
}

func TestSendAuthorizationCannotSkipOrLoseItsCurrentCallback(t *testing.T) {
	testSendAuthorizationCannotSkipOrLoseItsCurrentCallback(t, false)
}

func TestCreateAuthorizationCannotSkipOrLoseItsCurrentCallback(t *testing.T) {
	testSendAuthorizationCannotSkipOrLoseItsCurrentCallback(t, true)
}

func testSendAuthorizationCannotSkipOrLoseItsCurrentCallback(t *testing.T, direct bool) {
	for _, kind := range []string{"skip", "account-snapshot-only", "refuse", "late-refusal", "late-nil-callback", "late-nil-context", "late-nil-snapshot-context"} {
		t.Run(kind, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			i := input("1")
			ctx := context.Background()
			a := sendAuthorizationFunc(func(ctx context.Context, c capabilityport.SendCurrent) error {
				if kind == "account-snapshot-only" {
					_, err := c.AccountSnapshot(ctx)
					return err
				}
				if kind == "skip" {
					return nil
				}
				if kind == "refuse" {
					return domain.ErrLifecycleUnavailable
				}
				if err := c.WithCurrent(ctx, func(turn.TurnBinding) error { return nil }); err != nil {
					return err
				}
				// A broken consumer cannot hide a later refused inspection behind
				// an earlier positive callback and still disclose bytes.
				switch kind {
				case "late-nil-callback":
					_ = c.WithCurrent(ctx, nil)
				case "late-nil-context":
					_ = c.WithCurrent(nil, func(turn.TurnBinding) error { return nil })
				case "late-nil-snapshot-context":
					_, _ = c.AccountSnapshot(nil)
				default:
					_ = c.WithCurrent(ctx, func(turn.TurnBinding) error { return domain.ErrLifecycleUnavailable })
				}
				return nil
			})
			c, err := authorizedConversation(t, s, ctx, i, a, direct)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = prepareOn(s, ctx, 100); err != nil {
				t.Fatal(err)
			}
			if err = c.Send(ctx, 100); err != nil || len(b.sent) != 0 {
				t.Fatal("unauthorized Send", err)
			}
			result, err := c.Result(ctx)
			if err != nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known refusal missing", result, err)
			}
			count := j.count()
			if err = c.Send(ctx, 100); err == nil || len(b.sent) != 0 || j.count() != count {
				t.Fatal("refusal retried", err)
			}
		})
	}
}

func TestSendAuthorizationAccountSnapshotIsExactDetachedAndExpires(t *testing.T) {
	testSendAuthorizationAccountSnapshotIsExactDetachedAndExpires(t, false)
}

func TestCreateAuthorizationAccountSnapshotIsExactDetachedAndExpires(t *testing.T) {
	testSendAuthorizationAccountSnapshotIsExactDetachedAndExpires(t, true)
}

func testSendAuthorizationAccountSnapshotIsExactDetachedAndExpires(t *testing.T, direct bool) {
	s, b, _, _ := conversationOwner(t)
	i := input("1")
	ctx := context.Background()
	account := approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("c", 64),
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
	b.verifyHook = func(v *browser.SendVerification) { v.Account = account }
	var retained capabilityport.SendCurrent
	a := sendAuthorizationFunc(func(ctx context.Context, current capabilityport.SendCurrent) error {
		retained = current
		snapshot, err := current.AccountSnapshot(ctx)
		if err != nil || snapshot != account {
			t.Fatal("missing exact snapshot", err)
		}
		snapshot.PrincipalKey = strings.Repeat("d", 64)
		again, err := current.AccountSnapshot(ctx)
		if err != nil || again != account {
			t.Fatal("mutable snapshot escaped", err)
		}
		return current.WithCurrent(ctx, func(turn.TurnBinding) error { return nil })
	})
	c, err := authorizedConversation(t, s, ctx, i, a, direct)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err = c.Send(ctx, 100); err != nil || len(b.sent) != 1 || b.sent[0].Verification.Account != account {
		t.Fatal("snapshot changed exact outgoing witness", err)
	}
	if snapshot, err := retained.AccountSnapshot(ctx); !errors.Is(err, domain.ErrLifecycleUnavailable) || snapshot != (approval.AccountObservation{}) {
		t.Fatal("snapshot capability survived dispatch", err)
	}
}

func TestSendAuthorizationSurvivesConversationFollow(t *testing.T) {
	testSendAuthorizationSurvivesConversationFollow(t, false)
}

func TestCreateAuthorizationSurvivesConversationFollow(t *testing.T) {
	testSendAuthorizationSurvivesConversationFollow(t, true)
}

func testSendAuthorizationSurvivesConversationFollow(t *testing.T, direct bool) {
	for _, allowFollow := range []bool{true, false} {
		t.Run(map[bool]string{
			true:  "current",
			false: "revoked",
		}[allowFollow], func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			ctx := context.Background()
			calls := 0
			a := sendAuthorizationFunc(func(ctx context.Context, current capabilityport.SendCurrent) error {
				calls++
				if calls == 2 && !allowFollow {
					return domain.ErrLifecycleUnavailable
				}
				return current.WithCurrent(ctx, func(binding turn.TurnBinding) error {
					expected := input("1").Binding
					if calls == 2 {
						expected = followInput().Binding
					}
					if binding != expected {
						t.Fatal("authorization reused old turn")
					}
					return nil
				})
			})
			first, err := authorizedConversation(t, s, ctx, input("1"), a, direct)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = prepareOn(s, ctx, 100); err != nil {
				t.Fatal(err)
			}
			b.events = observations("user-1", "reply-1", "pear")
			if err = first.Send(ctx, 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, first)
			observeOK(t, first)
			observeOK(t, first)
			result, err := first.Result(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = first.acknowledge(ctx, result.ResultID); err != nil {
				t.Fatal(err)
			}
			observeOK(t, first)
			next, err := followOn(s, ctx, first, followInput())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = prepareOn(s, ctx, 100); err != nil {
				t.Fatal(err)
			}
			if err = next.Send(ctx, 100); err != nil {
				t.Fatal(err)
			}
			expectedSends := 1
			if allowFollow {
				expectedSends = 2
			}
			if calls != 2 || len(b.sent) != expectedSends {
				t.Fatal("followup dropped authorization", calls, len(b.sent))
			}
		})
	}
}

func TestCreateAuthorizationLowLevelSendCannotBypass(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	calls := 0
	c, err := createAuthorized(s, ctx, i, sendAuthorizationFunc(func(context.Context, capabilityport.SendCurrent) error {
		calls++
		return domain.ErrLifecycleUnavailable
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	view, err := sendOn(s, ctx, c.handle, i.Prompt, 100, i.Binding.OperationID)
	if err != nil || view == nil || !view.HasResult || view.Result.Outcome != turn.Failed || view.Result.Code != "SEND_NOT_SENT" || calls != 1 || len(b.sent) != 0 {
		t.Fatal("low-level Send bypassed guard or lost classification", view, err)
	}
}
