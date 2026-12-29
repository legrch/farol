package registry

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	"github.com/legrch/farol/pkg/clock"
	promotions "github.com/legrch/farol/pkg/lease"
)

func stored(tasks ...registry.Task) registry.Stored {
	return registry.Stored{Revision: 7, Tasks: tasks}
}

func record(name string, lifecycle registry.Lifecycle) registry.Task {
	return registry.Task{ID: name, SessionID: name, TurnID: "turn-" + name, Label: name, Lifecycle: lifecycle}
}

func TestOpenTurnsStoredRunningIntoUnknownAndSavesItFirst(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", registry.Running), record("b", registry.Completed)))
	result := must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	if result.Revision != 8 || result.Tasks[0].Lifecycle != registry.Unknown || result.Tasks[1].Lifecycle != registry.Completed {
		t.Fatalf("%+v", result.State)
	}
	if held := w.disk.held(); held.Revision != 8 || held.Tasks[0].Lifecycle != registry.Unknown || w.lease.count != 0 {
		t.Fatalf("%+v", held)
	}
	// A second open answers the current state and reads nothing.
	w.admit()
	loads := w.disk.loads
	again := must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	if again.Revision != 9 || len(again.Tasks) != 3 || w.disk.loads != loads {
		t.Fatalf("%+v", again.State)
	}
}

// Every phase and delivery of an Agent in real files: each opens, only what owes
// a result changes, and the next run finds nothing to write.
func TestOpenSettlesTheOwingAgentsOfARealFileOnce(t *testing.T) {
	var all []registry.AgentSummary
	for _, phase := range []registry.AgentPhase{registry.AgentRunning, registry.AgentCompleted, registry.AgentCancelled, registry.AgentFailed, registry.AgentUnknown} {
		for _, delivery := range []registry.Delivery{registry.DeliveryNone, registry.DeliveryPending, registry.DeliveryAcknowledged} {
			one := *agent(phase)
			one.Delivery = delivery
			all = append(all, one)
		}
	}
	for part := range slices.Chunk(all, registry.Capacity) {
		directory := filepath.Join(t.TempDir(), "state")
		tasks := make([]registry.Task, len(part))
		for i, each := range part {
			tasks[i] = record("t"+strconv.Itoa(i), registry.Idle)
			tasks[i].Agent = each
		}
		first, parts := composed(t, directory)
		// The file an earlier run left, written by the repository itself.
		left, _, err := parts.Repository.Own(background)
		if err != nil || left.Save(background, stored(tasks...), time.Now(), nil) != nil || left.Close() != nil {
			t.Fatal(err)
		}
		result := must[*OpenResult](t)(first.Open(background, OpenCommand{}))
		changed := false
		for i, each := range part {
			want := each
			if each.Phase == registry.AgentRunning || each.Phase == registry.AgentCompleted && each.Delivery != registry.DeliveryAcknowledged {
				want.Phase, want.Delivery, changed = registry.AgentUnknown, registry.DeliveryNone, true
			}
			if result.Tasks[i].Agent != want {
				t.Fatalf("%+v: %+v", each, result.Tasks[i].Agent)
			}
		}
		revision := uint64(7)
		if changed {
			revision++
		}
		if result.Revision != revision {
			t.Fatal(result.Revision, revision)
		}
		file := filepath.Join(directory, "live-tasks", "live-tasks.json")
		written, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		must[*CloseResult](t)(first.Close(background, CloseCommand{}))
		second := New(parts)
		again := must[*OpenResult](t)(second.Open(background, OpenCommand{}))
		if now, err := os.ReadFile(file); err != nil || !slices.Equal(now, written) || again.Revision != revision {
			t.Fatal(err, again.Revision, string(now))
		}
		must[*CloseResult](t)(second.Close(background, CloseCommand{}))
	}
}

func TestOpenWritesNothingWhenThereIsNothingToReconcile(t *testing.T) {
	for _, held := range []bool{false, true} {
		w := fresh(t)
		if held {
			w.disk.put(stored(record("a", registry.Idle)))
		}
		must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
		if w.disk.saves != 0 {
			t.Fatal(w.disk.saves)
		}
	}
}

