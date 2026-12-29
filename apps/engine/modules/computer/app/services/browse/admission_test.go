package browse

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestCallbackProtocol(t *testing.T) {
	for _, phase := range []int{1, 2} {
		for _, kind := range []string{"skipped", "repeated", "mutated", "mutated expiry", "error after success", "swallowed error"} {
			t.Run(kind+string(rune('0'+phase)), func(t *testing.T) {
				f := newFixture()
				calls := 0
				f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
					calls++
					a := f.approval.Clone()
					if calls != phase {
						return cb(&a)
					}
					switch kind {
					case "skipped":
						return nil
					case "repeated":
						_ = cb(&a)
						_ = cb(&a)
						return nil
					case "mutated":
						err := cb(&a)
						a.Workspaces[0].GitMetadata.CommonDirectory = "/mutated"
						return err
					case "mutated expiry":
						err := cb(&a)
						a.ExpiresAt = a.ExpiresAt.Add(time.Hour)
						return err
					case "error after success":
						_ = cb(&a)
						return errors.New("private diagnostics")
					default:
						_ = cb(nil)
						return nil
					}
				})
				out, err := f.service.List(context.Background(), request())
				code := "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
				if kind == "swallowed error" {
					code = "COMPUTER_APPROVAL_NOT_FOUND"
				}
				assertFailure(t, out, err, code)
				if phase == 1 && f.native.calls != 0 {
					t.Fatal("native dispatch after broken callback")
				}
			})
		}
	}
}

func TestCurrentPortRefusalBeforeCallback(t *testing.T) {
	for _, phase := range []int{1, 2} {
		f := newFixture()
		calls := 0
		f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
			calls++
			if calls == phase {
				return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			}
			a := f.approval.Clone()
			return cb(&a)
		})
		out, err := f.service.List(context.Background(), request())
		assertFailure(t, out, err, "AUTHORITY_COMPUTER_MISMATCH")
		if phase == 1 && f.native.calls != 0 {
			t.Fatal("dispatched after current refusal")
		}
	}
}

func TestCallbackErrorCannotBeSwallowed(t *testing.T) {
	f := newFixture()
	f.approval.Capabilities = nil
	f.afterCurrent = func(_ int, _ *authority.Approval, _ error) error { return nil }
	out, err := f.service.List(context.Background(), request())
	assertFailure(t, out, err, "AUTHORITY_CAPABILITY_DENIED")
	if f.native.calls != 0 {
		t.Fatal("swallowed policy error dispatched")
	}
}

func TestLateCallbackCannotExecute(t *testing.T) {
	f := newFixture()
	var late func(*authority.Approval) error
	f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error { late = cb; return nil })
	out, err := f.service.List(context.Background(), request())
	assertFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if err := late(&f.approval); err == nil {
		t.Fatal("late callback admitted")
	}
	if f.native.calls != 0 {
		t.Fatal("late dispatch")
	}
}
