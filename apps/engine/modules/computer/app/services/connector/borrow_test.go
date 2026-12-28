package connector_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
)

// The borrowed owner answers a refusal as the port does: an error and never a
// value, over a missing Service as over a pending one.
func TestBorrowedOwnerDisclosesNothingOnRefusal(t *testing.T) {
	f := newFixture(t)
	for name, service := range map[string]*connector.Service{"missing": nil, "pending": f.owner} {
		t.Run(name, func(t *testing.T) {
			b := connector.Borrow(service)
			ceiling, err := b.ExecutionCeiling(ctx)
			refused(t, err)
			binding, err := b.Reconnect(ctx)
			refused(t, err)
			if ceiling != nil || binding != nil {
				t.Fatal("refusal disclosed", ceiling, binding)
			}
			refused(t, b.Release(ctx))
			refused(t, b.WithCurrent(ctx, nil))
		})
	}
	absent := connector.Borrow(nil)
	refused(t, absent.WithCurrent(ctx, func(*authority.Binding) error { t.Fatal("inspected"); return nil }))
	refused(t, absent.Publish(ctx))
	refused(t, absent.Resume(ctx))
	refused(t, absent.Withdraw(ctx))
	refused(t, absent.WithdrawOriginalStop(ctx, "parent"))
	refused(t, absent.ConfirmOwnerStop(ctx))
	if proof, err := absent.CurrentVerification(ctx); proof != nil || err == nil {
		t.Fatal(proof, err)
	}
}

// The Service itself never answers a result beside an error.
func TestRefusedOwnerOperationsAnswerNoResult(t *testing.T) {
	f := newFixture(t)
	refusals := map[string]func() (bool, error){
		"current": func() (bool, error) {
			out, err := f.owner.WithCurrent(ctx, connector.WithCurrentCommand{})
			return out == nil, err
		},
		"release": func() (bool, error) {
			out, err := f.owner.Release(ctx, connector.ReleaseCommand{})
			return out == nil, err
		},
		"ceiling": func() (bool, error) {
			out, err := f.owner.ExecutionCeiling(ctx, connector.ExecutionCeilingQuery{})
			return out == nil, err
		},
		"confirm stop": func() (bool, error) {
			out, err := f.owner.ConfirmOwnerStop(ctx, connector.ConfirmOwnerStopCommand{})
			return out == nil, err
		},
		"challenge": func() (bool, error) {
			out, err := f.owner.CheckVerificationChallenge(ctx, connector.CheckVerificationChallengeQuery{})
			return out == nil, err
		},
		"begin": func() (bool, error) {
			out, err := f.owner.BeginVerification(ctx, connector.BeginVerificationCommand{})
			return out == nil, err
		},
		"begin catalogue": func() (bool, error) {
			out, err := f.owner.BeginCatalogueVerification(ctx, connector.BeginCatalogueVerificationCommand{})
			return out == nil, err
		},
		"record": func() (bool, error) {
			out, err := f.owner.RecordVerification(ctx, connector.RecordVerificationCommand{})
			return out == nil, err
		},
	}
	for name, call := range refusals {
		t.Run(name, func(t *testing.T) {
			empty, err := call()
			refused(t, err)
			if !empty {
				t.Fatal("result beside refusal")
			}
		})
	}
}
