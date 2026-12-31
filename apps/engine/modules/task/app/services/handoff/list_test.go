package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestListPagesInOrder(t *testing.T) {
	e := start(t)
	for n := range 3 {
		operation := fmt.Sprintf("op-%d", n)
		e.created(operation)
		e.Codex.End(operation, task.Completed, "")
	}
	var seen []Row
	cursor := ""
	for {
		page, err := e.call(handofffixture.Allowed).List(context.Background(), ListQuery{Limit: 2, Cursor: cursor})
		if err != nil || len(page.Rows) > 2 {
			t.Fatal(page, err)
		}
		seen, cursor = append(seen, page.Rows...), page.Next
		if cursor == "" {
			break
		}
	}
	if len(seen) != 3 || seen[0].TaskID >= seen[1].TaskID || seen[1].TaskID >= seen[2].TaskID {
		t.Fatal(seen)
	}
	for _, limit := range []int{-1, 51} {
		if _, err := e.call(handofffixture.Allowed).List(context.Background(), ListQuery{Limit: limit}); !errors.Is(err, task.ErrInvalid) {
			t.Fatal(limit, err)
		}
	}
}

// One part of the grant is swapped at a time. What the swapped caller gets must
// be what it would get had the task never existed.
func TestAnotherGrantSeesNothingOfATask(t *testing.T) {
	binding := func(change func(*task.Binding)) func(*capability.HandoffGrant) {
		return func(g *capability.HandoffGrant) {
			chosen := g.Selection.(handofffixture.Selection)
			change(&chosen.Bound)
			g.Selection = chosen
		}
	}
	for name, swap := range map[string]func(*capability.HandoffGrant){
		"owner":  func(g *capability.HandoffGrant) { g.Origin.OwnerID = "other" },
		"policy": binding(func(b *task.Binding) { b.ConfigDigest = strings.Repeat("b", 64) }),
		"model":  binding(func(b *task.Binding) { b.Model = "other" }),
		"root":   binding(func(b *task.Binding) { b.Project.Path, b.Writer.Path = "/fixture/other", "/fixture/other" }),
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			id := e.created("op")
			e.Stop()
			swapped := e.Grant
			swap(&swapped)
			e = e.run(swapped)
			if rows := e.rows(); len(rows) != 0 {
				t.Fatal("rows", rows)
			}
			for _, asked := range []string{id, "t-000000000000000000000000"} {
				_, status := e.call(handofffixture.Allowed).Status(context.Background(), StatusQuery{TaskID: asked})
				_, result := e.call(handofffixture.Allowed).Result(context.Background(), ResultQuery{TaskID: asked, DispatchID: "op"})
				_, message := e.call(handofffixture.Allowed).Message(context.Background(), following(asked, "op", "steer"))
				_, next := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(asked, "op", "next")))
				_, stop := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(asked, "op", "stop"))
				for _, err := range []error{status, result, message, next, stop} {
					if err != task.ErrNotFound {
						t.Fatal(asked, "told apart", err)
					}
				}
			}
			for _, asked := range []string{"op", "never"} {
				if _, err := e.call(handofffixture.Allowed).Operation(context.Background(), OperationQuery{OperationID: asked}); err != task.ErrNotFound {
					t.Fatal(asked, err)
				}
			}
			if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op")); err == nil || e.Codex.Sent() != 1 {
				t.Fatal("the same operation ran twice", err)
			}
		})
	}
	// A journal belongs to one profile, so another one's grant opens nothing here.
	e := start(t)
	e.created("op")
	e.Grant.Origin.ProfileID = "other"
	if _, err := e.call(handofffixture.Allowed).List(context.Background(), ListQuery{}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

// A folder is bound by its path. The tasks in it are the owner's as before; only
// a change needs the binding they were started with.
func TestARenumberedVolumeKeepsItsTasks(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Stop()
	e = e.run(handofffixture.Renumbered(e.Grant))
	if rows := e.rows(); len(rows) != 1 || rows[0].TaskID != id {
		t.Fatal("the reboot hid the task", rows)
	}
	if again := e.created("op"); again != id || e.Codex.Sent() != 1 {
		t.Fatal("a repeat did not answer")
	}
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("second")); err != task.ErrBusy || e.Codex.Sent() != 1 {
		t.Fatal("the reboot freed the folder of a running task", err)
	}
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
	if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != task.ErrState || e.Codex.Sent() != 1 {
		t.Fatal("changed under another binding than it was started with", err)
	}
	e.Codex.End("op", task.Completed, "done")
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Completed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
	if out, err := e.call(handofffixture.Allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Text != "done" {
		t.Fatal(out, err)
	}
	e.created("second")
}

func TestReadOnlyListChecksEveryPageAndNeverDispatches(t *testing.T) {
	e := start(t)
	for i := range 3 {
		op := fmt.Sprintf("page-%d", i)
		id := e.created(op)
		e.Codex.End(op, task.Completed, "answer")
		e.status(id)
	}
	e.Grant.Control = false
	e = e.restart()
	ctx := context.Background()
	call := e.call(handofffixture.Allowed)
	var ids []string
	var cursor string
	for {
		out, err := call.List(ctx, ListQuery{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range out.Rows {
			ids = append(ids, row.TaskID)
		}
		cursor = out.Next
		if cursor == "" {
			break
		}
	}
	if len(ids) != 3 || ids[0] >= ids[1] || ids[1] >= ids[2] || e.Codex.Sent() != 3 || len(e.Clients) != 0 {
		t.Fatal(ids)
	}
}

// A turn that ended by itself while nobody looked still reads as running: the
// report of Codex is told beside that, and no stop is offered.
func TestATurnCodexReportedAsEndedIsNotOfferedAStop(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if err := e.Codex.Report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Completed}); err != nil {
		t.Fatal(err)
	}
	way := &handofffixture.OwnerWay{E: e.Engine}
	o := e.switchedOff().owner(way)
	rows, err := o.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].TaskID != id || rows[0].Lifecycle != task.Running || rows[0].Reported != task.Completed || rows[0].CanStop || way.Asked != 0 {
		t.Fatal(rows, err, way.Asked)
	}
}

