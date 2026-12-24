package execution

import (
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"strings"
	"testing"
)

func TestReadinessComparesPresentationValuesRatherThanPointers(t *testing.T) {
	a, b := "sidecar-only", "sidecar-only"
	left, right := release.HelperRequest{RelaunchPresentation: &a}, release.HelperRequest{RelaunchPresentation: &b}
	if !sameHelperRequest(left, right) {
		t.Fatal("independently owned equal values refused")
	}
	b = "other"
	if sameHelperRequest(left, right) {
		t.Fatal("changed presentation accepted")
	}
	right.RelaunchPresentation = nil
	if sameHelperRequest(left, right) {
		t.Fatal("omitted presentation accepted")
	}
}

func TestInstallationReadinessRejectsBeforeAnyEffect(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		change     func(*milestoneRuntime)
	}{
		{"existing-journal", "operation_exists", func(r *milestoneRuntime) { r.phase = "prepared" }},
		{"previous", "operation_exists", func(r *milestoneRuntime) { r.trees[client.EntryPrevious] = r.trees[client.EntryApp] }},
		{"failed", "operation_exists", func(r *milestoneRuntime) { r.trees[client.EntryFailed] = r.trees[client.EntryApp] }},
		{"rejection", "operation_exists", func(r *milestoneRuntime) { r.reject = true }},
		{"app-missing", "app_missing", func(r *milestoneRuntime) { delete(r.trees, client.EntryApp) }},
		{"stage-missing", "staged_missing", func(r *milestoneRuntime) { delete(r.trees, client.EntryStaged) }},
		{"cross-device", "exchange_unsupported", func(r *milestoneRuntime) {
			v := r.trees[client.EntryStaged]
			v.identity.Device = "2"
			r.trees[client.EntryStaged] = v
		}},
		{"source-mismatch", "tree", func(r *milestoneRuntime) {
			v := r.trees[client.EntryApp]
			v.build.Version = "other"
			r.trees[client.EntryApp] = v
		}},
		{"pair-replaced", "readiness_pair_changed", func(r *milestoneRuntime) {
			r.after = func(s string) {
				if strings.HasPrefix(s, "verify:1:") {
					v := r.trees[client.EntryStaged]
					v.identity.Inode = "303"
					r.trees[client.EntryStaged] = v
				}
			}
		}},
		{"journal-replaced", "readiness_journal_changed", func(r *milestoneRuntime) {
			r.after = func(s string) {
				if strings.HasPrefix(s, "verify:1:") {
					r.revision++
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, r := milestoneFixture("apply", true)
			tc.change(r)
			ready, err := InspectInstallation(context.Background(), request, r)
			if ready != nil {
				t.Fatal("refused preflight returned observations")
			}
			requireExecutionCode(t, err, tc.code, false)
			requireNoEffect(t, r)
		})
	}
}

func TestInstallationReadinessPinsClosedRollbackPhaseAndRevision(t *testing.T) {
	for _, closed := range []bool{false, true} {
		for _, phase := range []string{"verified", "completed", "launch_requested", "prepared", "rollback_started"} {
			t.Run(fmt.Sprint(closed, "-", phase), func(t *testing.T) {
				request, r := milestoneFixture("rollback", closed)
				r.phase = phase
				ready, err := InspectInstallation(context.Background(), request, r)
				accepted := phase == "verified" || phase == "completed" || phase == "launch_requested" && !closed
				if accepted != (err == nil) || accepted != (ready != nil) {
					t.Fatal("phase admission changed", err)
				}
				requireNoEffect(t, r)
				if ready != nil {
					r.revision++
					err = ready.Recheck(context.Background(), r)
					if closed {
						requireExecutionCode(t, err, "closed_rollback_pair_changed", false)
					} else if err != nil {
						t.Fatal(err)
					}
					requireNoEffect(t, r)
				}
			})
		}
	}
}

func TestInstallationReadinessRollbackRefusalPhaseParity(t *testing.T) {
	for _, closed := range []bool{false, true} {
		for _, fault := range []string{"phase", "pair", "tree", "pair-change", "journal-change"} {
			t.Run(fmt.Sprint(closed, "/", fault), func(t *testing.T) {
				request, r := milestoneFixture("rollback", closed)
				phase, code := "refused", ""
				switch fault {
				case "phase":
					r.phase, code = "rollback_started", "rollback_phase"
					if closed {
						phase = r.phase
					}
				case "pair":
					r.reject, code = true, "rollback_pair"
					if closed {
						code = "closed_rollback_pair"
					}
				case "tree":
					v := r.trees[client.EntryApp]
					v.build.Version = "changed"
					r.trees[client.EntryApp] = v
					code = "tree"
				case "pair-change":
					code = "readiness_pair_changed"
					if closed {
						code = "closed_rollback_pair_changed"
					}
					r.after = func(s string) {
						if strings.HasPrefix(s, "verify:2:") {
							v := r.trees[client.EntryPrevious]
							v.identity.Inode = "303"
							r.trees[client.EntryPrevious] = v
						}
					}
				case "journal-change":
					code = "readiness_journal_changed"
					if closed {
						code = "closed_rollback_journal_changed"
					}
					r.after = func(s string) {
						if strings.HasPrefix(s, "verify:2:") {
							r.revision++
						}
					}
				}
				ready, err := InspectInstallation(context.Background(), request, r)
				failure, ok := err.(*Failure)
				if ready != nil || !ok || failure.Code != code || failure.Phase != phase || failure.Internal || failure.Uncertain {
					t.Fatalf("want %s/%s refusal, got %#v ready=%v", phase, code, err, ready)
				}
				requireNoEffect(t, r)
			})
		}
	}
}

func TestInstallationReadinessOpaqueReadKeepsCauses(t *testing.T) {
	request, r := milestoneFixture("apply", true)
	cause := errors.New("private journal observation failure")
	r.before = func(name string) error {
		if name == "observe-journal" {
			return errors.Join(cause, &release.HelperRecoveryFailure{Code: "journal_mismatch", Phase: "refused"})
		}
		return nil
	}
	ready, err := InspectInstallation(context.Background(), request, r)
	var failure *Failure
	if ready != nil || !errors.As(err, &failure) || !failure.Internal || !errors.Is(err, cause) {
		t.Fatal("opaque observation downgraded", err)
	}
	requireNoEffect(t, r)
}

func TestInstallationReadinessDoesNotRereadFailedJournal(t *testing.T) {
	for _, code := range []string{"journal_invalid", "recovery_attempt_unknown", "opaque"} {
		t.Run(code, func(t *testing.T) {
			request, native := milestoneFixture("apply", true)
			cause := errors.New("private malformed journal bytes")
			calls := 0
			native.before = func(name string) error {
				if name != "observe-journal" {
					return nil
				}
				calls++
				if calls > 1 {
					return nil // An unsafe fallback could misread this as absence.
				}
				if code == "opaque" {
					return cause
				}
				return &release.HelperRecoveryFailure{Code: code, Phase: "refused", Uncertain: code == "recovery_attempt_unknown", Cause: cause}
			}
			ready, err := InspectInstallation(context.Background(), request, native)
			if ready != nil || err == nil || calls != 1 || !errors.Is(err, cause) || strings.Contains(err.Error(), cause.Error()) {
				t.Fatal("failed read became absence or leaked its cause", ready, err, calls)
			}
			requireNoEffect(t, native)
		})
	}
}
