package authority

import (
	"context"
	"testing"
	"testing/synctest"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

func TestAHoldEndsOnceWithItsReleaseOrItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		holds := NewHolds()
		var ended []bool
		release := func(r service.Released) { ended = append(ended, r.AgentRunning) }
		connection, end := context.WithCancel(t.Context())
		other, leave := context.WithCancel(t.Context())
		defer leave()
		holds.Keep(connection, "a", release)
		holds.Keep(connection, "b", release)

		holds.Release(other, "a", false)
		holds.Release(connection, "none", false)
		if len(ended) != 0 {
			t.Fatal("released by nobody that holds it", ended)
		}
		holds.Release(connection, "a", false)
		holds.Release(connection, "a", true)
		if len(ended) != 1 || ended[0] {
			t.Fatal(ended)
		}
		// Nobody said that the Agent of the other ended, so it runs.
		end()
		synctest.Wait()
		if len(ended) != 2 || !ended[1] {
			t.Fatal(ended)
		}
		// One taken for a connection that is over is given back at once.
		holds.Keep(connection, "c", release)
		synctest.Wait()
		if len(ended) != 3 || len(holds.held) != 0 {
			t.Fatal(ended, holds.held)
		}
	})
}
