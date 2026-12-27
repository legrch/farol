package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// These are disposable filesystem fixtures; the process observer is a double.
func TestOfflineClosure(t *testing.T) {
	const marker = "{\"schema\":1,\"pid\":42,\"startedAt\":\"2026-10-15T12:00:00.000Z\",\"bootTime\":null,\"processStart\":\"Thu Oct 15 12:00:00 2026\"}\n"
	for _, scenario := range []string{"stable-copy", "recheck-quit", "recheck-companion", "missing-companion", "foreign-pair", "marker-present", "marker-reappears", "pid-present", "pid-reused", "nil-observer", "observer-error", "observer-unknown", "quit-replaced", "companion-replaced", "stale", "undrained", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t)
			wantQuit := goodQuit
			if scenario == "stable-copy" {
				// Same bytes as the durable connector stop in collect.test.ts.
				wantQuit = "{\"schema\":1,\"at\":\"2026-10-15T12:00:01.000Z\",\"drained\":true,\"unconfirmed\":[]}\n"
				f.writeQuit(wantQuit)
			}
			quitPath := filepath.Join(f.statePath, "last-quit.json")
			companionPath := filepath.Join(f.statePath, "last-closed.json")
			runningPath := filepath.Join(f.statePath, "running.json")
			if scenario == "stale" {
				f.writeQuit(strings.Replace(goodQuit, "12:00:01", "11:59:59", 1))
			}
			if scenario == "undrained" {
				f.writeQuit(strings.Replace(goodQuit, `"drained":true`, `"drained":false`, 1))
			}
			quit, err := os.Open(quitPath)
			must(t, err)
			quitIdentity := fileIdentity(t, quit)
			must(t, quit.Close())
			data, err := os.ReadFile(quitPath)
			must(t, err)
			stateIdentity := fileIdentity(t, f.state)
			if scenario == "foreign-pair" {
				quitIdentity.Inode = "1"
			}
			record, err := json.Marshal(map[string]any{"schema": 1, "marker": marker, "lastQuitSha256": digest(string(data)), "stateDevice": stateIdentity.Device, "stateInode": stateIdentity.Inode, "quitDevice": quitIdentity.Device, "quitInode": quitIdentity.Inode})
			must(t, err)
			if scenario != "missing-companion" {
				must(t, os.WriteFile(companionPath, record, 0600))
			}
			if scenario == "marker-present" {
				must(t, os.WriteFile(runningPath, []byte(marker), 0600))
			}
			until := time.Now().Add(time.Minute)
			if scenario == "expired" {
				until = time.Now().Add(-time.Second)
			}
			o, err := NewOffline(f.homePath, f.home, f.state, stateIdentity, until)
			must(t, err)
			o.route.reopen, o.route.now = fixtureRoute, f.v.now
			calls := 0
			var observer ProcessObserver = observerFunc(func(_ context.Context, pid int, start string) (ProcessState, error) {
				calls++
				if pid != 42 || start != f.v.expected.ProcessStart {
					t.Errorf("wrong original process: %d %q", pid, start)
				}
				switch scenario {
				case "marker-reappears":
					must(t, os.WriteFile(runningPath, []byte(marker), 0600))
				case "pid-present", "pid-reused":
					return ProcessPresent, nil
				case "observer-error":
					return ProcessAbsent, errors.New("observation failed")
				case "observer-unknown":
					return ProcessUnknown, nil
				case "quit-replaced":
					tmp := filepath.Join(f.statePath, "replacement-quit")
					must(t, os.WriteFile(tmp, data, 0600))
					must(t, os.Rename(tmp, quitPath))
				case "companion-replaced":
					changed := append(append([]byte(nil), record...), '\n')
					tmp := filepath.Join(f.statePath, "replacement-companion")
					must(t, os.WriteFile(tmp, changed, 0600))
					must(t, os.Rename(tmp, companionPath))
				}
				return ProcessAbsent, nil
			})
			if scenario == "nil-observer" {
				observer = nil
			}
			proof, err := o.Closure(context.Background(), observer)
			if scenario != "stable-copy" && scenario != "recheck-quit" && scenario != "recheck-companion" {
				if err == nil || proof != (updater.Closure{}) {
					t.Fatalf("%s: evidence after refusal: %#v, %v", scenario, proof, err)
				}
			} else {
				if err != nil || proof.Desktop.PID != 42 || proof.Desktop.ProcessStart != f.v.expected.ProcessStart || !proof.MarkerAbsent || !proof.Drained || !proof.ProcessGone || proof.Receipt.Kind != "confirmed_closed" || proof.Receipt.LastQuitSHA256 != digest(wantQuit) || proof.Receipt.StateIdentity.Device != stateIdentity.Device || proof.Receipt.StateIdentity.Inode != stateIdentity.Inode {
					t.Fatalf("wrong closure: %#v, %v", proof, err)
				}
				if scenario == "recheck-quit" {
					tmp := filepath.Join(f.statePath, "later-quit")
					must(t, os.WriteFile(tmp, data, 0600))
					must(t, os.Rename(tmp, quitPath))
				}
				if scenario == "recheck-companion" {
					tmp := filepath.Join(f.statePath, "later-companion")
					must(t, os.WriteFile(tmp, append(append([]byte(nil), record...), '\n'), 0600))
					must(t, os.Rename(tmp, companionPath))
				}
				copy := *o
				again, err := copy.Closure(context.Background(), observer)
				if scenario != "stable-copy" {
					if err == nil || again != (updater.Closure{}) {
						t.Fatalf("recheck accepted replaced evidence: %#v, %v", again, err)
					}
				} else if err != nil || again != proof || calls != 2 {
					t.Fatalf("copy did not recheck original: %#v, %v, calls=%d", again, err, calls)
				}
			}
			f.assertCustody()
		})
	}
}
