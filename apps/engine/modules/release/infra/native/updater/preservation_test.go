//go:build darwin || linux

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	du "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"golang.org/x/sys/unix"
)

// The synthetic installation of these tests.
const (
	bundleIdentity = `{"schema":1,"product":"Farol","version":"1.2.3-owner.beta.4","bundleId":"io.github.legrch.farol","updateChannel":"github-owner-beta","buildVersion":"76","builtAt":"2026-12-26T00:00:00.000Z","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","sourceDirty":false,"buildId":"7c0883909e01e4b12ba97946faf02c05df50478d61dff189988992771d39d276"}`
	bundlePlist    = `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>io.github.legrch.farol</string><key>CFBundleShortVersionString</key><string>1.2.3</string><key>CFBundleVersion</key><string>76</string></dict></plist>`
)

var bundleBuild = release.Build{Digest: "bf004085721e5e795ddba9e5599455eff829efd3a1bd66a12e6c624d8986e341", Version: "1.2.3-owner.beta.4", BuildID: "7c0883909e01e4b12ba97946faf02c05df50478d61dff189988992771d39d276"}

type preservationDrain struct {
	path   string
	closed bool
}

func (d *preservationDrain) MutationDirectory(context.Context) (*os.File, error) {
	return os.Open(d.path)
}
func (d *preservationDrain) Duplicate() (*os.File, error) { return nil, os.ErrInvalid }
func (d *preservationDrain) Check(context.Context) error {
	if d.closed {
		return os.ErrClosed
	}
	return nil
}
func (d *preservationDrain) Close() error { d.closed = true; return nil }

