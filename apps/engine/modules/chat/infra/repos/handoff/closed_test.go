package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	policy "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// CPU-only fixtures reuse the normal codec and full-chain transition scanner.
// Native directory names, locks and commit-file qualification are not exercised.
func TestClosedInspectionPureHandoffEntireEmptyConsumedChain(t *testing.T) {
	d := &memoryDisk{}
	r := recordFixture()
	a := historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 2))
	roots := repoFixture(d).owner.roots
	for cycle := 1; cycle <= 2; cycle++ {
		if cycle == 2 {
			r = historyRecord(a.Consumption.NextBinding, "handoff-2")
			a = historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 3))
		}
		got, err := closedInspectionScan(context.Background(), roots, a.Consumption.Next, d.read)
		if err != nil || got.Scope != a.Consumption.Next || got.NextBinding != a.Consumption.NextBinding || got.ParentRoot != roots.Parent.Identity || got.ChatRoot != roots.Chat.Identity || got.HeadDigest != a.HeadDigest || got.HeadStage != handoff.Consumed || len(got.Stages) != len(d.records) || d.fenced || d.calls != 0 {
			t.Fatal("complete empty chain differs or storage mutated", got, err)
		}
		for index, raw := range d.records {
			decoded, err := decode(raw)
			if err != nil || got.Stages[index] != (ClosedInspectionStage{Index: index + 1, Stage: decoded.Stage, Digest: sha256.Sum256(raw)}) {
				t.Fatal("exact stage/digest lost", err)
			}
		}
		if _, ok := any(got).(repo.CleanRetirement); ok {
			t.Fatal("diagnostic became origin proof")
		}
		if got.Head == nil || got.Head.Record == nil || !got.Head.EmptyRetirementChain || got.Head.Digest != got.HeadDigest || policy.ValidateRecord(*got.Head.Record) != nil {
			t.Fatal("missing exact validated internal head")
		}
		canonical, err := encode(*got.Head.Record)
		if err != nil || string(canonical) != string(d.records[len(d.records)-1]) {
			t.Fatal("head reconstructed instead of preserving original", err)
		}
		external, err := json.Marshal(got)
		if err != nil || strings.Contains(string(external), `"Head":`) || strings.Contains(string(external), `"Receipt":`) || strings.Contains(string(external), `"Terminal":`) || strings.Contains(string(external), `"ACK":`) || strings.Contains(string(external), `"Consumption":`) {
			t.Fatal("internal head entered external JSON", string(external), err)
		}
		err = closedInspectionCallback(context.Background(), got, func() error {
			again, err := encode(*got.Head.Record)
			if err != nil || string(again) != string(canonical) {
				t.Fatal("callback mutated retained head", err)
			}
			return nil
		}, func(v ClosedInspection) error {
			v.Head.Digest[0]++
			v.Head.EmptyRetirementChain = false
			v.Head.Record.Publication.HandoffID = "changed"
			v.Head.Record.Receipt.Write.Turns = append(v.Head.Record.Receipt.Write.Turns, journal.RetirementTurn{})
			v.Head.Record.ACK.Publication.HandoffID = "changed"
			v.Head.Record.Terminal.Publication.HandoffID = "changed"
			*v.Head.Record.Terminal.ExitCode = 99
			v.Head.Record.Consumption.Next.BackendGeneration = "changed"
			v.Stages[0].Digest[0]++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestClosedInspectionPureHandoffRefusalsNeverPoison(t *testing.T) {
	for _, kind := range []string{"empty-store", "captured", "acknowledged", "terminated", "scope", "root", "nonempty-origin", "nonempty-ancestor", "malformed", "noncanonical", "gap", "trailing-invalid", "read-failure"} {
		t.Run(kind, func(t *testing.T) {
			d := &memoryDisk{}
			r := recordFixture()
			if kind == "nonempty-origin" || kind == "nonempty-ancestor" {
				r = historyRecord(r.Publication.Binding, "nonempty", historyTurnSpec{"op", "owner", true})
			}
			a := historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 2))
			if kind == "nonempty-ancestor" {
				r = historyRecord(a.Consumption.NextBinding, "empty-successor")
				a = historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 3))
			}
			roots, scope := repoFixture(d).owner.roots, a.Consumption.Next
			switch kind {
			case "empty-store":
				d.records = nil
			case "captured":
				d.records = d.records[:1]
			case "acknowledged":
				d.records = d.records[:2]
			case "terminated":
				d.records = d.records[:3]
			case "scope":
				scope.BackendGeneration = "crossed"
			case "root":
				roots.Chat.Identity.Inode++
			case "malformed":
				d.records[0] = []byte("{}")
			case "noncanonical":
				d.records[0] = append(d.records[0], ' ')
			case "gap":
				d.records = append(d.records[:1], d.records[2:]...)
			case "trailing-invalid":
				d.records = append(d.records, []byte("{}"))
			}
			read := d.read
			if kind == "read-failure" {
				read = func(context.Context, int) ([]byte, bool, error) { return nil, false, errors.New("read failed") }
			}
			if got, err := closedInspectionScan(context.Background(), roots, scope, read); err == nil || got.HeadDigest != ([32]byte{}) || d.fenced || d.calls != 0 {
				t.Fatal("invalid chain accepted or inspection poisoned storage", got, err)
			}
		})
	}
	// Exact maxSteps and its first excess cycle use the same scanner budget.
	d := &memoryDisk{}
	b := recordFixture().Publication.Binding
	var a repo.HistoryAnchor
	for cycle := 1; cycle <= maxSteps/4+1; cycle++ {
		a = historyCycle(t, d, historyRecord(b, fmt.Sprintf("empty-%d", cycle)), historyNextBinding(b, cycle+1))
		b = a.Consumption.NextBinding
		if cycle < maxSteps/4 {
			continue
		}
		_, err := closedInspectionScan(context.Background(), repoFixture(d).owner.roots, a.Consumption.Next, d.read)
		if cycle == maxSteps/4 && err != nil || cycle > maxSteps/4 && err == nil || d.fenced || d.calls != 0 {
			t.Fatal("chain budget differs or storage mutated", cycle, err)
		}
	}
}

