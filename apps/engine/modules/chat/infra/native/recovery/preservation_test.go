package recovery

import (
	"testing"
)

func TestPendingPathIsTheRootSibling(t *testing.T) {
	for root, want := range map[string]string{
		"/private/tmp/Farol Dev/farol-state/go-core":    "/private/tmp/Farol Dev/farol-state/go-core.empty-recovery.pending",
		"/a/io.github.legrch.farol/farol-state/go-core": "/a/io.github.legrch.farol/farol-state/go-core.empty-recovery.pending",
		"/go-core": "/go-core.empty-recovery.pending",
	} {
		if got := PendingPath(root); got != want {
			t.Errorf("PendingPath(%q) = %q, want %q", root, got, want)
		}
	}
}
