package folder

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
)

func withdraw(t *testing.T, s *Service, facts Facts) *WithdrawResult {
	t.Helper()
	return must[*WithdrawResult](t)(s.Withdraw(context.Background(), WithdrawCommand{Facts: facts}))
}

func TestVanishedFoldersAreWithdrawnInOneChange(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.linked["/farol-folders/c"] = true
	result := withdraw(t, s, Facts{})
	expect(t, result.Outcome, Done, "")
	if !result.Settled || !result.Withdrawn || result.Vanished != 2 || w.called("withdraw") != 1 ||
		!slices.Equal(result.Drifts, []rules.Drift{rules.Unmeasured}) {
		t.Fatalf("%+v %v", result, w.calls)
	}
}

func TestALaunchThatCannotWithdrawIsNotSettled(t *testing.T) {
	for name, one := range map[string]struct {
		facts   Facts
		running bool
		code    string
	}{
		"quit":    {facts: Facts{Closed: true}, code: rules.CodeAuthority},
		"agent":   {facts: Facts{Agent: true}, code: rules.CodeConnector},
		"running": {running: true, code: rules.CodeConnector},
	} {
		w, s := opened(t, "ready")
		w.running = one.running
		delete(w.disk, "/farol-folders/a")
		result := withdraw(t, s, one.facts)
		if result.Settled || result.Withdrawn || result.Code != one.code || w.called("withdraw") != 0 {
			t.Error(name, result.Code, w.calls)
		}
	}
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.recorded["withdraw"] = capability.Recorded{Status: Unknown, Code: rules.CodeWriteFailed}
	if result := withdraw(t, s, Facts{}); result.Settled || result.Status != Unknown {
		t.Fatal(result.Code)
	}
}
