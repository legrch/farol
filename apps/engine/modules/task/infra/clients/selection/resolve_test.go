package selection

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSelectionAuthorityResolvePreservesExactBindingAndPolicyDigest(t *testing.T) {
	s := authoritySnapshot()
	a, f := authorityFixture(t, s)
	got, err := a.Resolve(context.Background(), authorityRequest(s))
	if err != nil || got != s.Selection.Binding {
		t.Fatalf("binding: %#v, %v", got, err)
	}
	if got.ConfigDigest != s.Selection.Binding.ConfigDigest {
		t.Fatal("semantic policy digest was rewritten")
	}
	if reads, verifies := f.counts(); reads != 2 || verifies != 1 {
		t.Fatalf("reads=%d Verify=%d", reads, verifies)
	}
}

func TestSelectionAuthorityRequestIdentityHasNoDefaultResolution(t *testing.T) {
	changes := map[string]func(*task.Selection){
		"provider":       func(r *task.Selection) { r.Provider = task.Claude },
		"project":        func(r *task.Selection) { r.ProjectID = "another" },
		"workspace":      func(r *task.Selection) { r.WorkspaceID = "another" },
		"alias":          func(r *task.Selection) { r.ModelAlias = "another" },
		"effort":         func(r *task.Selection) { r.Effort = "low" },
		"omitted-effort": func(r *task.Selection) { r.Effort = "" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s := authoritySnapshot()
			a, f := authorityFixture(t, s)
			req := authorityRequest(s)
			change(&req)
			b, err := a.Resolve(context.Background(), req)
			if !errors.Is(err, domain.ErrIdentity) || b != (task.Binding{}) {
				t.Fatalf("resolved mismatch: %#v %v", b, err)
			}
			if reads, verifies := f.counts(); reads != 0 || verifies != 0 {
				t.Fatal("mismatch reached boundaries")
			}
		})
	}
	// An explicitly selected empty effort stays empty. Serving catalogue support
	// is checked by the existing Client.Supports, never guessed by this adapter.
	s := authoritySnapshot()
	s.Selection.Binding.Effort = ""
	a, _ := authorityFixture(t, s)
	b, err := a.Resolve(context.Background(), authorityRequest(s))
	if err != nil || b.Effort != "" {
		t.Fatalf("empty effort changed: %v", err)
	}
}

func TestSelectionAuthorityCurrentSnapshotBeforeAndAfterVerify(t *testing.T) {
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			for name, change := range authorityChanges() {
				t.Run(name, func(t *testing.T) {
					s := authoritySnapshot()
					a, f := authorityFixture(t, s)
					if stage == "before" {
						f.change(change)
					} else {
						f.onVerify = func(context.Context) { f.change(change) }
					}
					b, err := a.Resolve(context.Background(), authorityRequest(s))
					if err == nil || b != (task.Binding{}) {
						t.Fatalf("stale binding authorized: %#v %v", b, err)
					}
					reads, verifies := f.counts()
					if stage == "before" && (reads != 1 || verifies != 0) {
						t.Fatalf("stale precheck: reads=%d Verify=%d", reads, verifies)
					}
					if stage == "after" && (reads != 2 || verifies != 1) {
						t.Fatalf("stale postcheck: reads=%d Verify=%d", reads, verifies)
					}
					// Re-resolution cannot adopt the changed settings even when its
					// requested fields happen to match the original Binding.
					if err := a.Recheck(context.Background(), s.Selection.Binding); err == nil {
						t.Fatal("adopted newer snapshot")
					}
				})
			}
		})
	}
}

func TestSelectionAuthorityBoundaryErrorsAreClassifiedWithoutRetry(t *testing.T) {
	for _, stage := range []string{"first-read", "verify", "second-read"} {
		for _, raw := range []error{errors.New("private diagnostic"), fmt.Errorf("private: %w", domain.ErrUnknown), fmt.Errorf("private: %w", domain.ErrIdentity), fmt.Errorf("private: %w", domain.ErrState)} {
			t.Run(stage+"/"+raw.Error(), func(t *testing.T) {
				s := authoritySnapshot()
				a, f := authorityFixture(t, s)
				if stage == "verify" {
					f.verifyErr = raw
				} else {
					f.onRead = func(n int) {
						if stage == "first-read" && n == 1 || stage == "second-read" && n == 2 {
							f.mu.Lock()
							f.readErr = raw
							f.mu.Unlock()
						}
					}
				}
				b, err := a.Resolve(context.Background(), authorityRequest(s))
				if err == nil || b != (task.Binding{}) || strings.Contains(err.Error(), "private") {
					t.Fatalf("raw/unclassified result: %v", err)
				}
				if errors.Is(raw, domain.ErrUnknown) && !errors.Is(err, domain.ErrUnknown) {
					t.Fatal("unknown reinterpreted")
				}
				reads, verifies := f.counts()
				expectedReads, expectedVerify := 1, 0
				if stage == "verify" {
					expectedVerify = 1
				}
				if stage == "second-read" {
					expectedReads, expectedVerify = 2, 1
				}
				if reads != expectedReads || verifies != expectedVerify {
					t.Fatalf("retry: reads=%d Verify=%d", reads, verifies)
				}
			})
		}
	}
}