func TestOpenIsRefusedWithoutAStateDirectory(t *testing.T) {
	w := fresh(t)
	parts := w.parts()
	parts.Repository, parts.Lease = nil, nil
	s := New(parts)
	_, err := s.Open(background, OpenCommand{})
	refused(t, err, ErrUnready)
	_, err = s.Read(background, ReadQuery{})
	refused(t, err, ErrUnavailable)
	_, err = s.Admit(background, AdmitCommand{})
	refused(t, err, ErrUnavailable)
}

// A refused Open keeps no ownership, so it can be tried again.
func TestOpenIsRefusedWhileAnotherOwnsTheTasks(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", registry.Idle)))
	for _, answer := range []func() (bool, error){
		func() (bool, error) { return true, nil },
		func() (bool, error) { return false, repo.ErrRegistryUnsafe },
	} {
		w.disk.owning = answer
		_, err := w.s.Open(background, OpenCommand{})
		refused(t, err, ErrUnready)
	}
	if w.disk.loads != 0 {
		t.Fatal("read without the ownership")
	}
	w.disk.owning = nil
	if result := must[*OpenResult](t)(w.s.Open(background, OpenCommand{})); len(result.Tasks) != 1 || !w.disk.owned {
		t.Fatalf("%+v", result.State)
	}
}

// What can be read is confirmed before it is published.
func TestOpenConfirmsWhatItReads(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", registry.Idle)))
	w.disk.unsynced = true
	w.disk.released = errors.New("disk")
	_, err := w.s.Open(background, OpenCommand{})
	refused(t, err, ErrUnready)
	if w.disk.confirms != 1 || w.disk.owned || w.disk.saves != 0 || !slices.Equal(w.log.all, []string{"live task ownership release failed"}) {
		t.Fatal(w.disk.confirms, w.disk.owned, w.log.all)
	}
	_, err = w.s.Read(background, ReadQuery{})
	refused(t, err, ErrUnavailable)
	w.disk.unsynced, w.disk.released = false, nil
	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
}

func TestOpenIsRefusedOverAFileItCannotTake(t *testing.T) {
	w := fresh(t)
	w.disk.after = func() (registry.Stored, bool, error) { return registry.Stored{}, false, repo.ErrRegistryUnsafe }
	_, err := w.s.Open(background, OpenCommand{})
	refused(t, err, ErrUnready)
	// Two tasks of one identity: the file is readable and cannot be restored.
	w.disk.after = nil
	w.disk.put(stored(record("a", registry.Idle), record("a", registry.Idle)))
	_, err = w.s.Open(background, OpenCommand{})
	refused(t, err, ErrUnready)
	if w.disk.saves != 0 || w.disk.owned {
		t.Fatal(w.disk.saves, w.disk.owned)
	}
}

// A turn that was running and an Agent that owes a result are settled by the
// same save: without it the registry does not open.
func TestAReconciliationThatIsNotSavedPublishesNothing(t *testing.T) {
	owing := record("a", registry.Idle)
	owing.Agent = *agent(registry.AgentRunning)
	for _, row := range []struct {
		name    string
		task    registry.Task
		settled func(Task) bool
	}{
		{"running turn", record("a", registry.Running), func(task Task) bool { return task.Lifecycle == registry.Unknown }},
		{"owing Agent", owing, func(task Task) bool { return task.Agent.Phase == registry.AgentUnknown }},
	} {
		reconciliationUnsaved(t, row.name, row.task, row.settled)
	}
}

func reconciliationUnsaved(t *testing.T, name string, task registry.Task, settled func(Task) bool) {
	for _, say := range answers() {
		t.Run(name+"/"+say.name, func(t *testing.T) {
			w := fresh(t)
			w.disk.put(stored(task))
			if say.save != nil {
				w.disk.next = func(state registry.Stored) error {
					if say.written {
						w.disk.put(state)
					}
					w.disk.after = say.reading
					return say.save
				}
			}
			result, err := w.s.Open(background, OpenCommand{})
			if say.want == nil {
				if err != nil || !settled(result.Tasks[0]) {
					t.Fatal(result, err)
				}
				return
			}
			refused(t, err, say.want)
			_, err = w.s.Read(background, ReadQuery{})
			refused(t, err, ErrUnavailable)
			w.disk.after = nil
			result, err = w.s.Open(background, OpenCommand{})
			if say.fenced {
				refused(t, err, ErrUnavailable)
			} else if err != nil || !settled(result.Tasks[0]) {
				t.Fatal(result, err)
			}
		})
	}
}

