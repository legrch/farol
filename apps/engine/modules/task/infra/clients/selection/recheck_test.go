package selection

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSelectionAuthorityExpiryAndCancellationAcrossEveryAwait(t *testing.T) {
	for _, stage := range []string{"before", "first-read", "verify", "second-read"} {
		for _, reason := range []string{"expiry", "cancel"} {
			t.Run(stage+"/"+reason, func(t *testing.T) {
				s := authoritySnapshot()
				a, f := authorityFixture(t, s)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				deny := func() {
					if reason == "cancel" {
						cancel()
					} else {
						f.mu.Lock()
						f.now = s.Selection.ExpiresAt
						f.mu.Unlock()
					}
				}
				switch stage {
				case "before":
					deny()
				case "verify":
					f.onVerify = func(context.Context) { deny() }
				case "first-read", "second-read":
					f.onRead = func(n int) {
						if stage == "first-read" && n == 1 || stage == "second-read" && n == 2 {
							deny()
						}
					}
				}
				if err := a.Recheck(ctx, s.Selection.Binding); err == nil {
					t.Fatal("expired/cancelled authority accepted")
				}
			})
		}
	}
	for _, name := range []string{"before-start", "at-start", "before-expiry", "at-expiry"} {
		t.Run(name, func(t *testing.T) {
			s := authoritySnapshot()
			a, f := authorityFixture(t, s)
			switch name {
			case "before-start":
				f.now = s.Selection.GrantedAt.Add(-time.Nanosecond)
			case "at-start":
				f.now = s.Selection.GrantedAt
			case "before-expiry":
				f.now = s.Selection.ExpiresAt.Add(-time.Nanosecond)
			case "at-expiry":
				f.now = s.Selection.ExpiresAt
			}
			err := a.Recheck(context.Background(), s.Selection.Binding)
			allowed := name == "at-start" || name == "before-expiry"
			if (err == nil) != allowed {
				t.Fatalf("grant interval: %v", err)
			}
		})
	}
}

func TestSelectionAuthorityWrongBindingNilAndCancelledInputs(t *testing.T) {
	s := authoritySnapshot()
	a, f := authorityFixture(t, s)
	other := s.Selection.Binding
	other.HostID = "another"
	if err := a.Recheck(context.Background(), other); !errors.Is(err, domain.ErrIdentity) {
		t.Fatalf("binding mismatch: %v", err)
	}
	var absent *SelectionAuthority
	if err := absent.Recheck(context.Background(), s.Selection.Binding); err == nil {
		t.Fatal("nil authority accepted")
	}
	if b, err := absent.Resolve(context.Background(), authorityRequest(s)); err == nil || b != (task.Binding{}) {
		t.Fatal("nil resolve accepted")
	}
	if err := a.Recheck(nil, s.Selection.Binding); err == nil {
		t.Fatal("nil context accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Recheck(ctx, s.Selection.Binding); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if reads, verifies := f.counts(); reads != 0 || verifies != 0 {
		t.Fatal("invalid input reached boundaries")
	}
}

func TestSelectionAuthorityConcurrentCurrentChecks(t *testing.T) {
	s := authoritySnapshot()
	a, f := authorityFixture(t, s)
	const count = 16
	var wg sync.WaitGroup
	for range count {
		wg.Go(func() {
			if err := a.Recheck(context.Background(), s.Selection.Binding); err != nil {
				t.Errorf("concurrent recheck: %v", err)
			}
		})
	}
	wg.Wait()
	if reads, verifies := f.counts(); reads != 2*count || verifies != count {
		t.Fatalf("counts: %d %d", reads, verifies)
	}
}

func TestSelectionAuthorityAwaitedVerifyRejectsConcurrentSettingsChange(t *testing.T) {
	s := authoritySnapshot()
	a, f := authorityFixture(t, s)
	entered, release := make(chan struct{}), make(chan struct{})
	f.onVerify = func(ctx context.Context) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Recheck(ctx, s.Selection.Binding) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("Verify not entered")
	}
	f.change(func(s *AuthoritySnapshot) { s.Approved = false })
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("concurrent withdrawal ignored")
		}
	case <-ctx.Done():
		t.Fatal("recheck did not finish")
	}
}
