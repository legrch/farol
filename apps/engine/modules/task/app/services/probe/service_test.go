package probe

import "testing"

func TestNewRunsNothing(t *testing.T) {
	picked := &pick{}
	if New(Dependencies{Probe: picked}) == nil || picked.calls != 0 {
		t.Fatal("a service that ran something")
	}
}
