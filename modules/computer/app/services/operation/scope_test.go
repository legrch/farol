package operation

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/ledger"
)

func TestScopeHoldsTheLedgerGate(t *testing.T) {
	h := newHarness(t)
	scope := h.ledger.Enter()
	if !h.gate.held.Load() {
		t.Fatal("scope without the gate")
	}
	scope.Insert("op", &record{pending: true, scratch: true})
	scope.Insert("done", &record{settled: true})
	scope.State().Draining = true
	if scope.Len() != 2 || scope.Record("op") == nil || scope.Record("absent") != nil || !scope.ScratchPending() {
		t.Fatal("scope reads")
	}
	seen := 0
	for id, r := range scope.Records() {
		if scope.Record(id) != r {
			t.Fatal(id)
		}
		seen++
		break
	}
	if seen != 1 {
		t.Fatal("records did not stop")
	}
	scope.Leave()
	if h.gate.held.Load() || !LedgerFixtureOf(h.ledger).State().Draining {
		t.Fatal("leave")
	}
}

// Every ledger operation takes the same gate a Scope holds: none runs while
// it is held.
func TestLedgerOperationsWaitForTheScope(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	pending, err := admit(h, "pending", &record{pending: true})
	if err != nil || pending.Admission == nil {
		t.Fatal(pending, err)
	}
	for name, op := range map[string]func(){
		"check": func() { _, _ = h.ledger.CheckSettingsEdit(ctx, CheckSettingsEditQuery{}) },
		"admit": func() { _, _ = admit(h, "op", &record{pending: true}) },
		"finish": func() {
			_, _ = pending.Admission.Finish(ctx, FinishCommand[*record]{Outcome: ledger.Outcome{Settled: true}})
		},
		"disposition": func() { _, _ = h.ledger.RecoveryDisposition(ctx, RecoveryDispositionQuery{}) },
		"reserve":     func() { _, _ = h.ledger.ReserveRecovery(ctx, ReserveRecoveryCommand{}) },
		"release":     func() { _, _ = h.ledger.ReleaseRecovery(ctx, ReleaseRecoveryCommand{}) },
		"enter":       func() { h.ledger.Enter().Leave() },
	} {
		scope := h.ledger.Enter()
		t.Run(name, func(t *testing.T) { blocked(t, h.gate, op, scope.Leave) })
	}
}

func TestScopeAfterLeavePanics(t *testing.T) {
	for name, use := range map[string]func(*Scope[*record]){
		"leave":   func(s *Scope[*record]) { s.Leave() },
		"record":  func(s *Scope[*record]) { s.Record("op") },
		"insert":  func(s *Scope[*record]) { s.Insert("op", &record{}) },
		"len":     func(s *Scope[*record]) { s.Len() },
		"records": func(s *Scope[*record]) { s.Records() },
		"state":   func(s *Scope[*record]) { s.State() },
		"scratch": func(s *Scope[*record]) { s.ScratchPending() },
	} {
		h := newHarness(t)
		scope := h.ledger.Enter()
		scope.Leave()
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal(name, "scope used after Leave")
				}
			}()
			use(scope)
		}()
		if h.gate.held.Load() {
			t.Fatal(name, "panicking use took the gate")
		}
	}
}

// A Records iterator taken inside a scope cannot outlive it.
func TestScopeRecordsAfterLeavePanics(t *testing.T) {
	h := newHarness(t)
	scope := h.ledger.Enter()
	records := scope.Records()
	scope.Leave()
	defer func() {
		if recover() == nil {
			t.Fatal("records iterated after Leave")
		}
	}()
	for range records {
	}
}
