package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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
		page, err := e.call(handofffixture.Allowed).ListHandoffs(context.Background(), ListHandoffsQuery{
			Limit:  2,
			Cursor: cursor,
		})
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
		if _, err := e.call(handofffixture.Allowed).ListHandoffs(context.Background(), ListHandoffsQuery{Limit: limit}); !errors.Is(err, domain.ErrInvalid) {
			t.Fatal(limit, err)
		}
	}
}

// One part of the grant is swapped at a time. What the swapped caller gets must
// be what it would get had the task never existed.
func TestAnotherGrantSeesNothingOfATask(t *testing.T) {
	binding := func(change func(*task.Binding)) func(*capabilityport.HandoffGrant) {
		return func(g *capabilityport.HandoffGrant) {
			chosen := g.Selection.(handofffixture.Selection)
			change(&chosen.Bound)
			g.Selection = chosen
		}
	}
	for name, swap := range map[string]func(*capabilityport.HandoffGrant){
		"owner":  func(g *capabilityport.HandoffGrant) { g.Origin.OwnerID = "other" },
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
				_, status := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{TaskID: asked})
				_, result := e.call(handofffixture.Allowed).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
					TaskID:     asked,
					DispatchID: "op",
				})
				_, message := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(asked, "op", "steer"))
				_, next := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(asked, "op", "next")))
				_, stop := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(asked, "op", "stop"))
				for _, err := range []error{status, result, message, next, stop} {
					if err != domain.ErrNotFound {
						t.Fatal(asked, "told apart", err)
					}
				}
			}
			for _, asked := range []string{"op", "never"} {
				if _, err := e.call(handofffixture.Allowed).ReadOperation(context.Background(), ReadOperationQuery{OperationID: asked}); err != domain.ErrNotFound {
					t.Fatal(asked, err)
				}
			}
			if _, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op")); err == nil || e.Codex.Sent() != 1 {
				t.Fatal("the same operation ran twice", err)
			}
		})
	}
	// A journal belongs to one profile, so another one's grant opens nothing here.
	e := start(t)
	e.created("op")
	e.Grant.Origin.ProfileID = "other"
	if _, err := e.call(handofffixture.Allowed).ListHandoffs(context.Background(), ListHandoffsQuery{}); err != domain.ErrUnavailable {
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
	if _, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("second")); err != domain.ErrBusy || e.Codex.Sent() != 1 {
		t.Fatal("the reboot freed the folder of a running task", err)
	}
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
	if _, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != domain.ErrState || e.Codex.Sent() != 1 {
		t.Fatal("changed under another binding than it was started with", err)
	}
	e.Codex.End("op", task.Completed, "done")
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Completed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
	if out, err := e.call(handofffixture.Allowed).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err != nil || out.Text != "done" {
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
		out, err := call.ListHandoffs(ctx, ListHandoffsQuery{
			Cursor: cursor,
			Limit:  2,
		})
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
	chosen.Bound.Project = task.Root{
		Path:               "/fixture/other",
		Device:             "1",
		Inode:              "3",
		GitCommonDirectory: "/fixture/other/.git",
	}
	chosen.Bound.Writer = chosen.Bound.Project
	other.Selection = chosen
	e = e.run(other)
	effect := creating("second")
	effect.ProjectID = handofffixture.ProjectID(chosen.Bound)
	out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), effect)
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
	for _, refusal := range []error{domain.ErrAgentWorkspace, domain.ErrIdentity} {
		w.Refused["/fixture/project"] = refusal
		if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != second {
			t.Fatal(ids)
		}
		_, status := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: first})
		_, result := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
			TaskID:     first,
			DispatchID: "op",
		})
		_, operation := call.ReadOperation(ctx, ReadOperationQuery{OperationID: "op"})
		if status != domain.ErrNotFound || result != domain.ErrNotFound || operation != domain.ErrNotFound {
			t.Fatal(status, result, operation)
		}
		if out, err := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
			TaskID:     second,
			DispatchID: "second",
		}); err != nil || out.Text != "done" {
			t.Fatal(out, err)
		}
	}
	// A publication that cannot be asked is no refusal of one row.
	w.Refused["/fixture/project"] = domain.ErrFullAccess
	if _, err := call.ListHandoffs(ctx, ListHandoffsQuery{}); err != domain.ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: first}); err != domain.ErrUnavailable {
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
	w.Gone["/fixture/project"] = domain.ErrIdentity
	if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != second {
		t.Fatal(ids)
	}
}

