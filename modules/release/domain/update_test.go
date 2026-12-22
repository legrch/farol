package release

import "testing"

func readyState(t *testing.T) *State {
	t.Helper()
	s := &State{}
	if !s.BeginInitialize() || s.BeginInitialize() {
		t.Fatal("initialization is not single use")
	}
	s.Reconciled(Restored{}, nil)
	if !s.BeginCheck(false, 1) || !s.BeginDownload() {
		t.Fatal("check did not start")
	}
	s.Retained(Archive{Handle: "h", Version: "2"})
	return s
}

func TestAutomaticCheckWaitsForTheRecheckInterval(t *testing.T) {
	s := &State{}
	if s.BeginCheck(true, 0) {
		t.Fatal("check began before reconciliation")
	}
	s.Reconciled(Restored{}, nil)
	if !s.BeginCheck(false, 10) {
		t.Fatal("first check refused")
	}
	s.NoUpdate()
	for _, now := range []int64{9, 10 + RecheckMilliseconds - 1} {
		if s.BeginCheck(false, now) {
			t.Fatalf("automatic check admitted at %d", now)
		}
	}
	if !s.BeginCheck(false, 10+RecheckMilliseconds) {
		t.Fatal("check refused after the interval")
	}
}

func TestSnapshotDoesNotShareCheckTime(t *testing.T) {
	s := &State{}
	s.Reconciled(Restored{}, nil)
	s.BeginCheck(true, 5)
	s.NoUpdate()
	*s.Snapshot().CheckedAt = 99
	if got := *s.Snapshot().CheckedAt; got != 5 {
		t.Fatalf("check time = %d", got)
	}
}

func TestReconciledRecoveryOutranksArchiveAndRollback(t *testing.T) {
	s := &State{}
	s.Reconciled(Restored{Archive: &Archive{Version: "2"}, RollbackVersion: "1", RecoveryVersion: "3"}, nil)
	if got := s.Snapshot(); got.Phase != Recovery || got.Version != "3" {
		t.Fatalf("snapshot = %+v", got)
	}
	if s.BeginCheck(true, 1) {
		t.Fatal("recovery admitted a check")
	}
}

func TestBlockedHandoffRestoresReadyAsDeferred(t *testing.T) {
	s := readyState(t)
	if archive, ok := s.BeginHandoff(Apply); !ok || archive.Handle != "h" {
		t.Fatal("apply refused")
	}
	s.HandedOff(Blocked, "UPDATE_BROWSER_OPEN")
	got := s.Snapshot()
	if got.Phase != Ready || !got.Deferred || got.BlockedBy != "UPDATE_BROWSER_OPEN" {
		t.Fatalf("snapshot = %+v", got)
	}
	if _, ok := s.BeginHandoff(Apply); ok {
		t.Fatal("blocked archive dispatched without a recheck")
	}
}

func TestUnknownHandoffRequiresRecovery(t *testing.T) {
	s := readyState(t)
	s.BeginHandoff(Apply)
	s.HandedOff(Unknown, "")
	got := s.Snapshot()
	if got.Phase != Failed || !got.RecoveryRequired || got.Code != "UPDATE_HANDOFF_UNKNOWN" {
		t.Fatalf("snapshot = %+v", got)
	}
	if _, ok := s.BeginHandoff(Rollback); ok || s.BeginCheck(true, 100) {
		t.Fatal("unknown handoff permitted further work")
	}
}

func TestDiscoveryFailureKeepsOnlySafeRollback(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		s := &State{}
		s.Reconciled(Restored{RollbackVersion: "1"}, nil)
		s.BeginCheck(true, 1)
		s.DiscoveryFailed(Failure{Code: "C", RecoveryRequired: recovery})
		if got := s.Snapshot().RollbackVersion; (got == "1") == recovery {
			t.Fatalf("recovery=%v offered rollback %q", recovery, got)
		}
		_, ok := s.BeginHandoff(Rollback)
		if ok == recovery {
			t.Fatalf("recovery=%v rollback=%v", recovery, ok)
		}
	}
}

func TestClosedStateNeverAdvertisesRetainedArchive(t *testing.T) {
	s := &State{}
	s.Reconciled(Restored{}, nil)
	s.BeginCheck(true, 1)
	s.BeginDownload()
	if !s.Close() || s.Close() {
		t.Fatal("close is not single use")
	}
	s.Retained(Archive{Version: "2"})
	if got := s.Snapshot(); got.Phase != Downloading {
		t.Fatalf("snapshot = %+v", got)
	}
	if _, ok := s.BeginHandoff(Apply); ok {
		t.Fatal("closed state dispatched")
	}
}
