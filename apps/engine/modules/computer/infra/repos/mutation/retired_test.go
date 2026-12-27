//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	fencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	"golang.org/x/sys/unix"
)

// retiredRoot is a launch root with the directory an earlier release kept its
// mutation records in.
func retiredRoot(t *testing.T) (Retired, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "mutations")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return Retired{Root: root}, directory
}

// line is the record of a state as it was stored, and its name.
func line(t *testing.T, state *domain.State) (string, []byte) {
	t.Helper()
	raw, err := encode(state)
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordKey(state.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	return name, raw
}

func put(t *testing.T, directory, name string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, state *domain.State, code, source string) *domain.State {
	t.Helper()
	got, err := state.Refuse(domain.Failure{Code: code, Source: source})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestNoRetiredRecordsAreSettled(t *testing.T) {
	r, directory := retiredRoot(t)
	for _, step := range []func() error{
		func() error { return nil },
		func() error { return os.Remove(directory) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
		if settled, err := r.Settled(context.Background()); err != nil || !settled {
			t.Fatal(settled, err)
		}
	}
	// Reading makes no directory.
	if _, err := os.Lstat(directory); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// Each phase as the earlier release stored it, beside a settled record.
func TestARetiredRecordIsSettledByItsPhase(t *testing.T) {
	_, _, open := fixture()
	other := open.Binding()
	other.Identity.OperationID = "other"
	beside, err := domain.NewPrepared(other)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		state *domain.State
		want  bool
	}{
		"prepared":        {open, false},
		"completed":       {completed(t, open), true},
		"failed":          {refused(t, open, "WORKSPACE_NOT_FOUND", "native-workspace"), true},
		"refused":         {refused(t, open, "AUTHORITY_EXPIRED", "task-grant"), true},
		"unknown":         {refused(t, open, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace"), false},
		"unknown, stored": {refused(t, open, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store"), false},
	} {
		t.Run(name, func(t *testing.T) {
			r, directory := retiredRoot(t)
			key, raw := line(t, c.state)
			put(t, directory, key, raw)
			settledKey, settledRaw := line(t, completed(t, beside))
			put(t, directory, settledKey, settledRaw)
			if settled, err := r.Settled(context.Background()); err != nil || settled != c.want {
				t.Fatal(settled, err)
			}
			for name, want := range map[string][]byte{key: raw, settledKey: settledRaw} {
				if got, err := os.ReadFile(filepath.Join(directory, name)); err != nil || !bytes.Equal(got, want) {
					t.Fatal("a record was changed", err)
				}
			}
		})
	}
}

// The line itself, as the TypeScript store of that release wrote a refusal.
func TestARetiredLineIsReadAsItWasWritten(t *testing.T) {
	_, _, open := fixture()
	r, directory := retiredRoot(t)
	key, raw := line(t, refused(t, open, "WORKSPACE_NOT_FOUND", "native-workspace"))
	written := `{"schemaVersion":1,"kind":"workspace_mutation","record":{"identity":{"operationId":"op","ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":7,"participantId":"participant"},"workspaceId":"work","requestDigest":"` +
		strings.Repeat("a", 64) + `","phase":"failed","outcome":{"code":"WORKSPACE_NOT_FOUND","source":"native-workspace"}}}` + "\n"
	if string(raw) != written {
		t.Fatalf("%q", raw)
	}
	put(t, directory, key, []byte(written))
	if settled, err := r.Settled(context.Background()); err != nil || !settled {
		t.Fatal(settled, err)
	}
}

// Every code the earlier release stored for a refusal is still read.
func TestEveryRetiredRefusalIsRead(t *testing.T) {
	_, _, open := fixture()
	for _, code := range strings.Fields(`WORKSPACE_INVALID_REQUEST WORKSPACE_POLICY_TOO_LARGE
		WORKSPACE_MUTATION_CANCELLED WORKSPACE_HELPER_UNTRUSTED WORKSPACE_INTERPRETER_UNTRUSTED
		WORKSPACE_PATH_REFUSED WORKSPACE_ROOT_CHANGED WORKSPACE_NOT_FOUND WORKSPACE_NOT_A_FILE
		WORKSPACE_FILE_TOO_LARGE WORKSPACE_MUTATION_CONFLICT WORKSPACE_NOT_TEXT WORKSPACE_EDIT_NO_MATCH
		WORKSPACE_EDIT_NOT_UNIQUE WORKSPACE_EDIT_OVERLAP WORKSPACE_HELPER_FAILED
		AUTHORITY_OWNER_MISMATCH AUTHORITY_TASK_MISMATCH AUTHORITY_COMPUTER_MISMATCH AUTHORITY_EXPIRED
		AUTHORITY_INFLATION_DENIED AUTHORITY_CAPABILITY_DENIED AUTHORITY_PATH_DENIED AUTHORITY_NETWORK_DENIED
		AUTHORITY_COMMAND_DENIED AUTHORITY_MUTATION_OWNERSHIP_DENIED`) {
		r, directory := retiredRoot(t)
		key, raw := line(t, refused(t, open, code, "native-workspace"))
		put(t, directory, key, raw)
		if settled, err := r.Settled(context.Background()); err != nil || !settled {
			t.Fatal(code, settled, err)
		}
	}
}

// What is no settled record of the earlier release never answers as settled,
// and what cannot be read is an error.
func TestARetiredEntryThatIsNoSettledRecord(t *testing.T) {
	_, _, open := fixture()
	key, raw := line(t, completed(t, open))
	link := func(place func(string, string) error) func(*testing.T, string) {
		return func(t *testing.T, directory string) {
			target := filepath.Join(filepath.Dir(directory), "target")
			if err := os.WriteFile(target, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := place(target, filepath.Join(directory, key)); err != nil {
				t.Fatal(err)
			}
		}
	}
	file := func(name string, raw []byte) func(*testing.T, string) {
		return func(t *testing.T, directory string) { put(t, directory, name, raw) }
	}
	scoped := open.Binding()
	scoped.Identity = domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	scoped.RelativePath = "file.md"
	state, err := domain.NewPrepared(scoped)
	if err != nil {
		t.Fatal(err)
	}
	scopedKey, scopedRaw := line(t, completed(t, state))
	for name, c := range map[string]struct {
		place      func(*testing.T, string)
		unreadable bool
	}{
		"a foreign name":        {file("notes.txt", raw), false},
		"a temporary record":    {file("."+key+".tmp-0011223344556677", raw), false},
		"another record's name": {file(strings.Repeat("a", 64)+".json", raw), false},
		"an empty file":         {file(key, nil), true},
		"no JSON":               {file(key, []byte("{")), true},
		"an unknown phase":      {file(key, bytes.Replace(raw, []byte(`"completed"`), []byte(`"finished"`), 1)), true},
		"a later version":       {file(key, bytes.Replace(raw, []byte(`"schemaVersion":1`), []byte(`"schemaVersion":9`), 1)), true},
		"an oversized file":     {file(key, bytes.Repeat([]byte(" "), maxRecordBytes+1)), true},
		"another scope":         {file(scopedKey, scopedRaw), true},
		"a symbolic link":       {link(os.Symlink), true},
		"a second hard link":    {link(os.Link), true},
		"a directory": {func(t *testing.T, directory string) {
			if err := os.Mkdir(filepath.Join(directory, key), 0o700); err != nil {
				t.Fatal(err)
			}
		}, true},
		"a pipe": {func(t *testing.T, directory string) {
			if err := unix.Mkfifo(filepath.Join(directory, key), 0o600); err != nil {
				t.Fatal(err)
			}
		}, true},
		"a file others may read": {func(t *testing.T, directory string) {
			put(t, directory, key, raw)
			if err := os.Chmod(filepath.Join(directory, key), 0o644); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, directory := retiredRoot(t)
			c.place(t, directory)
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				settled, err := r.Settled(context.Background())
				if settled || (err != nil) != c.unreadable {
					t.Error(settled, err)
				}
				if c.unreadable && err != nil && !strings.HasPrefix(err.Error(), "COMPUTER_MUTATION_") && !strings.HasPrefix(err.Error(), "WORKSPACE_MUTATION_") {
					t.Error("the failure is not classified", err)
				}
			}()
			select {
			case <-answered:
			case <-time.After(10 * time.Second):
				t.Fatal("the reading hangs")
			}
		})
	}
}

func TestAnUnsafeRetiredDirectoryIsNotRead(t *testing.T) {
	for name, change := range map[string]func(*Retired, string) error{
		"others may enter": func(_ *Retired, directory string) error { return os.Chmod(directory, 0o755) },
		"a file": func(_ *Retired, directory string) error {
			return replaced(directory, os.WriteFile(directory+".new", nil, 0o600))
		},
		"a symbolic link": func(_ *Retired, directory string) error {
			return replaced(directory, os.Symlink(filepath.Dir(directory), directory+".new"))
		},
		"a link above it": func(r *Retired, _ string) error {
			link := r.Root + "-link"
			err := os.Symlink(r.Root, link)
			r.Root = link
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, directory := retiredRoot(t)
			if err := change(&r, directory); err != nil {
				t.Fatal(err)
			}
			settled, err := r.Settled(context.Background())
			if settled {
				t.Fatal("settled")
			}
			code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
		})
	}
}

// replaced puts what was made beside the directory in its place.
func replaced(directory string, made error) error {
	if made != nil {
		return made
	}
	if err := os.Remove(directory); err != nil {
		return err
	}
	return os.Rename(directory+".new", directory)
}

func TestRetiredRecordsAreBounded(t *testing.T) {
	_, _, open := fixture()
	r, directory := retiredRoot(t)
	var names []string
	for i := range maxSelfTestInventory + 1 {
		b := open.Binding()
		b.Identity.TaskEpoch = uint64(i)
		state, err := domain.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		name, raw := line(t, completed(t, state))
		put(t, directory, name, raw)
		names = append(names, name)
	}
	if settled, err := r.Settled(context.Background()); err != nil || settled {
		t.Fatal("too many records are settled", settled, err)
	}
	slices.Sort(names)
	if err := os.Remove(filepath.Join(directory, names[0])); err != nil {
		t.Fatal(err)
	}
	if settled, err := r.Settled(context.Background()); err != nil || !settled {
		t.Fatal("the last admitted number of records", settled, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	settled, err := r.Settled(ended)
	if settled {
		t.Fatal("a reading that was cut short is settled")
	}
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
}

// Exercise the old record codec through the same admission as a closed
// update. An ambiguous earlier mutation must not become safe on a reread.
func TestClosedDrainObservesRetiredMutationRecords(t *testing.T) {
	_, _, prepared := fixture()
	for name, state := range map[string]*domain.State{
		"prepared":  prepared,
		"unknown":   refused(t, prepared, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace"),
		"completed": completed(t, prepared),
	} {
		t.Run(name, func(t *testing.T) {
			records, dir := retiredRoot(t)
			if err := os.Chmod(records.Root, 0700); err != nil {
				t.Fatal(err)
			}
			key, raw := line(t, state)
			put(t, dir, key, raw)
			files, err := fencerepo.ForDrain(records.Root, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			held, err := fencesvc.DrainClosed(t.Context(), files, records, time.Now)
			if (err == nil) != (name == "completed") {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(dir, key)); err != nil || !bytes.Equal(got, raw) {
				t.Fatal("retired record changed", err)
			}
			if held == nil {
				return
			}
			defer func() {
				if err := held.Close(); err != nil {
					t.Error(err)
				}
			}()
			otherKey, pending := line(t, prepared)
			put(t, dir, otherKey, pending)
			if held.Check(t.Context()) == nil {
				t.Fatal("new work admitted")
			}
			put(t, dir, key, raw)
			if held.Check(t.Context()) == nil {
				t.Fatal("recovered a spent admission")
			}
		})
	}
}
