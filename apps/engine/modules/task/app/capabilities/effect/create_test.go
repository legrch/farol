package effect_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestACallThatIsGoneStoresNothing(t *testing.T) {
	e := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stored := e.Bytes()
	if out, err := e.call(handofffixture.Allowed).Create(ctx, creating("op")); err == nil || e.Codex.Sent() != 0 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(out, err)
	}
}

func TestCreateRepeatedAnswersTheStoredReceiptAlsoAfterARestart(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	if !regexp.MustCompile(`^t-[0-9a-f]{24}$`).MatchString(id) {
		t.Fatal(id)
	}
	for range 2 {
		stored := e.Bytes()
		if again := e.Created("op"); again != id || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal("a repeat did something", again)
		}
		other := creating("op")
		other.Message = "do other work"
		if _, err := e.call(handofffixture.Allowed).Create(context.Background(), other); !errors.Is(err, domain.ErrConflict) || e.Codex.Sent() != 1 {
			t.Fatal("other text under the same operation", err)
		}
		e = e.restart()
	}
}

// It is stored, and may run. A repeat that cannot be answered now, because Codex
// was replaced or its approval went, must not read as one that never was.
func TestARepeatOfAStoredChangeIsNeverToldAsRefused(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e.Codex.End("op", task.Completed, "")
	calls := []func() error{
		func() error {
			_, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
			return err
		},
		func() error {
			_, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "op", "next"))
			return err
		},
		func() error {
			_, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "next", "steer"))
			return err
		},
		func() error {
			_, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "next", "stop"))
			return err
		},
	}
	for n, call := range calls {
		if err := call(); err != nil {
			t.Fatal(n, err)
		}
	}
	another := e.Grant.Selection.(handofffixture.Selection)
	another.Bound.ModelAlias = "another"
	changes := map[string]func(){
		"identity":        func() { e.Recheck = domain.ErrIdentity },
		"unavailable":     func() { e.Recheck = domain.ErrUnavailable },
		"another binding": func() { e.Grant.Selection = another },
		"no control":      func() { e.Grant.Control = false },
		"no sight":        func() { e.Grant.See = false },
		"expired":         func() { e.Grant.ExpiresAt = e.Now() },
		"withdrawn":       func() { e.Published = domain.ErrUnavailable },
	}
	granted := e.Grant
	for n, repeat := range calls {
		for name, change := range changes {
			change()
			if err := repeat(); !errors.Is(err, domain.ErrUnknown) {
				t.Error(n, name, err)
			}
			e.Grant, e.Recheck, e.Published = granted, nil, nil
		}
		if err := repeat(); err != nil || e.Codex.Sent() != 4 {
			t.Error(n, err)
		}
	}
	// One that was never stored is refused all the same.
	for name, want := range map[string]error{
		"another binding": domain.ErrNotFound,
		"no control":      domain.ErrUnsupported,
		"expired":         domain.ErrUnavailable,
		"withdrawn":       domain.ErrUnavailable,
	} {
		changes[name]()
		if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "next", "new")); !errors.Is(err, want) {
			t.Error(name, err)
		}
		e.Grant, e.Published = granted, nil
	}
	if err := os.WriteFile(filepath.Join(e.Root.Path, "journal.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for n, repeat := range calls {
		if err := repeat(); !errors.Is(err, domain.ErrUnknown) {
			t.Error(n, "an unreadable journal", err)
		}
	}
}

func TestCreateOverAnUnreadableJournalIsUnknown(t *testing.T) {
	e := start(t)
	e.Created("op")
	if err := os.WriteFile(filepath.Join(e.Root.Path, "journal.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"op", "new"} {
		if out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating(operation)); !errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 1 {
			t.Fatal("an unreadable journal was taken for an empty one", out, err)
		}
	}
}

