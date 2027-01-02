//go:build darwin || linux

package handoff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestNativeHandoffUncertainKnownPublicationFencesReopen(t *testing.T) {
	ctx := context.Background()
	roots := nativeRoots(t)
	repository := openRepo(t, roots)
	r := recordFixture()
	r.Publication.Binding = nativeBinding(roots)
	r.Receipt.Write.Root = roots.Chat.Identity
	if _, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
		PriorDigest: [32]byte{},
		Record:      r,
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate caller learning a late/lost reply after the adapter returned known
	// bytes. The distinct one-shot uncertainty fence must survive a new lifetime.
	if err := repository.FenceHandoffs(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repository.FenceHandoffs(ctx); err != nil {
		t.Fatal("cached fence outcome changed", err)
	}
	if _, err := repository.LoadHandoff(ctx); !errors.Is(err, Unknown) {
		t.Fatal("fenced repository usable", err)
	}
	if err := repository.Close(); err != nil {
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
