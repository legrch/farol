//go:build darwin || linux

package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	policy "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	lifecycleapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

var closedInspectionNative = flag.Bool("chat-closed-inspection-native", false, "run disposable closed Chat inspection on the Lead native lane")

// Raw fixture creation, never New/Publish/recovery. Retain the entire disposable
// profile on failure. These authored tests do not inspect any owner's profile.
func closedInspectionNativeFixture(t *testing.T) (Roots, domainjournal.Scope) {
	t.Helper()
	base, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.MkdirTemp(base, "farol-chat-handoff-closedinspection-")
	if err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(parent, "chat")
	if err := os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture_root=%s retained=true", parent)
	root := func(path string) Root {
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			t.Fatal(err)
		}
		return Root{Path: path, Identity: domainjournal.Root{Device: uint64(s.Dev), Inode: uint64(s.Ino), OwnerUID: s.Uid}}
	}
	roots := Roots{Rules: canonicalRules, ProfileID: "profile", Parent: root(parent), Chat: root(chat)}
	r := historyRecord(nativeBinding(roots), "empty-origin")
	d := &memoryDisk{}
	a := historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 2))
	if err := os.WriteFile(filepath.Join(chat, claimName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for index, raw := range d.records {
		sum := sha256.Sum256(raw)
		for name, content := range map[string][]byte{stepName(index+1, "attempt"): raw, stepName(index+1, "commit"): []byte(hex.EncodeToString(sum[:]))} {
			if err := os.WriteFile(filepath.Join(chat, name), content, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return roots, a.Consumption.Next
}

type closedInspectionNativeEntry struct {
	meta   unix.Stat_t
	digest [32]byte
}

func closedInspectionNativeInventory(t *testing.T, path string) map[string]closedInspectionNativeEntry {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]closedInspectionNativeEntry)
	for _, entry := range entries {
		name := filepath.Join(path, entry.Name())
		var s unix.Stat_t
		if err := unix.Lstat(name, &s); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		result[entry.Name()] = closedInspectionNativeEntry{s, sha256.Sum256(raw)}
	}
	return result
}

func TestClosedInspectionNativeHandoffClaimHeadAndReadOnly(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("requires explicit Lead native lane")
	}
	roots, scope := closedInspectionNativeFixture(t)
	before := closedInspectionNativeInventory(t, roots.Chat.Path)
	err := WithClosedInspection(context.Background(), roots, scope, func(v ClosedInspection) error {
		if v.Head == nil || !v.Head.EmptyRetirementChain || v.Head.Record.Stage != handoff.Consumed || v.Head.Digest != v.HeadDigest {
			t.Fatal("missing canonical internal head")
		}
		if d, err := openClosedInspectionDisk(context.Background(), roots); err == nil {
			d.close()
			t.Fatal("callback lost claim lock")
		}
		v.Head.Record.Consumption.Next.BackendGeneration = "callback-mutated"
		*v.Head.Record.Terminal.ExitCode = 99
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	after := closedInspectionNativeInventory(t, roots.Chat.Path)
	if len(before) != len(after) {
		t.Fatal("created/deleted entries")
	}
	for name, b := range before {
		a, exists := after[name]
		if !exists || !descriptor.Stable(b.meta, a.meta) || b.digest != a.digest {
			t.Fatal("changed entry", name)
		}
	}
	d, err := openClosedInspectionDisk(context.Background(), roots)
	if err != nil {
		t.Fatal("claim leaked", err)
	}
	if err := d.close(); err != nil {
		t.Fatal(err)
	}
}

func TestClosedInspectionNativeHandoffRefusesStagingGapsChangesAndRelocation(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("requires explicit Lead native lane")
	}
	for _, kind := range []string{"unknown", "hidden-staging", "staging", "gap", "missing-claim", "claim-mode", "commit-digest", "callback-replacement", "relocation"} {
		if !t.Run(kind, func(t *testing.T) {
			roots, scope := closedInspectionNativeFixture(t)
			chat := roots.Chat.Path
			switch kind {
			case "unknown", "hidden-staging", "staging":
				name := unknownName
				if kind == "hidden-staging" {
					name = ".chat-handoff-staging"
				}
				if kind == "staging" {
					name = "chat-handoff-staging"
				}
				if err := os.WriteFile(filepath.Join(chat, name), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "gap":
				if err := os.Rename(filepath.Join(chat, stepName(2, "attempt")), filepath.Join(roots.Parent.Path, "retained-attempt")); err != nil {
					t.Fatal(err)
				}
			case "missing-claim":
				if err := os.Rename(filepath.Join(chat, claimName), filepath.Join(roots.Parent.Path, "retained-claim")); err != nil {
					t.Fatal(err)
				}
			case "claim-mode":
				if err := os.Chmod(filepath.Join(chat, claimName), 0644); err != nil {
					t.Fatal(err)
				}
			case "commit-digest":
				if err := os.WriteFile(filepath.Join(chat, stepName(1, "commit")), make([]byte, 64), 0600); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			err := WithClosedInspection(context.Background(), roots, scope, func(ClosedInspection) error {
				calls++
				if kind == "callback-replacement" {
					path := filepath.Join(chat, stepName(1, "attempt"))
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(path, filepath.Join(roots.Parent.Path, "retained-attempt")); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, raw, 0600); err != nil {
						t.Fatal(err)
					}
				} else if kind == "relocation" {
					if err := os.Rename(chat, filepath.Join(roots.Parent.Path, "chat.fixed-archive")); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			})
			if err == nil || kind != "callback-replacement" && kind != "relocation" && calls != 0 {
				t.Fatal("invalid observation qualified", calls, err)
			}
			if kind == "relocation" {
				chat = filepath.Join(roots.Parent.Path, "chat.fixed-archive")
			}
			if kind != "unknown" {
				if _, err := os.Lstat(filepath.Join(chat, unknownName)); !os.IsNotExist(err) {
					t.Fatal("inspection poisoned storage", err)
				}
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

func TestClosedInspectionNativeHandoffRefusesHiddenStaging(t *testing.T) {
	roots := nativeRoots(t)
	writeNamed(t, roots.Chat.Path, claimName, "", 0600)
	d, err := openClosedInspectionDisk(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.close(); err != nil {
			t.Error(err)
		}
	})
	if err := closedInspectionNoStaging(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	writeNamed(t, roots.Chat.Path, ".chat-handoff.staging", "x", 0600)
	if err := closedInspectionNoStaging(context.Background(), d); !errors.Is(err, Refused) {
		t.Fatal("hidden staging accepted", err)
	}
}

// The inspection's staging scan reaches the end of the directory, and a scan
// that cannot reach it is unavailable rather than clean.
func TestClosedInspectionNativeHandoffStagingScanReadsEveryBatch(t *testing.T) {
	const staging = ".chat-handoff.staging"
	roots := nativeRoots(t)
	writeNamed(t, roots.Chat.Path, claimName, "", 0600)
	fillUnrelated(t, roots.Chat.Path, 3*scanBatch)
	d, err := openClosedInspectionDisk(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.close(); err != nil {
			t.Error(err)
		}
	})
	if err := closedInspectionNoStaging(context.Background(), d); err != nil {
		t.Fatal("unrelated names were refused", err)
	}
	d.batch = brokenScan()
	if err := closedInspectionNoStaging(context.Background(), d); !errors.Is(err, Unavailable) {
		t.Fatal("a partial scan was trusted", err)
	}
	writeNamed(t, roots.Chat.Path, staging, "x", 0600)
	d.batch = lastBatch(staging)
	if err := closedInspectionNoStaging(context.Background(), d); !errors.Is(err, Refused) {
		t.Fatal("hidden staging of a later batch was missed", err)
	}
}

// Authored for the Lead only; the existing native flag is opt-in. Fixtures are
// disposable retained roots, never an installed profile, app or provider call.
func TestInterruptedRetirementNativeHandoffClaimCopyAndReadOnly(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane")
	}
	roots, expected, id := acknowledgedInspectionNativeFixture(t, 2)
	scope := domainjournal.Scope{ProfileID: expected.ProfileID, BackendGeneration: expected.BackendGeneration}
	before := closedInspectionNativeInventory(t, roots.Chat.Path)
	if l, err := AcquireClosedInspection(context.Background(), roots, scope); l != nil || !errors.Is(err, Refused) {
		if l != nil {
			l.Close()
		}
		t.Fatal("ordinary inspector admitted ACK-only scope", err)
	}
	l, err := AcquireInterruptedRetirementInspection(context.Background(), roots, scope)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if other, err := AcquireInterruptedRetirementInspection(context.Background(), roots, scope); err == nil {
		other.Close()
		t.Fatal("claim was not retained")
	}
	v, err := l.Observation()
	if err != nil || v.Head == nil || v.HeadStage != handoff.Acknowledged || v.Publication.Binding != expected || v.Publication.HandoffID != id || v.Head.Record.Terminal != nil || v.Head.Record.Consumption != nil {
		t.Fatal("interrupted observation differs", err)
	}
	v.Head.Record.ACK.Publication.HandoffID = "changed"
	again, err := l.Observation()
	if err != nil || again.Head.Record.ACK.Publication.HandoffID != id || l.Verify() != nil {
		t.Fatal("copy or final verification failed", err)
	}
	if l.Close() != nil || l.Close() != nil {
		t.Fatal("close failed")
	}
	after := closedInspectionNativeInventory(t, roots.Chat.Path)
	if len(before) != len(after) {
		t.Fatal("inspection changed inventory")
	}
	for name, b := range before {
		a, ok := after[name]
		if !ok || !descriptor.Stable(b.meta, a.meta) || b.digest != a.digest {
			t.Fatal("inspection changed inode or bytes", name)
		}
	}
}

func TestInterruptedRetirementNativeHandoffLateChangesSticky(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane")
	}
	for _, kind := range []string{"ACK-replacement", "relocation", "terminal-appended", "unknown-late", "cancelled"} {
		if !t.Run(kind, func(t *testing.T) {
			roots, expected, _ := acknowledgedInspectionNativeFixture(t, 2)
			scope := domainjournal.Scope{ProfileID: expected.ProfileID, BackendGeneration: expected.BackendGeneration}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l, err := AcquireInterruptedRetirementInspection(ctx, roots, scope)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			switch kind {
			case "ACK-replacement":
				path := filepath.Join(roots.Chat.Path, stepName(2, "attempt"))
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "relocation":
				if err := os.Rename(roots.Chat.Path, roots.Chat.Path+".retained"); err != nil {
					t.Fatal(err)
				}
			case "terminal-appended":
				for _, part := range []string{"attempt", "commit"} {
					name := stepName(3, part)
					if err := os.Rename(filepath.Join(roots.Parent.Path, "retained-fixture-"+name), filepath.Join(roots.Chat.Path, name)); err != nil {
						t.Fatal(err)
					}
				}
			case "unknown-late":
				if err := os.WriteFile(filepath.Join(roots.Chat.Path, unknownName), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			first := l.Verify()
			if kind == "relocation" {
				if err := os.Rename(roots.Chat.Path+".retained", roots.Chat.Path); err != nil {
					t.Fatal(err)
				}
			}
			if first == nil || l.Verify() != first {
				t.Fatal("late failure not sticky", first)
			}
			if _, err := l.Observation(); err == nil {
				t.Fatal("failed lease exposed ACK")
			}
			if l.Close() != nil || l.Close() != nil {
				t.Fatal("close failed")
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

var acknowledgedInspectionNative = flag.Bool("chat-acknowledged-inspection-native", false, "run disposable acknowledged Chat inspection on the Lead native lane")

// Reuse the retained raw-file fixture, never a store/service constructor or
// runtime operation. Move later fixture steps outside Chat to leave exactly the
// initial ACK prefix. All fixture bytes remain retained, including on failure.
func acknowledgedInspectionNativeFixture(t *testing.T, steps int) (Roots, handoff.Binding, string) {
	t.Helper()
	roots, _ := closedInspectionNativeFixture(t)
	raw, err := os.ReadFile(filepath.Join(roots.Chat.Path, stepName(2, "attempt")))
	if err != nil {
		t.Fatal(err)
	}
	ack, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for index := steps + 1; index <= 4; index++ {
		for _, kind := range []string{"attempt", "commit"} {
			name := stepName(index, kind)
			if err := os.Rename(filepath.Join(roots.Chat.Path, name), filepath.Join(roots.Parent.Path, "retained-fixture-"+name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return roots, ack.Publication.Binding, ack.Publication.HandoffID
}

func TestAcknowledgedInspectionNativeExactPrefixClaimAndReadOnly(t *testing.T) {
	if !*acknowledgedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane grant")
	}
	roots, expected, id := acknowledgedInspectionNativeFixture(t, 2)
	before := closedInspectionNativeInventory(t, roots.Chat.Path)
	l, err := AcquireAcknowledgedInspection(context.Background(), roots, expected, id)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if other, err := AcquireAcknowledgedInspection(context.Background(), roots, expected, id); err == nil {
		other.Close()
		t.Fatal("existing claim not retained")
	}
	v := l.Observation()
	if v == nil || v.Record.Stage != handoff.Acknowledged || v.Record.Publication.Binding != expected || v.Record.Publication.HandoffID != id || !v.EmptyRetirementChain || v.Record.Terminal != nil || v.Record.Consumption != nil {
		t.Fatal("exact canonical ACK not observed")
	}
	v.Record.ACK.Publication.HandoffID = "caller-mutated"
	v.Record.Receipt.Write.Turns = append(v.Record.Receipt.Write.Turns, domainjournal.RetirementTurn{})
	if v := l.Observation(); v == nil || v.Record.ACK.Publication.HandoffID != id || len(v.Record.Receipt.Write.Turns) != 0 {
		t.Fatal("observation aliases retained head")
	}
	if err := l.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil || l.Close() != nil || l.Observation() != nil {
		t.Fatal("lease close failed", err)
	}
	after := closedInspectionNativeInventory(t, roots.Chat.Path)
	if len(before) != len(after) {
		t.Fatal("inspection created/deleted entries")
	}
	for name, b := range before {
		a, ok := after[name]
		if !ok || !descriptor.Stable(b.meta, a.meta) || b.digest != a.digest {
			t.Fatal("inspection changed inode or bytes", name)
		}
	}
	next, err := AcquireAcknowledgedInspection(context.Background(), roots, expected, id)
	if err != nil {
		t.Fatal("claim leaked", err)
	}
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAcknowledgedInspectionNativeRefusals(t *testing.T) {
	if !*acknowledgedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane grant")
	}
	for _, kind := range []string{"terminal", "consumed", "gap", "unknown", "hidden-staging", "staging", "missing-claim", "commit-digest", "id", "binding", "profile", "current-root"} {
		if !t.Run(kind, func(t *testing.T) {
			steps := 2
			if kind == "terminal" {
				steps = 3
			} else if kind == "consumed" {
				steps = 4
			}
			roots, expected, id := acknowledgedInspectionNativeFixture(t, steps)
			chat := roots.Chat.Path
			switch kind {
			case "gap", "missing-claim":
				name := stepName(1, "attempt")
				if kind == "missing-claim" {
					name = claimName
				}
				if err := os.Rename(filepath.Join(chat, name), filepath.Join(roots.Parent.Path, "retained-"+name)); err != nil {
					t.Fatal(err)
				}
			case "unknown", "hidden-staging", "staging", "commit-digest":
				name := unknownName
				switch kind {
				case "hidden-staging":
					name = ".chat-handoff-staging"
				case "staging":
					name = "chat-handoff-staging"
				case "commit-digest":
					name = stepName(2, "commit")
				}
				if err := os.WriteFile(filepath.Join(chat, name), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "id":
				id = "other"
			case "binding":
				expected.HostLifetimeID = "other"
			case "profile":
				roots.ProfileID, expected.ProfileID = "other", "other"
			case "current-root":
				roots.Chat.Identity.Inode++
				expected.ChatRoot = roots.Chat.Identity
			}
			before := closedInspectionNativeInventory(t, chat)
			l, err := AcquireAcknowledgedInspection(context.Background(), roots, expected, id)
			if err == nil || l != nil {
				if l != nil {
					l.Close()
				}
				t.Fatal("invalid native prefix qualified", err)
			}
			if kind == "unknown" {
				var failure *Failure
				if !errors.Is(err, Unknown) || !errors.As(err, &failure) || !failure.OutcomeUnknown {
					t.Fatal("UNKNOWN classification lost", err)
				}
			}
			after := closedInspectionNativeInventory(t, chat)
			if len(before) != len(after) {
				t.Fatal("refused inspection created/deleted entries")
			}
			for name, b := range before {
				a, ok := after[name]
				if !ok || !descriptor.Stable(b.meta, a.meta) || b.digest != a.digest {
					t.Fatal("refused inspection mutated storage", name)
				}
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

func TestAcknowledgedInspectionNativeLateChangesSticky(t *testing.T) {
	if !*acknowledgedInspectionNative {
		t.Skip("NOTRUN until explicit Lead native lane grant")
	}
	for _, kind := range []string{"callback-replacement", "claim-replacement", "root-latechanged", "extra-step", "unknown-late", "staging-late", "cancelled"} {
		if !t.Run(kind, func(t *testing.T) {
			roots, expected, id := acknowledgedInspectionNativeFixture(t, 2)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l, err := AcquireAcknowledgedInspection(ctx, roots, expected, id)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if l.Observation() == nil {
				t.Fatal("missing initial observation")
			}
			chat := roots.Chat.Path
			switch kind {
			case "callback-replacement", "claim-replacement":
				name := stepName(2, "attempt")
				if kind == "claim-replacement" {
					name = claimName
				}
				path := filepath.Join(chat, name)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, filepath.Join(roots.Parent.Path, "retained-"+name)); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "root-latechanged":
				if err := os.Rename(chat, chat+".retained"); err != nil {
					t.Fatal(err)
				}
			case "extra-step":
				for _, part := range []string{"attempt", "commit"} {
					name := stepName(3, part)
					if err := os.Rename(filepath.Join(roots.Parent.Path, "retained-fixture-"+name), filepath.Join(chat, name)); err != nil {
						t.Fatal(err)
					}
				}
			case "unknown-late", "staging-late":
				name := unknownName
				if kind == "staging-late" {
					name = ".chat-handoff-staging"
				}
				if err := os.WriteFile(filepath.Join(chat, name), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			failure := l.Verify()
			if kind == "root-latechanged" {
				if err := os.Rename(chat+".retained", chat); err != nil {
					t.Fatal(err)
				}
			}
			if failure == nil || l.Verify() != failure || l.Observation() != nil {
				t.Fatal("late change accepted or failure not sticky", failure)
			}
			if err := l.Close(); err != nil {
				t.Fatal("failed verification leaked descriptors", err)
			}
			if kind != "unknown-late" {
				if _, err := os.Lstat(filepath.Join(chat, unknownName)); !os.IsNotExist(err) {
					t.Fatal("inspection poisoned storage", err)
				}
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

// AUTHOR ONLY until the Lead selects the existing chat-closed-inspection-native
// lane. Actual lifecycle/repository owners create the chain in a fresh disposable
// profile; normal child exit is explicitly fixture input, not process evidence.
// Every newly allocated fixture root is deliberately retained, positive and
// negative alike, for post-run evidence. Cleanup closes only owned descriptors;
// it never recursively deletes or adopts a root. No installed profile, provider
// or app is used.
func terminatedInspectionNativeFixture(t *testing.T, ancestor bool) (Roots, domainjournal.Scope) {
	t.Helper()
	base, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.MkdirTemp(base, "farol-chat-terminatedinspection-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture_root=%s retained=true terminal=synthetic process_closure=unproven", parent)
	chat := filepath.Join(parent, "chat")
	if err := os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	root := func(path string) Root {
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			t.Fatal(err)
		}
		return Root{Path: path, Identity: domainjournal.Root{Device: uint64(s.Dev), Inode: uint64(s.Ino), OwnerUID: s.Uid}}
	}
	roots := Roots{Rules: canonicalRules, ProfileID: "profile", Parent: root(parent), Chat: root(chat)}
	b := nativeBinding(roots)
	scope := domainjournal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	chatRoot := lifecyclerepo.Root{Path: chat, ProfileID: b.ProfileID, Device: b.ChatRoot.Device, Inode: b.ChatRoot.Inode, OwnerUID: b.ChatRoot.OwnerUID}
	limits := lifecyclerepo.Limits{Bytes: 1048576, Records: 4096}
	ctx := context.Background()
	journal, err := lifecyclerepo.New(ctx, chatRoot, limits)
	if err != nil {
		t.Fatal(err)
	}
	retainJournal := func(opened *lifecyclerepo.Repository) {
		t.Cleanup(func() {
			if err := opened.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	retainJournal(journal)
	cycles := 1
	if ancestor {
		cycles = 2
	}
	for cycle := 1; cycle <= cycles; cycle++ {
		actual, err := lifecycleapp.New(ctx, scope, lifecycleapp.Dependencies{Gate: &sync.Mutex{}, Journal: journal})
		if err != nil {
			t.Fatal(err)
		}
		origin, err := retired(actual, ctx)
		if err != nil {
			t.Fatal(err)
		}
		repo := openRepo(t, roots)
		service, err := policy.New(repo)
		if err != nil {
			t.Fatal(err)
		}
		p, err := captured(service, ctx, b, fmt.Sprintf("terminated-%d", cycle), origin)
		if err != nil {
			t.Fatal(err)
		}
		ack, err := acked(service, ctx, handoff.ACK{Publication: *p})
		if err != nil {
			t.Fatal(err)
		}
		if err := journal.Close(); err != nil {
			t.Fatal(err)
		}
		if err := repo.Close(); err != nil {
			t.Fatal(err)
		}
		// A distinct recorder repository persists an explicitly synthetic terminal.
		recorder := openRepo(t, roots)
		service, err = policy.New(recorder)
		if err != nil {
			t.Fatal(err)
		}
		zero := 0
		step, err := observed(service, ctx, handoff.Terminal{Publication: *p, KnownACKDigest: ack, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &zero})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := step.Finalize(ctx); err != nil {
			t.Fatal(err)
		}
		if err := recorder.Close(); err != nil {
			t.Fatal(err)
		}
		if cycle == cycles {
			break
		}
		// Only fixture setup consumes the actual first retirement to obtain the
		// existing lifecycle successor. The inspector never receives its proof.
		successorStore := openRepo(t, roots)
		service, err = policy.New(successorStore)
		if err != nil {
			t.Fatal(err)
		}
		b = historyNextBinding(b, cycle+1)
		scope = domainjournal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
		successor, err := consumeOnce(service, ctx, *p, handoff.Consumption{PreviousHostDrainConfirmed: true, Next: scope, NextBinding: b, AttemptID: "fixture-successor"})
		if err != nil {
			t.Fatal(err)
		}
		journal, err = lifecyclerepo.NewAfterRetirement(ctx, chatRoot, successor.Scope, limits, successor.Proof)
		if err != nil {
			t.Fatal(err)
		}
		retainJournal(journal)
		if err := successorStore.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return roots, scope
}

func terminatedInspectionNativeUnchanged(t *testing.T, path string, before map[string]closedInspectionNativeEntry) {
	t.Helper()
	after := closedInspectionNativeInventory(t, path)
	if len(before) != len(after) {
		t.Fatal("inspection created/deleted entries")
	}
	for name, b := range before {
		a, ok := after[name]
		if !ok || !descriptor.Stable(b.meta, a.meta) || b.digest != a.digest {
			t.Fatal("inspection changed entry", name)
		}
	}
}

func TestTerminatedRetirementInspectionNativeActualOwnersAndClaim(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead chat-closed-inspection-native lane")
	}
	for _, ancestor := range []bool{false, true} {
		if !t.Run(fmt.Sprintf("consumed_ancestor=%t", ancestor), func(t *testing.T) {
			roots, scope := terminatedInspectionNativeFixture(t, ancestor)
			before := closedInspectionNativeInventory(t, roots.Chat.Path)
			l, err := AcquireTerminatedRetirementInspection(context.Background(), roots, scope)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := l.Close(); err != nil {
					t.Error(err)
				}
			})
			v, err := l.Observation()
			steps := 3
			if ancestor {
				steps = 7
			}
			if err != nil || v.Scope != scope || v.HeadStage != handoff.Terminated || len(v.Stages) != steps || v.Head == nil || v.Head.Record.Consumption != nil || *v.Head.Record.Terminal.ExitCode != 0 {
				t.Fatal("actual terminated chain differs", err)
			}
			if other, err := AcquireTerminatedRetirementInspection(context.Background(), roots, scope); err == nil {
				if err := other.Close(); err != nil {
					t.Error(err)
				}
				t.Fatal("inspection lost existing exclusive claim")
			}
			*v.Head.Record.Terminal.ExitCode = 99
			v.Head.Record.ACK.Publication.HandoffID = "changed"
			v.Stages[0].Digest[0]++
			if err := l.Verify(); err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			terminatedInspectionNativeUnchanged(t, roots.Chat.Path, before)
			other, err := AcquireTerminatedRetirementInspection(context.Background(), roots, scope)
			if err != nil {
				t.Fatal("inspection leaked its claim", err)
			}
			if err := other.Close(); err != nil {
				t.Fatal(err)
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

func TestTerminatedRetirementInspectionNativeRefusalsPreserveStorage(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead chat-closed-inspection-native lane")
	}
	for _, kind := range []string{"scope", "parent-root", "chat-root", "unknown", "hidden-staging", "staging", "gap", "missing-claim", "claim-mode", "claim-held", "commit-digest"} {
		if !t.Run(kind, func(t *testing.T) {
			roots, scope := terminatedInspectionNativeFixture(t, true)
			chat := roots.Chat.Path
			current := roots
			switch kind {
			case "scope":
				scope.BackendGeneration = "wrong"
			case "parent-root":
				current.Parent.Identity.Inode++
			case "chat-root":
				current.Chat.Identity.Inode++
			case "unknown", "hidden-staging", "staging":
				name := unknownName
				if kind == "hidden-staging" {
					name = ".chat-handoff-staging"
				} else if kind == "staging" {
					name = "chat-handoff-staging"
				}
				if err := os.WriteFile(filepath.Join(chat, name), []byte("retained fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "gap", "missing-claim":
				name := stepName(2, "attempt")
				if kind == "missing-claim" {
					name = claimName
				}
				if err := os.Rename(filepath.Join(chat, name), filepath.Join(roots.Parent.Path, "retained-entry")); err != nil {
					t.Fatal(err)
				}
			case "claim-mode":
				if err := os.Chmod(filepath.Join(chat, claimName), 0644); err != nil {
					t.Fatal(err)
				}
			case "claim-held":
				fd, err := unix.Open(filepath.Join(chat, claimName), unix.O_RDONLY|unix.O_NOFOLLOW, 0)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := unix.Close(fd); err != nil {
						t.Error(err)
					}
				})
				if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
					t.Fatal(err)
				}
			case "commit-digest":
				if err := os.WriteFile(filepath.Join(chat, stepName(1, "commit")), make([]byte, 64), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := closedInspectionNativeInventory(t, chat)
			l, err := AcquireTerminatedRetirementInspection(context.Background(), current, scope)
			if l != nil || err == nil {
				if l != nil {
					if err := l.Close(); err != nil {
						t.Error(err)
					}
				}
				t.Fatal("invalid storage acquired a lease", err)
			}
			terminatedInspectionNativeUnchanged(t, chat, before)
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

func TestTerminatedRetirementInspectionNativeFinalVerifyDetectsChanges(t *testing.T) {
	if !*closedInspectionNative {
		t.Skip("NOTRUN until explicit Lead chat-closed-inspection-native lane")
	}
	for _, kind := range []string{"bytes", "same-bytes-identity", "claim-identity", "root-identity", "unknown", "staging"} {
		if !t.Run(kind, func(t *testing.T) {
			roots, scope := terminatedInspectionNativeFixture(t, true)
			chat := roots.Chat.Path
			l, err := AcquireTerminatedRetirementInspection(context.Background(), roots, scope)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := l.Close(); err != nil {
					t.Error(err)
				}
			})
			if _, err := l.Observation(); err != nil || l.Verify() != nil {
				t.Fatal("initial observation failed", err)
			}
			switch kind {
			case "bytes":
				attempt := filepath.Join(chat, stepName(7, "attempt"))
				raw, err := os.ReadFile(attempt)
				if err != nil {
					t.Fatal(err)
				}
				// Keep the replacement record and commit canonical, but break the
				// exact previous ACK digest. Final Verify must reject the mutation.
				r, err := decode(raw)
				if err != nil {
					t.Fatal(err)
				}
				r.Terminal.KnownACKDigest[0]++
				raw, err = encode(r)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(attempt, raw, 0600); err != nil {
					t.Fatal(err)
				}
				digest := sha256.Sum256(raw)
				if err := os.WriteFile(filepath.Join(chat, stepName(7, "commit")), []byte(hex.EncodeToString(digest[:])), 0600); err != nil {
					t.Fatal(err)
				}
			case "same-bytes-identity", "claim-identity":
				name := stepName(1, "attempt")
				if kind == "claim-identity" {
					name = claimName
				}
				file := filepath.Join(chat, name)
				raw, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(file, filepath.Join(roots.Parent.Path, "retained-original")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "root-identity":
				if err := os.Rename(chat, chat+".retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(chat, 0700); err != nil {
					t.Fatal(err)
				}
			case "unknown", "staging":
				name := unknownName
				if kind == "staging" {
					name = ".chat-handoff-staging"
				}
				if err := os.WriteFile(filepath.Join(chat, name), []byte("late fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			observedChat := chat
			if kind == "root-identity" {
				observedChat += ".retained"
			}
			before := closedInspectionNativeInventory(t, observedChat)
			failure := l.Verify()
			if failure == nil || l.Verify() != failure {
				t.Fatal("late change accepted or failed verification retried", failure)
			}
			if _, err := l.Observation(); err == nil {
				t.Fatal("failed lease exposed stale observation")
			}
			if err := l.Close(); err != nil {
				t.Fatal("failed verification leaked claim", err)
			}
			terminatedInspectionNativeUnchanged(t, observedChat, before)
			if kind != "unknown" {
				if _, err := os.Lstat(filepath.Join(observedChat, unknownName)); !os.IsNotExist(err) {
					t.Fatal("inspection poisoned storage", err)
				}
			}
		}) {
			t.Fatal("stop and retain failed native fixture")
		}
	}
}

var preservationNative = flag.Bool("chat-preservation-native", false, "run retained disposable handoff preservation-claim checks")

func preservationNativeFixture(t *testing.T, count int) (Roots, domainjournal.Scope) {
	t.Helper()
	roots, _ := closedInspectionNativeFixture(t)
	for index := 1; index <= 4; index++ {
		for _, kind := range []string{"attempt", "commit"} {
			name := stepName(index, kind)
			if err := os.Rename(filepath.Join(roots.Chat.Path, name), filepath.Join(roots.Parent.Path, "retained-empty-"+name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	r := historyRecord(nativeBinding(roots), "nonempty-origin", historyTurnSpec{"operation", "owner", false})
	d := &memoryDisk{}
	a := historyCycle(t, d, r, historyNextBinding(r.Publication.Binding, 2))
	for index, raw := range d.records[:count] {
		sum := sha256.Sum256(raw)
		for name, bytes := range map[string][]byte{stepName(index+1, "attempt"): raw, stepName(index+1, "commit"): []byte(hex.EncodeToString(sum[:]))} {
			if err := os.WriteFile(filepath.Join(roots.Chat.Path, name), bytes, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	scope := r.Receipt.Write.Scope
	if count == 4 {
		scope = a.Consumption.Next
	}
	return roots, scope
}

// Actual private filesystem/claim, with synthetic canonical retirement data.
// Persisted terminal/ACK values are never original host or child custody.
func TestPreservationNativeRetainsNonemptyAndInitialCanonicalHandoffClaims(t *testing.T) {
	if !*preservationNative {
		t.Skip("requires explicit native inspection lane")
	}
	for _, count := range []int{0, 1, 2, 3, 4} {
		roots, scope := preservationNativeFixture(t, count)
		before := closedInspectionNativeInventory(t, roots.Chat.Path)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		l, err := AcquirePreservationInspection(ctx, roots, scope)
		if err != nil {
			cancel()
			t.Fatal(count, err)
		}
		v, err := l.Observation()
		if err != nil || v.Scope != scope || v.ParentRoot != roots.Parent.Identity || v.ChatRoot != roots.Chat.Identity || len(v.Stages) != count {
			t.Fatal("incorrect metadata", count, err)
		}
		raw, err := json.Marshal(v)
		if err != nil || strings.Contains(string(raw), "Receipt") || strings.Contains(string(raw), "Turns") || strings.Contains(string(raw), "Quiescence") {
			t.Fatal("stored authority exposed", err)
		}
		if count > 0 {
			v.Stages[0].Digest[0] ^= 1
			if again, err := l.Observation(); err != nil || again.Stages[0] == v.Stages[0] {
				t.Fatal("copied metadata aliases lease", err)
			}
		}
		if d, err := openClosedInspectionDisk(ctx, roots); err == nil {
			d.close()
			t.Fatal("claim not retained")
		}
		if err := l.Verify(); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Observation(); err == nil {
			t.Fatal("closed lease returned observation")
		}
		if old, err := AcquireClosedInspection(ctx, roots, scope); old != nil || err == nil {
			if old != nil {
				old.Close()
			}
			t.Fatal("old empty-only policy weakened")
		}
		after := closedInspectionNativeInventory(t, roots.Chat.Path)
		if len(before) != len(after) {
			t.Fatal("inventory changed")
		}
		for name, before := range before {
			after, ok := after[name]
			if !ok || before.digest != after.digest || !descriptor.Stable(before.meta, after.meta) {
				t.Fatal("inspection mutated bytes/metadata", name)
			}
		}
		cancel()
	}
}

func TestPreservationNativeHandoffOriginalLeasePoisonsOnChange(t *testing.T) {
	if !*preservationNative {
		t.Skip("requires explicit native inspection lane")
	}
	for _, kind := range []string{"same-byte-replacement", "claim-change", "staging", "relocation", "cancel", "orphan-attempt", "orphan-attempt-staging"} {
		t.Run(kind, func(t *testing.T) {
			roots, scope := preservationNativeFixture(t, 4)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			l, err := AcquirePreservationInspection(ctx, roots, scope)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "same-byte-replacement":
				file := filepath.Join(roots.Chat.Path, stepName(1, "attempt"))
				raw, err := os.ReadFile(file)
				must(err)
				must(os.Rename(file, filepath.Join(roots.Parent.Path, "retained-first")))
				must(os.WriteFile(file, raw, 0600))
			case "claim-change":
				must(os.WriteFile(filepath.Join(roots.Chat.Path, claimName), []byte("changed"), 0600))
			case "staging":
				must(os.WriteFile(filepath.Join(roots.Chat.Path, ".chat-handoff-staging"), []byte("retained"), 0600))
			case "relocation":
				must(os.Rename(roots.Chat.Path, roots.Chat.Path+".retained"))
			case "cancel":
				cancel()
			case "orphan-attempt", "orphan-attempt-staging":
				must(os.WriteFile(filepath.Join(roots.Chat.Path, stepName(5, "attempt")), []byte("{"), 0600))
				if kind == "orphan-attempt-staging" {
					must(os.WriteFile(filepath.Join(roots.Chat.Path, ".chat-handoff-staging"), []byte("retained"), 0600))
				}
			}
			err = l.Verify()
			if err == nil {
				t.Fatal("changed original handoff qualified")
			}
			if strings.HasPrefix(kind, "orphan-attempt") {
				if again := l.Verify(); !errors.Is(err, Unknown) || !errors.Is(again, Unknown) {
					t.Fatal("an unfinished publication was not unknown", err, again)
				}
				must(l.Close())
				if next, err := AcquirePreservationInspection(ctx, roots, scope); next != nil || !errors.Is(err, Unknown) {
					t.Fatal("an unfinished publication was not unknown to a new lease", err)
				}
				return
			}
			if _, err := l.Observation(); err == nil {
				t.Fatal("failed handoff lease revived")
			}
			must(l.Close())
		})
	}
}

type preservationLagContext struct {
	context.Context
	until time.Time
	calls atomic.Int32
}

func (c *preservationLagContext) Deadline() (time.Time, bool) { c.calls.Add(1); return c.until, true }

func TestPreservationNativeHandoffNeverRenewsOriginalDeadline(t *testing.T) {
	if !*preservationNative {
		t.Skip("requires explicit native inspection lane")
	}
	roots, scope := preservationNativeFixture(t, 4)
	if l, err := AcquirePreservationInspection(context.Background(), roots, scope); l != nil || err == nil {
		t.Fatal("unbounded claim admitted")
	}
	ctx := &preservationLagContext{Context: context.Background(), until: time.Now().Add(250 * time.Millisecond)}
	l, err := AcquirePreservationInspection(ctx, roots, scope)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	time.Sleep(time.Until(ctx.until) + time.Millisecond)
	if ctx.Err() != nil || ctx.calls.Load() != 1 || l.Verify() == nil {
		t.Fatal("original deadline renewed or timer lag accepted")
	}
	if _, err := l.Observation(); err == nil {
		t.Fatal("expired claim returned observation")
	}
}

func TestPreservationNativeEmptyHeadIsCopiedAndNotSerialized(t *testing.T) {
	if !*preservationNative {
		t.Skip("requires explicit native inspection lane")
	}
	roots, scope := closedInspectionNativeFixture(t)
	before := closedInspectionNativeInventory(t, roots.Chat.Path)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lease, err := AcquirePreservationInspection(ctx, roots, scope)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	v, err := lease.Observation()
	if err != nil || v.EmptyHead == nil || !v.EmptyHead.EmptyRetirementChain || v.EmptyHead.Record == nil || v.EmptyHead.Record.Consumption == nil {
		t.Fatal("canonical empty head missing", err)
	}
	raw, err := json.Marshal(v)
	if err != nil || strings.Contains(string(raw), "EmptyHead") || strings.Contains(string(raw), "Receipt") || strings.Contains(string(raw), "Consumption") {
		t.Fatal("internal empty history leaked", err)
	}
	v.EmptyHead.Record.Consumption.NextBinding.HostLifetimeID = "changed-copy"
	*v.EmptyHead.Record.Terminal.ExitCode = 99
	again, err := lease.Observation()
	if err != nil || again.EmptyHead.Record.Consumption.NextBinding.HostLifetimeID == "changed-copy" || *again.EmptyHead.Record.Terminal.ExitCode == 99 {
		t.Fatal("canonical head aliases observation", err)
	}
	if err := lease.Verify(); err != nil {
		t.Fatal(err)
	}
	after := closedInspectionNativeInventory(t, roots.Chat.Path)
	if len(before) != len(after) {
		t.Fatal("observation changed inventory")
	}
	for name, prior := range before {
		current, ok := after[name]
		if !ok || prior.digest != current.digest || !descriptor.Stable(prior.meta, current.meta) {
			t.Fatal("observation changed retained history")
		}
	}
}
