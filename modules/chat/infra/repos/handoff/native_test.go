//go:build darwin || linux

package handoff

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	policy "github.com/legrch/farol/modules/chat/app/services/handoff"
	lifecycleapp "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	lifecyclerepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"golang.org/x/sys/unix"
)

// These tests qualify disposable native files/locks and the existing actual
// lifecycle successor constructor. They do NOT qualify boot, process exit,
// initiating host trust, recorder attestation, Electron or normal Quit/reopen.
func nativeRoots(t *testing.T) Roots {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(parent, "chat")
	if err = os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	root := func(path string) Root {
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			t.Fatal(err)
		}
		return Root{Path: path, Identity: port.JournalRoot{Device: uint64(s.Dev), Inode: s.Ino, OwnerUID: s.Uid}}
	}
	return Roots{ProfileID: "profile", Parent: root(parent), Chat: root(chat)}
}
func nativeBinding(roots Roots) port.HandoffBinding {
	return port.HandoffBinding{ProfileID: roots.ProfileID, BackendGeneration: "generation-1", BuildID: "build", HostLifetimeID: "host-1", ChildLaunchID: "child-1", ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
}
func openRepo(t *testing.T, roots Roots) *Repository {
	t.Helper()
	r, err := New(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

// deliverRecorded delivers the Terminated head the recorder repository just
// published, as the terminal recorder does after its on-time reply.
func deliverRecorded(t *testing.T, repo *Repository) {
	t.Helper()
	head, err := repo.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	deliverTerminal(t, repo, head)
}
func TestNativeHandoffActualRetireSuccessorAndSecondCycle(t *testing.T) {
	for _, name := range []string{"empty", "withdrawn-read", "empty-cross-build"} {
		t.Run(name, func(t *testing.T) {
			nativeActualRetireSuccessor(t, name == "withdrawn-read", name == "empty-cross-build")
		})
	}
}

func nativeActualRetireSuccessor(t *testing.T, withdrawRead, crossBuild bool) {
	t.Helper()
	ctx := context.Background()
	roots := nativeRoots(t)
	b := nativeBinding(roots)
	chatRoot := lifecyclerepo.Root{Path: roots.Chat.Path, ProfileID: roots.ProfileID, Device: roots.Chat.Identity.Device, Inode: roots.Chat.Identity.Inode, OwnerUID: roots.Chat.Identity.OwnerUID}
	limits := lifecyclerepo.Limits{Bytes: 1048576, Records: 4096}
	journal, err := lifecyclerepo.New(ctx, chatRoot, limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.Close() })
	actual, err := lifecycleapp.New(ctx, port.JournalScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, lifecycleapp.Dependencies{Gate: &sync.Mutex{}, Journal: journal})
	if err != nil {
		t.Fatal(err)
	}
	if withdrawRead {
		fixed := port.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "read-turn", OperationID: "read-operation", TurnGeneration: 1}
		// Actual live admission and withdrawal; no Browser or provider is assembled.
		h, err := actual.Admit(ctx, fixed, strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}
		if err := actual.WithdrawReadIntent(ctx, h); err != nil {
			t.Fatal(err)
		}
		if err := h.WithCurrent(ctx, func(current *port.CurrentTurn) error {
			if current != nil {
				t.Fatal("withdrawn read remains current")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	origin, err := actual.Retire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	repo := openRepo(t, roots)
	service, _ := policy.New(repo)
	publication, err := service.Capture(ctx, b, "handoff-1", origin)
	if err != nil {
		t.Fatal(err)
	}
	head, err := repo.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w := head.Record.Receipt.Write
	if withdrawRead {
		if w.PreviousRevision != 3 || w.Revision != 4 || len(w.Turns) != 1 || w.Turns[0].AcknowledgedRevision != 3 || w.Turns[0].Binding.OperationID != "read-operation" {
			t.Fatal("capture did not retain exact withdrawn-read receipt")
		}
	} else if w.PreviousRevision != 0 || len(w.Turns) != 0 {
		t.Fatal("empty retirement changed")
	}
	if head.EmptyRetirementChain == withdrawRead {
		t.Fatal("native scan misclassified retirement prefix")
	}
	ack, err := service.Acknowledge(ctx, port.HandoffACK{Publication: *publication})
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Close(); err != nil {
		t.Fatal(err)
	}
	// A separate repository lifetime represents recorder persistence; the child
	// terminal below is an explicit FIXTURE, not an observed real process event.
	recorder := openRepo(t, roots)
	service, _ = policy.New(recorder)
	zero := 0
	if err = service.ObserveTerminal(ctx, port.HandoffTerminal{Publication: *publication, KnownACKDigest: ack, Kind: port.HandoffNormalExit, StopMode: port.HandoffGracefulStop, ExitCode: &zero}); err != nil {
		t.Fatal(err)
	}
	deliverRecorded(t, recorder)
	if err = recorder.Close(); err != nil {
		t.Fatal(err)
	}
	successorStore := openRepo(t, roots)
	service, _ = policy.New(successorStore)
	next := b
	if crossBuild {
		next.BuildID = "new-build"
	}
	next.BackendGeneration = "generation-2"
	next.HostLifetimeID = "host-2"
	next.ChildLaunchID = "child-2"
	nextScope := port.JournalScope{ProfileID: roots.ProfileID, BackendGeneration: next.BackendGeneration}
	successor, err := service.Consume(ctx, *publication, port.HandoffConsumption{PreviousHostDrainConfirmed: true, Next: nextScope, NextBinding: next, AttemptID: "attempt-2"})
	if err != nil {
		t.Fatal(err)
	}
	consumed, err := successorStore.Load(ctx)
	if err != nil || consumed.Record.Publication != *publication || consumed.Record.Consumption.NextBinding != next {
		t.Fatal("native cross-build provenance changed", err)
	}
	if _, err = service.Consume(ctx, *publication, port.HandoffConsumption{PreviousHostDrainConfirmed: true, Next: nextScope, NextBinding: next, AttemptID: "attempt-2"}); err == nil {
		t.Fatal("consumed successor replayed")
	}
	reopened, err := lifecyclerepo.NewAfterRetirement(ctx, chatRoot, successor.Scope, limits, successor.Proof)
	if err != nil {
		t.Fatal("existing lifecycle successor rejected retained actual origin", err)
	}
	t.Cleanup(func() { reopened.Close() })
	if err := successor.Proof.WithRetirement(ctx, func(*port.RetirementReceipt) error {
		t.Fatal("native constructor proof reused")
		return nil
	}); !errors.Is(err, policy.Refused) {
		t.Fatal("native constructor did not consume proof", err)
	}
	actualNext, err := lifecycleapp.New(ctx, successor.Scope, lifecycleapp.Dependencies{Gate: &sync.Mutex{}, Journal: reopened})
	if err != nil {
		t.Fatal(err)
	}
	nextOrigin, err := actualNext.Retire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := nextOrigin.WithRetirement(ctx, func(r *port.RetirementReceipt) error {
		if r.Write.PreviousRevision != 0 || r.Write.Revision != 1 || r.Write.Turns == nil || len(r.Write.Turns) != 0 || r.Write.Scope != nextScope {
			t.Fatal("native successor restored retired handles or history")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Capture(ctx, next, "handoff-2", nextOrigin); err != nil {
		t.Fatal("matching actual successor cannot retire", err)
	}
	if err = successorStore.Close(); err != nil {
		t.Fatal(err)
	}
	final := openRepo(t, roots)
	head, err = final.Load(ctx)
	if err != nil || head.Record.Publication.Binding != next || head.Record.Stage != port.HandoffCaptured {
		t.Fatal("second-cycle continuity lost", err)
	}
}
func TestNativeHandoffQualificationAndPermanentFences(t *testing.T) {
	for _, name := range []string{"parent-mode", "chat-mode", "cross-parent", "cross-chat", "claim-symlink", "claim-hardlink", "claim-fifo", "attempt-only", "orphan-commit", "gap", "unknown-name", "malformed", "file-mode", "file-hardlink", "file-symlink", "unknown-fence"} {
		t.Run(name, func(t *testing.T) {
			roots := nativeRoots(t)
			path := func(s string) string { return filepath.Join(roots.Chat.Path, s) }
			r := recordFixture()
			r.Publication.Binding = nativeBinding(roots)
			r.Receipt.Write.Root = roots.Chat.Identity
			raw, err := encode(r)
			if err != nil {
				t.Fatal(err)
			}
			write := func(n string, data []byte) {
				if err := os.WriteFile(path(n), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "parent-mode":
				os.Chmod(roots.Parent.Path, 0755)
			case "chat-mode":
				os.Chmod(roots.Chat.Path, 0755)
			case "cross-parent":
				roots.Parent.Identity.Inode++
			case "cross-chat":
				roots.Chat.Identity.Inode++
			case "claim-symlink":
				os.Symlink("target", path(claimName))
			case "claim-hardlink":
				write("target", []byte("x"))
				os.Link(path("target"), path(claimName))
			case "claim-fifo":
				if err = unix.Mkfifo(path(claimName), 0600); err != nil {
					t.Fatal(err)
				}
			default:
				write(claimName, []byte{})
				switch name {
				case "attempt-only":
					write(stepName(1, "attempt"), raw)
				case "orphan-commit":
					write(stepName(1, "commit"), []byte("x"))
				case "gap":
					write(stepName(2, "attempt"), raw)
				case "unknown-name":
					write("chat-handoff-unrecognized.tmp", []byte("x"))
				case "malformed":
					write(stepName(1, "attempt"), []byte("{"))
					write(stepName(1, "commit"), []byte("bad"))
				case "file-mode":
					write(stepName(1, "attempt"), raw)
					os.Chmod(path(stepName(1, "attempt")), 0644)
				case "file-hardlink":
					write("target", raw)
					os.Link(path("target"), path(stepName(1, "attempt")))
				case "file-symlink":
					write("target", raw)
					os.Symlink("target", path(stepName(1, "attempt")))
				case "unknown-fence":
					write(unknownName, []byte("UNKNOWN"))
				}
			}
			repo, err := New(context.Background(), roots)
			if err == nil {
				_, err = repo.Load(context.Background())
				repo.Close()
			}
			if err == nil {
				t.Fatal("unsafe native state accepted")
			}
			// Failure retains evidence. No deletion or alternate-root recovery occurs.
			if name == "attempt-only" {
				if _, err = os.Lstat(path(stepName(1, "attempt"))); err != nil {
					t.Fatal("attempt fence removed")
				}
			}
		})
	}
}
func TestNativeHandoffExclusiveCompareAndPublication(t *testing.T) {
	roots := nativeRoots(t)
	repo := openRepo(t, roots)
	if second, err := New(context.Background(), roots); err == nil {
		second.Close()
		t.Fatal("concurrent owner acquired claim")
	}
	r := recordFixture()
	r.Publication.Binding = nativeBinding(roots)
	r.Receipt.Write.Root = roots.Chat.Identity
	head, err := repo.Publish(context.Background(), [32]byte{}, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Publish(context.Background(), [32]byte{}, r); !errors.Is(err, Refused) {
		t.Fatal("CAS replay accepted", err)
	}
	if err = repo.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openRepo(t, roots)
	visible, err := reopened.Load(context.Background())
	if err != nil || visible.Digest != head.Digest {
		t.Fatal("durable readback differs", err)
	}
	// A retained record with removed claim must not recreate authority.
	if err = reopened.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(roots.Chat.Path, claimName)); err != nil {
		t.Fatal(err)
	} // disposable fault injection only
	if restored, err := New(context.Background(), roots); err == nil {
		restored.Close()
		t.Fatal("removed claim silently recreated")
	}
}

func TestNativeHandoffUncertainKnownPublicationFencesReopen(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	repo := openRepo(t, roots)
	r := recordFixture()
	r.Publication.Binding = nativeBinding(roots)
	r.Receipt.Write.Root = roots.Chat.Identity
	if _, err := repo.Publish(ctx, [32]byte{}, r); err != nil {
		t.Fatal(err)
	}
	// Simulate caller learning a late/lost reply after the adapter returned known
	// bytes. The distinct one-shot uncertainty fence must survive a new lifetime.
	if err := repo.Fence(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repo.Fence(ctx); err != nil {
		t.Fatal("cached fence outcome changed", err)
	}
	if _, err := repo.Load(ctx); !errors.Is(err, Unknown) {
		t.Fatal("fenced repository usable", err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	if next, err := New(ctx, roots); err == nil {
		next.Close()
		t.Fatal("uncertain known bytes reopened")
	}
	for _, name := range []string{claimName, stepName(1, "attempt"), stepName(1, "commit"), unknownName} {
		if _, err := os.Lstat(filepath.Join(roots.Chat.Path, name)); err != nil {
			t.Fatal("evidence removed", err)
		}
	}
}

// nativeAcknowledged publishes Captured and Acknowledged in one closed lifetime
// and returns the Terminated record that may follow it.
func nativeAcknowledged(t *testing.T, roots Roots) (*port.HandoffHead, port.HandoffRecord) {
	t.Helper()
	ctx := context.Background()
	repo := openRepo(t, roots)
	r := recordFixture()
	r.Publication.Binding = nativeBinding(roots)
	r.Receipt.Write.Root = roots.Chat.Identity
	head, err := repo.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 2; step++ {
		if head, err = repo.Publish(ctx, head.Digest, r); err != nil {
			t.Fatal(err)
		}
		r = nextRecord(t, r)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	return head, r
}

// nativeProvisional publishes the Terminated stage in an open recorder
// repository and does not deliver it.
func nativeProvisional(t *testing.T, roots Roots) (*Repository, *port.HandoffHead) {
	t.Helper()
	acknowledged, terminated := nativeAcknowledged(t, roots)
	recorder := openRepo(t, roots)
	head, err := recorder.Publish(context.Background(), acknowledged.Digest, terminated)
	if err != nil {
		t.Fatal(err)
	}
	return recorder, head
}

// requireNativeUnknown requires every opener and scanner of the handoff store
// to refuse it as UNKNOWN: the writer, and each read-only inspection lease.
func requireNativeUnknown(t *testing.T, roots Roots) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b := nativeBinding(roots)
	scope := port.JournalScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	if repo, err := New(ctx, roots); repo != nil || !errors.Is(err, Unknown) {
		if repo != nil {
			repo.Close()
		}
		t.Error("writer opened:", err)
	}
	type closer interface{ Close() error }
	for name, acquire := range map[string]func() (closer, error){
		"terminated":   func() (closer, error) { return AcquireTerminatedRetirementInspection(ctx, roots, scope) },
		"interrupted":  func() (closer, error) { return AcquireInterruptedRetirementInspection(ctx, roots, scope) },
		"closed":       func() (closer, error) { return AcquireClosedInspection(ctx, roots, scope) },
		"acknowledged": func() (closer, error) { return AcquireAcknowledgedInspection(ctx, roots, b, "handoff-1") },
		"preservation": func() (closer, error) { return AcquirePreservationInspection(ctx, roots, scope) },
	} {
		lease, err := acquire()
		if err == nil {
			lease.Close()
		}
		if !errors.Is(err, Unknown) {
			t.Errorf("%s inspection was not UNKNOWN: %v", name, err)
		}
	}
}

func requireNamed(t *testing.T, roots Roots, present bool, names ...string) {
	t.Helper()
	for _, name := range names {
		_, err := os.Lstat(filepath.Join(roots.Chat.Path, name))
		if present && err != nil {
			t.Error(name, "missing:", err)
		}
		if !present && !os.IsNotExist(err) {
			t.Error(name, "present:", err)
		}
	}
}

// A Terminated publication is provisional: its barrier is durable before the
// step. Its own repository still reads it but publishes nothing after it;
// once that repository closes undelivered, every other owner refuses UNKNOWN
// and no evidence is removed.
func TestNativeHandoffUndeliveredTerminalStaysUnknown(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	recorder, head := nativeProvisional(t, roots)
	requireNamed(t, roots, true, pendingName, stepName(3, "attempt"), stepName(3, "commit"))
	raw, err := os.ReadFile(filepath.Join(roots.Chat.Path, pendingName))
	if err != nil || string(raw) != string(pendingBarrier(3, head.Digest)) {
		t.Fatalf("barrier %q does not bind step 3 and its digest: %v", raw, err)
	}
	if own, err := recorder.Load(ctx); err != nil || own.Digest != head.Digest {
		t.Fatal("the publishing repository lost its own provisional head", err)
	}
	consumed := nextRecord(t, *head.Record)
	if got, err := recorder.Publish(ctx, head.Digest, consumed); got != nil || !errors.Is(err, Refused) {
		t.Fatal("a stage followed the undelivered terminal", err)
	}
	if err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	requireNativeUnknown(t, roots)
	requireNamed(t, roots, true, claimName, pendingName, stepName(3, "attempt"), stepName(3, "commit"))
}

// Deliver removes exactly the barrier and leaves the stage consumable, as a
// legacy Terminated stage without a barrier always was.
func TestNativeHandoffDeliveredTerminalReopens(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	recorder, head := nativeProvisional(t, roots)
	if err := recorder.Deliver(ctx, head.Digest); err != nil {
		t.Fatal(err)
	}
	requireNamed(t, roots, false, pendingName, unknownName)
	if err := recorder.Deliver(ctx, head.Digest); !errors.Is(err, Invalid) {
		t.Fatal("a delivered terminal was delivered again", err)
	}
	if err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	b := nativeBinding(roots)
	lease, err := AcquireTerminatedRetirementInspection(ctx, roots, port.JournalScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration})
	if err != nil {
		t.Fatal("delivered terminal not inspectable", err)
	}
	lease.Close()
	next := openRepo(t, roots)
	loaded, err := next.Load(ctx)
	if err != nil || loaded.Digest != head.Digest {
		t.Fatal("delivered terminal not reopened", err)
	}
	if _, err := next.Publish(ctx, head.Digest, nextRecord(t, *head.Record)); err != nil {
		t.Fatal("delivered terminal not consumable", err)
	}
}

// Each barrier state a fresh owner can find, over an Acknowledged head: with
// no barrier the store opens; any barrier, valid or not, published or not,
// is UNKNOWN. A barrier with no Terminated stage means the recorder died
// before or during its publication: the host saw no reply, so it is UNKNOWN
// too, never retryable.
func TestNativeHandoffBarrierStates(t *testing.T) {
	valid := string(pendingBarrier(3, [32]byte{1}))
	for _, c := range []struct {
		name    string
		prepare func(t *testing.T, chat string)
		unknown bool
	}{
		{"absent", func(*testing.T, string) {}, false},
		{"before-publication", func(t *testing.T, chat string) { writeNamed(t, chat, pendingName, valid, 0600) }, true},
		{"torn-attempt", func(t *testing.T, chat string) {
			writeNamed(t, chat, pendingName, valid, 0600)
			writeNamed(t, chat, stepName(3, "attempt"), "{", 0600)
		}, true},
		{"malformed", func(t *testing.T, chat string) { writeNamed(t, chat, pendingName, "junk", 0600) }, true},
		{"empty", func(t *testing.T, chat string) { writeNamed(t, chat, pendingName, "", 0600) }, true},
		{"mode", func(t *testing.T, chat string) { writeNamed(t, chat, pendingName, valid, 0644) }, true},
		{"symlink", func(t *testing.T, chat string) {
			if err := os.Symlink(claimName, filepath.Join(chat, pendingName)); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"directory", func(t *testing.T, chat string) {
			if err := os.Mkdir(filepath.Join(chat, pendingName), 0700); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"with-unknown-fence", func(t *testing.T, chat string) {
			writeNamed(t, chat, pendingName, valid, 0600)
			writeNamed(t, chat, unknownName, "UNKNOWN", 0600)
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			roots := nativeRoots(t)
			nativeAcknowledged(t, roots)
			c.prepare(t, roots.Chat.Path)
			if !c.unknown {
				openRepo(t, roots)
				return
			}
			requireNativeUnknown(t, roots)
		})
	}
}

func writeNamed(t *testing.T, dir, name, content string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// Deliver clears only the barrier it created, for the exact head it
// published. Another head, or a barrier changed under it (same file, other
// bytes; or another file under the name), is refused as UNKNOWN and nothing
// is removed.
func TestNativeHandoffDeliverRefusesAnotherBarrier(t *testing.T) {
	for _, c := range []string{"head", "rewritten", "replaced"} {
		t.Run(c, func(t *testing.T) {
			ctx := context.Background()
			roots := nativeRoots(t)
			recorder, head := nativeProvisional(t, roots)
			path := filepath.Join(roots.Chat.Path, pendingName)
			deliver := head.Digest
			want := string(pendingBarrier(3, head.Digest))
			switch c {
			case "head":
				deliver[0] ^= 0xff
			case "rewritten":
				want = string(pendingBarrier(9, head.Digest))
				f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteString(want); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				writeNamed(t, roots.Chat.Path, pendingName, want, 0600)
			}
			if err := recorder.Deliver(ctx, deliver); !errors.Is(err, Unknown) {
				t.Fatal("another barrier was delivered", err)
			}
			if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
				t.Fatalf("the barrier was changed or removed: %q %v", raw, err)
			}
			if err := recorder.Deliver(ctx, head.Digest); !errors.Is(err, Unknown) {
				t.Fatal("a refused delivery was retried", err)
			}
			if err := recorder.Close(); err != nil {
				t.Fatal(err)
			}
			requireNativeUnknown(t, roots)
		})
	}
}

// The barrier and its clear add file creation, fsync, read-back and a
// directory sync to the terminal record, inside its 2 s deadline. Each run
// times an ordinary stage, the barriered Terminated stage and its Deliver on
// fresh disposable roots, and logs the distribution on this machine.
func TestNativeHandoffTerminalDeliveryCost(t *testing.T) {
	ctx := context.Background()
	const runs = 25
	var ordinary, terminal, deliver, total []time.Duration
	for range runs {
		roots := nativeRoots(t)
		repo := openRepo(t, roots)
		r := recordFixture()
		r.Publication.Binding = nativeBinding(roots)
		r.Receipt.Write.Root = roots.Chat.Identity
		started := time.Now()
		head, err := repo.Publish(ctx, [32]byte{}, r)
		ordinary = append(ordinary, time.Since(started))
		if err != nil {
			t.Fatal(err)
		}
		r = nextRecord(t, r)
		if head, err = repo.Publish(ctx, head.Digest, r); err != nil {
			t.Fatal(err)
		}
		r = nextRecord(t, r)
		started = time.Now()
		head, err = repo.Publish(ctx, head.Digest, r)
		published := time.Since(started)
		if err != nil {
			t.Fatal(err)
		}
		cleared := time.Now()
		if err := repo.Deliver(ctx, head.Digest); err != nil {
			t.Fatal(err)
		}
		delivered := time.Since(cleared)
		terminal, deliver, total = append(terminal, published), append(deliver, delivered), append(total, published+delivered)
	}
	quantiles := func(d []time.Duration) string {
		s := slices.Clone(d)
		slices.Sort(s)
		return fmt.Sprintf("min %v median %v p90 %v max %v", s[0], s[len(s)/2], s[len(s)*9/10], s[len(s)-1])
	}
	t.Logf("%d runs; ordinary Publish: %s", runs, quantiles(ordinary))
	t.Logf("Terminated Publish with barrier: %s", quantiles(terminal))
	t.Logf("Deliver: %s", quantiles(deliver))
	t.Logf("Terminated Publish + Deliver: %s (deadline 2s)", quantiles(total))
	if worst := slices.Max(total); worst >= 2*time.Second {
		t.Fatal("barriered terminal publication and delivery exceed the 2 s record deadline", worst)
	}
}
