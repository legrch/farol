package handoff

import (
	"context"
	"testing"

	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

func TestHistoryReadRechecksSameAuthorityAroundEveryIO(t *testing.T) {
	for _, at := range []string{"before", "history", "result", "reactivate-history", "reactivate-result", "scope-result", "cancel-history"} {
		t.Run(at, func(t *testing.T) {
			r, store, a, results, _ := historyFixture(t)
			withdraw := func() { a.active = false }
			switch at {
			case "before":
				a.active = false
			case "history":
				store.hook = withdraw
			case "result":
				results.hook = withdraw
			case "reactivate-history":
				store.hook = func() { a.revision++; a.active = true }
			case "reactivate-result":
				results.hook = func() { a.revision++; a.active = true }
			case "scope-result":
				results.hook = func() { a.scope.OwnerID = "other" }
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if at == "cancel-history" {
				store.hook = cancel
			}
			got, err := r.Read(ctx, historyKey())
			if err == nil || got != nil {
				t.Fatal("withdrawn authority exposed content")
			}
			if at == "before" && store.finds != 0 {
				t.Fatal("unadmitted history IO")
			}
			if (at == "history" || at == "reactivate-history" || at == "cancel-history") && results.reads != 0 {
				t.Fatal("withdrawn authority reached result IO")
			}
		})
	}
}

func TestHistoryReadOriginCannotOutliveNextRetirementPublication(t *testing.T) {
	r, s, _, results, next := historyFixture(t)
	results.hook = func() {
		b := next.History.anchor.Consumption.NextBinding
		if _, err := captured(next.History.owner, context.Background(), b, "next-handoff", &fixtureOrigin{receipt: receipt(b)}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Read(context.Background(), historyKey())
	if err == nil || got != nil {
		t.Fatal("old history origin survived next retirement")
	}
	prior := s.pages
	if got, err := r.List(context.Background(), 0); err == nil || got != nil || s.pages != prior {
		t.Fatal("retired origin performed more IO")
	}
}

// A deterministic lock-acquisition barrier: the original lease check can pass,
// then current authority changes before the waiting caller owns the service gate.
// This avoids timing sleeps while reproducing that exact scheduling boundary.
type historyWaitGate struct {
	inner     domainowner.Gate
	calls, at int
	revoke    func()
}

func (g *historyWaitGate) Lock() {
	g.calls++
	if g.calls == g.at {
		g.revoke()
	}
	g.inner.Lock()
}

func (g *historyWaitGate) Unlock() { g.inner.Unlock() }

func TestHistoryReadRechecksAuthorityAfterServiceGateWait(t *testing.T) {
	for _, method := range []string{"list", "read"} {
		for _, when := range []string{"first-IO", "final-disclosure"} {
			t.Run(method+"/"+when, func(t *testing.T) {
				r, s, a, results, _ := historyFixture(t)
				at := 1
				if when == "final-disclosure" {
					if method == "list" {
						at = 3
					} else {
						at = 4
					}
				}
				r.origin.owner.guard = &historyWaitGate{inner: r.origin.owner.guard, at: at, revoke: func() { a.revision++; a.active = true }}
				if method == "list" {
					v, err := r.List(context.Background(), 0)
					if err == nil || v != nil {
						t.Fatal("gate wait revived revoked read lease")
					}
				} else {
					v, err := r.Read(context.Background(), historyKey())
					if err == nil || v != nil {
						t.Fatal("gate wait revived revoked read lease")
					}
				}
				if when == "first-IO" && (s.pages+s.finds != 0 || results.reads != 0) {
					t.Fatal("revoked waiter performed storage IO")
				}
			})
		}
	}
}
