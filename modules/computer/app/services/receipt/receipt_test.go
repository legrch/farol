//go:build darwin || linux

package receipt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/modules/computer/domain/receipt"
	files "github.com/legrch/farol/modules/computer/infra/repos/receipt"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

var (
	ctx     = context.Background()
	errDisk = errors.New("disk")
)

const operation = "44444444-4444-4444-8444-444444444444"

// faults is the real repo with a removal or a proof step that lies or fails.
type faults struct {
	*files.Repo
	keep                bool // Clear answers done and removes nothing
	sync, release, seal error
	same                []bool // what Same answers, in order; then true
	read                func() // runs once, after the held root was first read
}

type root struct {
	repo.ReceiptRoot
	owner *faults
}

func (r root) Same() bool {
	if len(r.owner.same) == 0 {
		return r.ReceiptRoot.Same()
	}
	answer := r.owner.same[0]
	r.owner.same = r.owner.same[1:]
	return answer
}

func (r root) Read() (*domain.Receipt, error) {
	value, err := r.ReceiptRoot.Read()
	if hook := r.owner.read; hook != nil {
		r.owner.read = nil
		hook()
	}
	return value, err
}

func (r root) Clear() error {
	if r.owner.keep {
		return nil
	}
	return r.ReceiptRoot.Clear()
}

func (r root) Sync() error {
	if r.owner.sync != nil {
		return r.owner.sync
	}
	return r.ReceiptRoot.Sync()
}

func (r root) Release() error { return errors.Join(r.ReceiptRoot.Release(), r.owner.release) }

func (f *faults) Hold() (repo.ReceiptRoot, error) {
	held, err := f.Repo.Hold()
	if err != nil {
		return nil, err
	}
	return root{held, f}, nil
}

func (f *faults) Seal(proof domain.Proof, prior *domain.Receipt) (domain.Proof, error) {
	if f.seal != nil {
		return domain.Proof{}, f.seal
	}
	return f.Repo.Seal(proof, prior)
}

func fixture(t *testing.T) (*Service, *faults, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(dir, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	real, err := files.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	repo := &faults{Repo: real}
	return New(repo), repo, filepath.Join(dir, domain.Name)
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

func confirm(s *Service) (*ConfirmResult, error) {
	return s.Confirm(ctx, ConfirmCommand{ParentOperationID: operation, EffectID: operation})
}

func TestACleanupIsProvenOrUnknown(t *testing.T) {
	for name, each := range map[string]struct {
		spoil func(*faults)
		kind  failure.Kind
		left  bool
	}{
		"root moved before the removal": {func(f *faults) { f.same = []bool{false} }, failure.Refused, true},
		"receipt still there":           {func(f *faults) { f.keep = true }, failure.Unknown, true},
		"root moved after the removal":  {func(f *faults) { f.same = []bool{true, false} }, failure.Unknown, false},
		"root moved after the sync":     {func(f *faults) { f.same = []bool{true, true, false} }, failure.Unknown, false},
		"not durable":                   {func(f *faults) { f.sync = errDisk }, failure.Unknown, false},
		"no proof":                      {func(f *faults) { f.seal = errDisk }, failure.Unknown, false},
		"root not released":             {func(f *faults) { f.release = errDisk }, failure.Unknown, false},
	} {
		s, repo, path := fixture(t)
		record(t, path)
		each.spoil(repo)
		result, err := confirm(s)
		if result != nil || failure.Of(err) != each.kind {
			t.Fatal(name, result, err)
		}
		if _, err := os.Lstat(path); (err == nil) != each.left {
			t.Fatal(name, "left", err)
		}
	}
	s, _, path := fixture(t)
	record(t, path)
	result, err := confirm(s)
	if err != nil || result.Proof.Readback != absent || len(result.Proof.PriorReceiptDigest) != 64 || len(result.Proof.Digest) != 64 {
		t.Fatal(result, err)
	}
}

func TestCheckNeverAttachesWhatIsAbsentOrUnreadable(t *testing.T) {
	s, _, path := fixture(t)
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
	if _, err := s.Confirm(ctx, ConfirmCommand{}); !errors.Is(err, domain.ErrCleanup) {
		t.Fatal(err)
	}
	if _, err := s.Clear(ctx, ClearCommand{}); err != nil {
		t.Fatal(err)
	}
	if read, err := s.Read(ctx, ReadQuery{}); err != nil || read.Receipt != nil {
		t.Fatal(read, err)
	}
}

// The removal is made in the directory that was read: a root that took its name
// meanwhile keeps its receipt.
func TestAReplacedRootKeepsItsReceipt(t *testing.T) {
	s, repo, named := fixture(t)
	dir := filepath.Dir(named)
	stored := []byte(`{"not":"read"}`)
	write := func() error { return os.WriteFile(named, stored, 0o600) }
	record(t, named)
	repo.read = func() {
		if err := errors.Join(os.Rename(dir, dir+".held"), os.Mkdir(dir, 0o700), write()); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.Confirm(ctx, ConfirmCommand{ParentOperationID: operation, EffectID: operation})
	if !errors.Is(err, domain.ErrMoved) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if left, err := os.ReadFile(named); err != nil || string(left) != string(stored) {
		t.Fatal("the replacement lost its receipt", err)
	}
}
