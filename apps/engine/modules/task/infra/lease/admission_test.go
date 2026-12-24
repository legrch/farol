//go:build darwin || linux

package lease

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/pkg/lease"
)

var background = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// state is a state directory that does not exist yet, and its lease file.
func state(t *testing.T) (string, string) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "farol-state")
	return directory, filepath.Join(directory, "promotion.lease")
}

func TestAdmissionIsTheAdmissionRole(t *testing.T) {
	directory, path := state(t)
	admission, err := NewAdmission(directory, "build")
	must(t, err)
	var port client.Lease = admission
	hold, busy, err := port.Acquire(background)
	if hold == nil || busy || err != nil {
		t.Fatal(hold, busy, err)
	}
	text, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Contains(text, []byte(`"generation":"build","role":"admission"`)) {
		t.Fatalf("%q", text)
	}
	// Busy is a value: no hold, not even a typed nil one, and no error.
	second, busy, err := port.Acquire(background)
	if second != nil || !busy || err != nil {
		t.Fatal(second, busy, err)
	}
	must(t, hold.Verify())
	must(t, os.Remove(path))
	if err := hold.Verify(); !errors.Is(err, client.ErrLeaseLost) {
		t.Fatal(err)
	}
	must(t, hold.Release())
	must(t, hold.Release())
}

func TestAdmissionPublishesThePortsValues(t *testing.T) {
	if _, err := NewAdmission("relative", "build"); !errors.Is(err, lease.ErrInvalid) {
		t.Fatal(err)
	}
	directory, _ := state(t)
	admission, err := NewAdmission(directory, "build")
	must(t, err)
	must(t, os.MkdirAll(directory, 0o700))
	must(t, os.Chmod(directory, 0o755))
	if hold, busy, err := admission.Acquire(background); hold != nil || busy || !errors.Is(err, client.ErrLeaseUnsafe) {
		t.Fatal(hold, busy, err)
	}
	cancelled, cancel := context.WithCancel(background)
	cancel()
	if _, _, err := admission.Acquire(cancelled); !errors.Is(err, context.Canceled) || errors.Is(err, client.ErrLeaseUnavailable) {
		t.Fatal(err)
	}
	if err := published(errors.Join(lease.ErrUnavailable, os.ErrClosed)); !errors.Is(err, client.ErrLeaseUnavailable) || !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}
