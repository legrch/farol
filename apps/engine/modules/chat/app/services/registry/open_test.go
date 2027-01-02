package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/id"
	promotions "github.com/legrch/farol/pkg/lease"
)

func stored(tasks ...conversation.Tab) conversation.Stored {
	return conversation.Stored{
		Revision: 7,
		Tasks:    tasks,
	}
}

func record(name string, lifecycle conversation.Lifecycle) conversation.Tab {
	return conversation.Tab{
		ID:        name,
		SessionID: name,
		TurnID:    "turn-" + name,
		Label:     name,
		Lifecycle: lifecycle,
	}
}

func TestOpenTurnsStoredRunningIntoUnknownAndSavesItFirst(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", conversation.Running), record("b", conversation.TabCompleted)))
	result := must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
	if result.Revision != 8 || result.Tasks[0].Lifecycle != conversation.Unknown || result.Tasks[1].Lifecycle != conversation.TabCompleted {
		t.Fatalf("%+v", result.State)
	}
	if held := w.disk.held(); held.Revision != 8 || held.Tasks[0].Lifecycle != conversation.Unknown || w.lease.count != 0 {
		t.Fatalf("%+v", held)
	}
	// A second open answers the current state and reads nothing.
	w.admit()
	loads := w.disk.loads
	again := must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
	if again.Revision != 9 || len(again.Tasks) != 3 || w.disk.loads != loads {
		t.Fatalf("%+v", again.State)
	}
}

