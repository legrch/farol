//go:build darwin || linux

package codex

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// An npm entry of Codex is a wrapper around the native program. Whatever became
// of the wrapper and of the exchange, Close ends all that it started.
func TestCloseEndsEverythingTheProxyStarted(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Both children end by themselves in time, should a test leave one behind.
	standing := fmt.Sprintf(`/usr/bin/env %s="$4" '%s' -test.run='^TestStandInProxy$' <&3 &`, standIn, binary)
	silent := `(i=0; while [ $i -lt 200 ]; do sleep 0.05; i=$((i+1)); done) <&3 &`
	stubborn := `(trap '' TERM; i=0; while [ $i -lt 200 ]; do sleep 0.05; i=$((i+1)); done) </dev/null >/dev/null &`
	wrapper := func(child, last string) string {
		return "exec 3<&0\n" + child + "\n" + `echo $! >> "$0.started"` + "\n" + last
	}
	for ending, last := range map[string]string{"stays": "wait", "exits": "exit 0"} {
		for name, child := range map[string]string{"success": standing, "success beside a stubborn one": stubborn + "\n" + `echo $! >> "$0.started"` + "\n" + standing} {
			t.Run(name+", the wrapper "+ending, func(t *testing.T) {
				r := wrapped(t, wrapper(child, last))
				attached := r.attach()
				if err := attached.Close(); err != nil {
					t.Error("close: ", err)
				}
				r.clean()
			})
		}
		t.Run("cancellation, the wrapper "+ending, func(t *testing.T) {
			r := wrapped(t, wrapper(silent, last))
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(500*time.Millisecond, cancel)
			if _, err := r.connections.Attach(ctx, r.host); refusal(err).Code != domain.RouteUnavailable {
				t.Error(err)
			}
			r.clean()
		})
		t.Run("timeout, the wrapper "+ending, func(t *testing.T) {
			r := wrapped(t, wrapper(silent, last))
			r.connections.bounds.call = 500 * time.Millisecond
			if _, err := r.connections.Attach(context.Background(), r.host); refusal(err).Code != domain.ProxyTimeout {
				t.Error(err)
			}
			r.clean()
		})
	}
}

// wrapped is a stand-in Codex behind that wrapper, which notes what it started.
// A test that fails leaves none of it running.
func wrapped(t *testing.T, proxy string) *running {
	t.Helper()
	r := run(t, proxy)
	t.Cleanup(func() {
		raw, _ := os.ReadFile(r.host.Executable + ".started")
		for _, line := range strings.Fields(string(raw)) {
			if process, err := strconv.Atoi(line); err == nil && process > 1 {
				_ = syscall.Kill(process, syscall.SIGKILL)
			}
		}
	})
	return r
}
