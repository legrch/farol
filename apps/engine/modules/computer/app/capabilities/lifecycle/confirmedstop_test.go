//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

type noHistory struct{}

func (noHistory) Preserve(context.Context) (bool, error) { return false, nil }

// lifetimes are two owners of one launch root, as two lifetimes of the core.
func lifetimes(t *testing.T) (first, second *Capability) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner := func() *Capability {
		files, err := lifecyclerepo.New(filepath.Join(root, "launch"))
		if err != nil {
			t.Fatal(err)
		}
		service, err := New(files, noHistory{})
		if err != nil {
			t.Fatal(err)
		}
		return service
	}
	return owner(), owner()
}

func begin(t *testing.T, o *Capability) connector.StartRevision {
	t.Helper()
	revision, err := o.BeginStop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

// A proof counts only for the revision of the Stop its asker began.
func TestAConfirmationIsOfTheAskersOwnStop(t *testing.T) {
	ctx := context.Background()
	owner, other := lifetimes(t)
	digest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	seen, err := owner.Revision(ctx)
	if err != nil || seen.Lifetime == "" || seen.Stop != 0 {
		t.Fatal(seen, err)
	}
	if err := owner.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: digest,
		Seen:   seen,
	}); err != nil {
		t.Fatal(err)
	}
	first := begin(t, owner)
	if first.Lifetime != seen.Lifetime || first.Stop != 1 {
		t.Fatal(first)
	}
	// A preparation asked before this Stop is refused under its code.
	if err := owner.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: "b" + digest[1:],
		Seen:   seen,
	}); !errors.Is(err, domain.ErrLifecycleStopped) {
		t.Fatal(err)
	}
	if pending, err := owner.HasUnconfirmedStop(ctx); err != nil || !pending {
		t.Fatal(pending, err)
	}
	if proof := owner.ConfirmedStop(ctx, first); proof != nil {
		t.Fatal("proven before its confirmation")
	}
	if err := owner.WaitForStop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := owner.ConfirmStop(ctx, first); err != nil {
		t.Fatal(err)
	}
	proof := owner.ConfirmedStop(ctx, first)
	if proof == nil || *proof != (capabilityport.ConfirmedStop{
		LifecycleID:         first.Lifetime,
		StopRevision:        "1",
		PreparationRevision: "1",
	}) {
		t.Fatal(proof)
	}
	if pending, err := owner.HasUnconfirmedStop(ctx); err != nil || pending {
		t.Fatal(pending, err)
	}

	// A newer Stop takes the older proof away, and confirms under its own.
	second := begin(t, owner)
	if proof := owner.ConfirmedStop(ctx, first); proof != nil {
		t.Fatal("an older Stop is still proven")
	}
	if err := owner.ConfirmStop(ctx, first); err == nil {
		t.Fatal("confirmed under an older revision")
	}
	if err := owner.ConfirmStop(ctx, second); err != nil {
		t.Fatal(err)
	}
	if proof := owner.ConfirmedStop(ctx, first); proof != nil {
		t.Fatal("the newer proof answered for the older Stop")
	}
	if proof := owner.ConfirmedStop(ctx, second); proof == nil {
		t.Fatal("not proven")
	}

	// Another lifetime reads the marker and proves nothing of these Stops.
	if pending, err := other.HasUnconfirmedStop(ctx); err != nil || !pending {
		t.Fatal(pending, err)
	}
	if proof := other.ConfirmedStop(ctx, second); proof != nil {
		t.Fatal("another lifetime proves it")
	}
	if err := other.ConfirmStop(ctx, second); err == nil {
		t.Fatal("confirmed another lifetime's Stop")
	}
}
