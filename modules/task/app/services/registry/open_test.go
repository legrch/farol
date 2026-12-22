package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/lease"
	registryrepo "github.com/legrch/farol/modules/task/infra/repos/registry"
	"github.com/legrch/farol/pkg/clock"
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
	w.thread("c")
	loads := w.disk.loads
	again := must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	if again.Revision != 9 || len(again.Tasks) != 3 || w.disk.loads != loads {
		t.Fatalf("%+v", again.State)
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
	_, err = s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrUnavailable)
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
	if w.disk.saves != 0 {
		t.Fatal(w.disk.saves)
	}
}

func TestAReconciliationThatIsNotSavedPublishesNothing(t *testing.T) {
	for _, say := range answers() {
		t.Run(say.name, func(t *testing.T) {
			w := fresh(t)
			w.disk.put(stored(record("a", registry.Running)))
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
				if err != nil || result.Tasks[0].Lifecycle != registry.Unknown {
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
			} else if err != nil || result.Tasks[0].Lifecycle != registry.Unknown {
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
	_, err := s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrUnavailable)
	if _, err := os.Lstat(directory); !os.IsNotExist(err) {
		t.Fatal("created before open", err)
	}
	must[*OpenResult](t)(s.Open(background, OpenCommand{}))
	if _, err := os.Lstat(filepath.Join(directory, "promotion.lease")); !os.IsNotExist(err) {
		t.Fatal("open took the lease", err)
	}
	must[*AdmitResult](t)(s.Admit(background, AdmitCommand{Origin: FromOwner}))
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
	admitted := must[*AdmitResult](t)(first.Admit(background, AdmitCommand{Origin: FromThread, Thread: "t"}))
	url := "https://chatgpt.com/c/1"
	must[*ObserveResult](t)(first.Observe(background, ObserveCommand{ID: "t", Conversation: &url}))

	second, _ := composed(t, directory)
	restored := must[*OpenResult](t)(second.Open(background, OpenCommand{}))
	if restored.Revision != admitted.Revision+1 || restored.Tasks[0].Lifecycle != registry.Unknown ||
		restored.Tasks[0].TurnInFlight || restored.Tasks[0].ConversationURL != url {
		t.Fatalf("%+v", restored.State)
	}
}

// halted is the real repository with a save that waits.
type halted struct {
	repo.Registry
	during func()
}

func (h halted) Save(ctx context.Context, state registry.Stored, at time.Time, hold repo.Hold) error {
	h.during()
	return h.Registry.Save(ctx, state, at, hold)
}

func TestTwoServicesOnOneDirectoryExcludeEachOtherAtAdmission(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	_, parts := composed(t, directory)
	saving, finish := make(chan struct{}), make(chan struct{})
	var once sync.Once
	parts.Repository = halted{parts.Repository, func() {
		once.Do(func() {
			close(saving)
			<-finish
		})
	}}
	first := New(parts)
	second, _ := composed(t, directory)
	must[*OpenResult](t)(first.Open(background, OpenCommand{}))
	must[*OpenResult](t)(second.Open(background, OpenCommand{}))
	done := make(chan error, 1)
	go func() {
		_, err := first.Admit(background, AdmitCommand{Origin: FromOwner})
		done <- err
	}()
	<-saving
	_, err := second.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrExcluded)
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// The files the TypeScript readers are held to, opened by the service: what they
// refuse or the running app cannot restore is refused and left as it was, and
// the rest is restored with every running turn unknown.
func TestOpenOverTheSharedCorpus(t *testing.T) {
	data, err := os.ReadFile("../../../../../tests/fixtures/live-task-registry-corpus.json")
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
	restored, reconciled := 0, 0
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
		file, _, _ := parts.Repository.Load(background)
		result, err := s.Open(background, OpenCommand{})
		left, readErr := os.ReadFile(target)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if c.Store.Refused != nil || c.Restore == "refused" {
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
	if restored < 10 || reconciled == 0 {
		t.Fatal(restored, reconciled)
	}
}
