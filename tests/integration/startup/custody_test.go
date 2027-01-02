//go:build darwin || linux

package startup_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	recoveryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	launchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/tests/support/role"
)

// warm composes one runtime, so that a later comparison of descriptors sees
// only what one composition owns and not what the process opens once.
func warm(t *testing.T) {
	t.Helper()
	if err := role.Start(t, role.Mutable(t, role.First(t)), role.Generation).Close(); err != nil {
		t.Fatal(err)
	}
}

// The start of a host launch and of a fresh session, as the constructors and
// their state files appear. The order is the custody order: a move that
// changes it has to change this trace.
func TestNativeRuntimeStartOpensItsOwnersInCustodyOrder(t *testing.T) {
	role.Native(t)
	warm(t)
	for name, want := range map[string][]string{
		"host": {
			"computer/computer-access.json", "computer/computer-access.lock",
			"handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim",
			"results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json",
			"mutation store", "computer/.mutation-writer.lock",
		},
		"fresh": {
			"computer/computer-access.json", "computer/computer-access.lock",
			"fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim",
			"results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-*/chat/chat-lifecycle.json",
			"mutation store", "computer/.mutation-writer.lock", "mutation history",
		},
	} {
		t.Run(name, func(t *testing.T) {
			started := role.Mutable(t, role.First(t))
			// A fresh session is started without a Codex host slot.
			if name == "fresh" {
				started.StartupMode = "fresh"
			} else {
				started.CodexRead = &launchcli.Read{
					HostID:      "codex",
					TrustedTemp: filepath.Join(started.Profile.Root, "tmp"),
				}
			}
			probe := role.NewProbe(t, started.Profile.Root)
			before := role.Descriptors()
			composed, err := role.Open(probe, started, "generation-1")
			if err != nil {
				t.Fatal(err)
			}
			probe.Look()
			if err := composed.Close(); err != nil {
				t.Fatal(err)
			}
			if leaked := role.Opened(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
			if !slices.Equal(probe.Trace, want) {
				t.Fatalf("start trace:\n%q", probe.Trace)
			}
		})
	}
}

// A start that fails at any step releases every owner an earlier step opened,
// opens nothing later and reports that step's own failure. Where two steps
// are damaged at once, the reported one is the step that runs first.
func TestNativeRuntimeStartStopsAtTheFailedStepAndReleasesEarlierOwners(t *testing.T) {
	role.Native(t)
	warm(t)
	chmod := func(t *testing.T, started role.Launch, child string) {
		if err := os.Chmod(filepath.Join(started.Profile.Root, child), 0750); err != nil {
			t.Error(err)
		}
	}
	write := func(t *testing.T, path, data string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	pending := func(t *testing.T, started role.Launch) {
		write(t, recoveryrepo.PendingPath(started.Profile.Root), "{}", 0600)
	}
	fresh := func(started *role.Launch) { started.StartupMode = "fresh" }
	loseClaim := func(t *testing.T, started role.Launch) func() {
		return func() {
			claim := filepath.Join(started.Profile.Root, "chat", "fresh-session.claim")
			if err := os.Rename(claim, claim+".retained"); err != nil {
				t.Error(err)
			}
		}
	}
	for name, row := range map[string]struct {
		fault func(*testing.T, *role.Launch, *role.Probe)
		want  string
		trace []string
	}{
		"launch-before-pending-recovery": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				started.OwnerID = ""
				pending(t, *started)
			},
			want: "PROFILE_BINDING_INVALID",
		},
		"pending-recovery-before-profile": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				pending(t, *started)
				chmod(t, *started, "chat")
			},
			want: "CHAT_HANDOFF_REFUSED",
		},
		"profile-before-access-store": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				chmod(t, *started, "task")
				started.StoreMode = "open"
			},
			want: "PROFILE_ROOT_REFUSED",
		},
		"access-store-before-fresh-claim": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				fresh(started)
				started.StoreMode = "open"
				write(t, filepath.Join(started.Profile.Root, "chat", "chat-lifecycle.claim"), "", 0644)
			},
			want:  "COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)",
			trace: []string{"computer/computer-access.lock"},
		},
		"fresh-claim": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				fresh(started)
				write(t, filepath.Join(started.Profile.Root, "chat", "chat-lifecycle.claim"), "", 0644)
			},
			want:  "FRESH_SESSION_CLAIM_UNCONFIRMED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim"},
		},
		"fresh-journal": {
			fault: func(t *testing.T, started *role.Launch, probe *role.Probe) {
				fresh(started)
				probe.Cancel = "journal"
			},
			want:  "CHAT_JOURNAL_CANCELLED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal"},
		},
		"handoff-store": {
			fault: func(_ *testing.T, _ *role.Launch, probe *role.Probe) { probe.Cancel = "handoff store" },
			want:  "CHAT_HANDOFF_STORE_CANCELLED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store"},
		},
		// The handoff store is recorded before it opens the journal.
		"handoff-open": {
			fault: func(_ *testing.T, _ *role.Launch, probe *role.Probe) { probe.Cancel = "journal" },
			want:  "CHAT_JOURNAL_CANCELLED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal"},
		},
		"profile-recheck-after-journal": {
			fault: func(t *testing.T, started *role.Launch, probe *role.Probe) {
				probe.On, probe.Act = "journal", func() { chmod(t, *started, "task") }
			},
			want:  "PROFILE_ROOT_REFUSED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim"},
		},
		"results": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				write(t, filepath.Join(started.Profile.Root, "chat", "chat-results"), "", 0600)
			},
			want:  "CHAT_RESULT_STORAGE_REFUSED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results"},
		},
		"chat-lifecycle": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				write(t, filepath.Join(started.Profile.Root, "chat", "chat-lifecycle.json"), "{}", 0600)
			},
			want:  "CHAT_LIFECYCLE_UNSETTLED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle"},
		},
		"file-policies": {
			fault: func(_ *testing.T, started *role.Launch, _ *role.Probe) {
				started.Home = filepath.Join(started.Profile.Root, `back\slash`)
			},
			want:  "WORKSPACE_INVALID_REQUEST (native-workspace)",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json"},
		},
		"mutation-store": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				if err := os.Remove(filepath.Join(started.Profile.Root, "computer", "mutations")); err != nil {
					t.Fatal(err)
				}
			},
			want:  "COMPUTER_MUTATION_STORE_UNAVAILABLE",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json", "mutation store"},
		},
		"mutation-history": {
			fault: func(t *testing.T, started *role.Launch, _ *role.Probe) {
				fresh(started)
				write(t, filepath.Join(started.Profile.Root, "computer", "mutations", strings.Repeat("a", 64)+".json"), "{}", 0600)
			},
			want:  "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\nCOMPUTER_MUTATION_STORE_NOT_PRESERVED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim", "results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-*/chat/chat-lifecycle.json", "mutation store", "computer/.mutation-writer.lock", "mutation history"},
		},
		"profile-recheck-after-settings": {
			fault: func(t *testing.T, started *role.Launch, probe *role.Probe) {
				probe.On, probe.Act = "mutation store", func() { chmod(t, *started, "task") }
			},
			want:  "PROFILE_ROOT_REFUSED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json", "mutation store", "computer/.mutation-writer.lock"},
		},
		// The history of the launch verifies the roots as it is composed, without
		// a Settings step to recheck them and before the Codex read.
		"profile-recheck-by-history": {
			fault: func(t *testing.T, started *role.Launch, probe *role.Probe) {
				started.SettingsMutations = false
				started.CodexRead = &launchcli.Read{
					HostID:      "codex",
					TrustedTemp: filepath.Join(started.Profile.Root, "tmp"),
				}
				probe.On, probe.Act = "chat lifecycle", func() { chmod(t, *started, "task") }
			},
			want:  "PROFILE_ROOT_REFUSED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json"},
		},
		"claim-lost-during-settings": {
			fault: func(t *testing.T, started *role.Launch, probe *role.Probe) {
				fresh(started)
				probe.On, probe.Act = "mutation history", loseClaim(t, *started)
			},
			want:  "FRESH_SESSION_CLAIM_UNCONFIRMED\nFRESH_SESSION_CLAIM_UNCONFIRMED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim", "results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-*/chat/chat-lifecycle.json", "mutation store", "computer/.mutation-writer.lock", "mutation history", "chat/fresh-session.claim.retained"},
		},
		"claim-lost-without-settings": {
			fault: func(t *testing.T, started *role.Launch, probe *role.Probe) {
				fresh(started)
				started.SettingsMutations = false
				probe.On, probe.Act = "chat lifecycle", loseClaim(t, *started)
			},
			want:  "FRESH_SESSION_CLAIM_UNCONFIRMED\nFRESH_SESSION_CLAIM_UNCONFIRMED",
			trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim", "results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-session.claim.retained", "chat/fresh-*/chat/chat-lifecycle.json"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			started := role.Mutable(t, role.First(t))
			probe := role.NewProbe(t, started.Profile.Root)
			row.fault(t, &started, probe)
			probe.Ignore(t)
			before := role.Descriptors()
			failed, err := role.Open(probe, started, "generation-1")
			if failed != nil {
				_ = failed.Close()
				t.Fatalf("faulted start admitted: %q", probe.Trace)
			}
			probe.Look()
			if err == nil || err.Error() != row.want {
				t.Errorf("failure %q", err)
			}
			if !slices.Equal(probe.Trace, row.trace) {
				t.Errorf("trace %q", probe.Trace)
			}
			if leaked := role.Opened(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v after %v", leaked, err)
			}
		})
	}
}

