package update

import (
	"context"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
	"testing"
)

// Policy-port evidence only: no package, helper, filesystem or installed effects.
func TestReadyBlockCannotRedispatchBeforeExplicitRecheck(t *testing.T) {
	s, r, _ := fixture()
	r.apply = func(context.Context, client.Archive) (*client.Handoff, error) {
		return &client.Handoff{Decision: client.DecisionBlocked, Code: "UPDATE_WORK_PENDING"}, nil
	}
	initialize(t, s)
	check(t, s, false)
	s.Apply(context.Background(), ApplyCommand{})
	s.Apply(context.Background(), ApplyCommand{})
	if r.count("apply") != 1 {
		t.Fatalf("blocked Ready replayed Apply without recheck: %v", r.trace())
	}
}

func TestManualCheckPreservesNonRecheckableReadyBlock(t *testing.T) {
	for _, code := range []string{"UPDATE_BROWSER_STATE_UNKNOWN", "UPDATE_BROWSER_RELEASE_UNCONFIRMED", "UPDATE_STATE_UNREADABLE", "UPDATE_NEW_UNCLASSIFIED_BLOCK"} {
		t.Run(code, func(t *testing.T) {
			s, r, _ := fixture()
			r.apply = func(context.Context, client.Archive) (*client.Handoff, error) {
				return &client.Handoff{Decision: client.DecisionBlocked, Code: code}, nil
			}
			initialize(t, s)
			check(t, s, false)
			s.Apply(context.Background(), ApplyCommand{})
			check(t, s, false)
			s.Apply(context.Background(), ApplyCommand{})
			if v := snapshot(t, s); v.BlockedBy != code || r.count("apply") != 1 {
				t.Fatalf("automatic Check or direct Apply cleared block: %+v %v", v, r.trace())
			}
			check(t, s, true)
			if v := snapshot(t, s); v.Phase != "ready" || v.BlockedBy != code {
				t.Fatalf("manual Check cleared nonrecheckable block: %+v", v)
			}
			s.Apply(context.Background(), ApplyCommand{})
			if r.count("apply") != 1 || r.count("download") != 1 {
				t.Fatalf("repeated blocked effect or download: %v", r.trace())
			}
		})
	}
}

func TestExplicitKnownAdmissionRecheckPreservesArchiveAndAllowsOneIntention(t *testing.T) {
	for _, code := range []string{"UPDATE_CONNECTOR_ACTIVE", "UPDATE_TASK_ROUTE_NEEDS_DRAIN", "UPDATE_BROWSER_OPEN", "UPDATE_BROWSER_BUSY", "UPDATE_BROWSER_DRAFT", "UPDATE_WORK_PENDING"} {
		t.Run(code, func(t *testing.T) {
			s, r, _ := fixture()
			r.apply = func(context.Context, client.Archive) (*client.Handoff, error) {
				return &client.Handoff{Decision: client.DecisionBlocked, Code: code}, nil
			}
			initialize(t, s)
			check(t, s, false)
			s.Apply(context.Background(), ApplyCommand{})
			check(t, s, false)
			s.Later(context.Background(), LaterCommand{})
			s.Apply(context.Background(), ApplyCommand{})
			if v := snapshot(t, s); v.BlockedBy != code || r.count("apply") != 1 {
				t.Fatalf("automatic Check, Later or direct Apply bypassed block: %+v %v", v, r.trace())
			}
			check(t, s, true)
			if v := snapshot(t, s); v.Phase != "ready" || v.BlockedBy != "" || !v.Deferred {
				t.Fatalf("known recheck view: %+v", v)
			}
			r.apply = nil
			s.Apply(context.Background(), ApplyCommand{})
			if r.count("apply") != 2 || r.count("download") != 1 || snapshot(t, s).Phase != "applying" {
				t.Fatalf("explicit recheck failed: %v", r.trace())
			}
		})
	}
}

func TestUnknownHandoffNeverBecomesRecheckableAdmissionBlock(t *testing.T) {
	s, r, _ := fixture()
	r.apply = func(context.Context, client.Archive) (*client.Handoff, error) {
		return &client.Handoff{Decision: client.DecisionUnknown, Code: "UPDATE_HANDOFF_UNKNOWN"}, nil
	}
	initialize(t, s)
	check(t, s, false)
	s.Apply(context.Background(), ApplyCommand{})
	for range 3 {
		check(t, s, true)
		check(t, s, false)
		s.Later(context.Background(), LaterCommand{})
		s.Apply(context.Background(), ApplyCommand{})
	}
	if v := snapshot(t, s); v.Phase != "failed" || !v.RecoveryRequired || v.Code != "UPDATE_HANDOFF_UNKNOWN" {
		t.Fatalf("unknown handoff escaped fence: %+v", v)
	}
	if r.count("apply") != 1 || r.count("download") != 1 || r.count("discover") != 1 {
		t.Fatalf("unknown handoff replayed: %v", r.trace())
	}
}

