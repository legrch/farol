package modelselection

import (
	"testing"
)

func TestAvailabilityNeverGrantsEntitlement(t *testing.T) {
	s := fixture()
	r, err := Resolve(s, s.Scope, 150, Request{Slug: "text", Effort: "careful"})
	if err != nil {
		t.Fatal(err)
	}
	views := ProjectForRequirements(s, s.Scope, 150, &r, Requirements{Image: true})
	if views[0].State != UnsupportedModel || !views[0].Selected {
		t.Fatalf("wrong unsupported selected projection: %+v", views[0])
	}
	for _, v := range views {
		if v.Entitlement != EntitlementUntested {
			t.Fatal("catalogue claimed entitlement")
		}
	}
	stale := Project(s, s.Scope, 200, &r)
	if stale[0].State != TemporarilyUnavailable {
		t.Fatal("stale entry advertised available")
	}
	partial := CloneSnapshot(s)
	partial.Complete = false
	partial.Entries = partial.Entries[1:]
	if got := Project(partial, partial.Scope, 150, &r); got[len(got)-1].State != TemporarilyUnavailable {
		t.Fatal("partial omission claimed revocation")
	}
	s.Entries = s.Entries[1:]
	views = Project(s, s.Scope, 150, &r)
	if views[len(views)-1].State != Revoked || views[len(views)-1].Discovered {
		t.Fatal("missing selected model not marked revoked")
	}
	other := s.Scope
	other.AccountID = "account-b"
	if Project(s, other, 150, &r) != nil {
		t.Fatal("cross-account catalogue leaked")
	}
}