func TestClosedInspectionPureHandoffCallbackAndInput(t *testing.T) {
	callbackErr := errors.New("caller stopped")
	for _, kind := range []string{"success", "callback-error", "recheck-error", "cancelled-before", "cancelled-during"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if kind == "cancelled-before" {
				cancel()
			}
			value := ClosedInspection{Stages: []ClosedInspectionStage{{Index: 1}}}
			order := ""
			err := closedInspectionCallback(ctx, value, func() error {
				order += "recheck"
				if kind == "recheck-error" {
					return Refused
				}
				return nil
			}, func(v ClosedInspection) error {
				order += "callback/"
				v.Stages[0].Index = 99
				if kind == "cancelled-during" {
					cancel()
				}
				if kind == "callback-error" || kind == "recheck-error" {
					return callbackErr
				}
				return nil
			})
			var want error
			switch kind {
			case "callback-error":
				want = callbackErr
			case "recheck-error":
				want = Refused
			case "cancelled-before", "cancelled-during":
				want = Cancelled
			}
			if !errors.Is(err, want) || value.Stages[0].Index != 1 || kind == "cancelled-before" && order != "" || kind != "cancelled-before" && order != "callback/recheck" {
				t.Fatal("callback/recheck contract differs", order, err)
			}
		})
	}
	if err := WithClosedInspection(nil, Roots{}, journal.Scope{}, nil); !errors.Is(err, Cancelled) {
		t.Fatal("invalid input accepted", err)
	}
}

// Canonical memory records only; no native files/claims or runtime ACK proof.
func TestInterruptedRetirementPureHandoffCompleteEmptyACKChain(t *testing.T) {
	for _, ancestor := range []bool{false, true} {
		d, roots, ack := acknowledgedInspectionPureFixture(t)
		if ancestor {
			d = &memoryDisk{}
			r := recordFixture()
			a := historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 2))
			r = historyRecord(a.Consumption.NextBinding, "interrupted-handoff")
			for step := 0; step < 2; step++ {
				raw, err := encode(r)
				if err != nil {
					t.Fatal(err)
				}
				d.records = append(d.records, raw)
				ack = r
				if step == 0 {
					r = nextRecord(t, r)
				}
			}
		}
		b := ack.Publication.Binding
		scope := journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
		chain, err := closedInspectionEmptyChainScan(context.Background(), roots, d.read)
		if err != nil {
			t.Fatal(err)
		}
		got, err := interruptedRetirementInspectionValue(roots, scope, chain)
		if err != nil || got.Scope != scope || got.Publication != ack.Publication || got.HeadStage != handoff.Acknowledged || got.HeadDigest != sha256.Sum256(d.records[len(d.records)-1]) || len(got.Stages) != len(d.records) || got.Head == nil || got.Head.Record.Terminal != nil || got.Head.Record.Consumption != nil || got.NextBinding != (handoff.Binding{}) || got.AttemptID != "" || d.fenced || d.calls != 0 {
			t.Fatal("interrupted canonical chain differs", got, err)
		}
		if _, err := closedInspectionValue(roots, scope, chain); !errors.Is(err, Refused) {
			t.Fatal("ACK broadened ordinary consumed-only inspection", err)
		}
		l := &ClosedLease{value: got, verify: func() error { return nil }, close: func() error { return nil }}
		v, err := l.Observation()
		if err != nil {
			t.Fatal(err)
		}
		v.Head.Record.ACK.Publication.HandoffID = "changed"
		v.Head.Record.Receipt.Write.Turns = append(v.Head.Record.Receipt.Write.Turns, journal.RetirementTurn{})
		v.Stages[0].Digest[0]++
		again, err := l.Observation()
		if err != nil || !reflect.DeepEqual(again, got) || again.Head == got.Head || again.Head.Record == got.Head.Record || again.Head.Record.ACK == got.Head.Record.ACK {
			t.Fatal("observation aliases retained ACK", err)
		}
		if _, ok := any(got).(repo.CleanRetirement); ok {
			t.Fatal("ACK inspection became clean proof")
		}
	}
}

