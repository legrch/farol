package mutation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestFilePolicyMutationModeTransitionRefusesOldPublication(t *testing.T) {
	for _, both := range []bool{false, true} {
		f := newExecutionFixture(t)
		f.native.run = func(ctx context.Context, r store.MutationRequest) (*store.MutationReceipt, error) {
			f.lease.a.FilePolicy = authority.RootScopedFiles
			if both {
				f.lease.p.Grant.FilePolicy = authority.RootScopedFiles
			}
			err := r.BeforePublish(ctx)
			requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
			return nil, err
		}
		_, err := f.service.Execute(context.Background(), ExecuteCommand(f.request))
		if both {
			// The port double changes both current values. The descriptor seal still
			// refuses publication; a real selected lease also seals the policy ceiling.
			if err != nil {
				t.Fatal(err)
			}
		} else {
			requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
		}
		if f.native.calls != 1 || f.store.record.Phase() != state.Failed {
			t.Fatal("old mutation published or repeated")
		}
	}
}