func TestCreateRefusesBeforeAnythingIsStored(t *testing.T) {
	var caller capabilityport.HandoffCaller
	for name, c := range map[string]struct {
		want   error
		change func(*engine, *capabilityport.HandoffCreation)
	}{
		"control":    {domain.ErrUnsupported, func(e *engine, _ *capabilityport.HandoffCreation) { e.Grant.Control = false }},
		"see":        {domain.ErrUnavailable, func(e *engine, _ *capabilityport.HandoffCreation) { e.Grant.See = false }},
		"expired":    {domain.ErrUnavailable, func(e *engine, _ *capabilityport.HandoffCreation) { e.Grant.ExpiresAt = e.Now() }},
		"generation": {domain.ErrUnavailable, func(e *engine, _ *capabilityport.HandoffCreation) { e.Grant.Origin.BackendGeneration = "other" }},
		"withdrawn":  {domain.ErrUnavailable, func(e *engine, _ *capabilityport.HandoffCreation) { e.Published = domain.ErrUnavailable }},
		"capability": {domain.ErrUnsupported, func(e *engine, _ *capabilityport.HandoffCreation) { e.Grant.Capabilities.Create = false }},
		"revision":   {domain.ErrRevision, func(e *engine, _ *capabilityport.HandoffCreation) { e.Revision = strings.Repeat("f", 40) }},
		"project":    {domain.ErrProjectChanged, func(_ *engine, c *capabilityport.HandoffCreation) { c.ProjectID = "other" }},
		"caller": {domain.ErrState, func(_ *engine, c *capabilityport.HandoffCreation) {
			caller = func(context.Context) error { return domain.ErrState }
		}},
		"no-caller": {domain.ErrUnavailable, func(*engine, *capabilityport.HandoffCreation) { caller = nil }},
		"long":      {domain.ErrInvalid, func(_ *engine, c *capabilityport.HandoffCreation) { c.Message = strings.Repeat("a", 8193) }},
		"blank":     {domain.ErrInvalid, func(_ *engine, c *capabilityport.HandoffCreation) { c.Message = " \n" }},
		"operation": {domain.ErrInvalid, func(_ *engine, c *capabilityport.HandoffCreation) { c.OperationID = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			stored, command := e.Bytes(), creating("op")
			caller = handofffixture.Allowed
			c.change(e, &command)
			if out, err := e.call(caller).Create(context.Background(), command); !errors.Is(err, c.want) || e.Codex.Sent() != 0 || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(out, err)
			}
		})
	}
}

// The caller is withdrawn between the stored intent and the write.
func TestCreateAsksTheCallerAtTheWriteBoundary(t *testing.T) {
	e := start(t)
	command := creating("op")
	caller := func(context.Context) error {
		if op, err := e.Store.FindOperation(context.Background(), "op"); err != nil || op != nil {
			return domain.ErrUnavailable
		}
		return nil
	}
	if out, err := e.call(caller).Create(context.Background(), command); !errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 0 {
		t.Fatal("a withdrawn caller reached Codex", out, err)
	}
}

// A lost create keeps the folder, whatever number its volume has now.
func TestALostCreateKeepsARenumberedFolder(t *testing.T) {
	e := start(t)
	e.Codex.Lost = "thread"
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op")); err != nil {
		t.Fatal(err)
	}
	e.Stop()
	e = e.run(handofffixture.Renumbered(e.Grant))
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("second")); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != 1 {
		t.Fatal(err)
	}
}

// The approval is renewed while the create waits. It is started under the new
// one, and told under it.
func TestCreateIsToldUnderTheGrantItWasSentWith(t *testing.T) {
	e := start(t)
	release, err := e.Served.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	lifetime := &waiting{
		Profile: e.Served.Profile,
		waits:   make(chan struct{}),
	}
	e.Served.Profile = lifetime
	go func() {
		out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
		if err == nil && out.Receipt.State != task.Known {
			err = domain.ErrState
		}
		done <- err
	}()
	<-lifetime.waits
	renewed := e.Grant.Selection.(handofffixture.Selection)
	renewed.Approval = "renewed"
	e.Grant.Selection = renewed
	release()
	if err := <-done; err != nil || e.Codex.Sent() != 1 {
		t.Fatal("a known start was not told", err)
	}
}

// waiting says when a change begins to wait for the turnstile.
type waiting struct {
	capabilityport.Profile
	waits chan struct{}
}

func (w *waiting) Hold(ctx context.Context) (func(), error) {
	close(w.waits)
	return w.Profile.Hold(ctx)
}

