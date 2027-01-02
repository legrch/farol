// Package closeprobe holds what the tests of the Computer access store share
// about lost close receipts. It first closes exactly the disposable owner that
// it is given and then reports an error. It does not simulate a physical OS
// Close refusal, resource exhaustion, or a field incident. There is no FD sweep,
// process limit change, alternate native engine, or production profile access.
package closeprobe

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Receipt is a symbolic close error that tests find again by identity.
type Receipt struct {
	Owner string
}

func (*Receipt) Error() string { return "private symbolic native close diagnostic" }

// Probe records the closes of one store and injects the receipts a test sets.
type Probe struct {
	t           *testing.T
	files       map[*os.File]int
	FDs         []int
	FileCalls   int
	FileFaultAt int
	FileCause   error
	FDCauses    []error
	AfterFD     func(int)
}

// New is a probe that injects nothing yet.
func New(t *testing.T) *Probe {
	return &Probe{
		t:     t,
		files: make(map[*os.File]int),
	}
}

// CloseFD closes fd and answers the receipt set for this call.
func (p *Probe) CloseFD(fd int) error {
	p.FDs = append(p.FDs, fd)
	if err := unix.Close(fd); err != nil {
		p.t.Fatal("closing the exact disposable descriptor failed")
	}
	if p.AfterFD != nil {
		p.AfterFD(fd)
	}
	if len(p.FDs) <= len(p.FDCauses) {
		return p.FDCauses[len(p.FDs)-1]
	}
	return nil
}

// CloseFile closes file, once, and answers the receipt set for this call.
func (p *Probe) CloseFile(file *os.File) error {
	p.FileCalls++
	p.files[file]++
	if p.files[file] != 1 {
		p.t.Fatal("retried an already consumed file owner")
	}
	if err := file.Close(); err != nil {
		p.t.Fatal("closing the exact disposable file failed")
	}
	if p.FileCalls == p.FileFaultAt {
		return p.FileCause
	}
	return nil
}

// PrivateRoot is an empty private directory for a disposable store.
func PrivateRoot(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("canonical disposable temp root unavailable")
	}
	root := filepath.Join(base, "access")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal("disposable access root unavailable")
	}
	return root
}

// SafeStoreError fails unless err shows only the classified text of the store.
func SafeStoreError(t *testing.T, err error) {
	t.Helper()
	const code = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	if err == nil || err.Error() != authority.Fail(code, "authority-store").Error() {
		t.Fatal("expected only classified store error text")
	}
	var f *domain.AuthorityFailure
	if !errors.As(err, &f) || f.Code != code || f.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}
