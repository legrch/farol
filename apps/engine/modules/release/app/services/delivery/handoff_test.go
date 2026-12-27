package delivery

import (
	"context"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

type handoffRecords struct {
	*settling
	valid bool
	last  settled.Removal
}

func (r *handoffRecords) Staged(_ string, _ release.Operation, _ bool, _ delivery.Identity, how settled.Removal) bool {
	r.last = how
	return r.valid && how.Allows(r.entries)
}

type handoffSlot struct{ source, target bool }

func (s *handoffSlot) Holds(_ context.Context, path string, b release.Build) (bool, error) {
	if path == userSlot {
		return s.source && b == before, nil
	}
	return s.target && b == after, nil
}

func handoffFixture() (*Handoff, *machine, *handoffRecords, *handoffSlot, release.HelperRequest) {
	m := restarted(nil)
	id := delivery.Identity{Device: "1", Inode: "2", Birth: "3"}
	m.update.ready.Staged = &id
	m.update.ready.Named = false
	r := &handoffRecords{settling: &m.update, valid: true}
	slot := &handoffSlot{source: true, target: true}
	s := m.service()
	s.Updates = r
	s.Slot = slot
	location := "legacy"
	input := release.HelperRequest{Home: "/Users/somebody", InstallLocation: &location, OperationID: restart.ID, Source: release.HelperBuild(restart.Source), Target: release.HelperBuild(restart.Target), StagedIdentity: release.HelperIdentity{Device: id.Device, Inode: id.Inode}, StagedBirth: id.Birth}
	return &Handoff{Service: s, Root: root, Slot: userSlot, Home: input.Home, Observe: func(context.Context, release.HelperSelfIdentity) (updaterdomain.Closure, error) {
		return updaterdomain.Closure{MarkerAbsent: true}, nil
	}}, m, r, slot, input
}

func TestHandoffInspectionFencesObservedChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*machine, *handoffRecords, *handoffSlot)
	}{
		{"record", func(m *machine, _ *handoffRecords, _ *handoffSlot) { m.update.record.Digest = "replacement" }},
		{"pending", func(m *machine, _ *handoffRecords, _ *handoffSlot) { m.pending = &delivery.Intent{BuildID: "other"} }},
		{"journal", func(m *machine, _ *handoffRecords, _ *handoffSlot) { m.update.journal = &release.Journal{} }},
		{"staged", func(_ *machine, r *handoffRecords, _ *handoffSlot) { r.valid = false }},
		{"helper", func(m *machine, _ *handoffRecords, _ *handoffSlot) { m.update.ready.Named = true }},
		{"source", func(_ *machine, _ *handoffRecords, slot *handoffSlot) { slot.source = false }},
		{"target", func(_ *machine, _ *handoffRecords, slot *handoffSlot) { slot.target = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, m, r, slot, input := handoffFixture()
			h.Observe = func(context.Context, release.HelperSelfIdentity) (updaterdomain.Closure, error) {
				tc.change(m, r, slot)
				return updaterdomain.Closure{MarkerAbsent: true}, nil
			}
			if _, err := h.Inspect(t.Context(), input, "restart", release.HelperSelfIdentity{}, false); err == nil {
				t.Fatal("accepted changed evidence")
			}
		})
	}
}

func TestHandoffStagesAndIdentity(t *testing.T) {
	h, m, r, _, input := handoffFixture()
	if _, err := h.Inspect(t.Context(), input, "restart", release.HelperSelfIdentity{}, false); err != nil {
		t.Fatal(err)
	}
	r.entries = append(r.entries, settled.Log)
	if _, err := h.Inspect(t.Context(), input, "restart", release.HelperSelfIdentity{}, false); err == nil {
		t.Fatal("pre-ack log accepted")
	}
	child := release.HelperSelfIdentity{PID: 42, ProcessStart: "start"}
	m.update.ready.Named = true
	m.update.ready.Helper = &release.Helper{PID: child.PID, ProcessStart: child.ProcessStart}
	if _, err := h.Inspect(t.Context(), input, "restart", child, true); err != nil {
		t.Fatal(err)
	}
	if r.last != settled.AfterRefusal {
		t.Fatal("wrong log policy")
	}
	input.StagedBirth = "changed"
	if _, err := h.Inspect(t.Context(), input, "restart", child, true); err == nil {
		t.Fatal("wrong staged identity accepted")
	}
}

func TestHandoffRecordFencesOperation(t *testing.T) {
	h, m, _, _, _ := handoffFixture()
	other := restart
	other.Source.Digest = "other"
	if _, err := h.Record(t.Context(), other, "restart", release.HelperSelfIdentity{PID: 42}); err == nil {
		t.Fatal("wrong source admitted")
	}
	if m.update.ready.Named {
		t.Fatal("wrong source wrote PID")
	}
	first, err := h.Record(t.Context(), restart, "restart", release.HelperSelfIdentity{PID: 42})
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.Record(t.Context(), restart, first, release.HelperSelfIdentity{PID: 42, ProcessStart: "start"})
	if err != nil || second == "" {
		t.Fatalf("second record: %q, %v", second, err)
	}
	if _, err := h.Record(t.Context(), restart, first, release.HelperSelfIdentity{PID: 42, ProcessStart: "start"}); err == nil {
		t.Fatal("stale record accepted")
	}
}

func TestHandoffRecordRejectsNewPendingBeforeEachWrite(t *testing.T) {
	for _, afterPID := range []bool{false, true} {
		h, m, _, _, _ := handoffFixture()
		record := "restart"
		child := release.HelperSelfIdentity{PID: 42}
		if afterPID {
			var err error
			record, err = h.Record(t.Context(), restart, record, child)
			if err != nil {
				t.Fatal(err)
			}
			child.ProcessStart = "start"
		}
		m.pending = &delivery.Intent{BuildID: "new"}
		if _, err := h.Record(t.Context(), restart, record, child); err == nil || m.update.record.Digest != record || m.update.ready.Named != afterPID || (afterPID && m.update.ready.Helper.ProcessStart != "") || m.pending == nil || m.pending.BuildID != "new" {
			t.Fatalf("changed another pending operation or advanced spawn afterPID=%v", afterPID)
		}
	}
}
