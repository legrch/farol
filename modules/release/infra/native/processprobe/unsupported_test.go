//go:build !darwin

package processprobe

import (
	"os"
	"testing"

	"github.com/legrch/farol/modules/release/app/port"
)

// Portable builds refuse at construction, before any native observation exists.
func TestUnsupportedPlatformRefusesConstruction(t *testing.T) {
	p, err := New(os.Getpid())
	if p != nil {
		t.Fatal("unqualified platform constructed a probe")
	}
	requireKind(t, err, port.ProcessProbeUnknown)
}
