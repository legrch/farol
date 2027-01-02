// Package tunnelfixture is what the tests of the tunnel client share: the script
// that stands in for the client and a few helpers over disposable files.
package tunnelfixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Client stands in for tunnel-client. It takes its behaviour from the mode
// file in its working directory, records what it was given and never opens a
// socket: the endpoint it publishes is a loopback server of the test. What
// stays running ends by itself once the test removes its directory.
const Client = `#!/bin/sh
for argument do printf '%s\n' "$argument" >>arguments; done
verb=$1
health=
while [ $# -gt 0 ]; do
  case $1 in --health.url-file) health=$2 ;; esac
  shift
done
env >environment
echo $$ >client.pid
# init and doctor are one-shot commands; the command file says how they go.
if [ "$verb" != run ]; then
  case $(cat command 2>/dev/null) in
    fail) echo "cannot write the profile" >&2; exit 1 ;;
    hang) exec sleep 30 ;;
    deaf) trap '' TERM; exec sleep 30 ;;
    loud) exec head -c 300000 /dev/zero ;;
    linger) sleep 2 & echo $! >grandchild.pid ;;
    *) echo ok ;;
  esac
  exit 0
fi
publish() { (umask 077; cat endpoint >"$health.tmp"); mv "$health.tmp" "$health"; }
linger() { while [ -f mode ]; do sleep 0.05; done; }
leave() { while [ ! -f leave ] && [ -f mode ]; do sleep 0.02; done; exit 7; }
case $(cat mode) in
  ready) publish; linger ;;
  slow) sleep 0.2; publish; linger ;;
  silent) linger ;;
  exit) exit 3 ;;
  leave) publish; leave ;;
  stubborn) trap '' TERM; publish; linger ;;
  grandchild) sleep 30 & echo $! >grandchild.pid; publish; leave ;;
  orphan) (trap '' TERM; exec sleep 30) & echo $! >grandchild.pid; publish; leave ;;
  unsafe) ln -s "$PWD/endpoint" "$health"; linger ;;
  flood) publish; while [ -f mode ]; do echo xxxxxxxxxxxxxxxxxxxxxxxx; echo xxxxxxxxxxxxxxxxxxxxxxxx >&2; done ;;
esac
`

// Digest is the SHA-256 of a file in hexadecimal.
func Digest(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	Must(t, err)
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// Must fails the test on an error.
func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Eventually asks until condition holds, for ten seconds at most.
func Eventually(condition func() bool) bool {
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if condition() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// Golden reads a fixture of the exact commands. The rows of the run command and
// of the generation were taken from the TypeScript the desktop once ran; those
// of the configuration hold the engine's own MCP command.
func Golden(t *testing.T, name string, into any) {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("the fixtures have no folder")
	}
	content, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", "fixtures", name))
	Must(t, err)
	Must(t, json.Unmarshal(content, into))
}
