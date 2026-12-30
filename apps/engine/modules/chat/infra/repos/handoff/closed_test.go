package handoff

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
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
		if err != nil || got == nil || got.Record == nil || got.Record.Consumption == nil || got.Record.Consumption.NextBinding != a.Consumption.NextBinding || got.Digest != a.HeadDigest || got.Record.Stage != handoff.Consumed || d.fenced || d.calls != 0 {
			t.Fatal("complete empty chain differs or storage mutated", got, err)
		}
		if _, ok := any(got).(repo.CleanRetirement); ok {
			t.Fatal("diagnostic became origin proof")
		}
		if got.Record == nil || !got.EmptyRetirementChain || got.Record.Validate() != nil {
			t.Fatal("missing exact validated internal head")
		}
		canonical, err := encode(*got.Record)
		if err != nil || string(canonical) != string(d.records[len(d.records)-1]) {
			t.Fatal("head reconstructed instead of preserving original", err)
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
			if got, err := closedInspectionScan(context.Background(), roots, scope, read); err == nil || got != nil || d.fenced || d.calls != 0 {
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
