package task

import (
	"bytes"
	"errors"
	"strconv"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestListNamesEveryTaskInOrderWithoutPublishing(t *testing.T) {
	j, m := filesystemFixture(t)
	if rows, err := j.ListTasks(filesystemCtx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	running := filesystemLaunch(t, j, task.Codex)
	i, prepared := filesystemCreate(t, task.Codex)
	i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "another", "a-task", "a-task", task.Parent{}
	i.Binding.Writer.Path = "/fixture/another"
	prepared = revised(t, prepared, func(v *task.Stored) {
		v.Binding = i.Binding
		v.ID, v.Admission.Binding, v.Parent = i.TaskID, i.Admission, i.Parent
	})
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: prepared,
	}); err != nil {
		t.Fatal(err)
	}
	stored, writes := bytes.Clone(m.data), m.writes
	rows, err := j.ListTasks(filesystemCtx)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if first := rows[0]; first.Snapshot.Task != prepared || first.Snapshot.Pending != "another" || first.Pending != task.Create {
		t.Fatal("pending task", first)
	}
	if second := rows[1]; second.Snapshot.Task != running || second.Pending != "" {
		t.Fatal("running task", second)
	}
	if m.writes != writes || !bytes.Equal(m.data, stored) {
		t.Fatal("a list changed the stored image")
	}
}

func TestListOfAnUnreadableJournalIsUnknown(t *testing.T) {
	j, m := filesystemFixture(t)
	m.unreadable = true
	if rows, err := j.ListTasks(filesystemCtx); rows != nil || !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(rows, err)
	}
}

// The publication failed, so nobody knows whether the image has the last task.
func TestListOfAFencedJournalIsUnknown(t *testing.T) {
	j, m := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	m.failBefore = true
	i, prepared := filesystemCreate(t, task.Codex)
	i.OperationID, i.TaskID, i.Admission.TaskID = "second", "second", "second"
	prepared = revised(t, prepared, func(v *task.Stored) { v.ID, v.Admission.Binding = i.TaskID, i.Admission })
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: prepared,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
	if rows, err := j.ListTasks(filesystemCtx); rows != nil || !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("a list without the task that may be missing", rows, err)
	}
}

// A task of a Chat starts beside another as before.
func TestATaskWithoutAParentIsStoredOnlyInAFreeFolder(t *testing.T) {
	j, _ := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	for _, parent := range []task.Parent{{}, {ThreadID: "parent", TurnID: "parent-turn"}} {
		i, prepared := filesystemCreate(t, task.Codex)
		i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "second", "second", "second", parent
		i.Binding.Writer.Device = "9"
		prepared = revised(t, prepared, func(v *task.Stored) {
			v.ID, v.Admission.Binding, v.Parent, v.Binding = i.TaskID, i.Admission, parent, i.Binding
		})
		_, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: 0,
			Prepared: prepared,
		})
		if parent == (task.Parent{}) && !errors.Is(err, domain.ErrBusy) || parent != (task.Parent{}) && err != nil {
			t.Fatal(parent, err)
		}
	}
}

func TestATaskWithoutAParentIsNotStoredInsideOrAroundABusyFolder(t *testing.T) {
	for path, busy := range map[string]bool{
		"/fixture":              true,
		"/fixture/writer/inner": true,
		"/fixture/writer-two":   false,
	} {
		j, m := filesystemFixture(t)
		filesystemLaunch(t, j, task.Codex)
		writes := m.writes
		i, prepared := filesystemCreate(t, task.Codex)
		i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "second", "second", "second", task.Parent{}
		i.Binding.Writer.Path = path
		prepared = revised(t, prepared, func(v *task.Stored) {
			v.ID, v.Admission.Binding, v.Parent, v.Binding = i.TaskID, i.Admission, i.Parent, i.Binding
		})
		_, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: 0,
			Prepared: prepared,
		})
		if busy && (!errors.Is(err, domain.ErrBusy) || m.writes != writes) || !busy && err != nil {
			t.Fatal(path, err)
		}
	}
}

// A Chat may start such a pair, and a journal from before the rule may hold one.
func TestStoredTasksInNestedFoldersAreReadAndStopped(t *testing.T) {
	j, m := filesystemFixture(t)
	outer := filesystemLaunch(t, j, task.Codex)
	i, inner := filesystemCreate(t, task.Codex)
	i.OperationID, i.TaskID, i.Admission.TaskID = "inner", "inner", "inner"
	i.Binding.Writer.Path += "/inner"
	inner = revised(t, inner, func(v *task.Stored) { v.ID, v.Admission.Binding, v.Binding = i.TaskID, i.Admission, i.Binding })
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: inner,
	}); err != nil {
		t.Fatal(err)
	}
	ref := task.Reference{
		ThreadID: "inner-thread",
		TurnID:   "inner-turn",
	}
	inner = revised(t, inner, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Running, i.OperationID
	})
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: i.OperationID,
		Receipt: task.Receipt{
			State:     task.Known,
			Reference: ref,
			Lifecycle: task.Running,
		},
		Task: inner,
	}); err != nil {
		t.Fatal(err)
	}
	again, err := newFilesystem(m, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := again.ListTasks(filesystemCtx); err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, running := range []task.Task{outer, inner} {
		before, err := again.FindTask(filesystemCtx, running.ID())
		if err != nil || before.Task != running {
			t.Fatal(before, err)
		}
		stop := task.Intent{
			OperationID: "stop-" + running.ID(),
			TaskID:      running.ID(),
			Action:      task.Cancel,
			Binding:     running.Binding(),
			Parent:      running.Parent(),
			Expected:    running.Reference(),
			Admission:   running.Admission().Binding,
			Digest:      i.Digest,
		}
		prepared := running
		prepared = revised(t, prepared, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
		if admitted, err := again.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   stop,
			Revision: before.Revision,
			Prepared: prepared,
		}); err != nil || !admitted.Claimed {
			t.Fatal(running.ID(), "cannot be stopped", err)
		}
	}
}

