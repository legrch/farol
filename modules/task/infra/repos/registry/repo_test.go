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
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

var background = context.Background()

// profile is a repository over a directory that does not exist yet.
func profile(t *testing.T) (*Repository, string) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "farol-state", "live-tasks")
	r, err := New(directory)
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
	var document struct{ UpdatedAt string }
	if err := json.Unmarshal(canonical, &document); err != nil {
		t.Fatal(err)
	}
	width := 4
	if document.UpdatedAt[0] == '+' || document.UpdatedAt[0] == '-' {
		width = 7
	}
	year, err := strconv.Atoi(document.UpdatedAt[:width])
	if err != nil {
		t.Fatal(err)
	}
	rest, err := time.Parse(stampLayout, document.UpdatedAt[width:])
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(year, rest.Month(), rest.Day(), rest.Hour(), rest.Minute(), rest.Second(), rest.Nanosecond(), time.UTC)
}

type verdict struct {
	Name, Base64 string
	Text         *string
	PadTo        int
	Restore      string
	Store        struct{ Canonical, Refused *string }
}

func corpus(t *testing.T) []verdict {
	t.Helper()
	data, err := os.ReadFile("../../../../../tests/fixtures/live-task-registry-corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var read struct{ Cases []verdict }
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
			state, found, err := r.Load(background)
			if c.Store.Refused != nil {
				if !errors.Is(err, repo.ErrRegistryCorrupt) || found || len(state.Tasks) != 0 {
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
			if _, err := (registry.Registry{}).Restore(state); (err != nil) != (c.Restore == "refused") {
				t.Fatalf("restore: %v", err)
			}
			canonical := []byte(*c.Store.Canonical)
			if err := r.Save(background, state, at(t, canonical), nil); err != nil {
				t.Fatal(err)
			}
			if got := content(t, target); !bytes.Equal(got, canonical) {
				t.Fatalf("wrote\n%q\nwant\n%q", got, canonical)
			}
			again, _, err := r.Load(background)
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
	bare := registry.Task{ID: "task-a", SessionID: "session-a", TurnID: "turn-a", Label: "Task", Lifecycle: registry.Idle}
	bare.Agent.Presence, bare.Context.Presence = registry.Cleared, registry.Cleared
	absent := registry.Task{ID: "task-b", SessionID: "session-b", TurnID: "turn-b", Label: "Task", Lifecycle: registry.Idle}
	pinned := registry.Task{
		ID: "task-a", SessionID: "session-a", TurnID: "turn-a", Label: "Pinned Codex task 1",
		RequestedModel: "Account default", ObservedModel: "Observed model",
		RequestedMode: "Account default", ObservedMode: "Observed mode",
		HasComputer: true, Pinned: true, Lifecycle: registry.Completed,
		Agent: registry.AgentSummary{
			Presence: registry.Reported, Binding: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			Phase: registry.AgentCompleted, WorkspaceID: "workspace-a", Delivery: registry.DeliveryAcknowledged,
			Enforcement: registry.EnforcementVerified, ResultAvailable: true, Observation: registry.ObservationUnavailable,
		},
		Context: registry.ContextSummary{
			Presence: registry.Reported, Epoch: 3, Phase: registry.ContextConfirmed, Source: registry.SourceAgent, Code: "CONTEXT_CODE",
		},
		ConversationURL: "https://chatgpt.com/c/0123",
	}
	unresolved := registry.Task{
		ID: "task-b", SessionID: "session-b", TurnID: "turn-b", Label: "ChatGPT task 2", Lifecycle: registry.Unknown,
		Agent: registry.AgentSummary{
			Presence: registry.Reported, Phase: registry.AgentUnknown, WorkspaceID: "workspace-a",
			Delivery: registry.DeliveryPending, Enforcement: registry.EnforcementNone,
		},
		Context: registry.ContextSummary{Presence: registry.Reported, Epoch: 1, Phase: registry.ContextActive, Source: registry.SourceHistory},
	}
	for name, state := range map[string]registry.Stored{
		"empty":    {},
		"optional": {Revision: 2, Tasks: []registry.Task{bare, absent}},
		"full":     {Revision: 42, Tasks: []registry.Task{pinned, unresolved}},
	} {
		r, target := profile(t)
		if err := r.Save(background, state, stored, nil); err != nil {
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
	if _, err := New("live-tasks"); !errors.Is(err, ErrDirectory) {
		t.Fatal(err)
	}
	r, target := profile(t)
	if _, err := os.Lstat(filepath.Dir(target)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("construction touched the disk", err)
	}
	if state, found, err := r.Load(background); found || err != nil || state.Revision != 0 || state.Tasks != nil {
		t.Fatal(state, found, err)
	}
	for _, made := range []string{filepath.Dir(target), filepath.Dir(filepath.Dir(target))} {
		if info, err := os.Stat(made); err != nil || info.Mode() != os.ModeDir|0o700 {
			t.Fatal(made, err)
		}
	}
	cancelled, cancel := context.WithCancel(background)
	cancel()
	if _, _, err := r.Load(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
