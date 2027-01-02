//go:build unix

package tunnel

import (
	"testing"
)

func TestLeftReturnsWhenNoTunnelIsRunning(t *testing.T) {
	h := newHarness(t, "ready")
	must(t, h.supervisor.Left(t.Context()))
}