// A Chat neither starts nor goes on where a handed off task is at work, or may be.
func TestAChatTakesNoFolderOfAHandedOffTask(t *testing.T) {
	for path, busy := range map[string]bool{
		"/fixture/writer":       true,
		"/fixture":              true,
		"/fixture/writer/inner": true,
		"/fixture/writer-two":   false,
	} {
		for _, ended := range []bool{false, true} {
			j, m := filesystemFixture(t)
			// The Chat's own task has completed a turn before.
			filesystemLaunch(t, j, task.Codex)
			chat := filesystemComplete(t, j)
			i, handed := filesystemCreate(t, task.Codex)
			i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "handed", "handed", "handed", task.Parent{}
			i.Binding.Writer.Path = path
			handed = revised(t, handed, func(v *task.Stored) {
				v.ID, v.Admission.Binding, v.Parent, v.Binding = i.TaskID, i.Admission, i.Parent, i.Binding
			})
			if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   i,
				Revision: 0,
				Prepared: handed,
			}); err != nil {
				t.Fatal(path, err)
			}
			if ended {
				ref := task.Reference{
					ThreadID: "handed-thread",
					TurnID:   "handed-turn",
				}
				handed = revised(t, handed, func(v *task.Stored) {
					v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID, v.Admission.State = ref, task.Completed, i.OperationID, task.AdmissionClosed
				})
				if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
					OperationID: i.OperationID,
					Receipt: task.Receipt{
						State:     task.Known,
						Reference: ref,
						Lifecycle: task.Completed,
					},
					Task: handed,
				}); err != nil {
					t.Fatal(path, err)
				}
			}
			writes, refused := m.writes, busy && !ended
			before, err := j.FindTask(filesystemCtx, chat.ID())
			if err != nil {
				t.Fatal(err)
			}
			next := task.Intent{
				OperationID: "next",
				TaskID:      chat.ID(),
				Action:      task.Continue,
				Binding:     chat.Binding(),
				Parent:      chat.Parent(),
				Expected:    chat.Reference(),
				Admission:   chat.Admission().Binding,
				Digest:      i.Digest,
			}
			next.Admission.TaskEpoch, next.Admission.TurnID = 2, "next-turn"
			prepared := chat
			prepared = revised(t, prepared, func(v *task.Stored) {
				v.Admission = task.ExecutionAdmission{
					Binding: next.Admission,
					State:   task.AdmissionActive,
				}
			})
			_, err = j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   next,
				Revision: before.Revision,
				Prepared: prepared,
			})
			if errors.Is(err, domain.ErrBusy) != refused || !refused && err != nil {
				t.Fatal(path, ended, "continue", err)
			}
			create, started := filesystemCreate(t, task.Codex)
			create.OperationID, create.TaskID, create.Admission.TaskID = "second", "second", "second"
			started = revised(t, started, func(v *task.Stored) { v.ID, v.Admission.Binding = create.TaskID, create.Admission })
			_, err = j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   create,
				Revision: 0,
				Prepared: started,
			})
			if errors.Is(err, domain.ErrBusy) != refused || !refused && err != nil {
				t.Fatal(path, ended, "create", err)
			}
			if refused && m.writes != writes || j.IsFenced() {
				t.Fatal(path, ended, "a refusal was stored", m.writes-writes)
			}
		}
	}
}

