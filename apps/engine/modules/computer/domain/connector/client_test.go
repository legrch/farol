package connector

import "testing"

func TestSelectClientAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectClient", func(settings Settings, input ClientSelection) (Delta, error) {
		return SelectClient(settings, input, recordNow)
	})
}

func TestSelectTunnelAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectTunnel", func(settings Settings, input struct {
		TunnelID string `json:"tunnelId"`
	}) (Delta, error) {
		return SelectTunnel(settings, input.TunnelID)
	})
}

func TestAnotherClientIsRefusedOverAnUnknownOutcomeAndUnderARunningOne(t *testing.T) {
	fenced := func(t *testing.T) Settings { return wrote(t, fresh())(BeginCredential(fresh())) }
	pending := func(t *testing.T) Settings { return pendingCheck(t) }
	lost := func(t *testing.T) Settings { return observed(t, fresh(), RuntimeUnknown) }
	both := func(t *testing.T) Settings { return observed(t, pendingCheck(t), RuntimeUnknown) }
	for name, row := range map[string]struct {
		settings func(*testing.T) Settings
		running  bool
		want     error
	}{
		"nothing is open":                        {func(*testing.T) Settings { return fresh() }, false, nil},
		"a client runs":                          {func(*testing.T) Settings { return fresh() }, true, RefusedStop},
		"a pending app check alone":              {pending, false, nil},
		"a pending app check of a running one":   {pending, true, RefusedStop},
		"a key change of unknown outcome":        {fenced, false, RefusedUnknown},
		"a start of unknown outcome":             {lost, false, RefusedUnknown},
		"the unknown comes before the running":   {lost, true, RefusedUnknown},
		"an unknown start under a pending check": {both, false, RefusedUnknown},
	} {
		settings := row.settings(t)
		if got := AdmitClient(settings, row.running); got != row.want {
			t.Errorf("%s: %v, want %v", name, got, row.want)
		}
		if _, err := SelectClient(settings, ClientSelection{Version: "2"}, recordNow); (err == nil) != (row.want != error(RefusedUnknown)) {
			t.Errorf("%s: the record says %v", name, err)
		}
	}
}

// A pending app check may be passed over only because nothing else hides behind
// its mark. No rule marks a check over another unknown outcome, none opens one
// under the mark, and none but the owner of the key ends the key's.
func TestAPendingCheckHidesNoOtherUnknownOutcome(t *testing.T) {
	fenced := wrote(t, fresh())(BeginCredential(fresh()))
	owners := map[string]bool{"Apply": true, "CompleteCredential": true, "ReleaseCredential": true}
	for name, calls := range writers {
		if owners[name] {
			continue
		}
		for _, call := range calls(fenced) {
			if delta, err := call(); err == nil && !merged(t, fenced, delta).Uncertain() {
				t.Errorf("%s hides an unknown key change", name)
			}
		}
	}
	if _, err := BeginCredential(pendingCheck(t)); err != error(RefusedUnknown) {
		t.Fatal("a key change under a pending check:", err)
	}
}

// Another client under a pending check keeps the check and its flag, and leaves
// no runtime a start could take for its own.
func TestAnotherClientKeepsThePendingCheck(t *testing.T) {
	before := pendingCheck(t)
	after := wrote(t, before)(SelectClient(before, ClientSelection{Version: "2"}, recordNow))
	if !after.Connect.OutcomeUnknown || !after.Connector.AppPending() || after.Connector.Runtime != nil ||
		after.Connector.Generation != before.Connector.Generation+1 {
		t.Fatalf("%+v %+v", after.Connector, after.Connect)
	}
}
