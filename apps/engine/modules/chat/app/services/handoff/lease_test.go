package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestHistoryScopeRefusesAMissingLeaseOrIncompleteScope(t *testing.T) {
	if _, err := historyScope(context.Background(), nil); err != handoff.Invalid {
		t.Fatal("missing lease", err)
	}
	a := &historyAuthority{scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "generation-2"}, active: true, revision: 1}
	lease, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if scope, err := historyScope(context.Background(), lease); err != handoff.Refused || scope != (capability.HistoryReadScope{}) {
		t.Fatal("scope without an owner accepted", scope, err)
	}
}