func TestInterruptedRetirementPureHandoffRefusalsNeverPoison(t *testing.T) {
	for _, kind := range []string{"empty", "captured", "terminated", "consumed", "scope", "profile", "parent", "chat", "nonempty-ancestor", "malformed", "noncanonical", "gap", "trailing-invalid", "read-unknown"} {
		t.Run(kind, func(t *testing.T) {
			d, roots, ack := acknowledgedInspectionPureFixture(t)
			b := ack.Publication.Binding
			scope := journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
			switch kind {
			case "empty":
				d.records = nil
			case "captured":
				d.records = d.records[:1]
			case "terminated", "consumed":
				r := nextRecord(t, ack)
				raw, _ := encode(r)
				d.records = append(d.records, raw)
				if kind == "consumed" {
					r = nextRecord(t, r)
					raw, _ = encode(r)
					d.records = append(d.records, raw)
				}
			case "scope":
				scope.BackendGeneration = "prior"
			case "profile":
				scope.ProfileID = "other"
			case "parent":
				roots.Parent.Identity.Inode++
			case "chat":
				roots.Chat.Identity.Inode++
			case "nonempty-ancestor":
				d = &memoryDisk{}
				r := historyRecord(b, "nonempty-ancestor", historyTurnSpec{"op", "owner", true})
				a := historyCycle(t, d, r, historyNextBinding(b, 2))
				r = historyRecord(a.Consumption.NextBinding, "empty-interrupted")
				for step := 0; step < 2; step++ {
					raw, err := encode(r)
					if err != nil {
						t.Fatal(err)
					}
					d.records = append(d.records, raw)
					if step == 0 {
						r = nextRecord(t, r)
					}
				}
				scope = journal.Scope{ProfileID: b.ProfileID, BackendGeneration: a.Consumption.Next.BackendGeneration}
			case "malformed":
				d.records[0] = []byte("{}")
			case "noncanonical":
				d.records[0] = append(d.records[0], ' ')
			case "gap":
				d.records = d.records[1:]
			case "trailing-invalid":
				d.records = append(d.records, []byte("{}"))
			}
			before := make([]string, len(d.records))
			for i, raw := range d.records {
				before[i] = string(raw)
			}
			read := d.read
			if kind == "read-unknown" {
				read = func(context.Context, int) ([]byte, bool, error) { return nil, false, fail(Unknown, true) }
			}
			chain, err := closedInspectionEmptyChainScan(context.Background(), roots, read)
			if err == nil {
				_, err = interruptedRetirementInspectionValue(roots, scope, chain)
			}
			if err == nil || d.fenced || d.calls != 0 {
				t.Fatal("unsafe chain accepted or poisoned", err)
			}
			for i, raw := range d.records {
				if string(raw) != before[i] {
					t.Fatal("inspection changed canonical bytes")
				}
			}
		})
	}
	if _, err := interruptedRetirementInspectionValue(Roots{}, journal.Scope{}, closedInspectionChain{}); !errors.Is(err, Refused) {
		t.Fatal("nil chain accepted", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []context.Context{nil, ctx} {
		if l, err := AcquireInterruptedRetirementInspection(c, Roots{}, journal.Scope{}); l != nil || !errors.Is(err, Cancelled) {
			t.Fatal("cancelled input reached IO", err)
		}
	}
	if l, err := AcquireInterruptedRetirementInspection(context.Background(), Roots{}, journal.Scope{}); l != nil || !errors.Is(err, Invalid) {
		t.Fatal("invalid input reached IO", err)
	}
}

func TestInterruptedRetirementPureHandoffLeaseFailureIsSticky(t *testing.T) {
	d, roots, ack := acknowledgedInspectionPureFixture(t)
	chain, err := closedInspectionEmptyChainScan(context.Background(), roots, d.read)
	if err != nil {
		t.Fatal(err)
	}
	b := ack.Publication.Binding
	got, err := interruptedRetirementInspectionValue(roots, journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, chain)
	if err != nil {
		t.Fatal(err)
	}
	checks, closes := 0, 0
	l := &ClosedLease{value: got, verify: func() error { checks++; return fail(Unavailable, false) }, close: func() error { closes++; return nil }}
	first := l.Verify()
	if first == nil || l.Verify() != first || checks != 1 {
		t.Fatal("failed verification was retried")
	}
	if _, err := l.Observation(); err == nil {
		t.Fatal("failed lease exposed ACK")
	}
	if l.Close() != nil || l.Close() != nil || closes != 1 {
		t.Fatal("close was retried")
	}
}