func TestHandoffNeverReplaysAfterAcceptedUnknownOrMalformedResult(t *testing.T) {
	for _, tc := range []struct {
		name  string
		h     *client.Handoff
		err   error
		phase string
	}{
		{"accepted", &client.Handoff{Decision: client.DecisionAccepted}, nil, "applying"},
		{"unknown", &client.Handoff{Decision: client.DecisionUnknown, Code: "UPDATE_HANDOFF_UNKNOWN"}, nil, "failed"},
		{"nil result", nil, nil, "failed"},
		{"invalid decision", &client.Handoff{Decision: 99}, nil, "failed"},
		{"unbound blocker", &client.Handoff{Decision: client.DecisionBlocked}, nil, "failed"},
		{"private blocker text", &client.Handoff{Decision: client.DecisionBlocked, Code: "private fixture text"}, nil, "failed"},
		{"error after dispatch", nil, &release.Refusal{Code: "UPDATE_WORK_PENDING"}, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, _ := fixture()
			r.apply = func(context.Context, client.Archive) (*client.Handoff, error) { return tc.h, tc.err }
			initialize(t, s)
			check(t, s, false)
			for range 3 {
				s.Apply(context.Background(), ApplyCommand{})
				check(t, s, true)
				s.Restore(context.Background(), RestoreCommand{Action: Rollback})
			}
			v := snapshot(t, s)
			if v.Phase != tc.phase || (v.Phase == "failed" && !v.RecoveryRequired) {
				t.Fatalf("view %+v", v)
			}
			if r.count("apply") != 1 || r.count("download") != 1 || r.count("rollback") != 0 {
				t.Fatalf("replayed: %v", r.trace())
			}
		})
	}
}

func TestKnownAdmissionBlockRetainsArchiveAndNeedsExplicitIntention(t *testing.T) {
	s, r, _ := fixture()
	r.apply = func(context.Context, client.Archive) (*client.Handoff, error) {
		return &client.Handoff{Decision: client.DecisionBlocked, Code: "UPDATE_WORK_PENDING"}, nil
	}
	initialize(t, s)
	check(t, s, false)
	s.Apply(context.Background(), ApplyCommand{})
	if v := snapshot(t, s); v.Phase != "ready" || !v.Deferred || v.BlockedBy != "UPDATE_WORK_PENDING" {
		t.Fatalf("view %+v", v)
	}
	check(t, s, false)
	if r.count("apply") != 1 {
		t.Fatal("automatic retry")
	}
	check(t, s, true)
	if snapshot(t, s).BlockedBy != "" || r.count("download") != 1 {
		t.Fatal("manual observation redownloaded")
	}
	r.apply = nil
	s.Apply(context.Background(), ApplyCommand{})
	if r.count("apply") != 2 || snapshot(t, s).Phase != "applying" {
		t.Fatal("explicit intention not admitted")
	}
}

func TestObservedRollbackStillNeedsRuntimeAdmission(t *testing.T) {
	s, r, _ := fixture()
	r.reconcile = func(context.Context) (*client.Restored, error) {
		return &client.Restored{RollbackVersion: "0.1.8-owner.beta.1"}, nil
	}
	initialize(t, s)
	// This double supplies an explicit pre-dispatch admission refusal. It does
	// not supply physical helper or native lease evidence.
	r.restore = func(_ context.Context, action client.Action) (*client.Handoff, error) {
		if action != client.ActionRollback {
			t.Fatalf("wrong restoration action: %v", action)
		}
		return &client.Handoff{Decision: client.DecisionBlocked, Code: "UPDATE_WORK_PENDING"}, nil
	}
	s.Restore(context.Background(), RestoreCommand{Action: Rollback})
	if v := snapshot(t, s); v.Phase == "applying" || v.BlockedBy != "UPDATE_WORK_PENDING" || v.RollbackVersion == "" {
		t.Fatalf("observed rollback bypassed native refusal: %+v", v)
	}
	snapshot(t, s)
	s.Later(context.Background(), LaterCommand{})
	check(t, s, true)
	if r.count("rollback") != 1 || r.count("apply") != 0 {
		t.Fatalf("presentation/check retried refused restoration: %v", r.trace())
	}
}
