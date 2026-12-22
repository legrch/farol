package update

import (
	"testing"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

func TestStatusIsOneObservation(t *testing.T) {
	f := setup(t, rules.Ports{})
	if got := f.status(); got.View.Phase != rules.Idle || got.Quit.Status != rules.QuitIdle || got.HandoffSafe || got.Lost || got.Pending != 0 {
		t.Fatalf("new %+v", got)
	}
	p := f.call(f.initialize)
	if got := f.status(); got.Pending != 1 {
		t.Fatalf("pending %d", got.Pending)
	}
	f.reply(rules.RecoverRetained, rules.Restored{})
	p.succeeds()
	if got := f.status(); got.Pending != 0 || !got.HandoffSafe {
		t.Fatalf("settled %+v", got)
	}
}
