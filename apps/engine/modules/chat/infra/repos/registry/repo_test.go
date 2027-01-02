//go:build darwin || linux

package registry

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/clock"
)

var background = context.Background()

// own takes the ownership for a test, which gives it up when it ends.
func own(t *testing.T, r *Repo) repoport.Owned {
	t.Helper()
	ownResult, err := r.OwnRegistry(background)
	if err != nil || ownResult.Busy {
		t.Fatal(ownResult, err)
	}
	held := ownResult.Owned
	t.Cleanup(func() { held.Close() })
	return held
}

// save and load are one call of a new owner, as most tests of one operation need.
func save(r *Repo, ctx context.Context, state conversation.Stored, at time.Time, hold repoport.Hold) error {
	ownResult, err := r.OwnRegistry(ctx)
	if err != nil {
		return unsaved(err)
	}
	held := ownResult.Owned
	defer held.Close()
	return held.SaveRegistry(ctx, repoport.SaveRegistryParams{
		State: state,
		At:    at,
		Hold:  hold,
	})
}

func load(r *Repo, ctx context.Context) (conversation.Stored, bool, error) {
	ownResult, err := r.OwnRegistry(ctx)
	if err != nil {
		return conversation.Stored{}, false, err
	}
	held := ownResult.Owned
	defer held.Close()
	stored, err := held.FindRegistry(ctx)
	if stored == nil {
		return conversation.Stored{}, false, err
	}
	return *stored, true, err
}

// profile is a repository over a directory that does not exist yet.
func profile(t *testing.T) (*Repo, string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "farol-state")
	directory := filepath.Join(state, "live-tasks")
	r, err := New(state)
	if err != nil {
		t.Fatal(err)
	}
	return r, filepath.Join(directory, fileName)
}