type listed struct {
	repo.ProfileJournal
	rows []repo.ProfileTask
}

func (l listed) List(context.Context) ([]repo.ProfileTask, error) { return l.rows, nil }

func TestTheOwnersListPutsWorkFirstThenTheLastHeardOf(t *testing.T) {
	e := start(t)
	stored := func(n int, lifecycle task.Lifecycle, seen uint64) repo.ProfileTask {
		var found repo.ProfileTask
		found.Seen = seen
		found.Snapshot.Task = task.Task{ID: fmt.Sprintf("t-%024d", n), Binding: e.Grant.Selection.Binding(), Run: task.Run{Lifecycle: lifecycle}}
		found.Snapshot.Task.Admission.Binding.OwnerID = "owner"
		return found
	}
	rows := []repo.ProfileTask{stored(1, task.Completed, 0), stored(2, task.Completed, 10), stored(3, task.Running, 5),
		stored(4, task.Failed, 20), stored(5, task.Unknown, 0), stored(6, task.Completed, 0)}
	other, chat := stored(7, task.Running, 99), stored(8, task.Running, 99)
	other.Snapshot.Task.Admission.Binding.OwnerID = "another"
	chat.Snapshot.Task.Parent = task.Parent{ThreadID: "thread", TurnID: "turn"}
	ended := stored(9, task.Running, 15)
	ended.Reported = task.Completed
	// A report ends only the running turn it was made of: not a turn about to
	// start, though a message to the ended one may still be pending.
	reported := func(n int, lifecycle task.Lifecycle, seen uint64, pending task.Action) repo.ProfileTask {
		found := stored(n, lifecycle, seen)
		found.Reported, found.Pending, found.Snapshot.Pending = task.Completed, pending, "next"
		return found
	}
	rows = append(rows, other, chat, ended, reported(10, task.Completed, 1, task.Continue),
		reported(11, task.Running, 2, task.Resume), reported(12, task.Running, 16, task.Message))
	for n := range maxRows {
		rows = append(rows, stored(100+n, task.Completed, 1))
	}
	parts := e.parts
	parts.Journal = listed{rows: rows}
	o, err := newOwner(&parts, e, &handofffixture.OwnerWay{E: e.Engine})
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.List(context.Background())
	if err != nil || len(got) != maxRows {
		t.Fatal(len(got), err)
	}
	for place, n := range []int{3, 11, 10, 5, 4, 12, 9, 2, 100} {
		if want := fmt.Sprintf("t-%024d", n); got[place].TaskID != want {
			t.Fatal(place, got[place].TaskID, want)
		}
	}
	for place, want := range []task.Lifecycle{"", "", "", "", "", task.Completed, task.Completed} {
		if got[place].Reported != want {
			t.Fatal(place, got[place].TaskID, got[place].Reported)
		}
	}
}