func TestCreateRechecksProjectBeforeEachProviderWrite(t *testing.T) {
	for _, afterThread := range []bool{false, true} {
		e := start(t)
		withdrawn := false
		e.Project = func(ctx context.Context, _ publication.AgentProject) (bool, error) {
			op, err := e.Store.FindOperation(ctx, "op")
			if op != nil && (!afterThread || op.Lineage.ThreadID != "") {
				withdrawn = true
			}
			return !withdrawn, err
		}
		out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
		if !errors.Is(err, domain.ErrUnknown) || out != nil || len(e.Codex.Order) != 0 || (e.Codex.Sent() == 1) != afterThread {
			t.Fatal(afterThread, out, err, e.Codex.Sent(), e.Codex.Order)
		}
	}
}

// second lists a project beside that of the saved route and answers the start of
// a task in it.
func (e *engine) second(operation string) capabilityport.HandoffCreation {
	bound := e.Grant.Selection.Binding()
	other := bound
	other.ProjectID, other.Project = "another", task.Root{
		Path:               "/fixture/other",
		Device:             "1",
		Inode:              "3",
		GitCommonDirectory: "/fixture/other/.git",
	}
	other.Writer = other.Project
	e.Listed = []publication.Candidate{handofffixture.Candidate(bound, 0, e.Grant.ExpiresAt), handofffixture.Candidate(other, 0, e.Grant.ExpiresAt)}
	command := creating(operation)
	command.ProjectID = handofffixture.ProjectID(other)
	return command
}

// refused requires that the start failed so and left nothing stored or sent.
func (e *engine) refused(command capabilityport.HandoffCreation, want error) {
	e.T.Helper()
	stored := e.Bytes()
	if out, err := e.call(handofffixture.Allowed).Create(context.Background(), command); out != nil || !errors.Is(err, want) || e.Codex.Sent() != 0 || string(stored) != string(e.Bytes()) {
		e.T.Fatal(out, err, e.Codex.Sent())
	}
}

func TestCreateStartsInTheListedProjectThatWasAsked(t *testing.T) {
	e := start(t)
	command := e.second("op")
	if out, err := e.call(handofffixture.Allowed).Create(context.Background(), command); err != nil || out.Receipt.State != task.Known || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
	sent := e.Codex.Dispatched[0].Binding
	if sent.ProjectID != "another" || sent.Writer.Path != "/fixture/other" || sent.Project.Path != "/fixture/other" {
		t.Fatal(sent)
	}
	op, err := e.Store.FindOperation(context.Background(), "op")
	if err != nil || op.Intent.Binding.ProjectID != "another" || e.Executes != 1 {
		t.Fatal(op, err, e.Executes)
	}
}

func TestCreateRefusesAProjectThatIsNotListed(t *testing.T) {
	for name, asked := range map[string]string{
		"an unknown ID": "p-0000",
		"the Codex ID":  "project",
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			command := creating("op")
			command.ProjectID = asked
			e.refused(command, domain.ErrProjectChanged)
			if e.Executes != 0 {
				t.Fatal("a grant without a project")
			}
		})
	}
}

// Codex is looked for before the turnstile, so a change inside does not wait for
// it.
func TestCreateLooksForTheProjectBeforeItTakesItsTurn(t *testing.T) {
	e := start(t)
	free := false
	e.Listing = func(ctx context.Context) {
		if release := e.Served.TryHold(ctx); release != nil {
			release()
			free = true
		}
	}
	if e.Created("op"); !free || e.Lists != 1 {
		t.Fatal(free, e.Lists)
	}
}

func TestCreateFailsUnderTheCodeOfWhatKeptTheProject(t *testing.T) {
	preparing := &domain.CodexFailure{Code: codex.AgentPreparing}
	for _, failed := range []error{preparing, domain.ErrFullAccess} {
		e := start(t)
		e.ListFail = failed
		e.refused(creating("op"), failed)
	}
}

