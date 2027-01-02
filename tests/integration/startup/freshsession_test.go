//go:build darwin || linux

package startup_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatlifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	computerlifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	launchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
)

// abandonedRun is a launch over the profile of a run that ended without a
// retirement and left a write whose outcome is unknown.
func abandonedRun(t *testing.T) role.Launch {
	t.Helper()
	role.Native(t)
	abandoned := role.Mutable(t, role.First(t))
	workspace := filepath.Join(abandoned.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"note.md":       "retained native recovery text\n",
		"untouched.txt": "unrequested recovery canary\n",
	} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := role.Start(t, abandoned, role.Generation).Close(); err != nil {
		t.Fatal(err)
	}
	computer := filepath.Join(abandoned.Profile.Root, "computer")
	var root unix.Stat_t
	if err := unix.Lstat(computer, &root); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	records, err := mutationrepo.New(ctx, mutationrepo.Root{
		Path:     computer,
		Device:   uint64(root.Dev),
		Inode:    root.Ino,
		OwnerUID: root.Uid,
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := mutation.NewPrepared(mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: "unknown-write",
			OwnerID:     abandoned.OwnerID,
			ProfileID:   abandoned.Profile.ProfileID,
			ComputerID:  abandoned.ComputerID,
		},
		ComputerGeneration: 1,
		WorkspaceID:        "00000000-0000-4000-8000-000000000004",
		RelativePath:       "note.md",
		RequestDigest:      strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := records.AdmitMutation(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	unknown, err := prepared.Refuse(mutation.Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(records.SaveMutation(ctx, unknown), records.Close()); err != nil {
		t.Fatal(err)
	}
	abandoned.StoreMode, abandoned.SettingsMutations = "open", false
	abandoned.HostLifetimeID, abandoned.ChildLaunchID = "recovery-host", "recovery-child"
	return abandoned
}

// retained is every file the runs before left in the profile, by content,
// identity and change time. A read may update the access time.
func retained(t *testing.T, abandoned role.Launch) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"chat", "task", filepath.Join("computer", "mutations"), "workspace"} {
		err := filepath.WalkDir(filepath.Join(abandoned.Profile.Root, name), func(path string, entry os.DirEntry, err error) error {
			if name == "workspace" && errors.Is(err, os.ErrNotExist) {
				out[name] = "absent"
				return nil
			}
			if err != nil || entry.IsDir() && name != "workspace" {
				return err
			}
			var data []byte
			if entry.Type().IsRegular() {
				if data, err = os.ReadFile(path); err != nil {
					return err
				}
			} else if !entry.IsDir() {
				return fmt.Errorf("unexpected file kind: %s", path)
			}
			var at unix.Stat_t
			if err := unix.Lstat(path, &at); err != nil {
				return err
			}
			out[strings.TrimPrefix(path, abandoned.Profile.Root)] = fmt.Sprintf("%o:%d:%d:%d:%d:%d:%d:%v:%v:%s", at.Mode, at.Dev, at.Ino, at.Uid, at.Gid, at.Nlink, at.Size, at.Mtim, at.Ctim, data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// A signed-out packaged host still waits for the next settings state. Fresh
// drain must end that wait before the host closes the inherited pipe.
func TestFreshSessionEndsTheDocumentWaitBeforeDrainReply(t *testing.T) {
	abandoned := role.Stateful(t, abandonedRun(t))
	abandoned.StartupMode, abandoned.SettingsMutations = "fresh", true
	r := role.Start(t, abandoned, "fresh-idle-settings")
	// wait asks for a settings state later than any.
	wait := func(within time.Duration) (*envelope.Outcome, error) {
		return r.Ask(context.Background(), "computer.settings.document.next", "", map[string]string{
			"after":          "18446744073709551615",
			"deadlineMillis": fmt.Sprint(time.Now().Add(within).UnixMilli()),
		})
	}
	type answer struct {
		out *envelope.Outcome
		err error
	}
	done := make(chan answer, 1)
	go func() {
		out, err := wait(10 * time.Second)
		done <- answer{out, err}
	}()
	if closed := r.Call(t, "core.fresh.close", "close-idle-settings", wire.CoreFreshClose{}); closed.Status != "ok" {
		t.Fatal("current fresh drain failed", closed)
	}
	select {
	case got := <-done:
		if got.err != nil || got.out.Code != "settings_document_quiet" {
			t.Fatal("poll lost instead of quiesced", got.out, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("the drained reply left the settings wait running")
	}
	if later, err := wait(100 * time.Millisecond); err != nil || later.Status != "unavailable" || later.Code != "settings_document_quiet" {
		t.Fatal("a later wait was admitted", later, err)
	}
}

// Disposable native stores only, with no Electron, provider, Shell, process
// cleanup or real-profile admission. Existing UNKNOWN bytes remain historical.
func TestFreshSessionRetainsHistoryWithoutPreviousRetirement(t *testing.T) {
	abandoned := abandonedRun(t)
	before := retained(t, abandoned)
	abandoned.StartupMode = "fresh"
	var earlier []string
	for _, gen := range []string{"fresh-a", "fresh-b"} {
		r, err := role.Open(context.Background(), abandoned, gen)
		if err != nil {
			t.Fatal(err)
		}
		claim := filepath.Join(abandoned.Profile.Root, "chat", "fresh-session.claim")
		if claimUnlocked(t, claim) {
			t.Fatal("running session holds no claim")
		}
		if _, ok := r.Methods()["core.retirement.prepare"]; ok {
			t.Fatal("old retirement route exposed")
		}
		for name := range r.Methods() {
			if strings.HasPrefix(name, "computer.process.") || slices.Contains([]string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.remove", "computer.workspace.mutation.read"}, name) {
				t.Fatal("fresh run without settings mutations offers", name)
			}
		}
		sessions, err := filepath.Glob(filepath.Join(abandoned.Profile.Root, "chat", "fresh-*", "chat", "*"))
		if err != nil || !slices.ContainsFunc(sessions, func(file string) bool { return !slices.Contains(earlier, file) }) {
			t.Fatal("Chat state was not opened under the new session root", sessions, err)
		}
		earlier = sessions
		if out := r.Call(t, "core.fresh.close", "close-current", wire.CoreFreshClose{}); out.Status != "ok" {
			t.Fatal(out)
		}
		if repeated := r.Call(t, "core.fresh.close", "second-close", wire.CoreFreshClose{}); repeated.Status != "refused" {
			t.Fatal("fresh drain was admitted twice", repeated)
		}
		if err = r.Close(); err != nil {
			t.Fatal(err)
		}
		if !claimUnlocked(t, claim) {
			t.Fatal("closed runtime retained the claim")
		}
		after := retained(t, abandoned)
		for key, value := range before {
			if after[key] != value {
				t.Fatalf("historical state changed: %s", key)
			}
		}
	}
	// The ordinary consumed-journal path still refuses missing previous drain.
	abandoned.StartupMode = "normal"
	if r, err := role.Open(context.Background(), abandoned, "ordinary-unconfirmed"); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("previous retirement guard weakened")
	}
}

// claimUnlocked reports whether an independent open file can take the flock.
func claimUnlocked(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}

// The fresh start of the launch root comes before this start creates anything: a
// member that stays refuses it with the profile untouched, and one that is just
// leaving is waited for.
func TestFreshSessionTakesTheLaunchRootBeforeItCreatesAnything(t *testing.T) {
	abandoned := abandonedRun(t)
	abandoned.StartupMode = "fresh"
	abandoned = role.Stateful(t, abandoned)
	root := filepath.Join(abandoned.StateDirectory, "secure-mcp-connector", "computer-authority")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	markers, err := computerlifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	member, err := markers.LockLifetime(context.Background(), repoport.LockLifetimeParams{
		Exclusive: false,
		Wait:      0,
	})
	if err != nil {
		t.Fatal(err)
	}
	before := retained(t, abandoned)
	if r, err := role.Open(context.Background(), abandoned, "beside-a-member"); r != nil || err == nil {
		t.Fatal("started beside a living member", err)
	}
	if after := retained(t, abandoned); !maps.Equal(before, after) {
		t.Fatal("a refused start created something")
	}
	released := make(chan error, 1)
	time.AfterFunc(300*time.Millisecond, func() { released <- member.Release() })
	r, err := role.Open(context.Background(), abandoned, "after-a-member")
	if err != nil {
		t.Fatal("a member that was leaving failed the start", err)
	}
	if err := errors.Join(<-released, r.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestFreshSessionAbandonedGenerationIsNeverReopened(t *testing.T) {
	given := abandonedRun(t)
	before := retained(t, given)
	given.StartupMode = "fresh"
	first, err := role.Open(context.Background(), given, "abandoned-session")
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	abandoned := retained(t, given)
	if repeated, err := role.Open(context.Background(), given, "abandoned-session"); repeated != nil || err == nil {
		if repeated != nil {
			_ = repeated.Close()
		}
		t.Fatal("same generation was reopened")
	}
	if !maps.Equal(abandoned, retained(t, given)) {
		t.Fatal("a refused start changed the abandoned generation")
	}
	next, err := role.Open(context.Background(), given, "independent-session")
	if err != nil {
		t.Fatal(err)
	}
	if err = next.Close(); err != nil {
		t.Fatal(err)
	}
	after := retained(t, given)
	for key, value := range before {
		if after[key] != value {
			t.Fatal("original history changed", key)
		}
	}
	// Nothing was said in the abandoned session: a later start removes it whole
	// and changes nothing else.
	session := "/chat/fresh-" + fmt.Sprintf("%x", sha256.Sum256([]byte("abandoned-session")))
	if _, stood := abandoned[session+"/chat/chat-lifecycle.json"]; !stood {
		t.Fatal("the abandoned generation left no journal")
	}
	if _, err := os.Lstat(given.Profile.Root + session); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the folder of the abandoned generation stayed", err)
	}
	for key, value := range abandoned {
		now, stands := after[key]
		if strings.HasPrefix(key, session+"/") {
			if stands {
				t.Fatal("a part of the abandoned generation stayed", key)
			}
		} else if now != value {
			t.Fatal("the abandoned generation's start or its removal changed", key)
		}
	}
}

func TestFreshSessionRefusesCurrentOwner(t *testing.T) {
	role.Native(t)
	abandoned := role.Mutable(t, role.First(t))
	role.Start(t, abandoned, role.Generation)
	before := retained(t, abandoned)
	abandoned.StoreMode = "open"
	abandoned.StartupMode = "fresh"
	abandoned.SettingsMutations = false
	if r, err := role.Open(context.Background(), abandoned, "competing"); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("active owner admitted")
	}
	after := retained(t, abandoned)
	for key, value := range before {
		if after[key] != value {
			t.Fatal("conflict mutated historical state", key)
		}
	}
}

func TestFreshSessionRefusesUnsafeOrPartialOriginalClaims(t *testing.T) {
	for _, kind := range []string{"partial", "mode", "symlink", "root-mode"} {
		t.Run(kind, func(t *testing.T) {
			abandoned := abandonedRun(t)
			root := filepath.Join(abandoned.Profile.Root, "chat")
			claim := filepath.Join(root, "chat-lifecycle.claim")
			switch kind {
			case "partial":
				if err := os.Rename(claim, claim+".retained"); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(claim, 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Rename(claim, claim+".retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(claim+".retained", claim); err != nil {
					t.Fatal(err)
				}
			case "root-mode":
				if err := os.Chmod(root, 0755); err != nil {
					t.Fatal(err)
				}
			}
			var before map[string]string
			if kind != "symlink" {
				before = retained(t, abandoned)
			}
			abandoned.StartupMode = "fresh"
			if r, err := role.Open(context.Background(), abandoned, "unsafe-original"); r != nil || err == nil {
				if r != nil {
					_ = r.Close()
				}
				t.Fatal("unsafe original claims admitted")
			}
			if kind == "symlink" {
				if target, err := os.Readlink(claim); err != nil || target != claim+".retained" {
					t.Fatal("symlink was repaired", target, err)
				}
			} else {
				after := retained(t, abandoned)
				for key, value := range before {
					if after[key] != value {
						t.Fatal("unsafe historical bytes changed", key)
					}
				}
			}
			matches, err := filepath.Glob(filepath.Join(root, "fresh-*", "chat"))
			if err != nil || len(matches) != 0 {
				t.Fatal("unsafe claims allowed new Chat state", matches, err)
			}
		})
	}
}

// The runtime holds the generation to the wire "id" rule before it reaches the
// claim, which is stricter than the opaque identifier rule of the kernel.
func TestFreshAdmissionRejectsNonWireGenerationBeforeClaim(t *testing.T) {
	for _, generation := range []string{"", "a b", `a"b`, "-a", "é", strings.Repeat("a", 121)} {
		abandoned := abandonedRun(t)
		abandoned.StartupMode = "fresh"
		r, err := role.Open(context.Background(), abandoned, generation)
		if r != nil || err == nil || err.Error() != profile.Fail(profile.Invalid).Error() {
			if r != nil {
				_ = r.Close()
			}
			t.Fatal("non-wire generation admitted", generation, err)
		}
		if _, err := os.Lstat(filepath.Join(abandoned.Profile.Root, "chat", "fresh-session.claim")); !os.IsNotExist(err) {
			t.Fatal("non-wire generation reached the claim", err)
		}
	}
}

func TestFreshAdmissionRejectsContradictionsWithoutChangingHistory(t *testing.T) {
	for name, change := range map[string]func(*role.Launch){
		"previous-drain": func(l *role.Launch) { l.PreviousHostDrainConfirmed = true },
		"missing-host":   func(l *role.Launch) { l.HostLifetimeID = "" },
		"missing-child":  func(l *role.Launch) { l.ChildLaunchID = "" },
		"codex-read":     func(l *role.Launch) { l.CodexRead = &launchcli.Read{} },
	} {
		t.Run(name, func(t *testing.T) {
			abandoned := abandonedRun(t)
			before := retained(t, abandoned)
			abandoned.StartupMode = "fresh"
			change(&abandoned)
			r, err := role.Open(context.Background(), abandoned, "contradictory-fresh")
			if r != nil || err == nil {
				if r != nil {
					_ = r.Close()
				}
				t.Fatal("contradictory fresh selection admitted")
			}
			after := retained(t, abandoned)
			for key, value := range before {
				if after[key] != value {
					t.Fatal("refused selection changed historical state", key)
				}
			}
			if _, err := os.Lstat(filepath.Join(abandoned.Profile.Root, "chat", "fresh-session.claim")); !os.IsNotExist(err) {
				t.Fatal("contradictory selection reached fresh claim creation", err)
			}
		})
	}
}

// The three ordinary Chat owners of one process share the root, and a fresh
// session starts beside none of them and creates nothing.
func TestFreshSessionRefusesBesideThreeOrdinaryOwnersOfOneProcess(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(parent, "chat")
	if err = os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	var up, st unix.Stat_t
	if err = unix.Lstat(parent, &up); err != nil {
		t.Fatal(err)
	}
	if err = unix.Lstat(chat, &st); err != nil {
		t.Fatal(err)
	}
	root := profile.Root{
		Path:      chat,
		ProfileID: "profile",
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
		OwnerUID:  st.Uid,
		Mode:      uint32(st.Mode),
	}
	ctx := context.Background()
	handoffs, err := handoffrepo.New(ctx, handoffrepo.RootsOf(profile.Binding{
		ProfileID: "profile",
		Root:      parent,
		Device:    uint64(up.Dev),
		Inode:     uint64(up.Ino),
	}, root))
	if err != nil {
		t.Fatal(err)
	}
	defer handoffs.Close()
	records, err := chatlifecyclerepo.New(ctx, chatlifecyclerepo.Root{
		Path:      chat,
		ProfileID: "profile",
		Device:    root.Device,
		Inode:     root.Inode,
		OwnerUID:  root.OwnerUID,
	}, chatlifecyclerepo.Limits{
		Bytes:   1048576,
		Records: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	results, err := resultrepo.NewNative(ctx, ctx, resultrepo.Root{
		Path:      chat,
		ProfileID: "profile",
		Identity: journal.Root{
			Device:   root.Device,
			Inode:    root.Inode,
			OwnerUID: root.OwnerUID,
		},
	}, journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "generation",
	}, resultrepo.TextLimits(), "create")
	if err != nil {
		t.Fatal(err)
	}
	defer results.Close()
	if s, err := freshrepo.Acquire(ctx, root, "generation"); s != nil || err == nil {
		t.Fatal("fresh session admitted beside ordinary owners", err)
	}
	if _, err = os.Lstat(filepath.Join(chat, "fresh-session.claim")); !os.IsNotExist(err) {
		t.Fatal("refused session created its claim", err)
	}
}

// A session that lost its claim, before its close or while the close drained,
// is never answered as ended.
func TestNativeFreshSessionWithALostClaimIsNotReportedDrained(t *testing.T) {
	for name, row := range map[string]struct {
		during bool
	}{
		"before the close": {},
		"during the drain": {during: true},
	} {
		t.Run(name, func(t *testing.T) {
			abandoned := role.Stateful(t, abandonedRun(t))
			abandoned.StartupMode, abandoned.SettingsMutations = "fresh", true
			runtime, err := role.Open(context.Background(), abandoned, "fresh-lost-claim")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = runtime.Close() })
			claim := filepath.Join(abandoned.Profile.Root, "chat", "fresh-session.claim")
			lose := func() {
				if err := os.Rename(claim, claim+".retained"); err != nil {
					t.Error(err)
				}
			}
			journals, err := filepath.Glob(filepath.Join(abandoned.Profile.Root, "chat", "fresh-*", "chat", "chat-lifecycle.json"))
			if err != nil || len(journals) == 0 {
				t.Fatal("the session's journal", journals, err)
			}
			before := retained(t, abandoned)
			probe := role.NewProbe(t, abandoned.Profile.Root)
			if row.during {
				probe.On, probe.Act = "settings freeze", lose
			} else {
				lose()
			}
			out, err := runtime.Ask(probe, "core.fresh.close", "close-lost", wire.CoreFreshClose{})
			if err != nil || out == nil || out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
				t.Fatal("lost claim reported drained", out, err)
			}
			// The drain that had begun ran to its end.
			if row.during {
				after := retained(t, abandoned)
				if !slices.ContainsFunc(journals, func(file string) bool {
					key := strings.TrimPrefix(file, abandoned.Profile.Root)
					return after[key] != before[key]
				}) {
					t.Fatal("the drain did not retire the journal")
				}
			}
			if status := runtime.Call(t, "core.fresh.status", "", wire.Empty{}); status.Status != "unknown" || status.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
				t.Fatal("lost claim still served", status)
			}
			if err := runtime.Close(); err == nil {
				t.Fatal("lost claim close reported clean")
			}
		})
	}
}

// From the start of its close a fresh session serves no call, while it still
// holds its claim. The close is held where it waits for the journal that the
// drain is replacing.
func TestNativeFreshSessionRefusesItsRoutesFromTheStartOfClose(t *testing.T) {
	role.Native(t)
	started := role.Mutable(t, role.First(t))
	started.StartupMode = "fresh"
	runtime, err := role.Open(context.Background(), started, "fresh-closing")
	if err != nil {
		t.Fatal(err)
	}
	status := func() *envelope.Outcome { return runtime.Call(t, "core.fresh.status", "", wire.Empty{}) }
	if out := status(); out.Status != "ok" {
		t.Fatal("open session refused its status", out)
	}
	entered, proceed := make(chan struct{}), make(chan struct{})
	probe := role.NewProbe(t, started.Profile.Root)
	probe.On, probe.Act = "journal replacement", func() { close(entered); <-proceed }
	drained := make(chan error, 1)
	go func() {
		_, err := runtime.Ask(probe, "core.fresh.close", "close-held", wire.CoreFreshClose{})
		drained <- err
	}()
	select {
	case <-entered:
	case err := <-drained:
		t.Fatal("the drain did not reach the journal", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- runtime.Close() }()
	// Close says nothing as it starts, so it is read from the answers.
	deadline := time.Now().Add(5 * time.Second)
	for status().Status == "ok" {
		if time.Now().After(deadline) {
			t.Fatal("close did not start")
		}
		time.Sleep(time.Millisecond)
	}
	claim := filepath.Join(started.Profile.Root, "chat", "fresh-session.claim")
	if claimUnlocked(t, claim) {
		t.Fatal("claim released before the journal")
	}
	if out := status(); out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("closing session still served", out)
	}
	close(proceed)
	if err := errors.Join(<-drained, <-closed); err != nil {
		t.Fatal(err)
	}
}
