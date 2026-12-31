package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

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
