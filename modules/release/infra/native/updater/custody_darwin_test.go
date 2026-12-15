//go:build darwin

package updater

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
)

// Self is this very process with a probe bound to it.
func TestCustodySelfIsThisProcess(t *testing.T) {
	pid, probe, err := Custody{}.Self()
	if err != nil || pid != os.Getpid() || probe == nil {
		t.Fatal(pid, probe, err)
	}
	observation, err := probe.Observe(context.Background(), time.Now().Add(5*time.Second))
	if joined := probe.Join(); err != nil || joined != nil || observation.Presence != port.ProcessPresent || observation.Start == "" {
		t.Fatal(observation, err, joined)
	}
}
