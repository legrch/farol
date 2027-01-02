//go:build darwin || linux

package continuity_test

// A launch composed as boot composes it: the context store and the execution
// fence of one state directory, the registry of the live tasks over them, and
// the connector's own start gate over what the recovery concluded.

import (
	"context"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	continuitycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/continuity"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	chatcontinuitypeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	sessionrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computercontinuitypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/continuity"
	"github.com/legrch/farol/tests/support/launchroot"
	"github.com/legrch/farol/tests/support/retained"
)

// The names an earlier version stored a task's context under, written out: a
// product that asks by other ones finds nothing of an old profile.
const (
	openTask   = "0199c0de-0000-7000-8000-00000000f101"
	closedTask = "0199c0de-0000-7000-8000-00000000f102"
)

func stored(task string) session.Binding {
	return session.Binding{
		OwnerID:           "owner-desktop",
		TaskID:            task,
		HostThreadID:      task,
		SessionID:         task,
		ProviderProfileID: "profile-isolated-farol",
		ModelID:           "chatgpt",
		Mode:              "chatgpt",
	}
}

// made answers the identities of the tasks a case admits, in order.
type made struct {
	ids []string
}

func (m *made) NewID() (string, error) {
	next := m.ids[0]
	m.ids = m.ids[1:]
	return next, nil
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

type launched struct {
	root     string
	contexts *continuitycap.Capability
	tasks    *registrysvc.Service
}

// boot starts a launch over root. fences replaces the launch root's fence.
func boot(t *testing.T, root string, fences func(string) (clientport.ContextFences, error)) launched {
	t.Helper()
	contexts, err := container.Contexts(func(build func(string) error) error { return build(root) }, fences)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := registryrepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := leaseclient.NewAdmission(root, "build")
	if err != nil {
		t.Fatal(err)
	}
	ids := &made{[]string{openTask, "session-1", "turn-1", closedTask, "session-2", "turn-2"}}
	tasks := registrysvc.New(registrysvc.Deps{
		Setup:      taskSetup{},
		Repository: repository,
		Lease:      admission,
		Now:        wallClock{}.Now,
		IDs:        ids,
		Log:        log.New(io.Discard, "", 0),
		Gate:       &sync.Mutex{},
		Contexts:   contexts,
	})
	l := launched{root, contexts, tasks}
	t.Cleanup(func() { l.end(t) })
	return l
}

func (l launched) end(t *testing.T) {
	t.Helper()
	if err := l.tasks.SealContexts(ctx, registrysvc.SealContextsCommand{}); err != nil {
		t.Error(err)
	}
	if err := l.tasks.Close(ctx, registrysvc.CloseCommand{}); err != nil {
		t.Error(err)
	}
}

// admit opens the registry and adds the tasks of the case.
func (l launched) admit(t *testing.T, tasks int) {
	t.Helper()
	if _, err := l.tasks.Open(ctx, registrysvc.OpenCommand{}); err != nil {
		t.Fatal(err)
	}
	for range tasks {
		if _, err := l.tasks.Admit(ctx, registrysvc.AdmitCommand{}); err != nil {
			t.Fatal(err)
		}
	}
}

// ran is a launch before the one of the case, which left the tasks in the file.
func ran(t *testing.T, root string, tasks int) {
	t.Helper()
	l := boot(t, root, launchroot.Fences)
	l.admit(t, tasks)
	l.end(t)
}

func (l launched) recover(t *testing.T) registrysvc.State {
	t.Helper()
	got, err := l.tasks.RecoverContexts(ctx, registrysvc.RecoverContextsCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return got.State
}

// gate is what the recovery concluded, and what a connector start answers over
// it.
func (l launched) gate() (connector.FenceRecovery, error) {
	fence := computercontinuitypeer.New(chatcontinuitypeer.New(l.contexts)).Fence()
	refused := connector.AdmitStart(connector.Settings{}, connector.StartGate{
		OriginalStopClear: true,
		Fence:             fence,
	})
	if fence == nil {
		return connector.FenceRecovery{}, refused
	}
	return *fence, refused
}

func (l launched) concluded(t *testing.T, want connector.FenceRecovery, admitted bool) {
	t.Helper()
	got, refused := l.gate()
	if got != want || (refused == nil) != admitted {
		t.Fatalf("%+v, the start answers %v", got, refused)
	}
}

func state(t *testing.T) string {
	t.Helper()
	// The fence takes only a root without a symbolic link.
	root, err := filepath.EvalSymlinks(private(t))
	if err != nil {
		t.Fatal(err)
	}
	// The launch root, which a start of the product makes.
	if err := os.MkdirAll(filepath.Join(root, "secure-mcp-connector", "computer-authority"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

const storeName = "context-continuity"

// tree is every file and directory of the context store with its content.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(filepath.Join(root, storeName), func(path string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || entry.IsDir() {
			found[path] = "directory"
			return err
		}
		content, err := os.ReadFile(path)
		info, statErr := entry.Info()
		if statErr != nil {
			return statErr
		}
		found[path] = string(content) + info.ModTime().String()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// contextStore is the store where the product looks for it.
func contextStore(t *testing.T, root string) *sessionrepo.Repo {
	t.Helper()
	opened, err := sessionrepo.New(filepath.Join(root, storeName), sessionrepo.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return opened
}

// settled stores the session of a task that owes nothing.
func settled(t *testing.T, root, task string) {
	t.Helper()
	if err := contextStore(t, root).Save(ctx, repoport.ContextSaveParams{
		Next:  session.New(stored(task)),
		Grant: nil,
	}); err != nil {
		t.Fatal(err)
	}
}

// sent stores a task whose summary may still be running, and raises its fence
// where asked.
func sent(t *testing.T, root, task string, fenced bool) {
	t.Helper()
	settled(t, root, task)
	attempt := session.Attempt{
		OperationID:    "operation-" + task,
		Binding:        stored(task),
		Source:         session.CanonicalHistory,
		SourceBoundary: "boundary",
		Phase:          session.PossibleSend,
	}
	path := sessionrepo.Keyed(sessionrepo.Layout{Root: filepath.Join(root, storeName)}.Attempts(attempt.Binding), attempt.OperationID)
	if err := retained.Write(path, retained.Attempt(attempt)); err != nil {
		t.Fatal(err)
	}
	if fenced {
		raise(t, root, "operation-"+task, task)
	}
}

func raise(t *testing.T, root, operation, task string) {
	t.Helper()
	fences, err := launchroot.Fences(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := fences.Raise(ctx, clientport.RaiseParams{
		OperationID: operation,
		TaskID:      task,
	}); err != nil {
		t.Fatal(err)
	}
}

// records names the fence records that stand.
func records(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "secure-mcp-connector", "computer-authority", "execution-fence"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".json" {
			names = append(names, entry.Name())
		}
	}
	return names
}

var (
	untouched = connector.FenceRecovery{Status: "untouched"}
	follows   = connector.FenceRecovery{Status: "reconciled"}
	active    = conversation.ContextSummary{
		Presence: conversation.Reported,
		Epoch:    1,
		Phase:    session.Active,
	}
)

func shows(t *testing.T, got registrysvc.State, task string, want conversation.ContextSummary) {
	t.Helper()
	for _, held := range got.Tasks {
		if held.ID == task {
			if held.Context != want {
				t.Fatalf("%s shows %+v", task, held.Context)
			}
			return
		}
	}
	t.Fatal("no task", task)
}

func TestWithoutAFenceRecordTheStoreIsLeftAndTheConnectorMayStart(t *testing.T) {
	for _, laid := range []bool{true, false} {
		root := state(t)
		if laid {
			settled(t, root, openTask)
			settled(t, root, closedTask)
		}
		before := tree(t, root)
		l := boot(t, root, launchroot.Fences)
		l.admit(t, 1)
		if _, refused := l.gate(); refused != domain.ErrConnectorFence {
			t.Fatal("admitted before the recovery", refused)
		}
		shows(t, l.recover(t), openTask, conversation.ContextSummary{})
		l.concluded(t, untouched, true)
		if after := tree(t, root); !maps.Equal(before, after) || !laid && len(after) != 0 {
			t.Fatal("the store changed", after)
		}
	}
}

func TestARecordTheStoreProvesOverIsLoweredAndTheTaskShowsItsContext(t *testing.T) {
	root := state(t)
	settled(t, root, openTask)
	raise(t, root, "operation", openTask)
	l := boot(t, root, launchroot.Fences)
	l.admit(t, 1)
	shows(t, l.recover(t), openTask, active)
	l.concluded(t, follows, true)
	if left := records(t, root); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestARecordThatMayStillRunStays(t *testing.T) {
	root := state(t)
	sent(t, root, openTask, true)
	before := records(t, root)
	l := boot(t, root, launchroot.Fences)
	l.admit(t, 1)
	shows(t, l.recover(t), openTask, active)
	// The connector may start; its calls meet the record.
	l.concluded(t, follows, true)
	if after := records(t, root); len(before) != 1 || !slices.Equal(before, after) {
		t.Fatal(before, after)
	}
}

// failing is the launch root's fence that cannot be reconciled, and with deaf
// takes no sentinel either.
type failing struct {
	clientport.ContextFences
	deaf bool
}

func (failing) Reconcile(context.Context, []clientport.FencedSummary) error { return os.ErrPermission }

func (f failing) Raise(ctx context.Context, params clientport.RaiseParams) error {
	if f.deaf {
		return os.ErrPermission
	}
	return f.ContextFences.Raise(ctx, clientport.RaiseParams{
		OperationID: params.OperationID,
		TaskID:      params.TaskID,
	})
}

func unreconcilable(deaf bool) func(string) (clientport.ContextFences, error) {
	return func(root string) (clientport.ContextFences, error) {
		fences, err := launchroot.Fences(root)
		return failing{fences, deaf}, err
	}
}

// broken replaces what is at path with a file that holds no record.
func broken(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// sessions are the files that hold the tasks' sessions.
func sessions(t *testing.T, root string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(root, storeName, "tasks", "*", "session.json"))
	if err != nil || len(found) == 0 {
		t.Fatal("no session", err)
	}
	return found
}

func TestWhatCannotBeReadOrReconciledIsConcludedAsItWas(t *testing.T) {
	for name, one := range map[string]struct {
		damage   func(*testing.T, string)
		fences   func(string) (clientport.ContextFences, error)
		want     connector.FenceRecovery
		admitted bool
	}{
		"store unreadable": {func(t *testing.T, root string) { broken(t, filepath.Join(root, storeName, "tasks")) },
			launchroot.Fences, connector.FenceRecovery{
				Status: "kept",
				Code:   "CONTEXT_STORE_UNREADABLE",
			}, true},
		"one task unreadable": {func(t *testing.T, root string) { broken(t, sessions(t, root)[0]) },
			launchroot.Fences, connector.FenceRecovery{
				Status: "kept",
				Code:   "CONTEXT_TASK_UNREADABLE",
			}, true},
		"sentinel raised": {func(*testing.T, string) {}, unreconcilable(false),
			connector.FenceRecovery{
				Status: "kept",
				Code:   "EXECUTION_FENCE_UNRECONCILED",
				Held:   true,
			}, true},
		"sentinel not raised": {func(*testing.T, string) {}, unreconcilable(true),
			connector.FenceRecovery{
				Status: "kept",
				Code:   "EXECUTION_FENCE_UNRECONCILED",
			}, false},
	} {
		t.Run(name, func(t *testing.T) {
			root := state(t)
			sent(t, root, openTask, true)
			one.damage(t, root)
			l := boot(t, root, one.fences)
			l.admit(t, 1)
			l.recover(t)
			l.concluded(t, one.want, one.admitted)
			if len(records(t, root)) == 0 {
				t.Fatal("a fence was lowered")
			}
		})
	}
}

func TestAnUnreadableRegistrySweepsNothing(t *testing.T) {
	root := state(t)
	sent(t, root, openTask, true)
	settled(t, root, closedTask)
	if err := os.MkdirAll(filepath.Join(root, "live-tasks"), 0o700); err != nil {
		t.Fatal(err)
	}
	names, err := filepath.Glob(filepath.Join(root, "live-tasks", "*"))
	if err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	broken(t, filepath.Join(root, "live-tasks", "live-tasks.json"))
	l := boot(t, root, launchroot.Fences)
	if _, err := l.tasks.Open(ctx, registrysvc.OpenCommand{}); err == nil {
		t.Fatal("the registry opened")
	}
	// The recovery concludes and answers no state.
	if _, err := l.tasks.RecoverContexts(ctx, registrysvc.RecoverContextsCommand{}); err != registrysvc.ErrUnavailable {
		t.Fatal(err)
	}
	l.concluded(t, follows, true)
	if got := sessions(t, root); len(got) != 2 {
		t.Fatal("swept", got)
	}
}

func TestWhatAClosedTaskLeftIsSweptOnlyByARegistryThatWasRead(t *testing.T) {
	// A registry never written may stand for a lost one, also once this launch
	// has added a task to it.
	for name, c := range map[string]struct {
		before int
		added  int
		left   int
	}{
		"never written":          {0, 0, 2},
		"written by this launch": {0, 1, 2},
		"read":                   {1, 0, 1},
	} {
		root := state(t)
		settled(t, root, openTask)
		settled(t, root, closedTask)
		raise(t, root, "operation", openTask)
		if c.before > 0 {
			ran(t, root, c.before)
		}
		l := boot(t, root, launchroot.Fences)
		l.admit(t, c.added)
		l.recover(t)
		if got := sessions(t, root); len(got) != c.left {
			t.Fatal(name, got)
		}
	}
}

// The one record that stands is of a task that is gone, and the summary that may
// still run has none. Wherever the first launch ends, the second must still find
// a record, or it would leave the store unread and that summary without a fence.
func TestTheLastRecordOutlivesALaunchThatRaisedNothing(t *testing.T) {
	for name, first := range map[string]func(*testing.T, string){
		"its context was swept": func(t *testing.T, root string) {
			l := boot(t, root, unreconcilable(true))
			l.admit(t, 0)
			l.recover(t)
			l.concluded(t, connector.FenceRecovery{
				Status: "kept",
				Code:   "EXECUTION_FENCE_UNRECONCILED",
			}, false)
			l.end(t)
		},
		"its context was removed": func(t *testing.T, root string) {
			l := boot(t, root, launchroot.Fences)
			l.admit(t, 0)
			if gone, err := l.delete(t, closedTask); err != nil || !gone {
				t.Fatal(gone, err)
			}
			l.end(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := state(t)
			sent(t, root, openTask, false)
			settled(t, root, closedTask)
			raise(t, root, "operation", closedTask)
			ran(t, root, 1)
			before := records(t, root)
			first(t, root)
			if after := records(t, root); len(before) != 1 || !slices.Equal(before, after) || len(sessions(t, root)) != 1 {
				t.Fatal("the first launch left", after, sessions(t, root))
			}
			l := boot(t, root, launchroot.Fences)
			l.admit(t, 0)
			l.recover(t)
			l.concluded(t, follows, true)
			if after := records(t, root); len(after) != 1 || slices.Equal(before, after) {
				t.Fatal("the summary has no fence", after)
			}
		})
	}
}

// The same loss after a start that could not read everything and so raised
// nothing: the owner then closes the task of the one record that stands.
func TestTheLastRecordOutlivesAClosedTaskWhereTheStoreWasNotRead(t *testing.T) {
	for name, c := range map[string]struct {
		file string
		code string
	}{
		"a session": {"session.json", "CONTEXT_TASK_UNREADABLE"},
		"a request": {filepath.Join("summary-attempts", "*"), "CONTEXT_STORE_UNREADABLE"},
	} {
		t.Run(name, func(t *testing.T) {
			root := state(t)
			sent(t, root, openTask, false)
			found, err := filepath.Glob(filepath.Join(root, storeName, "tasks", "*", c.file))
			if err != nil || len(found) != 1 {
				t.Fatal(found, err)
			}
			settled(t, root, closedTask)
			raise(t, root, "operation", closedTask)
			ran(t, root, 1)
			whole, err := os.ReadFile(found[0])
			if err != nil {
				t.Fatal(err)
			}
			before := records(t, root)

			broken(t, found[0])
			l := boot(t, root, launchroot.Fences)
			l.admit(t, 0)
			l.recover(t)
			l.concluded(t, connector.FenceRecovery{
				Status: "kept",
				Code:   c.code,
			}, true)
			if _, err := l.delete(t, closedTask); err != nil {
				t.Fatal(err)
			}
			l.end(t)
			if after := records(t, root); len(before) != 1 || !slices.Equal(before, after) {
				t.Fatal("the last record went", after)
			}

			if err := os.WriteFile(found[0], whole, 0o600); err != nil {
				t.Fatal(err)
			}
			l = boot(t, root, launchroot.Fences)
			l.admit(t, 0)
			l.recover(t)
			l.concluded(t, follows, true)
			if after := records(t, root); len(after) != 1 || slices.Equal(before, after) {
				t.Fatal("the summary has no fence", after)
			}
		})
	}
}

func TestASecondRecoveryRunsNothing(t *testing.T) {
	root := state(t)
	settled(t, root, openTask)
	raise(t, root, "operation", openTask)
	l := boot(t, root, launchroot.Fences)
	l.admit(t, 1)
	first := l.recover(t)
	raise(t, root, "later", openTask)
	before := tree(t, root)
	second := l.recover(t)
	if second.Revision != first.Revision || !maps.Equal(before, tree(t, root)) || len(records(t, root)) != 1 {
		t.Fatal("it ran again", second.Revision, records(t, root))
	}
}

// entered says when a recovery reaches the fence of the launch root.
type entered struct {
	clientport.ContextFences
	reconciling chan struct{}
}

func (f entered) Reconcile(ctx context.Context, open []clientport.FencedSummary) error {
	close(f.reconciling)
	return f.ContextFences.Reconcile(ctx, open)
}

// A close ends a recovery that waits for the fence's mutation directory, which a
// raiser that died left: nothing is concluded and nothing more is written.
func TestACloseEndsTheWaitForAFenceThatWasLeftHeld(t *testing.T) {
	root := state(t)
	sent(t, root, openTask, false)
	// A record, without which the store is not read.
	raise(t, root, "operation", openTask)
	held := filepath.Join(root, "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")
	if err := os.MkdirAll(held, 0o700); err != nil {
		t.Fatal(err)
	}
	reconciling := make(chan struct{})
	l := boot(t, root, func(root string) (clientport.ContextFences, error) {
		fences, err := launchroot.Fences(root)
		return entered{fences, reconciling}, err
	})
	l.admit(t, 1)
	before, kept := records(t, root), tree(t, root)
	file := filepath.Join(root, "live-tasks", "live-tasks.json")
	written, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	answered := make(chan error, 1)
	go func() {
		_, err := l.tasks.RecoverContexts(ctx, registrysvc.RecoverContextsCommand{})
		answered <- err
	}()
	<-reconciling
	closing, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := l.tasks.SealContexts(closing, registrysvc.SealContextsCommand{}); err != nil {
		t.Fatal("the close waited for a fence that was left held", err)
	}
	select {
	case err := <-answered:
		if err != registrysvc.ErrUnavailable {
			t.Fatal(err)
		}
	case <-closing.Done():
		t.Fatal("the recovery did not end")
	}
	if _, err := os.Stat(filepath.Join(root, "summary-fence-recovery.json")); !os.IsNotExist(err) || !maps.Equal(kept, tree(t, root)) {
		t.Fatal("the store or the record changed", err)
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(written) || !slices.Equal(records(t, root), before) {
		t.Fatal("written after the seal", err, records(t, root))
	}
	l.concluded(t, connector.FenceRecovery{}, false)
	// Nothing begins after the seal.
	if _, err := l.tasks.RecoverContexts(ctx, registrysvc.RecoverContextsCommand{}); err != registrysvc.ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := l.tasks.DeleteContext(ctx, registrysvc.DeleteContextCommand{ID: closedTask}); err != registrysvc.ErrUnavailable {
		t.Fatal(err)
	}
}

func (l launched) delete(t *testing.T, task string) (bool, error) {
	t.Helper()
	got, err := l.tasks.DeleteContext(ctx, registrysvc.DeleteContextCommand{ID: task})
	if err != nil {
		return false, err
	}
	return got.Deleted, nil
}

func TestTheContextOfATaskThatIsGoneIsRemoved(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		root := state(t)
		settled(t, root, openTask)
		settled(t, root, closedTask)
		if recorded {
			raise(t, root, "operation", openTask)
		}
		l := boot(t, root, launchroot.Fences)
		// Nothing is admitted, so the sweep of a recovery takes neither.
		l.admit(t, 0)
		l.recover(t)
		if gone, err := l.delete(t, closedTask); err != nil || !gone || len(sessions(t, root)) != 1 {
			t.Fatal(recorded, gone, err, sessions(t, root))
		}
		// A task still here keeps its context.
		if _, err := l.tasks.Admit(ctx, registrysvc.AdmitCommand{}); err != nil {
			t.Fatal(err)
		}
		if _, err := l.delete(t, openTask); failure.Of(err) != failure.Refused || err.Error() != "TASK_OPERATION_IN_PROGRESS" || len(sessions(t, root)) != 1 {
			t.Fatal(recorded, err)
		}
		// A store that cannot be opened is no removal.
		broken(t, filepath.Join(root, storeName, "tasks"))
		if gone, err := l.delete(t, closedTask); err != nil || gone {
			t.Fatal(gone, err)
		}
	}
}

// What an earlier version wrote lies where this one looks for it.
func TestAnOldProfileShowsTheSameContexts(t *testing.T) {
	root := state(t)
	sent(t, root, openTask, true)
	if _, err := os.Stat(filepath.Join(root, storeName, "tasks", oldDirectory, "session.json")); err != nil {
		t.Fatal(err)
	}
	l := boot(t, root, launchroot.Fences)
	l.admit(t, 1)
	shows(t, l.recover(t), openTask, active)
	l.concluded(t, follows, true)
	if len(records(t, root)) != 1 || len(sessions(t, root)) != 1 {
		t.Fatal("the context moved")
	}
}

// oldDirectory is the directory of openTask's context as a version before this
// one named it.
const oldDirectory = "a4ae857aaa3a6172930e5d51f13373355eaf29d1b6952c670c890a34fa8eb8f3"

// taskSetup is Computer's answer about the ChatGPT setup, which here always
// allows a new task.
type taskSetup struct{}

func (taskSetup) TaskReady(context.Context) bool {
	return true
}