// stubbed is a journal with one row that no create of these tests could store.
type stubbed struct {
	capabilityport.ProfileJournal
	row repoport.Snapshot
}

func (s stubbed) List(context.Context) ([]repoport.ProfileTask, error) {
	return []repoport.ProfileTask{{Snapshot: s.row}}, nil
}

func (s stubbed) FindTask(context.Context, string) (*repoport.Snapshot, error) {
	return &s.row, nil
}

func TestARowThatIsNotOursIsNeverAskedAbout(t *testing.T) {
	for name, change := range map[string]func(*task.Stored){
		"owner": func(v *task.Stored) { v.Admission.Binding.OwnerID = "another" },
		"chat": func(v *task.Stored) {
			v.Parent = task.Parent{
				ThreadID: "chat",
				TurnID:   "turn",
			}
		},
		"provider": func(v *task.Stored) {
			v.Binding.Provider = task.Claude
			v.Run.Reference = task.Reference{
				SessionID:    "session",
				InvocationID: "invocation",
			}
		},
	} {
		e := start(t)
		id := e.created("op")
		row, err := e.Store.FindTask(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		w := e.Ways()
		row.Task = revised(t, row.Task, change)
		e.Records.ProfileJournal = stubbed{e.Records.ProfileJournal, *row}
		_, status := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{TaskID: id})
		if rows := e.rows(); len(rows) != 0 || status != domain.ErrNotFound || w.Journals != 0 || w.Looks() != 0 {
			t.Fatal(name, rows, status, w.Journals)
		}
	}
}

// A folder that is withdrawn between the look and the answer withholds it.
func TestAFolderWithdrawnDuringAReadWithholdsTheAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	e.Codex.Seen = func() { w.Gone["/fixture/project"] = domain.ErrIdentity }
	if out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{TaskID: id}); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

// fencedJournal is a journal whose last write may or may not have arrived: what it
// does not find may still be there.
type fencedJournal struct {
	capabilityport.ProfileJournal
}

func (fencedJournal) Fenced() bool { return true }
func (j fencedJournal) FindTask(ctx context.Context, id string) (*repoport.Snapshot, error) {
	found, err := j.ProfileJournal.FindTask(ctx, id)
	if found == nil && err == nil {
		err = domain.ErrUnknown
	}
	return found, err
}
func (j fencedJournal) FindOperation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	found, err := j.ProfileJournal.FindOperation(ctx, id)
	if found == nil && err == nil {
		err = domain.ErrUnknown
	}
	return found, err
}

// reads are the reads of one row, each of the given task and operation.
func reads(e *engine, taskID, operationID string) map[string]error {
	ctx, call := context.Background(), e.call(handofffixture.Allowed)
	_, status := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: taskID})
	_, evidence := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{
		TaskID:          taskID,
		IncludeEvidence: true,
	})
	_, result := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
		TaskID:     taskID,
		DispatchID: operationID,
	})
	_, operation := call.ReadOperation(ctx, ReadOperationQuery{OperationID: operationID})
	return map[string]error{
		"status":    status,
		"evidence":  evidence,
		"result":    result,
		"operation": operation,
	}
}

const never = "t-000000000000000000000000"

