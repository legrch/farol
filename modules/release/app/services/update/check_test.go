package update

import (
	"context"
	"errors"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestReadyRequiresDurableRetainAndLaterNeverApplies(t *testing.T) {
	s, r, _ := fixture()
	initialize(t, s)
	initialize(t, s)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.retain = func(a client.Archive) error { close(entered); <-release; return nil }
	go func() { s.Check(context.Background(), CheckCommand{}); close(done) }()
	wait(t, entered)
	if snapshot(t, s).Phase != "downloading" {
		t.Fatal("ready before durable retain")
	}
	s.Apply(context.Background(), ApplyCommand{})
	if r.count("apply") != 0 {
		t.Fatal("applied unretained bytes")
	}
	close(release)
	wait(t, done)
	s.Later(context.Background(), LaterCommand{})
	check(t, s, true)
	v := snapshot(t, s)
	if v.Phase != "ready" || !v.Deferred || v.Version != staged().Version {
		t.Fatalf("view %+v", v)
	}
	if !reflect.DeepEqual(r.trace(), []string{"reconcile", "discover", "download", "retain"}) {
		t.Fatalf("unexpected effects %v", r.trace())
	}
}

func TestRecoveryInitializationObservesAndDoesNotDispatch(t *testing.T) {
	for _, tc := range []struct {
		name      string
		recovered *client.Restored
		action    RestoreAction
		expected  string
	}{
		{"ready", &client.Restored{Archive: ptrArchive(staged())}, 0, "ready"},
		{"recover", &client.Restored{RecoveryVersion: "0.1.8-owner.beta.1"}, Recover, "recovery"},
		{"rollback", &client.Restored{RollbackVersion: "0.1.8-owner.beta.1"}, Rollback, "idle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, _ := fixture()
			r.reconcile = func(context.Context) (*client.Restored, error) { return tc.recovered, nil }
			initialize(t, s)
			if snapshot(t, s).Phase != tc.expected {
				t.Fatal("wrong restored view")
			}
			if !reflect.DeepEqual(r.trace(), []string{"reconcile"}) {
				t.Fatalf("recovery dispatched: %v", r.trace())
			}
			if tc.action != 0 {
				s.Restore(context.Background(), RestoreCommand{Action: tc.action})
				s.Restore(context.Background(), RestoreCommand{Action: tc.action})
				if r.count(tc.name) != 1 {
					t.Fatalf("restore replayed: %v", r.trace())
				}
			} else {
				check(t, s, true)
				if r.count("download") != 0 {
					t.Fatal("ready redownloaded")
				}
			}
		})
	}
}

func ptrArchive(a client.Archive) *client.Archive { return &a }

func TestKnownOfflineCheckPreservesMeasuredRollback(t *testing.T) {
	s, r, _ := fixture()
	r.reconcile = func(context.Context) (*client.Restored, error) {
		return &client.Restored{RollbackVersion: "0.1.8-owner.beta.1"}, nil
	}
	r.discover = func(context.Context) (*client.Discovery, error) {
		return nil, &release.Refusal{Code: "UPDATE_NETWORK_FAILURE"}
	}
	initialize(t, s)
	check(t, s, false)
	if v := snapshot(t, s); v.Phase != "failed" || v.RecoveryRequired || v.RollbackVersion == "" {
		t.Fatalf("view %+v", v)
	}
	r.restore = func(context.Context, client.Action) (*client.Handoff, error) {
		return &client.Handoff{Decision: client.DecisionBlocked, Code: "UPDATE_WORK_PENDING"}, nil
	}
	s.Restore(context.Background(), RestoreCommand{Action: Rollback})
	if v := snapshot(t, s); v.Code != "UPDATE_WORK_PENDING" || v.RollbackVersion == "" {
		t.Fatalf("view %+v", v)
	}
	r.restore = func(context.Context, client.Action) (*client.Handoff, error) {
		return &client.Handoff{Decision: client.DecisionUnknown}, nil
	}
	s.Restore(context.Background(), RestoreCommand{Action: Rollback})
	s.Restore(context.Background(), RestoreCommand{Action: Rollback})
	check(t, s, true)
	if v := snapshot(t, s); !v.RecoveryRequired || v.RollbackVersion != "" {
		t.Fatalf("view %+v", v)
	}
	if r.count("rollback") != 2 || r.count("discover") != 1 {
		t.Fatalf("replayed: %v", r.trace())
	}
}

