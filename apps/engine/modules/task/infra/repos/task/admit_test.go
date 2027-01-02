package task

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFilesystemLogicIntentionClaimsAndReplay(t *testing.T) {
	j, m := filesystemFixture(t)
	i, next := filesystemCreate(t, task.Codex)
	var wg sync.WaitGroup
	var mu sync.Mutex
	claims := 0
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   i,
				Revision: 0,
				Prepared: next,
			})
			if err != nil {
				t.Error(err)
				return
			}
			if a.Claimed {
				mu.Lock()
				claims++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if claims != 1 || m.writes != 1 {
		t.Fatalf("claims=%d writes=%d", claims, m.writes)
	}
	a, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	if err != nil || a.Claimed || a.Operation.Settled || a.Snapshot.Pending != i.OperationID {
		t.Fatalf("replay: %+v %v", a, err)
	}
	other := i
	other.Digest = strings.Repeat("b", 64)
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   other,
		Revision: 0,
		Prepared: next,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	other = i
	other.OperationID = "different-key"
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   other,
		Revision: 1,
		Prepared: next,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
}

func TestFilesystemLogicGlobalOperationBindingAndProfile(t *testing.T) {
	j, m := filesystemFixture(t)
	i, next := filesystemCreate(t, task.Codex)
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	}); err != nil {
		t.Fatal(err)
	}
	other := i
	other.TaskID = "other-task"
	other.Admission.TaskID = "other-task"
	otherNext := next
	otherNext = revised(t, otherNext, func(v *task.Stored) { v.ID, v.Admission.Binding = other.TaskID, other.Admission })
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   other,
		Revision: 0,
		Prepared: otherNext,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	other.OperationID = "other-create"
	other.Binding.ProfileID = "other-profile"
	otherNext = revised(t, otherNext, func(v *task.Stored) { v.Binding = other.Binding })
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   other,
		Revision: 0,
		Prepared: otherNext,
	}); err == nil {
		t.Fatal("journal profile changed")
	}
	if m.writes != 1 {
		t.Fatal("mismatched global operation/profile published")
	}
}

