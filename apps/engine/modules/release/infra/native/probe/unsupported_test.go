//go:build !darwin

package probe

import (
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"os"
	"testing"
)

// Portable builds refuse at construction, before any native observation exists.
func TestUnsupportedPlatformRefusesConstruction(t *testing.T) {
	p, err := New(os.Getpid())
	if p != nil {
		t.Fatal("unqualified platform constructed a probe")
	}
	requireKind(t, err, release.ProcessProbeUnknown)
}