func TestUnboundProjectDisclosesNothing(t *testing.T) {
	e := start(t)
	e.Project = nil
	if e.call(handofffixture.Allowed) != nil {
		t.Fatal("a slot without a project is served")
	}
}

// elsewhere starts a second engine over another folder, whose task is stored
// beside the first. It answers that engine and both task IDs.
func elsewhere(t *testing.T, ended bool) (e *engine, first, second string) {
	t.Helper()
	e = start(t)
	first = e.created("op")
	if ended {
		e.Codex.End("op", task.Completed, "done")
		e.status(first)
	}
	e.Stop()
	other := e.Grant
	chosen := other.Selection.(handofffixture.Selection)
	chosen.Bound.ProjectID = "another"
	chosen.Bound.Project = task.Root{Path: "/fixture/other", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/other/.git"}
	chosen.Bound.Writer = chosen.Bound.Project
	other.Selection = chosen
	e = e.run(other)
	effect := creating("second")
	effect.ProjectID = "another"
	out, err := e.call(handofffixture.Allowed).Create(context.Background(), effect)
	if err != nil {
		t.Fatal(err)
	}
	second = out.TaskID
	if ended {
		e.Codex.End("second", task.Completed, "done")
		e.status(second)
	}
	return e, first, second
}

func listedIDs(t *testing.T, e *engine) []string {
	t.Helper()
	var ids []string
	for _, row := range e.rows() {
		ids = append(ids, row.TaskID)
	}
	return ids
}

func TestEachRowIsReadUnderItsOwnBinding(t *testing.T) {
	e, first, second := elsewhere(t, true)
	w := e.Ways()
	ctx := context.Background()
	call := e.call(handofffixture.Allowed)
	if ids := listedIDs(t, e); len(ids) != 2 || w.Journals != 2 {
		t.Fatal(ids, w.Journals)
	}
	for _, refusal := range []error{task.ErrAgentWorkspace, task.ErrIdentity} {
		w.Refused["/fixture/project"] = refusal
		if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != second {
			t.Fatal(ids)
		}
		_, status := call.Status(ctx, StatusQuery{TaskID: first})
		_, result := call.Result(ctx, ResultQuery{TaskID: first, DispatchID: "op"})
		_, operation := call.Operation(ctx, OperationQuery{OperationID: "op"})
		if status != task.ErrNotFound || result != task.ErrNotFound || operation != task.ErrNotFound {
			t.Fatal(status, result, operation)
		}
		if out, err := call.Result(ctx, ResultQuery{TaskID: second, DispatchID: "second"}); err != nil || out.Text != "done" {
			t.Fatal(out, err)
		}
	}
	// A publication that cannot be asked is no refusal of one row.
	w.Refused["/fixture/project"] = task.ErrFullAccess
	if _, err := call.List(ctx, ListQuery{}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := call.Status(ctx, StatusQuery{TaskID: first}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

func TestAListAsksOnceForEachBindingAndKeepsTheRowsBesideAGoneFolder(t *testing.T) {
	e := start(t)
	for _, operation := range []string{"one", "two"} {
		e.created(operation)
		e.Codex.End(operation, task.Completed, "")
	}
	w := e.Ways()
	if ids := listedIDs(t, e); len(ids) != 2 || w.Journals != 1 {
		t.Fatal(ids, w.Journals)
	}
	e, _, second := elsewhere(t, true)
	w = e.Ways()
	w.Gone["/fixture/project"] = task.ErrIdentity
	if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != second {
		t.Fatal(ids)
	}
}

// stubbed is a journal with one row that no create of these tests could store.
type stubbed struct {
	repo.ProfileJournal
	row repo.Snapshot
}

func (s stubbed) List(context.Context) ([]repo.ProfileTask, error) {
	return []repo.ProfileTask{{Snapshot: s.row}}, nil
}
func (s stubbed) Read(context.Context, string) (*repo.Snapshot, error) { return &s.row, nil }

func TestARowThatIsNotOursIsNeverAskedAbout(t *testing.T) {
	for name, change := range map[string]func(*task.Task){
		"owner":    func(t *task.Task) { t.Admission.Binding.OwnerID = "another" },
		"chat":     func(t *task.Task) { t.Parent = task.Parent{ThreadID: "chat", TurnID: "turn"} },
		"provider": func(t *task.Task) { t.Binding.Provider = task.Claude },
	} {
		e := start(t)
		id := e.created("op")
		row, err := e.Store.Read(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		w := e.Ways()
		change(&row.Task)
		e.Records.ProfileJournal = stubbed{e.Records.ProfileJournal, *row}
		_, status := e.call(handofffixture.Allowed).Status(context.Background(), StatusQuery{TaskID: id})
		if rows := e.rows(); len(rows) != 0 || status != task.ErrNotFound || w.Journals != 0 || w.Looks() != 0 {
			t.Fatal(name, rows, status, w.Journals)
		}
	}
}

// A folder that is withdrawn between the look and the answer withholds it.
func TestAFolderWithdrawnDuringAReadWithholdsTheAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	e.Codex.Seen = func() { w.Gone["/fixture/project"] = task.ErrIdentity }
	if out, err := e.call(handofffixture.Allowed).Status(context.Background(), StatusQuery{TaskID: id}); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

// fencedJournal is a journal whose last write may or may not have arrived: what it
// does not find may still be there.
type fencedJournal struct{ repo.ProfileJournal }

func (fencedJournal) Fenced() bool { return true }
func (j fencedJournal) Read(ctx context.Context, id string) (*repo.Snapshot, error) {
	found, err := j.ProfileJournal.Read(ctx, id)
	if found == nil && err == nil {
		err = task.ErrUnknown
	}
	return found, err
}
func (j fencedJournal) Lookup(ctx context.Context, id string) (*repo.Operation, error) {
	found, err := j.ProfileJournal.Lookup(ctx, id)
	if found == nil && err == nil {
		err = task.ErrUnknown
	}
	return found, err
}

// reads are the reads of one row, each of the given task and operation.
func reads(e *engine, taskID, operationID string) map[string]error {
	ctx, call := context.Background(), e.call(handofffixture.Allowed)
	_, status := call.Status(ctx, StatusQuery{TaskID: taskID})
	_, evidence := call.Status(ctx, StatusQuery{TaskID: taskID, IncludeEvidence: true})
	_, result := call.Result(ctx, ResultQuery{TaskID: taskID, DispatchID: operationID})
	_, operation := call.Operation(ctx, OperationQuery{OperationID: operationID})
	return map[string]error{"status": status, "evidence": evidence, "result": result, "operation": operation}
}

const never = "t-000000000000000000000000"

// A row that is refused for itself, before a read or during it, answers as an ID
// that never was, also where the journal cannot say that there is none.
func TestARowRefusedForItselfAnswersAsOneThatNeverWas(t *testing.T) {
	for state, ended := range map[string]bool{"settled": true, "pending": false} {
		e := start(t)
		if !ended {
			e.Codex.Lost = "thread"
		}
		out, err := e.call(handofffixture.Allowed).Create(t.Context(), creating("op"))
		if err != nil {
			t.Fatal(err)
		}
		if ended {
			e.Codex.End("op", task.Completed, "done")
			e.status(out.TaskID)
		}
		w := e.Ways()
		journal := e.Records.ProfileJournal
		for _, fenced := range []bool{false, true} {
			want := task.ErrNotFound
			e.Records.ProfileJournal = journal
			if fenced {
				want, e.Records.ProfileJournal = task.ErrUnknown, fencedJournal{journal}
			}
			told := func(when, taskID, operationID string) {
				t.Helper()
				for read, err := range reads(e, taskID, operationID) {
					if err != want {
						t.Error(state, fenced, when, read, err)
					}
				}
			}
			e.Project = func(context.Context, publication.AgentProject) (bool, error) { return true, nil }
			told("never was", never, "never")
			for _, refusal := range []error{task.ErrIdentity, task.ErrAgentProject, task.ErrAgentWorkspace} {
				w.Gone["/fixture/project"] = refusal
				told("folder check "+refusal.Error(), out.TaskID, "op")
				delete(w.Gone, "/fixture/project")
				w.Refused["/fixture/project"] = refusal
				told("grant "+refusal.Error(), out.TaskID, "op")
				delete(w.Refused, "/fixture/project")
				// Withdrawn once the read has its grant.
				for read, ask := range map[string]func() error{
					"status": func() error {
						_, err := e.call(handofffixture.Allowed).Status(t.Context(), StatusQuery{TaskID: out.TaskID})
						return err
					},
					"result": func() error {
						_, err := e.call(handofffixture.Allowed).Result(t.Context(), ResultQuery{TaskID: out.TaskID, DispatchID: "op"})
						return err
					},
					"operation": func() error {
						_, err := e.call(handofffixture.Allowed).Operation(t.Context(), OperationQuery{OperationID: "op"})
						return err
					},
				} {
					checks := 0
					e.Project = func(context.Context, publication.AgentProject) (bool, error) {
						if checks++; checks > 1 {
							return false, refusal
						}
						return true, nil
					}
					if err := ask(); err != want {
						t.Error(state, fenced, "withdrawn during", refusal, read, err)
					}
				}
				e.Project = func(context.Context, publication.AgentProject) (bool, error) { return true, nil }
			}
			// What an authorised row answers is not changed by the fence.
			if _, err := e.call(handofffixture.Allowed).Status(t.Context(), StatusQuery{TaskID: out.TaskID}); err != nil {
				t.Error(state, fenced, "authorised", err)
			}
			// A publication that cannot be asked is not an ID that never was.
			w.Refused["/fixture/project"] = task.ErrUnavailable
			if _, err := e.call(handofffixture.Allowed).Status(t.Context(), StatusQuery{TaskID: out.TaskID}); err != task.ErrUnavailable {
				t.Error(state, fenced, "unavailable", err)
			}
			delete(w.Refused, "/fixture/project")
		}
	}
}

// Every grant whose rows a list speaks of is asked again at its end, also that of
// the row which only says that there is a next page.
func TestAListAsksAgainForTheRowThatSetsNext(t *testing.T) {
	for _, refusal := range []error{task.ErrIdentity, task.ErrAgentWorkspace} {
		e, first, second := elsewhere(t, true)
		e.Ways()
		next := map[string]string{first: "/fixture/project", second: "/fixture/other"}[max(first, second)]
		checks := 0
		e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
			if q.Root == next {
				if checks++; checks > 1 {
					return false, refusal
				}
			}
			return true, nil
		}
		if out, err := e.call(handofffixture.Allowed).List(t.Context(), ListQuery{Limit: 1}); out != nil || err != task.ErrUnavailable {
			t.Fatal(refusal, out, err)
		}
	}
}

// The origin of a reading grant is that of this lifetime, as of any other.
func TestAReadingGrantOfAnotherLifetimeTellsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Ways()
	e.Grant.Origin = codexdomain.ProfileOrigin{ProfileID: "other", BackendGeneration: "generation", OwnerID: "owner"}
	if _, err := e.call(handofffixture.Allowed).Status(context.Background(), StatusQuery{TaskID: id}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

// A folder that the participant may not read hides its own rows. For the saved
// route it is the only folder, so there is no handoff.
func TestAFolderTheParticipantMayNotReadHidesItsRowsAlone(t *testing.T) {
	e, first, second := elsewhere(t, true)
	e.Ways()
	e.Project = func(_ context.Context, project publication.AgentProject) (bool, error) {
		if project.Root == "/fixture/other" {
			return false, task.ErrAgentWorkspace
		}
		return true, nil
	}
	if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != first {
		t.Fatal(ids)
	}
	if _, err := e.call(handofffixture.Allowed).Status(context.Background(), StatusQuery{TaskID: second}); err != task.ErrNotFound {
		t.Fatal(err)
	}
}