// A stop takes the place of a message or a stop of unknown outcome in one update,
// so that one is given up only with the stop that is stored for it.
func TestFilesystemLogicAStopReplacesAnUnknownControlInOneUpdate(t *testing.T) {
	never := task.Receipt{
		State: task.Uncertain,
		Code:  task.NeverKnown,
	}
	pending := func(t *testing.T, action task.Action) (*Filesystem, *filesystemMemory, *repoport.Admission, task.Intent, task.Task) {
		j, m := filesystemFixture(t)
		running := filesystemLaunch(t, j, task.Codex)
		first, _ := filesystemCreate(t, task.Codex)
		first.OperationID, first.Action, first.Expected = "first", action, running.Reference()
		if action == task.Cancel {
			running = revised(t, running, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
		}
		before, _ := j.FindTask(filesystemCtx, "task")
		admitted, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   first,
			Revision: before.Revision,
			Prepared: running,
		})
		if err != nil {
			t.Fatal(err)
		}
		stop := first
		stop.OperationID, stop.Action = "stop", task.Cancel
		running = revised(t, running, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
		return j, m, admitted, stop, running
	}
	for _, action := range []task.Action{task.Message, task.Cancel} {
		j, m, before, stop, prepared := pending(t, action)
		if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   stop,
			Revision: before.Snapshot.Revision,
			Prepared: prepared,
		}); !errors.Is(err, domain.ErrUnknown) {
			t.Fatal("a plain admission passed the unknown one", err)
		}
		writes, data := m.writes, bytes.Clone(m.data)
		for name, refused := range map[string]func() error{
			"another operation": func() error {
				_, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
					Intent:   stop,
					Revision: before.Snapshot.Revision,
					Prepared: prepared,
					Replaced: "create",
				})
				return err
			},
			"no operation": func() error {
				_, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
					Intent:   stop,
					Revision: before.Snapshot.Revision,
					Prepared: prepared,
					Replaced: "",
				})
				return err
			},
			"another revision": func() error {
				_, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
					Intent:   stop,
					Revision: before.Snapshot.Revision - 1,
					Prepared: prepared,
					Replaced: "first",
				})
				return err
			},
			"no stop": func() error {
				message := stop
				message.Action = task.Message
				_, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
					Intent:   message,
					Revision: before.Snapshot.Revision,
					Prepared: prepared,
					Replaced: "first",
				})
				return err
			},
			"an unprepared task": func() error {
				active := prepared
				active = revised(t, active, func(v *task.Stored) { v.Admission.State = task.AdmissionActive })
				_, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
					Intent:   stop,
					Revision: before.Snapshot.Revision,
					Prepared: active,
					Replaced: "first",
				})
				return err
			},
		} {
			if err := refused(); err == nil || m.writes != writes || !bytes.Equal(m.data, data) {
				t.Fatal(action, name, err)
			}
		}
		admitted, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
			Intent:   stop,
			Revision: before.Snapshot.Revision,
			Prepared: prepared,
			Replaced: "first",
		})
		if err != nil || !admitted.Claimed || admitted.Snapshot.Pending != "stop" || m.writes != writes+1 {
			t.Fatal(action, admitted, err, m.writes-writes)
		}
		again, err := newFilesystem(m, "dev")
		if err != nil {
			t.Fatal(err)
		}
		first, err := again.FindOperation(filesystemCtx, "first")
		if err != nil || !first.Settled || first.Receipt != never {
			t.Fatal(action, first, err)
		}
	}
	// Codex acknowledged it: that is known, and not to be given up.
	j, m, before, stop, prepared := pending(t, task.Message)
	if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
		OperationID: "first",
		Lineage:     stop.Expected,
	}); err != nil {
		t.Fatal(err)
	}
	data := bytes.Clone(m.data)
	if _, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
		Intent:   stop,
		Revision: before.Snapshot.Revision,
		Prepared: prepared,
		Replaced: "first",
	}); !errors.Is(err, domain.ErrUnknown) || !bytes.Equal(m.data, data) {
		t.Fatal(err)
	}
	// No turn is known yet, so there is nothing to stop.
	j, _ = filesystemFixture(t)
	create, unknown := filesystemCreate(t, task.Codex)
	admitted, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   create,
		Revision: 0,
		Prepared: unknown,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.AdmitStop(filesystemCtx, repoport.AdmitStopParams{
		Intent:   stop,
		Revision: admitted.Snapshot.Revision,
		Prepared: prepared,
		Replaced: "create",
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
}

// The last task is stored, and the one after it is refused as having no room.
func TestFilesystemLogicACreateBeyondTheLastTaskIsRefusedAsFull(t *testing.T) {
	image := filesystemEmpty("dev")
	image.Revision = 1
	add := func(id string) (task.Intent, task.Task) {
		i, next := filesystemCreate(t, task.Codex)
		i.OperationID, i.TaskID, i.Admission.TaskID = id, id, id
		next = revised(t, next, func(v *task.Stored) { v.ID, v.Admission.Binding = id, i.Admission })
		return i, next
	}
	for n := range filesystemMaxTasks - 1 {
		i, refused := add("task-" + strconv.Itoa(n))
		refused = revised(t, refused, func(v *task.Stored) { v.Run.Lifecycle, v.Admission.State = task.Refused, task.AdmissionClosed })
		image.Tasks[i.TaskID] = repoport.Snapshot{
			Task:     refused,
			Revision: 1,
		}
		image.Operations[i.OperationID] = filesystemOperation{
			Intent: i,
			Receipt: task.Receipt{
				State: task.Rejected,
				Code:  "REFUSED",
			},
			Settled: true,
		}
	}
	data, err := filesystemEncode(image)
	if err != nil {
		t.Fatal(err)
	}
	m := &filesystemMemory{data: data}
	j, err := newFilesystem(m, "dev")
	if err != nil {
		t.Fatal(err)
	}
	last, prepared := add("last")
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   last,
		Revision: 0,
		Prepared: prepared,
	}); err != nil || m.writes != 1 {
		t.Fatal(err, m.writes)
	}
	more, prepared := add("one-more")
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   more,
		Revision: 0,
		Prepared: prepared,
	}); !errors.Is(err, domain.ErrFull) || m.writes != 1 || j.IsFenced() {
		t.Fatal(err, m.writes)
	}
}