// A row that is refused for itself, before a read or during it, answers as an ID
// that never was, also where the journal cannot say that there is none.
func TestARowRefusedForItselfAnswersAsOneThatNeverWas(t *testing.T) {
	for state, ended := range map[string]bool{
		"settled": true,
		"pending": false,
	} {
		e := start(t)
		if !ended {
			e.Codex.Lost = "thread"
		}
		out, err := e.call(handofffixture.Allowed).CreateHandoff(t.Context(), creating("op"))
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
			want := domain.ErrNotFound
			e.Records.ProfileJournal = journal
			if fenced {
				want, e.Records.ProfileJournal = domain.ErrUnknown, fencedJournal{journal}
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
			for _, refusal := range []error{domain.ErrIdentity, domain.ErrAgentProject, domain.ErrAgentWorkspace} {
				w.Gone["/fixture/project"] = refusal
				told("folder check "+refusal.Error(), out.TaskID, "op")
				delete(w.Gone, "/fixture/project")
				w.Refused["/fixture/project"] = refusal
				told("grant "+refusal.Error(), out.TaskID, "op")
				delete(w.Refused, "/fixture/project")
				// Withdrawn once the read has its grant.
				for read, ask := range map[string]func() error{
					"status": func() error {
						_, err := e.call(handofffixture.Allowed).ReadHandoffStatus(t.Context(), ReadHandoffStatusCommand{TaskID: out.TaskID})
						return err
					},
					"result": func() error {
						_, err := e.call(handofffixture.Allowed).ReadHandoffResult(t.Context(), ReadHandoffResultCommand{
							TaskID:     out.TaskID,
							DispatchID: "op",
						})
						return err
					},
					"operation": func() error {
						_, err := e.call(handofffixture.Allowed).ReadOperation(t.Context(), ReadOperationQuery{OperationID: "op"})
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
			if _, err := e.call(handofffixture.Allowed).ReadHandoffStatus(t.Context(), ReadHandoffStatusCommand{TaskID: out.TaskID}); err != nil {
				t.Error(state, fenced, "authorised", err)
			}
			// A publication that cannot be asked is not an ID that never was.
			w.Refused["/fixture/project"] = domain.ErrUnavailable
			if _, err := e.call(handofffixture.Allowed).ReadHandoffStatus(t.Context(), ReadHandoffStatusCommand{TaskID: out.TaskID}); err != domain.ErrUnavailable {
				t.Error(state, fenced, "unavailable", err)
			}
			delete(w.Refused, "/fixture/project")
		}
	}
}

// Every grant whose rows a list speaks of is asked again at its end, also that of
// the row which only says that there is a next page.
func TestAListAsksAgainForTheRowThatSetsNext(t *testing.T) {
	for _, refusal := range []error{domain.ErrIdentity, domain.ErrAgentWorkspace} {
		e, first, second := elsewhere(t, true)
		e.Ways()
		next := map[string]string{
			first:  "/fixture/project",
			second: "/fixture/other",
		}[max(first, second)]
		checks := 0
		e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
			if q.Root == next {
				if checks++; checks > 1 {
					return false, refusal
				}
			}
			return true, nil
		}
		if out, err := e.call(handofffixture.Allowed).ListHandoffs(t.Context(), ListHandoffsQuery{Limit: 1}); out != nil || err != domain.ErrUnavailable {
			t.Fatal(refusal, out, err)
		}
	}
}

// The origin of a reading grant is that of this lifetime, as of any other.
func TestAReadingGrantOfAnotherLifetimeTellsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Ways()
	e.Grant.Origin = codex.ProfileOrigin{
		ProfileID:         "other",
		BackendGeneration: "generation",
		OwnerID:           "owner",
	}
	if _, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{TaskID: id}); err != domain.ErrUnavailable {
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
			return false, domain.ErrAgentWorkspace
		}
		return true, nil
	}
	if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != first {
		t.Fatal(ids)
	}
	if _, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{TaskID: second}); err != domain.ErrNotFound {
		t.Fatal(err)
	}
}

func restored(t *testing.T, s task.Stored) task.Task {
	t.Helper()
	v, err := task.Rehydrate(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// revised is the task with some of its parts stored differently.
func revised(t *testing.T, v task.Task, change func(*task.Stored)) task.Task {
	t.Helper()
	s := task.Stored{
		Admission: v.Admission(),
		ID:        v.ID(),
		Binding:   v.Binding(),
		Parent:    v.Parent(),
		Run:       v.Run(),
	}
	change(&s)
	return restored(t, s)
}
