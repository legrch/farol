//go:build darwin || linux

package handoff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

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

// A prepared Terminated step is its attempt alone. The claim stays held, and
// while it is held and after the repository closes unsettled, every other owner
// refuses the store as UNKNOWN. Only a later writer's own read adds the fence.
func TestNativeHandoffPreparedTerminalStaysUnknown(t *testing.T) {
	roots := nativeRoots(t)
	recorder, _, _ := nativePrepared(t, roots)
	requireNames(t, roots, 2, stepName(3, "attempt"))
	before := chatNames(t, roots)
	// The recorder still holds the claim and may yet finish the step.
	requireWriterRefusal(t, roots, Refused)
	if after := chatNames(t, roots); after != before {
		t.Fatal("a refused opener changed the store", before, after)
	}
	if err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	requireWriterRefusal(t, roots, Unknown)
	requireNames(t, roots, 2, stepName(3, "attempt"), unknownName)
}

// Finalize writes the matching commit: one pair per step and no other name,
// under the claim the repository still holds. The stage is then inspectable,
// reopens and is consumable.
func TestNativeHandoffFinalizedTerminalReopens(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	recorder, step, terminated := nativePrepared(t, roots)
	head, err := step.Finalize(ctx)
	if err != nil || head.Record.Stage != handoff.Terminated {
		t.Fatal(err)
	}
	requireNames(t, roots, 3)
	requireWriterRefusal(t, roots, Refused)
	if loaded, err := recorder.Load(ctx); err != nil || loaded.Digest != head.Digest {
		t.Fatal("the recorder lost its finalized head", err)
	}
	if err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	next := openRepo(t, roots)
	loaded, err := next.Load(ctx)
	if err != nil || loaded.Digest != head.Digest {
		t.Fatal("finalized terminal not reopened", err)
	}
	if _, err := next.Publish(ctx, head.Digest, nextRecord(t, terminated)); err != nil {
		t.Fatal("finalized terminal not consumable", err)
	}
}

func TestNativeHandoffAbandonedTerminalIsFenced(t *testing.T) {
	roots := nativeRoots(t)
	recorder, step, _ := nativePrepared(t, roots)
	if err := step.Abandon(context.Background()); err != nil {
		t.Fatal(err)
	}
	requireNames(t, roots, 2, stepName(3, "attempt"), unknownName)
	if err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	requireWriterRefusal(t, roots, Unknown)
}

// Finalize completes only the very attempt it prepared, over the prefix it
// prepared it on. A file with identical bytes under the name is another file.
func TestNativeHandoffFinalizeRefusesAChangedStore(t *testing.T) {
	for _, change := range []string{"replaced", "swapped", "rewritten", "other-bytes", "removed", "mode", "linked", "commit-present", "later-step", "foreign-artifact", "fence", "prefix", "claim-replaced"} {
		t.Run(change, func(t *testing.T) {
			roots := nativeRoots(t)
			recorder, step, terminated := nativePrepared(t, roots)
			chat := roots.Chat.Path
			attempt := filepath.Join(chat, stepName(3, "attempt"))
			raw, err := os.ReadFile(attempt)
			if err != nil {
				t.Fatal(err)
			}
			if want, err := encode(terminated); err != nil || string(want) != string(raw) {
				t.Fatal("the attempt is not the prepared record", err)
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch change {
			case "replaced":
				must(os.Remove(attempt))
				writeNamed(t, chat, stepName(3, "attempt"), string(raw), 0600)
			case "swapped":
				must(os.Rename(attempt, filepath.Join(chat, "aside")))
				writeNamed(t, chat, stepName(3, "attempt"), string(raw), 0600)
			case "rewritten":
				must(os.WriteFile(attempt, raw, 0600))
			case "other-bytes":
				must(os.WriteFile(attempt, append(raw[:len(raw)-1:len(raw)-1], ' '), 0600))
			case "removed":
				must(os.Remove(attempt))
			case "mode":
				must(os.Chmod(attempt, 0644))
			case "linked":
				must(os.Link(attempt, filepath.Join(chat, "aside")))
			case "commit-present":
				writeNamed(t, chat, stepName(3, "commit"), "x", 0600)
			case "later-step":
				writeNamed(t, chat, stepName(4, "attempt"), "x", 0600)
			case "foreign-artifact":
				writeNamed(t, chat, "chat-handoff.other", "x", 0600)
			case "fence":
				writeNamed(t, chat, unknownName, "UNKNOWN", 0600)
			case "prefix":
				must(os.WriteFile(filepath.Join(chat, stepName(1, "commit")), []byte(strings.Repeat("0", 64)), 0600))
			case "claim-replaced":
				must(os.Remove(filepath.Join(chat, claimName)))
				writeNamed(t, chat, claimName, "", 0600)
			}
			head, err := step.Finalize(context.Background())
			if head != nil || !errors.Is(err, Unknown) {
				t.Fatal("a changed store was completed", err)
			}
			if _, err := os.Lstat(filepath.Join(chat, stepName(3, "commit"))); change != "commit-present" && !os.IsNotExist(err) {
				t.Fatal("a commit was written", err)
			}
			if _, err := os.Lstat(filepath.Join(chat, unknownName)); err != nil {
				t.Fatal("the store was not fenced", err)
			}
			if got, err := step.Finalize(context.Background()); got != nil || !errors.Is(err, Unknown) {
				t.Fatal("a refused completion was retried", err)
			}
			if err := recorder.Close(); err != nil {
				t.Fatal(err)
			}
			requireWriterRefusal(t, roots, Unknown)
		})
	}
}
