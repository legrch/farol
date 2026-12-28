package audit

import (
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

func TestEveryMethodIsClosedAndRefusedWithoutADirectory(t *testing.T) {
	log := openedWith(t, composed(nil))
	for side, methods := range map[string]map[string]envelope.Method{"host": log.Host(), "socket": log.Socket(nil)} {
		want := []string{"operation.log.append", "operation.log.flush", "operation.log.labels", "operation.log.snapshot"}
		if side == "socket" {
			want[3] = "operation.log.lookup"
		} else {
			want = append(want, "operation.log.interrupted")
		}
		if got := slices.Sorted(maps.Keys(methods)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Fatal(side, got)
		}
		for name := range methods {
			body := `{"writer":"w"}`
			switch name {
			case "operation.log.append":
				body = `{"writer":"w","entries":[]}`
			case "operation.log.labels", "operation.log.interrupted":
				body = `{}`
			case "operation.log.lookup":
				body = lookupBody
			}
			if status, code, _ := call(t, methods, name, body); status != "refused" || code != "OPERATION_LOG_UNAVAILABLE" {
				t.Error(name, status, code)
			}
			if _, code, _ := call(t, methods, name, `{"unknown":1}`); code != "invalid_ingress_request" {
				t.Error(name, "open shape", code)
			}
		}
	}
}

// ending counts what a connector tells its log.
type ending struct {
	closed  int
	stopped []bool
}

func (e *ending) Close()                 { e.closed++ }
func (e *ending) Stopped(confirmed bool) { e.stopped = append(e.stopped, confirmed) }

// Without an owner the pipes are no log, whatever methods they hold.
func TestPipesWithoutAnOwnerAreNoLog(t *testing.T) {
	opened := map[string]rpc.Method{}
	owned := &ending{}
	for _, tc := range []struct {
		name  string
		pipes Pipes
		log   bool
	}{
		{"zero", Pipes{}, false},
		{"methods alone", Pipes{Desktop: opened, Attached: opened}, false},
		{"owned", Pipes{Owner: owned, Desktop: opened, Attached: opened}, true},
	} {
		host, socket := tc.pipes.Host(), tc.pipes.Socket(nil)
		if (host != nil) != tc.log || (socket != nil) != tc.log {
			t.Fatal(tc.name, "methods", host, socket)
		}
		tc.pipes.Close()
		tc.pipes.Stopped(true)
		tc.pipes.Stopped(false)
	}
	if owned.closed != 1 || !slices.Equal(owned.stopped, []bool{true, false}) {
		t.Fatal("the owner was not told", owned.closed, owned.stopped)
	}
}