// This uses a synthetic bundle and disposable profile; it does not qualify an installed update.
func TestLocalPreservation(t *testing.T) {
	source := bundleBuild
	for _, mode := range []string{"success", "replay", "copy", "other source", "other root", "other slot", "other closure", "lost operation", "observe", "exchange", "settings changed", "premature saved", "wrong id", "wrong parent", "changed parent", "changed wrapper", "late import", "late ack", "late terminal"} {
		t.Run(mode, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := filepath.Join(root, "Applications", "Farol.app")
			profile := filepath.Join(root, "io.github.legrch.farol")
			state := filepath.Join(profile, "farol-state")
			updates := filepath.Join(profile, "installed-updates")
			mutation := filepath.Join(state, "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")
			saved := filepath.Join(root, "saved")
			for _, dir := range []string{filepath.Join(app, "Contents/Resources/app"), mutation, updates, saved} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for path, data := range map[string]string{filepath.Join(app, "Contents/Info.plist"): bundlePlist, filepath.Join(app, "Contents/Resources/app/build-identity.json"): bundleIdentity, filepath.Join(state, "config.json"): `{"enabled":true}`, filepath.Join(state, "promotion.lease"): ""} {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var st unix.Stat_t
			if err := unix.Stat(state, &st); err != nil {
				t.Fatal(err)
			}
			proof := du.Closure{Desktop: release.HelperSelfIdentity{PID: 42, ProcessStart: "start"}, Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z", LastQuitSHA256: strings.Repeat("c", 64), StateIdentity: release.HelperIdentity{Device: strconv.FormatUint(uint64(st.Dev), 10), Inode: strconv.FormatUint(st.Ino, 10)}}, MarkerAbsent: true, Drained: true, ProcessGone: true}
			var p route.Parents
			p.State, p.StateIdentity = borrowedState(t, state)
			p.Applications, p.ApplicationsIdentity = borrowedState(t, filepath.Dir(app))
			parent, err := os.Open(saved)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			claim := &lifetimeFixture{}
			s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return claim, nil }}
			var escaped *Backup
			err = s.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(ctx context.Context, o *LocalOwners) error {
				o.local.state = p.State
				o.local.root = updates
				o.local.slotPath = app
				o.local.drain = &preservationDrain{path: mutation}
				o.local.readers = handoff.WorkReaders{
					Settings: func([]byte) (*int64, error) { return nil, nil },
					Tasks:    func([]byte) (bool, error) { return true, nil },
					Journal:  func([]byte, string, bool) (bool, error) { return true, nil },
				}
				o.local.observation = &observation{closure: func(context.Context, handoff.ProcessObserver) (du.Closure, error) { return proof, nil }}
				return o.WithPreservation(ctx, parent, strings.Repeat("3", 32), func(b *Backup) error {
					escaped = b
					if b.RecoveryID() != "" {
						t.Fatal("reported a recovery ID before capture")
					}
					owners := b.Owners()
					if owners == nil || owners.local != o.local {
						t.Fatal("backup detached from original owner")
					}
					*owners = LocalOwners{}
					if b.Owners().local != o.local {
						t.Fatal("changed the captured owner")
					}
					switch mode {
					case "other source", "other root", "other slot", "other closure", "lost operation":
						r, slotPath, candidate, prior := updates, app, source, proof
						operation, stop := context.WithCancel(ctx)
						defer stop()
						switch mode {
						case "other source":
							candidate.BuildID = strings.Repeat("a", 64)
						case "other root":
							r += "-other"
						case "other slot":
							slotPath += "-other"
						case "other closure":
							prior.Desktop.PID++
						case "lost operation":
							stop()
						}
						if b.Preserve(operation, r, slotPath, candidate, prior) == nil || b.Preserve(ctx, updates, app, source, proof) == nil {
							t.Fatal("accepted invalid first observation or retried")
						}
						if entries, err := os.ReadDir(saved); err != nil || len(entries) != 0 {
							t.Fatal("created backup despite failed admission", entries, err)
						}
						// A callback cannot convert this failure into success.
						return nil
					}
					if err := b.Preserve(ctx, updates, app, source, proof); err != nil {
						t.Fatalf("Preserve: %v", err)
					}
					if err := b.Verify(ctx); err != nil {
						t.Fatalf("Verify: %v", err)
					}
					if b.RecoveryID() != strings.Repeat("3", 32) || b.Root() != filepath.Join(saved, "farol-closed-pair-"+b.RecoveryID()) {
						t.Fatal("missing backup root")
					}
					sum := sha256.Sum256([]byte(`{"enabled":true}`))
					if b.SettingsSHA256() != hex.EncodeToString(sum[:]) {
						t.Fatalf("settings digest %q", b.SettingsSHA256())
					}
					switch mode {
					case "wrong id", "wrong parent":
						other := *b.state
						if mode == "wrong id" {
							other.recoveryID = strings.Repeat("4", 32)
						} else {
							other.parent = p.State
						}
						if (&Backup{state: &other}).RecoveryID() != "" || b.RecoveryID() != "" {
							t.Fatal("changed pair identity did not revoke all copies")
						}
						return nil
					case "changed parent", "changed wrapper":
						path := saved
						if mode == "changed wrapper" {
							path = b.Root()
						}
						if err := os.Rename(path, path+"-original"); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(path, 0700); err != nil {
							t.Fatal(err)
						}
						// Even a successful callback cannot attest a replaced wrapper.
						return nil
					case "late import", "late ack", "late terminal":
						// A real saved pair, with the helper and live closure simulated.
						// Change an existing file during the observation following the
						// content check. Neither the wrapper nor the cached digest moves.
						var child release.HelperSelfIdentity
						if mode != "late import" {
							child = release.HelperSelfIdentity{PID: 45, ProcessStart: "synthetic-child"}
							until := time.Now().Add(time.Minute)
							presence := client.ProcessObservation{Presence: client.ProcessPresent, Start: child.ProcessStart}
							if mode == "late terminal" {
								presence = client.ProcessObservation{Presence: client.ProcessAbsent}
							}
							o.local.observation.helper = watched{until: until, open: func(int) (client.UpdaterProbe, error) {
								return &closureProbe{until: until, result: presence}, nil
							}}
							o.local.child, o.local.spent, o.local.exchanging, o.local.transferred = child, true, mode == "late ack", mode == "late terminal"
							defer func() {
								o.local.child, o.local.spent, o.local.exchanging, o.local.transferred = release.HelperSelfIdentity{}, false, false, false
							}()
							verify := b.Verify
							if mode == "late terminal" {
								verify = b.VerifySaved
							}
							if err := verify(ctx); err != nil {
								t.Fatal(err)
							}
						}
						if err := b.CheckInventory(ctx); err != nil {
							t.Fatal(err)
						}
						initial := b.ProfileDigest()
						location := b.Root()
						file := filepath.Join(location, "profile", "farol-state", "config.json")
						observed := false
						o.local.observation.closure = func(context.Context, handoff.ProcessObserver) (du.Closure, error) {
							if observed {
								t.Fatal("reentered closure")
							}
							observed = true
							if err := os.WriteFile(file, []byte("{\"enabled\":false}"), 0600); err != nil {
								t.Fatal(err)
							}
							return proof, nil
						}
						if got, err := b.Observe(ctx, child); err != nil || got != proof || !observed {
							t.Fatal("missing observation", err)
						}
						if b.RecoveryID() == "" || b.ProfileDigest() != initial {
							t.Fatal("fixture changed the wrapper or cached digest")
						}
						if err := b.CheckInventory(ctx); err == nil || b.RecoveryID() != "" || b.Owners() != nil || b.Root() != location {
							t.Fatal("late nested write left the backup usable or lost the locator")
						}
						if bytes, err := os.ReadFile(file); err != nil || string(bytes) != "{\"enabled\":false}" {
							t.Fatal("unconfirmed copy changed", err)
						}
						return nil
					case "observe":
						got, err := b.Observe(ctx, release.HelperSelfIdentity{})
						if err != nil || got != proof {
							t.Fatalf("held observation: %v %v", got, err)
						}
					case "exchange":
						child := release.HelperSelfIdentity{PID: 45, ProcessStart: "synthetic-child"}
						until := time.Now().Add(time.Minute)
						probe := &closureProbe{until: until, result: client.ProcessObservation{Presence: client.ProcessPresent, Start: child.ProcessStart}}
						o.local.observation.helper = watched{until: until, open: func(int) (client.UpdaterProbe, error) { return probe, nil }}
						o.local.child, o.local.spent, o.local.exchanging = child, true, true
						got, err := b.Observe(ctx, child)
						o.local.child, o.local.spent, o.local.exchanging = release.HelperSelfIdentity{}, false, false
						if err != nil || got != proof || probe.observed != 1 || probe.joined != 1 {
							t.Fatalf("exchange observation: %v %v %+v", got, err, probe)
						}
					case "settings changed":
						if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(`{"enabled":false}`), 0600); err != nil {
							t.Fatal(err)
						}
						copied := *b
						if _, err := b.Observe(ctx, release.HelperSelfIdentity{}); err == nil || copied.Owners() != nil || copied.RecoveryID() != "" || copied.Verify(ctx) == nil {
							t.Fatal("changed settings accepted or revocation not shared")
						}
					case "premature saved":
						copied := *b
						if b.VerifySaved(ctx) == nil || copied.Owners() != nil || copied.RecoveryID() != "" || copied.Verify(ctx) == nil {
							t.Fatal("premature saved verification accepted or revocation not shared")
						}
					case "replay":
						if b.Preserve(ctx, updates, app, source, proof) == nil {
							t.Fatal("replay accepted")
						}
					case "copy":
						copied := *b
						if copied.Preserve(ctx, updates, app, source, proof) == nil {
							t.Fatal("copied backup replay accepted")
						}

					}
					return nil
				})
			})
			if (err == nil) != (mode == "success" || mode == "replay" || mode == "copy" || mode == "observe" || mode == "exchange") {
				t.Fatalf("unexpected hold result: %v", err)
			}
			if escaped == nil || escaped.Owners() != nil || escaped.RecoveryID() != "" || escaped.Verify(context.Background()) == nil {
				t.Fatal("backup escaped callback")
			}
		})
	}
}
