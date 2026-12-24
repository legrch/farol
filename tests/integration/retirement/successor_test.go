//go:build darwin || linux

package retirement_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/role"
)

// recorded is a first run whose clean exit is recorded, which admits one
// successor.
func recorded(t *testing.T) role.Launch {
	t.Helper()
	launch, observed := closed(t)
	if err := role.Record(context.Background(), launch, observed, role.Known); err != nil {
		t.Fatal(err)
	}
	return launch
}

// chatFiles are the files of the Chat root and their bytes.
func chatFiles(t *testing.T, launch role.Launch) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := filepath.Join(launch.Profile.Root, "chat")
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

// Each store mode opens the journal only over the handoff it was made for: a
// first provisioning needs a never-used handoff and every other start consumes
// the one terminated handoff, after the host drain, for a new generation. A
// refusal precedes every write, and a consumed handoff stays consumed even when
// its journal then fails to open.
func TestNativeRetirementOpensJournalOnlyForItsModeAndGeneration(t *testing.T) {
	launch := recorded(t)
	refused := func(t *testing.T, launch role.Launch, generation string) {
		t.Helper()
		before := chatFiles(t, launch)
		if err := role.Refused(t, launch, generation); !errors.Is(err, chathandoff.Refused) {
			t.Fatal(err)
		}
		if !maps.Equal(before, chatFiles(t, launch)) {
			t.Fatal("the Chat root was written before the refusal")
		}
	}
	access := filepath.Join(launch.Profile.Root, "computer", "computer-access.json")
	t.Run("create-over-history", func(t *testing.T) {
		// The access store refuses a second creation by itself, so it is new here.
		if err := os.Rename(access, access+".kept"); err != nil {
			t.Fatal(err)
		}
		create := role.Next(launch, "2")
		create.StoreMode = "create"
		refused(t, create, "generation-2")
		if err := os.Rename(access+".kept", access); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("open-without-drain", func(t *testing.T) {
		undrained := role.Next(launch, "2")
		undrained.PreviousHostDrainConfirmed = false
		refused(t, undrained, "generation-2")
	})
	t.Run("open-same-generation", func(t *testing.T) { refused(t, role.Next(launch, "2"), role.Generation) })

	t.Run("open-never-used", func(t *testing.T) {
		unused := role.First(t)
		donor, err := os.ReadFile(access)
		if err != nil {
			t.Fatal(err)
		}
		// Only the access store was provisioned, as after a first start that
		// ended right behind it.
		if err := os.WriteFile(filepath.Join(unused.Profile.Root, "computer", "computer-access.json"), donor, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := role.Refused(t, role.Next(unused, "2"), "generation-2"); !errors.Is(err, chathandoff.Refused) {
			t.Fatal("a never-used handoff:", err)
		}
		if _, err := os.Lstat(filepath.Join(unused.Profile.Root, "chat", "chat-lifecycle.claim")); !os.IsNotExist(err) {
			t.Fatal("a refused opening reached the journal", err)
		}
		_ = role.Start(t, role.First(t), "generation-2")
	})

	// The terminated handoff is consumed before the journal is touched: a
	// journal that then fails reports its own failure and leaves no second try.
	journal := filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json")
	original, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	var failure *chatrepo.Failure
	if err := role.Refused(t, role.Next(launch, "2"), "generation-2"); !errors.As(err, &failure) {
		t.Fatal("damaged journal", err)
	}
	if err := os.WriteFile(journal, original, 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, role.Next(launch, "3"), "generation-3")
}

// A consumed successor reads the history of its predecessor, which is empty here.
func TestNativeRetirementSuccessorCarriesHistory(t *testing.T) {
	next := role.Start(t, role.Next(recorded(t), "2"), "generation-2")
	page := role.Data[wire.ChatHistoryPage](t, next.Call(t, "chat.history.list", "", wire.ChatHistoryListRequest{}))
	if page.Total != 0 || page.Entries == nil {
		t.Fatalf("history: %+v", page)
	}
}

// A result store that is missing or damaged refuses the successor, which
// neither creates nor repairs it.
func TestNativeRetainedMissingOrCorruptStoreRefusesSuccessorWithoutRepair(t *testing.T) {
	const corrupt = "corrupt controlled claim"
	for _, fault := range []string{"missing", "claim"} {
		t.Run(fault, func(t *testing.T) {
			launch := recorded(t)
			store := filepath.Join(launch.Profile.Root, "chat", "chat-results")
			claim := filepath.Join(store, "chat-results.claim")
			if fault == "missing" {
				if err := os.Rename(store, store+"-withheld"); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(claim, []byte(corrupt), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
			if fault == "missing" {
				if _, err := os.Lstat(store); !os.IsNotExist(err) {
					t.Fatal("the refused start made a new result store", err)
				}
			} else if got, err := os.ReadFile(claim); err != nil || string(got) != corrupt {
				t.Fatal("the refused start repaired the claim", err)
			}
		})
	}
}