// A task without a parent goes on only while no other one took its folder.
func TestAContinueIsStoredOnlyInAFreeFolder(t *testing.T) {
	for _, taken := range []bool{false, true} {
		j, _ := filesystemFixture(t)
		i, prepared := filesystemCreate(t, task.Codex)
		i.Parent = task.Parent{}
		prepared = revised(t, prepared, func(v *task.Stored) { v.Parent = task.Parent{} })
		if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: 0,
			Prepared: prepared,
		}); err != nil {
			t.Fatal(err)
		}
		ref := filesystemReference(task.Codex, i.OperationID)
		ended := prepared
		ended = revised(t, ended, func(v *task.Stored) {
			v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID, v.Admission.State = ref, task.Completed, i.OperationID, task.AdmissionClosed
		})
		if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
			OperationID: i.OperationID,
			Receipt: task.Receipt{
				State:     task.Known,
				Reference: ref,
				Lifecycle: task.Completed,
			},
			Task: ended,
		}); err != nil {
			t.Fatal(err)
		}
		if taken {
			chat, next := filesystemCreate(t, task.Codex)
			chat.OperationID, chat.TaskID, chat.Admission.TaskID = "chat", "chat", "chat"
			next = revised(t, next, func(v *task.Stored) { v.ID, v.Admission.Binding = chat.TaskID, chat.Admission })
			if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   chat,
				Revision: 0,
				Prepared: next,
			}); err != nil {
				t.Fatal(err)
			}
		}
		before, err := j.FindTask(filesystemCtx, i.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		i.OperationID, i.Action, i.Expected = "next", task.Continue, ref
		i.Admission.TaskEpoch, i.Admission.TurnID = 2, "next-turn"
		ended = revised(t, ended, func(v *task.Stored) {
			v.Admission = task.ExecutionAdmission{
				Binding: i.Admission,
				State:   task.AdmissionActive,
			}
		})
		if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: before.Revision,
			Prepared: ended,
		}); taken != errors.Is(err, domain.ErrBusy) || !taken && err != nil {
			t.Fatal(taken, err)
		}
	}
}

// The next turn of a Chat's Claude task is a resume. That it waits for the folder too is
// older than this test, which only holds it: without the resume in Admit it fails.
func TestTheFolderCheckHoldsForAResumeOfAChat(t *testing.T) {
	for _, taken := range []bool{false, true} {
		j, m := filesystemFixture(t)
		launched := filesystemLaunch(t, j, task.Claude)
		prepared := filesystemComplete(t, j)
		if taken {
			handed, next := filesystemCreate(t, task.Codex)
			handed.OperationID, handed.TaskID, handed.Admission.TaskID, handed.Parent = "handed", "handed", "handed", task.Parent{}
			next = revised(t, next, func(v *task.Stored) {
				v.ID, v.Admission.Binding, v.Parent = handed.TaskID, handed.Admission, handed.Parent
			})
			if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   handed,
				Revision: 0,
				Prepared: next,
			}); err != nil {
				t.Fatal(err)
			}
		}
		before, err := j.FindTask(filesystemCtx, launched.ID())
		if err != nil {
			t.Fatal(err)
		}
		i, _ := filesystemCreate(t, task.Claude)
		i.OperationID, i.Action, i.Expected = "resume", task.Resume, launched.Reference()
		i.Admission.TaskEpoch, i.Admission.TurnID = 2, "next-turn"
		prepared = revised(t, prepared, func(v *task.Stored) {
			v.Admission = task.ExecutionAdmission{
				Binding: i.Admission,
				State:   task.AdmissionActive,
			}
		})
		writes := m.writes
		out, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: before.Revision,
			Prepared: prepared,
		})
		if taken && (out != nil || !errors.Is(err, domain.ErrBusy) || m.writes != writes) {
			t.Fatal("resumed beside a handed off task", out, err)
		}
		if !taken && (err != nil || !out.Claimed) {
			t.Fatal(out, err)
		}
	}
}

// The times are those of the retained events: of the create for the start, and
// the last of any operation for what was heard last. A task without one has none.
func TestListTellsWhenTheProviderFirstAndLastReported(t *testing.T) {
	j, _ := filesystemFixture(t)
	running := filesystemLaunch(t, j, task.Codex)
	if rows, err := j.ListTasks(filesystemCtx); err != nil || rows[0].Started != 0 || rows[0].Seen != 0 {
		t.Fatal(rows, err)
	}
	for n, at := range []uint64{300, 500} {
		event := retainedEvent(running, uint64(n+1))
		event.EventID, event.TimestampMillis = "event-"+strconv.Itoa(n), at
		if err := j.RecordEvent(filesystemCtx, event); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := j.ListTasks(filesystemCtx); err != nil || rows[0].Started != 300 || rows[0].Seen != 500 {
		t.Fatal(rows, err)
	}
}

// The end Codex reported of a turn is told beside the task, which nobody looked
// at since.
func TestListTellsTheEndCodexReportedOfTheTurn(t *testing.T) {
	j, _ := filesystemFixture(t)
	running := filesystemLaunch(t, j, task.Codex)
	if rows, err := j.ListTasks(filesystemCtx); err != nil || rows[0].Reported != "" {
		t.Fatal(rows, err)
	}
	ended := retainedEvent(running, 1)
	ended.Kind, ended.ReportedLifecycle, ended.ItemID = task.ProviderTerminal, task.Interrupted, ""
	if err := j.RecordEvent(filesystemCtx, ended); err != nil {
		t.Fatal(err)
	}
	if rows, err := j.ListTasks(filesystemCtx); err != nil || rows[0].Reported != task.Interrupted || rows[0].Snapshot.Task.Lifecycle() != task.Running {
		t.Fatal(rows, err)
	}
}