// place writes the target as another writer would have left it.
func place(t *testing.T, target string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// at is the time a canonical file is dated.
func at(t *testing.T, canonical []byte) time.Time {
	t.Helper()
	var document struct {
		UpdatedAt string
	}
	if err := json.Unmarshal(canonical, &document); err != nil {
		t.Fatal(err)
	}
	when, ok := clock.Unstamp(document.UpdatedAt)
	if !ok {
		t.Fatal(document.UpdatedAt)
	}
	return when
}

type verdict struct {
	Name    string
	Base64  string
	Text    *string
	PadTo   int
	Restore string
	Store   struct {
		Canonical *string
		Refused   *string
	}
}

func corpus(t *testing.T) []verdict {
	t.Helper()
	data, err := os.ReadFile("../../../../../../../tests/fixtures/live-task-registry-corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		Cases []verdict
	}
	if err := json.Unmarshal(data, &read); err != nil {
		t.Fatal(err)
	}
	if len(read.Cases) != 203 {
		t.Fatalf("%d cases", len(read.Cases))
	}
	return read.Cases
}

func (v verdict) input(t *testing.T) []byte {
	t.Helper()
	var data []byte
	if v.Text != nil {
		data = []byte(*v.Text)
	} else {
		decoded, err := base64.StdEncoding.DecodeString(v.Base64)
		if err != nil {
			t.Fatal(err)
		}
		data = decoded
	}
	if v.PadTo != 0 {
		data = append(bytes.Repeat([]byte{' '}, v.PadTo-len(data)), data...)
	}
	return data
}

// Every case of the corpus the TypeScript readers are held to, through the file:
// the same files are refused, and an accepted one is written back to the same
// bytes, which then decode and encode to themselves.
func TestTheSharedCorpus(t *testing.T) {
	for _, c := range corpus(t) {
		t.Run(c.Name, func(t *testing.T) {
			r, target := profile(t)
			input := c.input(t)
			place(t, target, input)
			state, found, err := load(r, background)
			if c.Store.Refused != nil {
				if !errors.Is(err, repoport.ErrRegistryCorrupt) || found || len(state.Tasks) != 0 {
					t.Fatalf("%v %v %+v", found, err, state)
				}
				if !bytes.Equal(content(t, target), input) {
					t.Fatal("a refused file was changed")
				}
				return
			}
			if err != nil || !found {
				t.Fatalf("%v %v", found, err)
			}
			if _, err := (conversation.Registry{}).Rehydrate(state); (err != nil) != (c.Restore == "refused") {
				t.Fatalf("rehydrate: %v", err)
			}
			canonical := []byte(*c.Store.Canonical)
			if err := save(r, background, state, at(t, canonical), nil); err != nil {
				t.Fatal(err)
			}
			if got := content(t, target); !bytes.Equal(got, canonical) {
				t.Fatalf("wrote\n%q\nwant\n%q", got, canonical)
			}
			again, _, err := load(r, background)
			if err != nil {
				t.Fatal(err)
			}
			data, err := encode(again, at(t, canonical))
			if err != nil || !bytes.Equal(data, canonical) {
				t.Fatalf("%v\n%q", err, data)
			}
		})
	}
}

func golden(t *testing.T, name string) []byte {
	t.Helper()
	for _, c := range corpus(t) {
		if c.Name == "golden-"+name {
			return []byte(*c.Store.Canonical)
		}
	}
	t.Fatal("no golden case", name)
	return nil
}

var stored = time.Date(2026, 9, 18, 16, 0, 0, 0, time.UTC)

// Go values, not a decoded file, give the bytes TypeScript wrote.
func TestWritesWhatTypeScriptWrites(t *testing.T) {
	bare := conversation.Tab{
		ID:        "task-a",
		SessionID: "session-a",
		TurnID:    "turn-a",
		Label:     "Task",
		Lifecycle: conversation.Idle,
	}
	bare.Agent.Presence, bare.Context.Presence = conversation.Cleared, conversation.Cleared
	absent := conversation.Tab{
		ID:        "task-b",
		SessionID: "session-b",
		TurnID:    "turn-b",
		Label:     "Task",
		Lifecycle: conversation.Idle,
	}
	pinned := conversation.Tab{
		ID:             "task-a",
		SessionID:      "session-a",
		TurnID:         "turn-a",
		Label:          "Pinned Codex task 1",
		RequestedModel: "Account default",
		ObservedModel:  "Observed model",
		RequestedMode:  "Account default",
		ObservedMode:   "Observed mode",
		HasComputer:    true,
		Pinned:         true,
		Lifecycle:      conversation.TabCompleted,
		Agent: conversation.AgentSummary{
			Presence:        conversation.Reported,
			Binding:         "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			Phase:           conversation.AgentCompleted,
			WorkspaceID:     "workspace-a",
			Delivery:        conversation.DeliveryAcknowledged,
			Enforcement:     conversation.EnforcementVerified,
			ResultAvailable: true,
			Observation:     conversation.ObservationUnavailable,
		},
		Context: conversation.ContextSummary{
			Presence: conversation.Reported,
			Epoch:    3,
			Phase:    session.HostContextConfirmed,
			Source:   session.RetainedAgent,
			Code:     "CONTEXT_CODE",
		},
		ConversationURL: "https://chatgpt.com/c/0123",
	}
	unresolved := conversation.Tab{
		ID:        "task-b",
		SessionID: "session-b",
		TurnID:    "turn-b",
		Label:     "ChatGPT task 2",
		Lifecycle: conversation.Unknown,
		Agent: conversation.AgentSummary{
			Presence:    conversation.Reported,
			Phase:       conversation.AgentUnknown,
			WorkspaceID: "workspace-a",
			Delivery:    conversation.DeliveryPending,
			Enforcement: conversation.EnforcementNone,
		},
		Context: conversation.ContextSummary{
			Presence: conversation.Reported,
			Epoch:    1,
			Phase:    session.Active,
			Source:   session.CanonicalHistory,
		},
	}
	for name, state := range map[string]conversation.Stored{
		"empty":    {},
		"optional": {Revision: 2, Tasks: []conversation.Tab{bare, absent}},
		"full":     {Revision: 42, Tasks: []conversation.Tab{pinned, unresolved}},
	} {
		r, target := profile(t)
		if err := save(r, background, state, stored, nil); err != nil {
			t.Fatal(name, err)
		}
		if got, want := content(t, target), golden(t, name); !bytes.Equal(got, want) {
			t.Fatalf("%s wrote\n%q\nwant\n%q", name, got, want)
		}
		if info, err := os.Stat(target); err != nil || info.Mode() != 0o600 {
			t.Fatal(name, info.Mode(), err)
		}
	}
}

func TestConstructionAndAbsence(t *testing.T) {
	if _, err := New("live-tasks"); !errors.Is(err, errDirectory) {
		t.Fatal(err)
	}
	r, target := profile(t)
	if _, err := os.Lstat(filepath.Dir(target)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("construction touched the disk", err)
	}
	if state, found, err := load(r, background); found || err != nil || state.Revision != 0 || state.Tasks != nil {
		t.Fatal(state, found, err)
	}
	for _, made := range []string{filepath.Dir(target), filepath.Dir(filepath.Dir(target))} {
		if info, err := os.Stat(made); err != nil || info.Mode() != os.ModeDir|0o700 {
			t.Fatal(made, err)
		}
	}
	cancelled, cancel := context.WithCancel(background)
	cancel()
	if _, _, err := load(r, cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// locking is a folder whose lock answers as told.
type locking struct {
	folder
	asked  *int
	closed *int
	busy   int
	err    error
}

func (l locking) lock() (bool, error) {
	*l.asked++
	if l.err != nil {
		return false, l.err
	}
	return *l.asked <= l.busy, nil
}

func (l locking) close() error {
	*l.closed++
	return l.folder.close()
}

func locked(r *Repo, busy int, err error) (asked, closed *int) {
	asked, closed = new(int), new(int)
	r.open = func(directory string) (folder, error) {
		held, failure := openFolder(directory)
		if failure != nil {
			return nil, failure
		}
		return locking{held, asked, closed, busy, err}, nil
	}
	return asked, closed
}

func TestTheDirectoryHasOneOwnerAtATime(t *testing.T) {
	first, target := profile(t)
	second, err := New(filepath.Dir(filepath.Dir(target)))
	if err != nil {
		t.Fatal(err)
	}
	held := own(t, first)
	// The lock is on the directory: there is no file of its own.
	if entries := names(t, target); len(entries) != 0 {
		t.Fatal(entries)
	}
	if ownResult, err := second.OwnRegistry(background); err != nil || ownResult.Owned != nil || !ownResult.Busy {
		t.Fatal(ownResult, err)
	}
	must(t, held.SaveRegistry(background, repoport.SaveRegistryParams{
		State: state(1),
		At:    stored,
		Hold:  nil,
	}))
	must(t, held.Close())
	must(t, held.Close())
	next := own(t, second)
	gotPtr, err := next.FindRegistry(background)
	found := gotPtr != nil
	var got conversation.Stored
	if gotPtr != nil {
		got = *gotPtr
	}
	if err != nil || !found || got.Revision != 1 {
		t.Fatal(got, found, err)
	}
	// The former owner can do nothing any more.
	if _, err := held.FindRegistry(background); !errors.Is(err, errClosed) || !errors.Is(err, repoport.ErrRegistryUnreadable) {
		t.Fatal(err)
	}
	check(t, held.SaveRegistry(background, repoport.SaveRegistryParams{
		State: state(2),
		At:    stored,
		Hold:  nil,
	}), notSaved)
	check(t, held.ConfirmRegistry(background, repoport.ConfirmRegistryParams{
		Next:     state(1),
		Previous: nil,
	}), unsure)
	if !bytes.Equal(content(t, target), written(t, 1)) {
		t.Fatal("changed after close")
	}
}

func TestABusyDirectoryIsAskedAFewTimes(t *testing.T) {
	r, _ := profile(t)
	asked, closed := locked(r, attempts-1, nil)
	held := own(t, r)
	if *asked != attempts || *closed != 0 || attempts != 21 {
		t.Fatal(*asked, *closed)
	}
	held.Close()
	asked, closed = locked(r, attempts, nil)
	if ownResult, err := r.OwnRegistry(background); err != nil || ownResult.Owned != nil || !ownResult.Busy || *asked != attempts || *closed != 1 {
		t.Fatal(ownResult, err, *asked, *closed)
	}
	asked, closed = locked(r, 0, fault)
	if ownResult, err := r.OwnRegistry(background); ownResult != nil || !errors.Is(err, fault) || *asked != 1 || *closed != 1 {
		t.Fatal(ownResult, err, *asked, *closed)
	}
	cancelled, cancel := context.WithCancel(background)
	cancel()
	asked, _ = locked(r, attempts, nil)
	if ownResult, err := r.OwnRegistry(cancelled); ownResult != nil || !errors.Is(err, context.Canceled) || *asked != 0 {
		t.Fatal(err, *asked)
	}
}

// A directory that was moved away, or replaced, keeps its lock and its file:
// writing there would be lost, so nothing is written anywhere.
func TestAnOwnerWhoseDirectoryIsNoLongerNamedSavesNothing(t *testing.T) {
	for name, replaced := range map[string]bool{
		"moved away": false,
		"replaced":   true,
	} {
		t.Run(name, func(t *testing.T) {
			r, target := profile(t)
			held := own(t, r)
			must(t, held.SaveRegistry(background, repoport.SaveRegistryParams{
				State: state(1),
				At:    stored,
				Hold:  nil,
			}))
			directory := filepath.Dir(target)
			must(t, os.Rename(directory, directory+".moved"))
			if replaced {
				must(t, os.Mkdir(directory, 0o700))
			}
			check(t, held.SaveRegistry(background, repoport.SaveRegistryParams{
				State: state(2),
				At:    stored,
				Hold:  nil,
			}), notSaved)
			check(t, held.ConfirmRegistry(background, repoport.ConfirmRegistryParams{
				Next:     state(1),
				Previous: nil,
			}), unsure)
			if _, err := held.FindRegistry(background); err == nil {
				t.Fatal("read from a directory nobody names")
			}
			if got := content(t, filepath.Join(directory+".moved", fileName)); !bytes.Equal(got, written(t, 1)) {
				t.Fatalf("%s", got)
			}
			if replaced && len(names(t, target)) != 0 {
				t.Fatal(names(t, target))
			}
		})
	}
}

func TestNewKeepsTheFileInItsLiveTasksFolder(t *testing.T) {
	state := t.TempDir()
	repository, err := New(state)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(state, "live-tasks"); repository.directory != want {
		t.Fatalf("directory = %q, want %q", repository.directory, want)
	}
	if _, err := New("live-tasks"); err == nil {
		t.Fatal("a relative state directory was accepted")
	}
}