func TestUncertainStagingRetentionAndRecoveryFenceFurtherWork(t *testing.T) {
	for _, stage := range []string{"download", "retain", "reconcile", "classified-reconcile"} {
		t.Run(stage, func(t *testing.T) {
			s, r, _ := fixture()
			err := errors.New("private fixture detail must not escape")
			switch stage {
			case "download":
				r.download = func(context.Context) (*client.Archive, error) { return nil, err }
			case "retain":
				r.retain = func(client.Archive) error { return err }
			case "classified-reconcile":
				r.reconcile = func(context.Context) (*client.Restored, error) {
					return nil, &release.Refusal{Code: "UPDATE_RECOVERY_UNAVAILABLE"}
				}
			case "reconcile":
				r.reconcile = func(context.Context) (*client.Restored, error) { return nil, err }
			}
			initialize(t, s)
			check(t, s, false)
			before := r.trace()
			check(t, s, true)
			s.Apply(context.Background(), ApplyCommand{})
			v := snapshot(t, s)
			if !v.RecoveryRequired || v.Phase != "failed" || strings.Contains(v.Code, "private") {
				t.Fatalf("view %+v", v)
			}
			if !reflect.DeepEqual(before, r.trace()) {
				t.Fatalf("replayed: %v", r.trace())
			}
		})
	}
}

func TestSixHourClockAndSnapshotIsolation(t *testing.T) {
	s, r, c := fixture()
	r.discover = func(context.Context) (*client.Discovery, error) { return &client.Discovery{}, nil }
	check(t, s, true)
	if r.count("discover") != 0 {
		t.Fatal("checked before initialization")
	}
	initialize(t, s)
	check(t, s, false)
	v := snapshot(t, s)
	if v.CheckedAt == nil || *v.CheckedAt != 1000 {
		t.Fatalf("view %+v", v)
	}
	*v.CheckedAt = 0
	if *snapshot(t, s).CheckedAt != 1000 {
		t.Fatal("snapshot mutated state")
	}
	c.now += 6*60*60*1000 - 1
	check(t, s, false)
	if r.count("discover") != 1 {
		t.Fatal("early automatic check")
	}
	c.now++
	check(t, s, false)
	if r.count("discover") != 2 {
		t.Fatal("missed interval")
	}
	c.now = 1
	check(t, s, false)
	if r.count("discover") != 2 {
		t.Fatal("clock regression retried")
	}
	check(t, s, true)
	if r.count("discover") != 3 {
		t.Fatal("explicit check blocked by clock")
	}
}

func TestConcurrentChecksAndApplyCoalesce(t *testing.T) {
	s, r, _ := fixture()
	initialize(t, s)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.download = func(context.Context) (*client.Archive, error) {
		close(entered)
		<-release
		a := staged()
		return &a, nil
	}
	go func() { s.Check(context.Background(), CheckCommand{}); close(done) }()
	wait(t, entered)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			s.Check(context.Background(), CheckCommand{Manual: true})
			s.Apply(context.Background(), ApplyCommand{})
		})
	}
	wg.Wait()
	if r.count("download") != 1 || r.count("apply") != 0 {
		t.Fatalf("concurrent effects %v", r.trace())
	}
	close(release)
	wait(t, done)
	for range 20 {
		wg.Go(func() { s.Apply(context.Background(), ApplyCommand{}) })
	}
	wg.Wait()
	if r.count("apply") != 1 {
		t.Fatalf("apply replayed %v", r.trace())
	}
}

func TestInvalidPortRepliesCannotExposeReadyOrPermitRetry(t *testing.T) {
	for _, stage := range []string{"reconcile", "download"} {
		t.Run(stage, func(t *testing.T) {
			s, r, _ := fixture()
			bad := staged()
			bad.BuildID = "unmeasured"
			if stage == "reconcile" {
				r.reconcile = func(context.Context) (*client.Restored, error) { return &client.Restored{Archive: &bad}, nil }
			} else {
				r.download = func(context.Context) (*client.Archive, error) { return &bad, nil }
			}
			initialize(t, s)
			check(t, s, false)
			check(t, s, true)
			if v := snapshot(t, s); v.Phase != "failed" || !v.RecoveryRequired {
				t.Fatalf("view %+v", v)
			}
			if r.count("retain") != 0 || r.count("download") > 1 {
				t.Fatalf("effects %v", r.trace())
			}
		})
	}
	s, r, _ := fixture()
	initialize(t, s)
	if response, err := s.Restore(context.Background(), RestoreCommand{Action: 99}); response != nil || !errors.Is(err, ErrInvalidAction) {
		t.Fatal("accepted invalid action")
	}
	if r.count("recover")+r.count("rollback") != 0 {
		t.Fatal("invalid action dispatched")
	}
}

func TestUnclassifiedFailureTextDoesNotEscape(t *testing.T) {
	s, r, _ := fixture()
	r.discover = func(context.Context) (*client.Discovery, error) {
		return nil, &release.Refusal{Code: "private fixture text"}
	}
	initialize(t, s)
	check(t, s, false)
	if v := snapshot(t, s); v.Code != "UPDATE_CHECK_FAILED" || v.RecoveryRequired {
		t.Fatalf("view %+v", v)
	}
}