// What changed between the list and the grant stores nothing.
func TestCreateStoresNothingWhereTheGroundMovedAfterTheList(t *testing.T) {
	for name, change := range map[string]func(*engine){
		"the publication was withdrawn": func(e *engine) { e.Listing = func(context.Context) { e.Published = domain.ErrUnavailable } },
		"the server was replaced":       func(e *engine) { e.Granting = domain.ErrIdentity },
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			change(e)
			e.refused(creating("op"), domain.ErrUnavailable)
		})
	}
}

// The publication is withdrawn once the thread is recorded: no turn is asked for.
func TestCreateStartsNoTurnOnceThePublicationIsWithdrawn(t *testing.T) {
	e := start(t)
	e.Codex.Threaded = func() { e.Published = domain.ErrUnavailable }
	out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
	if !errors.Is(err, domain.ErrUnknown) || out != nil || e.Codex.Sent() != 1 || len(e.Codex.Order) != 0 {
		t.Fatal(out, err, e.Codex.Sent(), e.Codex.Order)
	}
}

func TestCreateKeepsOneWorkerInAListedFolder(t *testing.T) {
	e := start(t)
	first := e.second("first")
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	again := first
	again.OperationID = "again"
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), again); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != 1 {
		t.Fatal(err, e.Codex.Sent())
	}
}

// The look outlives the execution part of the call; the rest of it stays to
// answer in.
func TestCreateStoresNothingOnceTheLookOutlivesItsBudget(t *testing.T) {
	e := start(t)
	budgeted, err := handofffixture.Deadlines().Effect(context.Background(), strconv.FormatInt(time.Now().Add(2100*time.Millisecond).UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := budgeted.Context, budgeted.Cancel
	defer cancel()
	e.Listing = func(look context.Context) { <-look.Done() }
	stored := e.Bytes()
	out, err := e.call(handofffixture.Allowed).Create(ctx, creating("op"))
	if out != nil || !errors.Is(err, domain.ErrUnavailable) || ctx.Err() != nil || e.Codex.Sent() != 0 || e.Executes != 0 || string(stored) != string(e.Bytes()) {
		t.Fatal(out, err, ctx.Err())
	}
}

// A stored start is only replayed: it looks for no project, is told under the
// Codex ID it was stored with too, and conflicts with any other.
func TestCreateAnswersAStoredStartWithoutALook(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	for _, project := range []string{creating("op").ProjectID, "project"} {
		again := creating("op")
		again.ProjectID = project
		if out, err := e.call(handofffixture.Allowed).Create(context.Background(), again); err != nil || out.TaskID != id {
			t.Fatal(project, out, err)
		}
	}
	reworded := creating("op")
	reworded.Message = "do other work"
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), reworded); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	other := creating("op")
	other.ProjectID = "another"
	if _, err := e.call(handofffixture.Allowed).Create(context.Background(), other); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if e.Lists != 1 || e.Codex.Sent() != 1 {
		t.Fatal(e.Lists, e.Codex.Sent())
	}
}

// An earlier Farol started it over the saved route, in a linked worktree that no
// agent's look accepts. The route still covers it, so its receipt is answered.
func TestAStoredStartIsAnsweredOverTheRouteThatStillCoversIt(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e = e.restart()
	ways, executes := e.Ways(), e.Executes
	e.Published = nil
	ways.Missing = func(task.Binding) error { return domain.ErrIdentity }
	again := creating("op")
	again.ProjectID = "project"
	out, err := e.call(handofffixture.Allowed).Create(context.Background(), again)
	if err != nil || out.TaskID != id || e.Codex.Sent() != 1 || e.Executes != executes || ways.Looks() != 0 {
		t.Fatal(out, err, e.Codex.Sent(), e.Executes, ways.Looks())
	}
}

// Its Codex is gone: the start may have run, so it is never told as refused.
func TestAStoredStartWhoseCodexIsGoneAnswersUnknown(t *testing.T) {
	e := start(t)
	e.Created("op")
	e.Ways().Missing = func(task.Binding) error { return &domain.CodexFailure{Code: codex.DaemonUnavailable} }
	e.Grant.Control = false // The saved route covers nothing now.
	out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
	var failed *domain.CodexFailure
	if out != nil || !errors.Is(err, domain.ErrUnknown) || errors.As(err, &failed) || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
}
