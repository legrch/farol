//go:build darwin || linux

package receipt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/modules/computer/domain/receipt"
	files "github.com/legrch/farol/modules/computer/infra/repos/receipt"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

var ctx = context.Background()

const operation = "44444444-4444-4444-8444-444444444444"

func fixture(t *testing.T) (*Service, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(dir, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	store, err := files.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(store), filepath.Join(dir, domain.Name)
}

func record(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile("testdata/receipt.json")
	if err == nil {
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The proof is the certificate of the removal, with the digest a drain records
// for it.
func TestACleanupIsProven(t *testing.T) {
	s, path := fixture(t)
	record(t, path)
	result, err := s.Confirm(ctx, ConfirmCommand{ParentOperationID: operation, EffectID: operation})
	if err != nil {
		t.Fatal(err)
	}
	proof := result.Proof
	if proof.Readback != absent || len(proof.PriorReceiptDigest) != 64 || len(proof.Digest) != 64 ||
		proof.ParentOperationID != operation || proof.RootDevice == "" || proof.RootInode == "" {
		t.Fatal(proof)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the receipt is left", err)
	}
	if result, err := s.Confirm(ctx, ConfirmCommand{}); result != nil || !errors.Is(err, domain.ErrCleanup) {
		t.Fatal(result, err)
	}
}

func TestCheckNeverAttachesWhatIsAbsentOrUnreadable(t *testing.T) {
	s, path := fixture(t)
	got, err := s.Check(ctx, CheckQuery{})
	if err != nil || got.Present {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Check(ctx, CheckQuery{}); got != nil || !errors.Is(err, domain.ErrInvalid) || failure.Of(err) != failure.Refused {
		t.Fatal(got, err)
	}
	record(t, path)
	got, err = s.Check(ctx, CheckQuery{})
	if err != nil || !got.Present || got.Verdict == domain.Attached {
		t.Fatal(got, err)
	}
	if _, err := s.Clear(ctx, ClearCommand{}); err != nil {
		t.Fatal(err)
	}
	if read, err := s.Read(ctx, ReadQuery{}); err != nil || read.Receipt != nil {
		t.Fatal(read, err)
	}
}
