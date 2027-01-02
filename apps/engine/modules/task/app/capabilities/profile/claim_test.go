package profile

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

func TestClaimHoldsAnOperationForOneCall(t *testing.T) {
	f := newHandoffFixture(t)
	release := f.claim(t, "operation")
	if again, err := f.profile.Claim(capabilityport.ClaimParams{
		OperationID: "operation",
		Caller:      func(context.Context) error { return nil },
	}); again != nil || err != capabilityport.ErrHandoffHeld {
		t.Fatal("claimed twice", err)
	}
	f.claim(t, "other")()
	if !f.profile.Claimed("operation") || f.profile.Claimed("other") {
		t.Fatal("claim of the wrong operation")
	}
	release()
	f.claim(t, "operation")()
	for name, refused := range map[string]func() (func(), error){
		"caller": func() (func(), error) {
			return f.profile.Claim(capabilityport.ClaimParams{
				OperationID: "operation",
				Caller:      nil,
			})
		},
		"id": func() (func(), error) {
			return f.profile.Claim(capabilityport.ClaimParams{
				OperationID: "",
				Caller:      func(context.Context) error { return nil },
			})
		},
		"closed": func() (func(), error) {
			f.closed.Store(true)
			return f.profile.Claim(capabilityport.ClaimParams{
				OperationID: "operation",
				Caller:      func(context.Context) error { return nil },
			})
		},
	} {
		if name == "closed" {
			defer f.closed.Store(false)
		}
		if release, err := refused(); release != nil || err == nil {
			t.Fatal(name, "claimed")
		}
	}
}