// composed is a service over the real repository and lease of one state directory,
// as a run composes it.
func composed(t *testing.T, directory string) (*Service, Dependencies) {
	t.Helper()
	repository, err := registryrepo.New(filepath.Join(directory, "live-tasks"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := lease.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	parts := Dependencies{
		Repository: repository, Lease: held, Clock: clock.System{}, IDs: id.Random{}, Log: &lines{},
		Gate: &sync.Mutex{},
	}
	return New(parts), parts
}

func TestNothingIsOnDiskBeforeOpen(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	s, _ := composed(t, directory)
	_, err := s.Admit(background, AdmitCommand{})
	refused(t, err, ErrUnavailable)
	if _, err := os.Lstat(directory); !os.IsNotExist(err) {
		t.Fatal("created before open", err)
	}
	must[*OpenResult](t)(s.Open(background, OpenCommand{}))
	if _, err := os.Lstat(filepath.Join(directory, "promotion.lease")); !os.IsNotExist(err) {
		t.Fatal("open took the lease", err)
	}
	must[*AdmitResult](t)(s.Admit(background, AdmitCommand{}))
	for _, name := range []string{"promotion.lease", filepath.Join("live-tasks", "live-tasks.json")} {
		if _, err := os.Lstat(filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARestartFindsARunningTaskUnknown(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	first, _ := composed(t, directory)
	must[*OpenResult](t)(first.Open(background, OpenCommand{}))
	admitted := must[*AdmitResult](t)(first.Admit(background, AdmitCommand{}))
	url := "https://chatgpt.com/c/1"
	id, turn, running := admitted.Task.ID, admitted.Task.TurnID, registry.ActivityRunning
	must[*ObserveResult](t)(first.Observe(background, ObserveCommand{ID: id, TurnID: turn, Conversation: &url}))
	last := must[*ObserveResult](t)(first.Observe(background, ObserveCommand{ID: id, TurnID: turn, Activity: &running}))
	must[*CloseResult](t)(first.Close(background, CloseCommand{}))

	second, _ := composed(t, directory)
	restored := must[*OpenResult](t)(second.Open(background, OpenCommand{}))
	if restored.Revision != last.Revision+1 || restored.Tasks[0].Lifecycle != registry.Unknown ||
		restored.Tasks[0].ConversationURL != url {
		t.Fatalf("%+v", restored.State)
	}
}

// One service at a time owns a directory, so that two cannot take the lease one
// after the other and write over each other's tasks.
func TestASecondServiceOpensOnlyAfterTheFirstClosed(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	first, _ := composed(t, directory)
	second, _ := composed(t, directory)
	must[*OpenResult](t)(first.Open(background, OpenCommand{}))
	_, err := second.Open(background, OpenCommand{})
	refused(t, err, ErrUnready)
	must[*AdmitResult](t)(first.Admit(background, AdmitCommand{}))
	_, err = second.Admit(background, AdmitCommand{})
	refused(t, err, ErrUnavailable)
	must[*CloseResult](t)(first.Close(background, CloseCommand{}))
	opened := must[*OpenResult](t)(second.Open(background, OpenCommand{}))
	if len(opened.Tasks) != 1 || opened.Tasks[0].Label != "ChatGPT task 1" {
		t.Fatalf("%+v", opened.State)
	}
	added := must[*AdmitResult](t)(second.Admit(background, AdmitCommand{}))
	if added.Task.Label != "ChatGPT task 2" || added.Revision != 2 {
		t.Fatalf("%+v", added.Change)
	}
}

// Another holder of the lease keeps new work out.
func TestAPromotionExcludesAdmission(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	s, _ := composed(t, directory)
	must[*OpenResult](t)(s.Open(background, OpenCommand{}))
	promotion, err := promotions.New(directory, "next-build", "promotion")
	if err != nil {
		t.Fatal(err)
	}
	held, busy, err := promotion.Acquire(background)
	if err != nil || busy {
		t.Fatal(busy, err)
	}
	_, err = s.Admit(background, AdmitCommand{})
	refused(t, err, ErrExcluded)
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	must[*AdmitResult](t)(s.Admit(background, AdmitCommand{}))
}

// read is what the file holds, as its owner loads it, zero for a refused one.
func read(t *testing.T, repository repo.Registry) registry.Stored {
	t.Helper()
	held, busy, err := repository.Own(background)
	if err != nil || busy {
		return registry.Stored{}
	}
	defer held.Close()
	state, _, err := held.Load(background)
	if err != nil {
		return registry.Stored{}
	}
	return state
}

// The files the TypeScript readers are held to, opened by the service: what they
// refuse or the running app cannot restore is refused and left as it was, and
// the rest is restored with every running turn unknown.
func TestOpenOverTheSharedCorpus(t *testing.T) {
	data, err := os.ReadFile("../../../../../../../tests/fixtures/live-task-registry-corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name    string  `json:"name"`
			Text    *string `json:"text"`
			Base64  string  `json:"base64"`
			PadTo   int     `json:"padTo"`
			Restore string  `json:"restore"`
			Store   struct {
				Refused *string `json:"refused"`
			} `json:"store"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	restored, reconciled, unportable := 0, 0, 0
	for _, c := range corpus.Cases {
		var input []byte
		if c.Text != nil {
			input = []byte(*c.Text)
		} else if input, err = base64.StdEncoding.DecodeString(c.Base64); err != nil {
			t.Fatal(err)
		}
		if c.PadTo != 0 {
			input = append([]byte(strings.Repeat(" ", c.PadTo-len(input))), input...)
		}
		directory := t.TempDir()
		if err := os.Chmod(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(directory, "live-tasks", "live-tasks.json")
		if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, input, 0o600); err != nil {
			t.Fatal(err)
		}
		s, parts := composed(t, directory)
		file := read(t, parts.Repository)
		result, err := s.Open(background, OpenCommand{})
		left, readErr := os.ReadFile(target)
		if readErr != nil {
			t.Fatal(readErr)
		}
		// A file the other readers take may hold an identity this service could
		// only answer as another one.
		carried := portable(file)
		if !carried {
			unportable++
		}
		if c.Store.Refused != nil || c.Restore == "refused" || !carried {
			refused(t, err, ErrUnready)
			if !slices.Equal(left, input) {
				t.Fatal(c.Name, "changed a refused file")
			}
			continue
		}
		if err != nil || len(result.Tasks) != len(file.Tasks) {
			t.Fatal(c.Name, err)
		}
		restored++
		running := false
		for i, task := range file.Tasks {
			want := task.Lifecycle
			if want == registry.Running {
				running, want = true, registry.Unknown
			}
			if got := result.Tasks[i]; got.ID != task.ID || got.Lifecycle != want || got.ConversationURL != task.ConversationURL {
				t.Fatal(c.Name, got, task)
			}
		}
		revision := file.Revision
		if running {
			reconciled++
			revision++
		} else if !slices.Equal(left, input) {
			t.Fatal(c.Name, "rewrote a file that needed no change")
		}
		if result.Revision != revision {
			t.Fatal(c.Name, result.Revision, revision)
		}
	}
	if restored < 10 || reconciled == 0 || unportable == 0 {
		t.Fatal(restored, reconciled, unportable)
	}
}

// Two identities that the wire would carry as one are refused, with nothing
// written: replaced characters would make them meet.
func TestOpenRefusesIdentitiesItCannotCarry(t *testing.T) {
	const first, second = "a\xed\xa0\x80", "a\xed\xb0\x80"
	for name, spoil := range map[string]func(*registry.Task){
		"tasks":     func(task *registry.Task) { task.ID, task.SessionID = first, first },
		"session":   func(task *registry.Task) { task.SessionID = second },
		"turn":      func(task *registry.Task) { task.TurnID = first },
		"workspace": func(task *registry.Task) { task.Agent = *agent(registry.AgentRunning); task.Agent.WorkspaceID = first },
	} {
		w := fresh(t)
		one, other := record("b", registry.Running), record("c", registry.Idle)
		spoil(&one)
		if name == "tasks" {
			other.ID, other.SessionID = second, second
		}
		w.disk.put(stored(one, other))
		_, err := w.s.Open(background, OpenCommand{})
		refused(t, err, ErrUnready)
		if w.disk.saves != 0 || w.disk.owned {
			t.Fatal(name, "wrote or kept the file")
		}
	}
}

// agent is the summary an earlier version stored for a task's Agent.
func agent(phase registry.AgentPhase) *registry.AgentSummary {
	return &registry.AgentSummary{
		Presence: registry.Reported, Phase: phase, WorkspaceID: "workspace",
		Delivery: registry.DeliveryNone, Enforcement: registry.EnforcementNone,
	}
}

func legacyInput(t *testing.T, root, id string, schema int) string {
	t.Helper()
	dir := filepath.Join(root, "product-agent-inputs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))))
	scope := `"focusPath":"/test"`
	if schema == 2 {
		scope = `"scope":{"mode":"subtree","root":"/test"},"excludedPaths":[]`
	}
	data := fmt.Sprintf(`{"schema":%d,"kind":"product_agent_input","input":{
		"taskId":%q,"sessionId":"s","assignmentId":"a","authorityId":"b","parentParticipantId":"p",
		"agentParticipantId":"c","taskEpoch":0,"generation":1,"workspaceId":"w","objective":"test",
		"computerGeneration":1,"executableSha256":"%064d","schemaSha256":"%064d","buildId":"build",
		"expiresAt":1,"createdAt":"2026-01-01T00:00:00.000Z",%s}}`, schema, id, 1, 2, scope)
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestOpenSweepsOnlyAfterStoredRemoval(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	first, _ := composed(t, root)
	must[*OpenResult](t)(first.Open(background, OpenCommand{}))
	task := must[*AdmitResult](t)(first.Admit(background, AdmitCommand{})).Task
	name := legacyInput(t, root, task.ID, 2)
	must[*CloseResult](t)(first.Close(background, CloseCommand{}))

	second, _ := composed(t, root)
	must[*OpenResult](t)(second.Open(background, OpenCommand{}))
	if _, err := os.Stat(name); err != nil {
		t.Fatal("lost a retained task's input", err)
	}
	must[*RemoveResult](t)(second.Remove(background, RemoveCommand{ID: task.ID, TurnID: task.TurnID}))
	// End the run with only the durable removal and the old input on disk.
	must[*CloseResult](t)(second.Close(background, CloseCommand{}))
	if _, err := os.Stat(name); err != nil {
		t.Fatal("unexpected close-time sweep", err)
	}
	older := legacyInput(t, root, "earlier", 1)
	third, parts := composed(t, root)
	must[*OpenResult](t)(third.Open(background, OpenCommand{}))
	defer third.Close(background, CloseCommand{})
	for _, orphan := range []string{name, older} {
		if _, err := os.Lstat(orphan); !os.IsNotExist(err) || len(parts.Log.(*lines).all) != 0 {
			t.Fatal("orphan after restart", err, parts.Log)
		}
	}
}

func TestOpenLeavesInputsWithoutAnInventory(t *testing.T) {
	for _, broken := range []bool{false, true} {
		root := t.TempDir()
		name := legacyInput(t, root, "unread", 1)
		service, _ := composed(t, root)
		if broken {
			dir := filepath.Join(root, "live-tasks")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "live-tasks.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, err := service.Open(background, OpenCommand{})
		if broken != errors.Is(err, ErrUnready) || !broken && err != nil {
			t.Fatal(broken, err)
		}
		must[*CloseResult](t)(service.Close(background, CloseCommand{}))
		if _, err := os.Stat(name); err != nil {
			t.Fatal("lost an unproven input", err)
		}
	}
}

func TestOpenReportsIncompleteInputCleanupOnce(t *testing.T) {
	root := t.TempDir()
	first, parts := composed(t, root)
	held, _, err := parts.Repository.Own(background)
	if err != nil {
		t.Fatal(err)
	}
	if err := held.Save(background, stored(), time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	name := legacyInput(t, root, "gone", 1)
	if err := os.Chmod(name, 0o644); err != nil {
		t.Fatal(err)
	}
	defer first.Close(background, CloseCommand{})
	for range 2 {
		must[*OpenResult](t)(first.Open(background, OpenCommand{}))
	}
	if _, err := os.Stat(name); err != nil || !slices.Equal(parts.Log.(*lines).all, []string{"task input cleanup failed"}) {
		t.Fatal(err, parts.Log)
	}
}
