//go:build darwin || linux

package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/profile"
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
		return Root{
			Path: path,
			Identity: journal.Root{
				Device:   uint64(s.Dev),
				Inode:    s.Ino,
				OwnerUID: s.Uid,
			},
		}
	}
	return Roots{
		ProfileID: "profile",
		Parent:    root(parent),
		Chat:      root(chat),
	}
}

func nativeBinding(roots Roots) handoff.Binding {
	return handoff.Binding{
		ProfileID:         roots.ProfileID,
		BackendGeneration: "generation-1",
		BuildID:           "build",
		HostLifetimeID:    "host-1",
		ChildLaunchID:     "child-1",
		ParentRoot:        roots.Parent.Identity,
		ChatRoot:          roots.Chat.Identity,
	}
}

func openRepo(t *testing.T, roots Roots) *Repo {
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
	chatRoot := lifecyclerepo.Root{
		Path:      roots.Chat.Path,
		ProfileID: roots.ProfileID,
		Device:    roots.Chat.Identity.Device,
		Inode:     roots.Chat.Identity.Inode,
		OwnerUID:  roots.Chat.Identity.OwnerUID,
	}
	limits := lifecyclerepo.Limits{
		Bytes:   1048576,
		Records: 4096,
	}
	trail, err := lifecyclerepo.New(ctx, chatRoot, limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { trail.Close() })
	actual, err := lifecyclecap.New(ctx, journal.Scope{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
	}, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          trail,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	if withdrawRead {
		fixed := turn.TurnBinding{
			ProfileID:         b.ProfileID,
			BackendGeneration: b.BackendGeneration,
			OwnerID:           "owner",
			SessionID:         "session",
			TaskID:            "task",
			TaskEpoch:         1,
			ParticipantID:     "participant",
			TurnID:            "read-turn",
			OperationID:       "read-operation",
			TurnGeneration:    1,
		}
		// Actual live admission and withdrawal; no Browser or provider is assembled.
		h, err := admitOn(actual, ctx, fixed, strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}
		if err := withdrawOn(actual, ctx, h); err != nil {
			t.Fatal(err)
		}
		if err := h.WithCurrent(ctx, func(current *capabilityport.CurrentTurn) error {
			if current != nil {
				t.Fatal("withdrawn read remains current")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	origin, err := retired(actual, ctx)
	if err != nil {
		t.Fatal(err)
	}
	store := openRepo(t, roots)
	service, _ := handoffcap.New(store)
	publication, err := captured(service, ctx, b, "handoff-1", origin)
	if err != nil {
		t.Fatal(err)
	}
	head, err := store.LoadHandoff(ctx)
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
	ack, err := acked(service, ctx, handoff.ACK{Publication: *publication})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	// A separate repository lifetime represents recorder persistence; the child
	// terminal below is an explicit FIXTURE, not an observed real process event.
	recorder := openRepo(t, roots)
	zero := 0
	err = observed(recorder, ctx, handoff.Terminal{
		Publication:    *publication,
		KnownACKDigest: ack,
		Kind:           handoff.NormalExit,
		StopMode:       handoff.GracefulStop,
		ExitCode:       &zero,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = recorder.Close(); err != nil {
		t.Fatal(err)
	}
	successorStore := openRepo(t, roots)
	service, _ = handoffcap.New(successorStore)
	next := b
	if crossBuild {
		next.BuildID = "new-build"
	}
	next.BackendGeneration = "generation-2"
	next.HostLifetimeID = "host-2"
	next.ChildLaunchID = "child-2"
	nextScope := journal.Scope{
		ProfileID:         roots.ProfileID,
		BackendGeneration: next.BackendGeneration,
	}
	successor, err := consumeOnce(service, ctx, handoff.Consumption{
		PreviousHostDrainConfirmed: true,
		Next:                       nextScope,
		NextBinding:                next,
		AttemptID:                  "attempt-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	consumed, err := successorStore.LoadHandoff(ctx)
	if err != nil || consumed.Record.Publication != *publication || consumed.Record.Consumption.NextBinding != next {
		t.Fatal("native cross-build provenance changed", err)
	}
	if _, err = consumeOnce(service, ctx, handoff.Consumption{
		PreviousHostDrainConfirmed: true,
		Next:                       nextScope,
		NextBinding:                next,
		AttemptID:                  "attempt-2",
	}); err == nil {
		t.Fatal("consumed successor replayed")
	}
	reopened, err := lifecyclerepo.NewAfterRetirement(ctx, chatRoot, successor.Scope(), limits, successor)
	if err != nil {
		t.Fatal("existing lifecycle successor rejected retained actual origin", err)
	}
	t.Cleanup(func() { reopened.Close() })
	if err := successor.WithRetirement(ctx, func(*journal.RetirementReceipt) error {
		t.Fatal("native constructor proof reused")
		return nil
	}); !errors.Is(err, domain.ErrHandoffRefused) {
		t.Fatal("native constructor did not consume proof", err)
	}
	actualNext, err := lifecyclecap.New(ctx, successor.Scope(), lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          reopened,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	nextOrigin, err := retired(actualNext, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := nextOrigin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		if r.Write.PreviousRevision != 0 || r.Write.Revision != 1 || r.Write.Turns == nil || len(r.Write.Turns) != 0 || r.Write.Scope != nextScope {
			t.Fatal("native successor restored retired handles or history")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = captured(service, ctx, next, "handoff-2", nextOrigin); err != nil {
		t.Fatal("matching actual successor cannot retire", err)
	}
	if err = successorStore.Close(); err != nil {
		t.Fatal(err)
	}
	final := openRepo(t, roots)
	head, err = final.LoadHandoff(ctx)
	if err != nil || head.Record.Publication.Binding != next || head.Record.Stage != handoff.Captured {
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
			store, err := New(context.Background(), roots)
			if err == nil {
				_, err = store.LoadHandoff(context.Background())
				store.Close()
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

// nativeAcknowledged publishes Captured and Acknowledged in one closed lifetime
// and returns the Terminated record that may follow them.
func nativeAcknowledged(t *testing.T, roots Roots) (*handoff.Head, handoff.Record) {
	t.Helper()
	ctx := context.Background()
	store := openRepo(t, roots)
	r := recordFixture()
	r.Publication.Binding = nativeBinding(roots)
	r.Receipt.Write.Root = roots.Chat.Identity
	head, err := store.LoadHandoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 2; step++ {
		if head, err = store.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: head.Digest,
			Record:      r,
		}); err != nil {
			t.Fatal(err)
		}
		r = nextRecord(t, r)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	return head, r
}

// nativePrepared prepares the Terminated step in an open recorder repository.
func nativePrepared(t *testing.T, roots Roots) (*Repo, repoport.HandoffPreparation, handoff.Record) {
	t.Helper()
	acknowledged, terminated := nativeAcknowledged(t, roots)
	recorder := openRepo(t, roots)
	step, err := recorder.PrepareHandoff(context.Background(), repoport.HandoffParams{
		PriorDigest: acknowledged.Digest,
		Record:      terminated,
	})
	if err != nil {
		t.Fatal(err)
	}
	return recorder, step, terminated
}

// The writer refuses at open, or, when it obtains the claim, at its first read,
// which fences an unresolved store.
func requireWriterRefusal(t *testing.T, roots Roots, want Code) {
	t.Helper()
	ctx := context.Background()
	store, err := New(ctx, roots)
	if err == nil {
		defer store.Close()
		_, err = store.LoadHandoff(ctx)
	}
	if !errors.Is(err, want) {
		t.Errorf("writer was not %s: %v", want, err)
	}
}

// chatNames lists every name of the Chat root with its kind, mode and size.
func chatNames(t *testing.T, roots Roots) string {
	t.Helper()
	entries, err := os.ReadDir(roots.Chat.Path)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		listed = append(listed, fmt.Sprintf("%s %s %d", entry.Name(), info.Mode(), size))
	}
	return strings.Join(listed, ",")
}

// requireNames requires exactly the claim, pairs complete steps and extra.
func requireNames(t *testing.T, roots Roots, pairs int, extra ...string) {
	t.Helper()
	want := []string{claimName}
	for index := 1; index <= pairs; index++ {
		want = append(want, stepName(index, "attempt"), stepName(index, "commit"))
	}
	want = append(want, extra...)
	entries, err := os.ReadDir(roots.Chat.Path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("Chat names %v, want %v", got, want)
	}
}

// Positive evidence of an unresolved publication, the fence or a step with one
// of its two files, outranks a claim that is missing or unusable: every opener
// reports UNKNOWN. Without it the same claims stay REFUSED. Under a held claim
// only the fence is evidence, because the owner may be between the two files of
// an ordinary publication. No opener changes the store.
func TestNativeHandoffEvidenceOutranksAnUnobtainableClaim(t *testing.T) {
	evidence := map[string]func(t *testing.T, chat string){
		"none":           func(*testing.T, string) {},
		"orphan-attempt": func(t *testing.T, chat string) { writeNamed(t, chat, stepName(3, "attempt"), "{", 0600) },
		"orphan-commit":  func(t *testing.T, chat string) { writeNamed(t, chat, stepName(3, "commit"), "x", 0600) },
		"gap-in-prefix": func(t *testing.T, chat string) {
			if err := os.Remove(filepath.Join(chat, stepName(1, "commit"))); err != nil {
				t.Fatal(err)
			}
		},
		"fence": func(t *testing.T, chat string) { writeNamed(t, chat, unknownName, "UNKNOWN", 0600) },
	}
	claims := map[string]func(t *testing.T, chat, claim string) error{
		"missing":   func(_ *testing.T, _, claim string) error { return os.Remove(claim) },
		"mode":      func(_ *testing.T, _, claim string) error { return os.Chmod(claim, 0644) },
		"directory": func(_ *testing.T, _, claim string) error { return errors.Join(os.Remove(claim), os.Mkdir(claim, 0700)) },
		"symlink": func(_ *testing.T, chat, claim string) error {
			return errors.Join(os.Remove(claim), os.Symlink(filepath.Join(chat, "absent"), claim))
		},
		"held": func(t *testing.T, _, claim string) error {
			held, err := os.OpenFile(claim, os.O_RDWR, 0)
			if err != nil {
				return err
			}
			t.Cleanup(func() { held.Close() })
			return unix.Flock(int(held.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		},
	}
	for claim, spoil := range claims {
		for name, leave := range evidence {
			t.Run(claim+"/"+name, func(t *testing.T) {
				roots := nativeRoots(t)
				nativeAcknowledged(t, roots)
				leave(t, roots.Chat.Path)
				if err := spoil(t, roots.Chat.Path, filepath.Join(roots.Chat.Path, claimName)); err != nil {
					t.Fatal(err)
				}
				want := Unknown
				if name == "none" || claim == "held" && name != "fence" {
					want = Refused
				}
				before := chatNames(t, roots)
				requireWriterRefusal(t, roots, want)
				if after := chatNames(t, roots); after != before {
					t.Fatal("an opener changed the store", before, after)
				}
			})
		}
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

// fillUnrelated adds count private directories named as fresh sessions are.
func fillUnrelated(t *testing.T, dir string, count int) {
	t.Helper()
	for index := range count {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("fresh-%064x", index)), 0700); err != nil {
			t.Fatal(err)
		}
	}
}

// expiring is a context that ends after a number of checks.
type expiring struct {
	context.Context
	checks int
}

func (e *expiring) Err() error {
	if e.checks--; e.checks < 0 {
		return context.Canceled
	}
	return nil
}

// Wherever the first open is cancelled up to its scan, it leaves no claim.
func TestNativeHandoffCancelledOpenCreatesNoClaim(t *testing.T) {
	for checks := range 3 {
		roots := nativeRoots(t)
		fillUnrelated(t, roots.Chat.Path, 3*scanBatch)
		if _, err := openDisk(&expiring{context.Background(), checks}, roots); !errors.Is(err, Cancelled) {
			t.Fatal("a cancelled open was not reported as cancelled", checks, err)
		}
		if _, err := os.Lstat(filepath.Join(roots.Chat.Path, claimName)); !os.IsNotExist(err) {
			t.Fatal("a cancelled open created the claim", checks, err)
		}
	}
}

// Native lane: disposable handoff files/claim only. All retirement, completion,
// terminal and drain values are explicit fixtures. These tests supply no app,
// current reader, actual journal successor, process, Electron or provider proof.
// Names intentionally exclude the CPU-only -run '^TestHistory' lane.
func historyNativeCycle(t *testing.T, store *Repo, r handoff.Record, next handoff.Binding) repoport.HistoryAnchor {
	t.Helper()
	ctx := context.Background()
	head, err := store.LoadHandoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 4; step++ {
		head, err = advance(ctx, store, head.Digest, r)
		if err != nil {
			t.Fatal(err)
		}
		if step < 3 {
			r = nextRecord(t, r)
			if r.Consumption != nil {
				r.Consumption.NextBinding = next
				r.Consumption.Next = journal.Scope{
					ProfileID:         next.ProfileID,
					BackendGeneration: next.BackendGeneration,
				}
				r.Consumption.AttemptID = "attempt-" + next.BackendGeneration
			}
		}
	}
	return repoport.HistoryAnchor{
		HeadDigest:  head.Digest,
		Consumption: *head.Record.Consumption,
	}
}

type historyNativeFile struct {
	inode    uint64
	links    uint64
	mode     uint32
	size     int64
	modified unix.Timespec
	changed  unix.Timespec
	digest   [32]byte
}

func historyNativeFiles(t *testing.T, roots Roots) map[string]historyNativeFile {
	t.Helper()
	entries, err := os.ReadDir(roots.Chat.Path)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]historyNativeFile)
	for _, entry := range entries {
		path := filepath.Join(roots.Chat.Path, entry.Name())
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = historyNativeFile{
			inode:    s.Ino,
			links:    uint64(s.Nlink),
			mode:     uint32(s.Mode),
			size:     s.Size,
			modified: s.Mtim,
			changed:  s.Ctim,
			digest:   sha256.Sum256(raw),
		}
	}
	return files
}

func TestNativeHistoryReopenEmptyCycleAndReadOnlyFiles(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	r := historyRecord(nativeBinding(roots), "history-1", historyTurnSpec{"operation", "owner", false})
	store := openRepo(t, roots)
	anchorB := historyNativeCycle(t, store, r, historyNextBinding(r.Publication.Binding, 2))
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openRepo(t, roots)
	key := historyKey(r.Receipt.Write.Turns[0])
	check := func(a repoport.HistoryAnchor) {
		t.Helper()
		before := historyNativeFiles(t, roots)
		want := repoport.HistoryMatch{
			Anchor:           a,
			Origin:           r.Publication,
			PreviousRevision: r.Receipt.Write.PreviousRevision,
			Turn:             r.Receipt.Write.Turns[0],
		}
		page, err := store.ReadHistoryPage(ctx, repoport.ReadHistoryPageParams{
			Anchor:  a,
			OwnerID: "owner",
			Offset:  0,
		})
		if err != nil || page == nil || page.Total != 1 || !reflect.DeepEqual(page.Entries, []repoport.HistoryMatch{want}) {
			t.Fatal("native page lost exact ancestor", err)
		}
		match, err := store.FindHistory(ctx, repoport.FindHistoryParams{
			Anchor:  a,
			OwnerID: "owner",
			Key:     key,
		})
		if err != nil || match == nil || *match != want {
			t.Fatal("native find lost exact ancestor", err)
		}
		if got, err := store.FindHistory(ctx, repoport.FindHistoryParams{
			Anchor:  a,
			OwnerID: "other-owner",
			Key:     key,
		}); got != nil || err != nil {
			t.Fatal("native wrong-owner leak", err)
		}
		if got, err := store.FindHistory(ctx, repoport.FindHistoryParams{
			Anchor:  a,
			OwnerID: "owner",
			Key: handoff.HistoryKey{
				BackendGeneration: key.BackendGeneration,
				OperationID:       "missing",
			},
		}); got != nil || err != nil {
			t.Fatal("native missing lookup", err)
		}
		if got, err := store.ReadHistoryPage(ctx, repoport.ReadHistoryPageParams{
			Anchor:  a,
			OwnerID: "owner",
			Offset:  1,
		}); got == nil || err != nil || got.Entries == nil || len(got.Entries) != 0 {
			t.Fatal("native end page", err)
		}
		if after := historyNativeFiles(t, roots); !reflect.DeepEqual(before, after) {
			t.Fatal("history success/missing changed files, identities or write timestamps")
		}
	}
	check(anchorB)
	emptyB := historyRecord(anchorB.Consumption.NextBinding, "history-2")
	anchorC := historyNativeCycle(t, store, emptyB, historyNextBinding(emptyB.Publication.Binding, 3))
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openRepo(t, roots)
	check(anchorC)
	head, err := store.LoadHandoff(ctx)
	if err != nil || head.Record.Receipt.Write.Turns == nil || len(head.Record.Receipt.Write.Turns) != 0 {
		t.Fatal("native empty receipt acquired historical registry", err)
	}
	if got, err := store.FindHistory(ctx, repoport.FindHistoryParams{
		Anchor:  anchorB,
		OwnerID: "owner",
		Key:     key,
	}); got != nil || !errors.Is(err, Refused) {
		t.Fatal("native stale anchor accepted", err)
	}
}

func TestNativeHistoryPhysicalAndSuffixFencesAfterMatch(t *testing.T) {
	for _, lookup := range []string{"page", "find"} {
		for _, fault := range []string{"attempt-only", "orphan-commit", "gap", "unknown-name", "malformed-suffix", "unknown-fence",
			"record-mode", "record-hardlink", "record-symlink", "record-fifo", "claim-mode", "claim-replaced", "claim-removed", "parent-mode", "chat-replaced"} {
			t.Run(lookup+"/"+fault, func(t *testing.T) {
				ctx := context.Background()
				roots := nativeRoots(t)
				store := openRepo(t, roots)
				r := historyRecord(nativeBinding(roots), "history-1", historyTurnSpec{"operation", "owner", false})
				a := historyNativeCycle(t, store, r, historyNextBinding(r.Publication.Binding, 2))
				empty := historyRecord(a.Consumption.NextBinding, "history-2")
				a = historyNativeCycle(t, store, empty, historyNextBinding(empty.Publication.Binding, 3))
				path := func(name string) string { return filepath.Join(roots.Chat.Path, name) }
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				write := func(name string, raw []byte) { must(os.WriteFile(path(name), raw, 0600)) }
				suffix := stepName(8, "attempt") // Matching ancestor precedes this file.
				switch fault {
				case "attempt-only":
					write(stepName(9, "attempt"), []byte("{"))
				case "orphan-commit":
					write(stepName(9, "commit"), []byte("orphan"))
				case "gap":
					write(stepName(10, "attempt"), []byte("after-gap"))
				case "unknown-name":
					write("chat-handoff-unrecognized.tmp", []byte("unknown"))
				case "malformed-suffix":
					raw := []byte("{")
					write(suffix, raw)
					sum := sha256.Sum256(raw)
					write(stepName(8, "commit"), []byte(hex.EncodeToString(sum[:])))
				case "unknown-fence":
					write(unknownName, []byte("UNKNOWN"))
				case "record-mode":
					must(os.Chmod(path(suffix), 0644))
				case "record-hardlink":
					must(os.Link(path(suffix), path("linked-record")))
				case "record-symlink":
					must(os.Rename(path(suffix), path("record-target")))
					must(os.Symlink("record-target", path(suffix)))
				case "record-fifo":
					must(os.Remove(path(suffix)))
					must(unix.Mkfifo(path(suffix), 0600))
				case "claim-mode":
					must(os.Chmod(path(claimName), 0644))
				case "claim-replaced":
					must(os.Rename(path(claimName), path("original-claim")))
					write(claimName, []byte{})
				case "claim-removed":
					must(os.Remove(path(claimName)))
				case "parent-mode":
					must(os.Chmod(roots.Parent.Path, 0755))
				case "chat-replaced":
					must(os.Rename(roots.Chat.Path, roots.Chat.Path+"-original"))
					must(os.Mkdir(roots.Chat.Path, 0700))
				}
				if lookup == "page" {
					if got, err := store.ReadHistoryPage(ctx, repoport.ReadHistoryPageParams{
						Anchor:  a,
						OwnerID: "owner",
						Offset:  0,
					}); got != nil || !errors.Is(err, Unknown) {
						t.Fatal("native fault exposed page", got, err)
					}
				} else if got, err := store.FindHistory(ctx, repoport.FindHistoryParams{
					Anchor:  a,
					OwnerID: "owner",
					Key:     historyKey(r.Receipt.Write.Turns[0]),
				}); got != nil || !errors.Is(err, Unknown) {
					t.Fatal("native fault exposed earlier match", got, err)
				}
				if !store.owner.poisoned {
					t.Fatal("native failure lost sticky unknown")
				}
			})
		}
	}
}

func TestNativeHistoryClaimExclusiveAndUnknownReopen(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	store := openRepo(t, roots)
	r := historyRecord(nativeBinding(roots), "history-1", historyTurnSpec{"operation", "owner", false})
	a := historyNativeCycle(t, store, r, historyNextBinding(r.Publication.Binding, 2))
	if other, err := New(ctx, roots); err == nil {
		other.Close()
		t.Fatal("second reader bypassed exclusive claim")
	}
	if err := store.FenceHandoffs(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := store.FindHistory(ctx, repoport.FindHistoryParams{
		Anchor:  a,
		OwnerID: "owner",
		Key:     historyKey(r.Receipt.Write.Turns[0]),
	}); got != nil || !errors.Is(err, Unknown) {
		t.Fatal("unknown repository exposed retained match", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := New(ctx, roots); err == nil {
		reopened.Close()
		t.Fatal("unknown history claim reopened")
	}
	for _, name := range []string{claimName, unknownName, stepName(1, "attempt"), stepName(4, "commit")} {
		if _, err := os.Lstat(filepath.Join(roots.Chat.Path, name)); err != nil {
			t.Fatal("unknown fence removed retained evidence", err)
		}
	}
}

// File wall times can be restored or skewed independently of journal order.
// Disposable native files qualify this counterexample, not live continuation.
func TestNativeHistoryPageIgnoresReversedFileWallTimes(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	store := openRepo(t, roots)
	first := historyRecord(nativeBinding(roots), "history-z", historyTurnSpec{"z-operation", "owner", false})
	a := historyNativeCycle(t, store, first, historyNextBinding(first.Publication.Binding, 2))
	second := historyRecord(a.Consumption.NextBinding, "history-a", historyTurnSpec{"a-operation", "owner", false})
	a = historyNativeCycle(t, store, second, historyNextBinding(second.Publication.Binding, 3))
	entries, err := os.ReadDir(roots.Chat.Path)
	if err != nil {
		t.Fatal(err)
	}
	for index, entry := range entries {
		path := filepath.Join(roots.Chat.Path, entry.Name())
		// The record inventory names are lexical step numbers. Reverse their
		// timestamps so the earlier publication looks newer on the wall clock.
		stamp := time.Unix(100000-int64(index), 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	before := historyNativeFiles(t, roots)
	if before[stepName(4, "attempt")].modified.Sec <= before[stepName(8, "attempt")].modified.Sec {
		t.Fatal("fixture did not reverse consumed publication wall times")
	}
	page, err := store.ReadHistoryPage(ctx, repoport.ReadHistoryPageParams{
		Anchor:  a,
		OwnerID: "owner",
		Offset:  0,
	})
	if err != nil || page == nil || len(page.Entries) != 2 || page.Entries[0].Turn != first.Receipt.Write.Turns[0] || page.Entries[1].Turn != second.Receipt.Write.Turns[0] {
		t.Fatal("wall times/lexical IDs overrode consumed ancestry", page, err)
	}
	if after := historyNativeFiles(t, roots); !reflect.DeepEqual(before, after) {
		t.Fatal("page lookup changed native files")
	}
}

func admitOn(s *lifecyclecap.Capability, ctx context.Context, b turn.TurnBinding, digest string) (capabilityport.ReadTurn, error) {
	return s.Admit(ctx, capabilityport.AdmitParams{
		Binding: b,
		Digest:  digest,
	})
}

func withdrawOn(_ *lifecyclecap.Capability, ctx context.Context, h capabilityport.ReadTurn) error {
	return h.Withdraw(ctx)
}

// rootEntries lists everything under a Chat root, so that a refusal can be held
// to have created nothing.
func rootEntries(t *testing.T, path string) []string {
	t.Helper()
	var names []string
	if err := filepath.WalkDir(path, func(p string, _ os.DirEntry, err error) error {
		names = append(names, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

// rootLock takes a flock on the Chat root itself, on an open file of its own as
// another process would, and answers with its release.
func rootLock(t *testing.T, path string, how int) (func(), bool) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if unix.Flock(int(f.Fd()), how|unix.LOCK_NB) != nil {
		_ = f.Close()
		return nil, false
	}
	return func() { _ = f.Close() }, true
}

func freshRoot(t *testing.T, path, profileID string) profile.Root {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	return profile.Root{
		Path:      path,
		ProfileID: profileID,
		Device:    uint64(s.Dev),
		Inode:     uint64(s.Ino),
		OwnerUID:  s.Uid,
		Mode:      uint32(s.Mode),
	}
}

// freshOnly leaves what an earlier fresh session leaves in an unused root, then
// drops the named entry.
func freshOnly(t *testing.T, root profile.Root, drop string) {
	t.Helper()
	s, err := freshrepo.Acquire(context.Background(), root, "earlier")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if drop == "" {
		return
	}
	matches, err := filepath.Glob(filepath.Join(root.Path, drop))
	if err != nil || len(matches) != 1 {
		t.Fatal("fresh entry missing", matches, err)
	}
	for _, p := range matches {
		if err = os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
}

// A fresh session and this ordinary owner exclude each other before either
// creates anything.
func TestOrdinaryOwnerAndFreshSessionExcludeEachOther(t *testing.T) {
	setup := func(t *testing.T) (Roots, string) {
		roots := nativeRoots(t)
		return roots, roots.Chat.Path
	}
	refused := func(t *testing.T, path string) {
		t.Helper()
		before := rootEntries(t, path)
		root := nativeRoots(t)
		root.Chat.Path, root.Parent.Path = path, filepath.Dir(path)
		for target, p := range map[*Root]string{
			&root.Chat:   path,
			&root.Parent: filepath.Dir(path),
		} {
			s := freshRoot(t, p, "")
			target.Identity = journal.Root{
				Device:   s.Device,
				Inode:    s.Inode,
				OwnerUID: s.OwnerUID,
			}
		}
		r, err := New(context.Background(), root)
		if r != nil {
			_ = r.Close()
		}
		var failed *Failure
		if !errors.As(err, &failed) || failed.Code != Refused || failed.OutcomeUnknown {
			t.Fatal("want a known refusal", err)
		}
		if after := rootEntries(t, path); !slices.Equal(before, after) {
			t.Fatal("refused owner changed the root", before, after)
		}
	}
	t.Run("fresh session first", func(t *testing.T) {
		root, path := setup(t)
		s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		refused(t, path)
		if err = s.Verify(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("ordinary owner first", func(t *testing.T) {
		root, path := setup(t)
		closeOwner := func() func() {
			r := openRepo(t, root)
			return func() { _ = r }
		}()
		defer closeOwner()
		before := rootEntries(t, path)
		s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
		if s != nil || err == nil {
			t.Fatal("fresh session admitted beside an ordinary owner", err)
		}
		if after := rootEntries(t, path); !slices.Equal(before, after) {
			t.Fatal("refused fresh session changed the root", before, after)
		}
	})
	t.Run("session refused for an unrelated file", func(t *testing.T) {
		root, path := setup(t)
		if err := os.WriteFile(filepath.Join(path, "unrelated"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		before := rootEntries(t, path)
		s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
		if s != nil || err == nil {
			t.Fatal("fresh session admitted", err)
		}
		if after := rootEntries(t, path); !slices.Equal(before, after) {
			t.Fatal("refused fresh session changed the root", before, after)
		}
		openRepo(t, root)
	})
	t.Run("fresh session before its claim", func(t *testing.T) {
		_, path := setup(t)
		release, ok := rootLock(t, path, unix.LOCK_EX)
		if !ok {
			t.Fatal("unused root is locked")
		}
		defer release()
		refused(t, path)
	})
	for name, drop := range map[string]string{
		"claim and session": "",
		"claim alone":       "fresh-" + strings.Repeat("?", 64),
		"session alone":     "fresh-session.claim",
	} {
		t.Run("fresh only root, "+name, func(t *testing.T) {
			root, path := setup(t)
			freshOnly(t, freshRoot(t, path, root.ProfileID), drop)
			refused(t, path)
			s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
			if err != nil {
				t.Fatal("fresh session refused after an ordinary open", err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("lock ends with the descriptor", func(t *testing.T) {
		root, path := setup(t)
		for range 2 {
			r, err := New(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := rootLock(t, path, unix.LOCK_EX); ok {
				t.Fatal("live owner does not hold the root")
			}
			if err = r.Close(); err != nil {
				t.Fatal(err)
			}
			release, ok := rootLock(t, path, unix.LOCK_EX)
			if !ok {
				t.Fatal("closed owner still holds the root")
			}
			release()
		}
		r, err := New(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		// A dead process: its descriptors go and nothing else happens.
		d := r.owner.disk.(*disk)
		for _, fd := range []int{d.claim, d.dir, d.parent} {
			if err = unix.Close(fd); err != nil {
				t.Fatal(err)
			}
		}
		release, ok := rootLock(t, path, unix.LOCK_EX)
		if !ok {
			t.Fatal("dead owner still holds the root")
		}
		release()
	})
	t.Run("earlier fresh sessions beside every legacy claim", func(t *testing.T) {
		root, path := setup(t)
		if err := os.Mkdir(filepath.Join(path, "chat-results"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{claimName, "chat-lifecycle.claim", filepath.Join("chat-results", "chat-results.claim")} {
			if err := os.WriteFile(filepath.Join(path, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		freshOnly(t, freshRoot(t, path, root.ProfileID), "")
		openRepo(t, root)
	})
}
