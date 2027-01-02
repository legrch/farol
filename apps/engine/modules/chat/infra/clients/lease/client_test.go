//go:build darwin || linux

package lease

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/pkg/lease"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdmissionIsTheAdmissionRole(t *testing.T) {
	background := context.Background()
	directory := filepath.Join(t.TempDir(), "farol-state")
	path := filepath.Join(directory, "promotion.lease")
	admission, err := NewAdmission(directory, "build")
	must(t, err)
	acquireResult, err := admission.Acquire(background)
	hold, busy := acquireResult.Hold, acquireResult.Busy
	if hold == nil || busy || err != nil {
		t.Fatal(hold, busy, err)
	}
	text, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Contains(text, []byte(`"generation":"build","role":"admission"`)) {
		t.Fatalf("%q", text)
	}
	// Busy is a value: no hold, not even a typed nil one, and no error.
	acquireResult, err = admission.Acquire(background)
	second, busy := acquireResult.Hold, acquireResult.Busy
	if second != nil || !busy || err != nil {
		t.Fatal(second, busy, err)
	}
	must(t, hold.Verify())
	must(t, os.Remove(path))
	if err := hold.Verify(); !errors.Is(err, clientport.ErrLeaseLost) {
		t.Fatal(err)
	}
	must(t, hold.Release())
	must(t, hold.Release())
}

func TestAdmissionPublishesThePortsValues(t *testing.T) {
	if _, err := NewAdmission("relative", "build"); !errors.Is(err, lease.ErrInvalid) {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "farol-state")
	admission, err := NewAdmission(directory, "build")
	must(t, err)
	must(t, os.MkdirAll(directory, 0o700))
	must(t, os.Chmod(directory, 0o755))
	if acquireResult, err := admission.Acquire(context.Background()); acquireResult.Hold != nil || acquireResult.Busy || !errors.Is(err, clientport.ErrLeaseUnsafe) {
		t.Fatal(acquireResult.Hold, acquireResult.Busy, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := admission.Acquire(cancelled); !errors.Is(err, context.Canceled) || errors.Is(err, clientport.ErrLeaseUnavailable) {
		t.Fatal(err)
	}
	if err := published(errors.Join(lease.ErrUnavailable, os.ErrClosed)); !errors.Is(err, clientport.ErrLeaseUnavailable) || !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}
