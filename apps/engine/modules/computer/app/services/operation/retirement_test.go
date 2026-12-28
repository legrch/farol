package operation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type retiringOwner struct {
	busy  bool
	cause error
	steps []string
}

func (o *retiringOwner) CloseParent(context.Context) (bool, error) {
	o.steps = append(o.steps, "parent")
	return !o.busy, nil
}

func (o *retiringOwner) Freeze(_ context.Context, cmd FreezeCommand) (*FreezeResult, error) {
	o.steps = append(o.steps, "ledger")
	if o.cause != nil {
		return nil, o.cause
	}
	if cmd.Unconfirmed {
		return &FreezeResult{Retired: cmd.Unknown}, nil
	}
	return &FreezeResult{}, nil
}

type unconfirmedParent struct {
	err  error
	idle bool
}

func (p unconfirmedParent) CloseParent(context.Context) (bool, error) { return p.idle, p.err }

// The parent admission closes before the ledger is judged, a busy parent keeps
// the outcome unknown under its own code and a ledger refusal comes back.
func TestRetireClosesTheParentBeforeTheLedger(t *testing.T) {
	ctx := context.Background()
	idle := &retiringOwner{}
	if err := retire(ctx, idle, idle); err != nil || !reflect.DeepEqual(idle.steps, []string{"parent", "ledger"}) {
		t.Fatal(err, idle.steps)
	}
	busy := &retiringOwner{busy: true}
	var failure *authority.Failure
	if err := retire(ctx, busy, busy); !errors.As(err, &failure) || *failure != (authority.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
		t.Fatal(err)
	}
	broken := &retiringOwner{cause: errors.New("cause")}
	if err := retire(ctx, broken, broken); err != broken.cause {
		t.Fatal(err)
	}
	// A parent that did not confirm its closure never retires clean, and the
	// ledger still closes.
	for name, parent := range map[string]unconfirmedParent{"no answer": {}, "failed": {errors.New("cause"), false},
		"failed idle": {errors.New("cause"), true}} {
		ledger := &retiringOwner{}
		if err := retire(ctx, parent, ledger); !errors.As(err, &failure) || !reflect.DeepEqual(ledger.steps, []string{"ledger"}) {
			t.Fatal(name, err, ledger.steps)
		}
	}
}