// A journal that takes no more launches and messages still takes the stop of the
// turn that runs, and its end, whichever bound was reached.
func TestFilesystemLogicAFullJournalStillStopsWhatRuns(t *testing.T) {
	for name, full := range map[string]struct {
		settled int
		path    int
	}{
		"operations": {filesystemMaxOperations - filesystemEndOperations - 1, 16},
		"bytes":      {(filesystemMaxBytes - filesystemEndBytes) / (4 * 4096), 4096},
	} {
		t.Run(name, func(t *testing.T) {
			image := filesystemEmpty("dev")
			create, running := filesystemCreate(t, task.Codex)
			path := "/" + strings.Repeat("p", full.path-1)
			create.Binding.Project.Path, create.Binding.Project.GitCommonDirectory = path, path
			create.Binding.Writer.Path, create.Binding.Writer.GitCommonDirectory = path, path
			ref := filesystemReference(task.Codex, "create")
			running = revised(t, running, func(v *task.Stored) {
				v.Binding, v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = create.Binding, ref, task.Running, "create"
			})
			image.Revision = 1
			image.Tasks["task"] = repoport.Snapshot{
				Task:     running,
				Revision: 1,
			}
			image.Operations["create"] = filesystemOperation{
				Intent: create,
				Receipt: task.Receipt{
					State:     task.Known,
					Reference: ref,
					Lifecycle: task.Running,
				},
				Settled: true,
			}
			message := create
			message.Action, message.Expected = task.Message, ref
			for n := range full.settled {
				message.OperationID = "message-" + strconv.Itoa(n)
				image.Operations[message.OperationID] = filesystemOperation{
					Intent: message,
					Receipt: task.Receipt{
						State: task.Rejected,
						Code:  "REFUSED",
					},
					Settled: true,
				}
			}
			data, err := filesystemEncode(image)
			if err != nil {
				t.Fatal(err)
			}
			m := &filesystemMemory{data: data}
			j, err := newFilesystem(m, "dev")
			if err != nil {
				t.Fatal(err)
			}
			message.OperationID = "one-more"
			if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   message,
				Revision: 1,
				Prepared: running,
			}); !errors.Is(err, domain.ErrFull) || m.writes != 0 || j.IsFenced() {
				t.Fatal("a message took the room of a stop", err)
			}
			stop := message
			stop.OperationID, stop.Action = "stop", task.Cancel
			running = revised(t, running, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
			admitted, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   stop,
				Revision: 1,
				Prepared: running,
			})
			if err != nil || !admitted.Claimed {
				t.Fatal("the running turn could not be stopped", err)
			}
			stopped := running
			stopped = revised(t, stopped, func(v *task.Stored) { v.Run.CancelRequested = true })
			if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
				OperationID: "stop",
				Receipt: task.Receipt{
					State:           task.Known,
					Reference:       ref,
					Lifecycle:       task.Running,
					CancelRequested: true,
				},
				Task: stopped,
			}); err != nil {
				t.Fatal(err)
			}
			before, err := j.FindTask(filesystemCtx, "task")
			if err != nil {
				t.Fatal(err)
			}
			ended := before.Task
			ended = revised(t, ended, func(v *task.Stored) { v.Run.Lifecycle, v.Run.Result = task.Interrupted, strings.Repeat("r", 65536) })
			if err := j.RecordObservation(filesystemCtx, repoport.RecordObservationParams{
				Snapshot: *before,
				Task:     ended,
			}); err != nil {
				t.Fatal("the end could not be stored", err)
			}
		})
	}
}