// Every phase and delivery of an Agent in real files: each opens, only what owes
// a result changes, and the next run finds nothing to write.
func TestOpenSettlesTheOwingAgentsOfARealFileOnce(t *testing.T) {
	var all []conversation.AgentSummary
	for _, phase := range []conversation.AgentPhase{conversation.AgentRunning, conversation.AgentCompleted, conversation.AgentCancelled, conversation.AgentFailed, conversation.AgentUnknown} {
		for _, delivery := range []conversation.Delivery{conversation.DeliveryNone, conversation.DeliveryPending, conversation.DeliveryAcknowledged} {
			one := *agent(phase)
			one.Delivery = delivery
			all = append(all, one)
		}
	}
	for part := range slices.Chunk(all, conversation.Capacity) {
		directory := filepath.Join(t.TempDir(), "state")
		tasks := make([]conversation.Tab, len(part))
		for i, each := range part {
			tasks[i] = record("t"+strconv.Itoa(i), conversation.Idle)
			tasks[i].Agent = each
		}
		first, parts := composed(t, directory)
		// The file an earlier run left, written by the repository itself.
		ownResult, err := parts.Repository.OwnRegistry(background)
		if err != nil {
			t.Fatal(err)
		}
		left := ownResult.Owned
		if left.SaveRegistry(background, repoport.SaveRegistryParams{
			State: stored(tasks...),
			At:    time.Now(),
			Hold:  nil,
		}) != nil || left.Close() != nil {
			t.Fatal(err)
		}
		result := must[*OpenRegistryResult](t)(first.OpenRegistry(background, OpenRegistryCommand{}))
		changed := false
		for i, each := range part {
			want := each
			if each.Phase == conversation.AgentRunning || each.Phase == conversation.AgentCompleted && each.Delivery != conversation.DeliveryAcknowledged {
				want.Phase, want.Delivery, changed = conversation.AgentUnknown, conversation.DeliveryNone, true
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
		if err := first.CloseRegistry(background); err != nil {
			t.Fatal(err)
		}
		second := New(parts)
		again := must[*OpenRegistryResult](t)(second.OpenRegistry(background, OpenRegistryCommand{}))
		if now, err := os.ReadFile(file); err != nil || !slices.Equal(now, written) || again.Revision != revision {
			t.Fatal(err, again.Revision, string(now))
		}
		if err := second.CloseRegistry(background); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenWritesNothingWhenThereIsNothingToReconcile(t *testing.T) {
	for _, held := range []bool{false, true} {
		w := fresh(t)
		if held {
			w.disk.put(stored(record("a", conversation.Idle)))
		}
		must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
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
	_, err := s.OpenRegistry(background, OpenRegistryCommand{})
	refused(t, err, errUnready)
	_, err = s.ReadRegistry(background)
	refused(t, err, ErrUnavailable)
	_, err = s.AdmitTask(background)
	refused(t, err, ErrUnavailable)
}

// A refused Open keeps no ownership, so it can be tried again.
func TestOpenIsRefusedWhileAnotherOwnsTheTasks(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", conversation.Idle)))
	for _, answer := range []func() (bool, error){
		func() (bool, error) { return true, nil },
		func() (bool, error) { return false, repoport.ErrRegistryUnsafe },
	} {
		w.disk.owning = answer
		_, err := w.s.OpenRegistry(background, OpenRegistryCommand{})
		refused(t, err, errUnready)
	}
	if w.disk.loads != 0 {
		t.Fatal("read without the ownership")
	}
	w.disk.owning = nil
	if result := must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{})); len(result.Tasks) != 1 || !w.disk.owned {
		t.Fatalf("%+v", result.State)
	}
}

// What can be read is confirmed before it is published.
func TestOpenConfirmsWhatItReads(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", conversation.Idle)))
	w.disk.unsynced = true
	w.disk.released = errors.New("disk")
	_, err := w.s.OpenRegistry(background, OpenRegistryCommand{})
	refused(t, err, errUnready)
	if w.disk.confirms != 1 || w.disk.owned || w.disk.saves != 0 || !slices.Equal(w.log.all, []string{"live task ownership release failed"}) {
		t.Fatal(w.disk.confirms, w.disk.owned, w.log.all)
	}
	_, err = w.s.ReadRegistry(background)
	refused(t, err, ErrUnavailable)
	w.disk.unsynced, w.disk.released = false, nil
	must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
}

func TestOpenIsRefusedOverAFileItCannotTake(t *testing.T) {
	w := fresh(t)
	w.disk.after = func() (conversation.Stored, bool, error) {
		return conversation.Stored{}, false, repoport.ErrRegistryUnsafe
	}
	_, err := w.s.OpenRegistry(background, OpenRegistryCommand{})
	refused(t, err, errUnready)
	// Two tasks of one identity: the file is readable and cannot be restored.
	w.disk.after = nil
	w.disk.put(stored(record("a", conversation.Idle), record("a", conversation.Idle)))
	_, err = w.s.OpenRegistry(background, OpenRegistryCommand{})
	refused(t, err, errUnready)
	if w.disk.saves != 0 || w.disk.owned {
		t.Fatal(w.disk.saves, w.disk.owned)
	}
}

// A turn that was running and an Agent that owes a result are settled by the
// same save: without it the registry does not open.
func TestAReconciliationThatIsNotSavedPublishesNothing(t *testing.T) {
	owing := record("a", conversation.Idle)
	owing.Agent = *agent(conversation.AgentRunning)
	for _, row := range []struct {
		name    string
		task    conversation.Tab
		settled func(Task) bool
	}{
		{"running turn", record("a", conversation.Running), func(task Task) bool { return task.Lifecycle == conversation.Unknown }},
		{"owing Agent", owing, func(task Task) bool { return task.Agent.Phase == conversation.AgentUnknown }},
	} {
		reconciliationUnsaved(t, row.name, row.task, row.settled)
	}
}

func reconciliationUnsaved(t *testing.T, name string, task conversation.Tab, settled func(Task) bool) {
	for _, say := range answers() {
		t.Run(name+"/"+say.name, func(t *testing.T) {
			w := fresh(t)
			w.disk.put(stored(task))
			if say.save != nil {
				w.disk.next = func(state conversation.Stored) error {
					if say.written {
						w.disk.put(state)
					}
					w.disk.after = say.reading
					return say.save
				}
			}
			result, err := w.s.OpenRegistry(background, OpenRegistryCommand{})
			if say.want == nil {
				if err != nil || !settled(result.Tasks[0]) {
					t.Fatal(result, err)
				}
				return
			}
			refused(t, err, say.want)
			_, err = w.s.ReadRegistry(background)
			refused(t, err, ErrUnavailable)
			w.disk.after = nil
			result, err = w.s.OpenRegistry(background, OpenRegistryCommand{})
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
func composed(t *testing.T, directory string) (*Service, Deps) {
	t.Helper()
	repository, err := registryrepo.New(directory)
	if err != nil {
		t.Fatal(err)
	}
	held, err := leaseclient.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	parts := Deps{
		Repository: repository,
		Lease:      held,
		Now:        clock.System{}.Now,
		IDs:        identityclient.New(id.Random{}.New),
		Log:        &lines{},
		Gate:       &sync.Mutex{},
		Setup:      taskSetup(func(context.Context) bool { return true }),
	}
	return New(parts), parts
}

func TestNothingIsOnDiskBeforeOpen(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	s, _ := composed(t, directory)
	_, err := s.AdmitTask(background)
	refused(t, err, ErrUnavailable)
	if _, err := os.Lstat(directory); !os.IsNotExist(err) {
		t.Fatal("created before open", err)
	}
	must[*OpenRegistryResult](t)(s.OpenRegistry(background, OpenRegistryCommand{}))
	if _, err := os.Lstat(filepath.Join(directory, "promotion.lease")); !os.IsNotExist(err) {
		t.Fatal("open took the lease", err)
	}
	must[*AdmitTaskResult](t)(s.AdmitTask(background))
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
	must[*OpenRegistryResult](t)(first.OpenRegistry(background, OpenRegistryCommand{}))
	admitted := must[*AdmitTaskResult](t)(first.AdmitTask(background))
	url := "https://chatgpt.com/c/1"
	taskID, turn, running := admitted.Task.ID, admitted.Task.TurnID, conversation.ActivityRunning
	must[*ObserveTaskResult](t)(first.ObserveTask(background, ObserveTaskCommand{
		ID:           taskID,
		TurnID:       turn,
		Conversation: &url,
	}))
	last := must[*ObserveTaskResult](t)(first.ObserveTask(background, ObserveTaskCommand{
		ID:       taskID,
		TurnID:   turn,
		Activity: &running,
	}))
	if err := first.CloseRegistry(background); err != nil {
		t.Fatal(err)
	}

	second, _ := composed(t, directory)
	restored := must[*OpenRegistryResult](t)(second.OpenRegistry(background, OpenRegistryCommand{}))
	if restored.Revision != last.Revision+1 || restored.Tasks[0].Lifecycle != conversation.Unknown ||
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
	must[*OpenRegistryResult](t)(first.OpenRegistry(background, OpenRegistryCommand{}))
	_, err := second.OpenRegistry(background, OpenRegistryCommand{})
	refused(t, err, errUnready)
	must[*AdmitTaskResult](t)(first.AdmitTask(background))
	_, err = second.AdmitTask(background)
	refused(t, err, ErrUnavailable)
	if err := first.CloseRegistry(background); err != nil {
		t.Fatal(err)
	}
	opened := must[*OpenRegistryResult](t)(second.OpenRegistry(background, OpenRegistryCommand{}))
	if len(opened.Tasks) != 1 || opened.Tasks[0].Label != "ChatGPT task 1" {
		t.Fatalf("%+v", opened.State)
	}
	added := must[*AdmitTaskResult](t)(second.AdmitTask(background))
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
	must[*OpenRegistryResult](t)(s.OpenRegistry(background, OpenRegistryCommand{}))
	promotion, err := promotions.New(directory, "next-build", "promotion")
	if err != nil {
		t.Fatal(err)
	}
	held, busy, err := promotion.Acquire(background)
	if err != nil || busy {
		t.Fatal(busy, err)
	}
	_, err = s.AdmitTask(background)
	refused(t, err, errExcluded)
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	must[*AdmitTaskResult](t)(s.AdmitTask(background))
}

// read is what the file holds, as its owner loads it, zero for a refused one.
func read(t *testing.T, repository repoport.Registry) conversation.Stored {
	t.Helper()
	ownResult, err := repository.OwnRegistry(background)
	if err != nil || ownResult.Busy {
		return conversation.Stored{}
	}
	held := ownResult.Owned
	defer held.Close()
	statePtr, err := held.FindRegistry(background)
	var state conversation.Stored
	if statePtr != nil {
		state = *statePtr
	}
	if err != nil {
		return conversation.Stored{}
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
		result, err := s.OpenRegistry(background, OpenRegistryCommand{})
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
			refused(t, err, errUnready)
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
			if want == conversation.Running {
				running, want = true, conversation.Unknown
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
	for name, spoil := range map[string]func(*conversation.Tab){
		"tasks":   func(task *conversation.Tab) { task.ID, task.SessionID = first, first },
		"session": func(task *conversation.Tab) { task.SessionID = second },
		"turn":    func(task *conversation.Tab) { task.TurnID = first },
		"workspace": func(task *conversation.Tab) {
			task.Agent = *agent(conversation.AgentRunning)
			task.Agent.WorkspaceID = first
		},
	} {
		w := fresh(t)
		one, other := record("b", conversation.Running), record("c", conversation.Idle)
		spoil(&one)
		if name == "tasks" {
			other.ID, other.SessionID = second, second
		}
		w.disk.put(stored(one, other))
		_, err := w.s.OpenRegistry(background, OpenRegistryCommand{})
		refused(t, err, errUnready)
		if w.disk.saves != 0 || w.disk.owned {
			t.Fatal(name, "wrote or kept the file")
		}
	}
}

// agent is the summary an earlier version stored for a task's Agent.
func agent(phase conversation.AgentPhase) *conversation.AgentSummary {
	return &conversation.AgentSummary{
		Presence:    conversation.Reported,
		Phase:       phase,
		WorkspaceID: "workspace",
		Delivery:    conversation.DeliveryNone,
		Enforcement: conversation.EnforcementNone,
	}
}
