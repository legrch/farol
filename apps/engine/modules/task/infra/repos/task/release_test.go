package task

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReleaseComparesTheImageAndPreservesTheOperation(t *testing.T) {
	j, m := filesystemFixture(t)
	i, row := filesystemCreate(t, task.Codex)
	i.Parent = task.Parent{}
	row = revised(t, row, func(v *task.Stored) { v.Parent = task.Parent{} })
	if _, err := j.AdmitTask(t.Context(), repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: row,
	}); err != nil {
		t.Fatal(err)
	}
	if err := j.RecordProgress(t.Context(), repoport.RecordProgressParams{
		OperationID: i.OperationID,
		Lineage:     task.Reference{ThreadID: "thread"},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := j.ListTasks(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	target := rows[0].Release
	stale := target
	stale.Revision--
	count := m.writes
	if _, err := j.ReleaseTask(t.Context(), repoport.ReleaseTaskParams{
		Owner:  "owner",
		Target: stale,
		At:     111,
	}); err != domain.ErrConflict {
		t.Fatal(err)
	}
	if _, err := j.ReleaseTask(t.Context(), repoport.ReleaseTaskParams{
		Owner:  "other",
		Target: target,
		At:     111,
	}); err != domain.ErrNotFound || count != m.writes {
		t.Fatal(err)
	}
	for _, at := range []uint64{123, 456} {
		if got, err := j.ReleaseTask(t.Context(), repoport.ReleaseTaskParams{
			Owner:  "owner",
			Target: target,
			At:     at,
		}); err != nil || got != 123 || m.writes != count+1 {
			t.Fatal(got, err, m.writes)
		}
	}
	op, err := j.FindOperation(t.Context(), i.OperationID)
	if err != nil || op.Settled || op.Lineage.ThreadID != "thread" || op.Receipt.State != task.Uncertain {
		t.Fatal(op, err)
	}
	// A Chat does not go through handoff's idle check. The journal must
	// restore occupancy as soon as it stores proof, even before Finish.
	if err := j.RecordProgress(t.Context(), repoport.RecordProgressParams{
		OperationID: i.OperationID,
		Lineage:     filesystemReference(task.Codex, "late"),
	}); err != nil {
		t.Fatal(err)
	}
	chat, prepared := filesystemCreate(t, task.Codex)
	chat.OperationID, chat.TaskID, chat.Admission.TaskID = "other", "chat", "chat"
	prepared = revised(t, prepared, func(v *task.Stored) { v.ID, v.Admission.Binding = chat.TaskID, chat.Admission })
	if _, err := j.AdmitTask(t.Context(), repoport.AdmitTaskParams{
		Intent:   chat,
		Revision: 0,
		Prepared: prepared,
	}); err != domain.ErrBusy || m.writes != count+2 {
		t.Fatal(err, m.writes)
	}
}

func TestAReleaseWhoseWriteIsUnknownFencesTheJournal(t *testing.T) {
	j, m := filesystemFixture(t)
	i, row := filesystemCreate(t, task.Codex)
	i.Parent = task.Parent{}
	row = revised(t, row, func(v *task.Stored) { v.Parent = task.Parent{} })
	if _, err := j.AdmitTask(t.Context(), repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: row,
	}); err != nil {
		t.Fatal(err)
	}
	if err := j.RecordProgress(t.Context(), repoport.RecordProgressParams{
		OperationID: i.OperationID,
		Lineage:     task.Reference{ThreadID: "thread"},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := j.ListTasks(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	m.failAfter = true
	writes := m.writes
	if at, err := j.ReleaseTask(t.Context(), repoport.ReleaseTaskParams{
		Owner:  "owner",
		Target: rows[0].Release,
		At:     123,
	}); at != 0 || err != domain.ErrUnknown || !j.IsFenced() || m.writes != writes+1 {
		t.Fatal(at, err)
	}
	if _, err := j.ListTasks(t.Context()); err != domain.ErrUnknown {
		t.Fatal(err)
	}
}

func TestRejectUnstartedComparesSnapshotAndLineage(t *testing.T) {
	j, m := filesystemFixture(t)
	i, row := filesystemCreate(t, task.Codex)
	i.Parent = task.Parent{}
	row = revised(t, row, func(v *task.Stored) { v.Parent = task.Parent{} })
	a, err := j.AdmitTask(t.Context(), repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: row,
	})
	if err != nil {
		t.Fatal(err)
	}
	stale := a.Snapshot
	stale.Revision++
	writes := m.writes
	if err := j.RejectUnstartedTask(t.Context(), stale); err != domain.ErrConflict || m.writes != writes {
		t.Fatal(err)
	}
	if err := j.RecordProgress(t.Context(), repoport.RecordProgressParams{
		OperationID: i.OperationID,
		Lineage:     task.Reference{ThreadID: "thread"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := j.RejectUnstartedTask(t.Context(), a.Snapshot); err != domain.ErrConflict || m.writes != writes+1 {
		t.Fatal(err)
	}
}

func TestReleaseAdmissionBytes(t *testing.T) {
	for _, want := range []string{
		`{"OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","TurnID":""}`,
		`{"Client":"client","OwnerID":"o","SessionID":"s","TaskID":"t","TaskEpoch":7,"ParticipantID":"p","TurnID":"u"}`,
	} {
		var op filesystemOperation
		if err := json.Unmarshal([]byte(want), &op.Intent.Admission); err != nil {
			t.Fatal(err)
		}
		binding, _ := json.Marshal(op.Intent.Binding)
		raw := `{"Binding":` + string(binding) + `,"Admission":` + want + `}`
		if op.target(1).Binding != digest.Of([]byte(raw)) {
			t.Fatal(raw)
		}
	}
}