// A composition that fails part way releases every descriptor it had opened and
// reports the constructor's own failure.
func TestNativeRuntimeFailedCompositionReleasesEverythingBuilt(t *testing.T) {
	warm(t)
	for name, row := range map[string]struct {
		want  string
		fault func(*testing.T, *role.Launch)
	}{
		"access-store": {"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)", func(_ *testing.T, started *role.Launch) { started.StoreMode = "open" }},
		"journal": {"CHAT_LIFECYCLE_UNSETTLED", func(t *testing.T, started *role.Launch) {
			if err := os.WriteFile(filepath.Join(started.Profile.Root, "chat", "chat-lifecycle.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		// The mutations directory is never provisioned: everything up to the
		// connector is built before this constructor refuses.
		"mutation-store": {"COMPUTER_MUTATION_STORE_UNAVAILABLE", func(_ *testing.T, started *role.Launch) { started.SettingsMutations = true }},
		// A fresh start reads retained process history before any method exists;
		// an unreadable record refuses the whole composition.
		"fresh-process-history": {"FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\nCOMPUTER_MUTATION_STORE_NOT_PRESERVED", func(t *testing.T, started *role.Launch) {
			started.StartupMode, started.SettingsMutations = "fresh", true
			mutations := filepath.Join(started.Profile.Root, "computer", "mutations")
			if err := os.Mkdir(mutations, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(mutations, strings.Repeat("a", 64)+".json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			started := role.First(t)
			row.fault(t, &started)
			before := role.Descriptors()
			failed, err := role.Open(context.Background(), started, "generation-1")
			if failed != nil {
				_ = failed.Close()
				t.Fatal("faulted composition admitted")
			}
			// The exact text names the constructor that failed and shows that
			// releasing the others added no failure of its own.
			if err == nil || err.Error() != row.want {
				t.Fatal("constructor failure", err)
			}
			if leaked := role.Opened(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v after %v", leaked, err)
			}
		})
	}
}

// A launch without a host lifetime opens only the strict journal: it has no
// handoff, no retirement, no history and no archive.
func TestNativeLaunchWithoutHostLifetimeHasNoHandoffOrHistory(t *testing.T) {
	role.Native(t)
	started := role.First(t)
	started.HostLifetimeID, started.ChildLaunchID = "", ""
	runtime := role.Start(t, started, role.Generation)
	for name := range runtime.Methods() {
		if strings.HasPrefix(name, "core.") || strings.HasPrefix(name, "chat.history.") || strings.HasPrefix(name, "chat.retired.") {
			t.Fatal("a launch without a host lifetime serves", name)
		}
	}
	chat := filepath.Join(started.Profile.Root, "chat")
	if _, err := os.Lstat(filepath.Join(chat, "chat-lifecycle.claim")); err != nil {
		t.Fatal("the journal is not open:", err)
	}
	if _, err := os.Lstat(filepath.Join(chat, "chat-handoff.claim")); !os.IsNotExist(err) {
		t.Fatal("a launch without a host lifetime claimed the handoff:", err)
	}
}
