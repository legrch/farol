package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
	"reflect"
	"strings"
	"testing"
	"time"
)

// These tests pin the sequence carried over from the former boot
// implementation, installReleaseSwap in boot/installrelease.go, which this
// module replaced; read it with `git show 1dd56e3c:boot/installrelease.go`.
// Line references below are into that file. The sequence could not be driven
// there without a real /Applications, custody, profile, ps and codesign:
// every port call is logged in order, and each fake can fail one step.

var errMove = errors.New("move error")

// world is a fake installation: every call appends to log; fail names the
// one step that fails and with which error.
type world struct {
	t       *testing.T
	log     []string
	fail    map[string]error
	writes  [][]byte
	runs    int
	fence   func(context.Context) error
	until   time.Time
	ids     [3]installdomain.Identity
	outcome installdomain.MoveOutcome
	// runFence makes the move call the fence first, as the native move does.
	runFence  bool
	noLease   bool
	inventory []byte
	state     installdomain.ProfileState
	changed   bool // the second profile inspection sees another state
	inspects  int
	manifest  []byte
	build     []byte
	previous  []byte
	pin       publisher.Pin
}

func (w *world) step(name string) error {
	w.log = append(w.log, name)
	return w.fail[name]
}

func manifestJSON(t *testing.T) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"schema": "farol.github-release/1", "repository": "legrch/farol",
		"channel": "stable", "product": "Farol", "bundleId": "io.github.legrch.farol",
		"version": "0.5.20", "buildVersion": "76", "sourceCommit": strings.Repeat("a", 40),
		"sourceTreeDigest": strings.Repeat("b", 64), "buildId": strings.Repeat("c", 64),
		"artifactSha256": strings.Repeat("d", 64), "archiveSha256": strings.Repeat("e", 64),
		"archiveName": "Farol-0.5.20-darwin-arm64.zip", "archiveSize": 1024,
		"platform": "darwin", "arch": "arm64", "signing": "unsigned",
		"notarized": false, "sourceDirty": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newWorld(t *testing.T) *world {
	build, _ := json.Marshal(map[string]any{
		"version": "0.5.20", "buildVersion": "76", "buildId": strings.Repeat("c", 64),
		"sourceCommit": strings.Repeat("a", 40), "sourceTreeDigest": strings.Repeat("b", 64),
		"updateChannel": "github-stable", "sourceDirty": false,
	})
	return &world{
		t: t, fail: map[string]error{}, runFence: true,
		inventory: []byte("1 /sbin/launchd\n42 /private/tmp/staged/farol-backend\n"),
		state:     installdomain.ProfileState{Fresh: true},
		manifest:  manifestJSON(t), build: build,
		outcome: installdomain.MoveOutcome{},
	}
}

func (w *world) service() *Service {
	return New(Dependencies{Host: host{w}, Files: files{w}, Profile: profile{w}, Processes: processes{w}, Pin: w.pin})
}

type host struct{ *world }

func (h host) Platform() error { return h.step("host.Platform") }
func (h host) Account() (client.InstallAccount, error) {
	return client.InstallAccount{Home: "/home/owner", Custody: "/home/owner/custody", Profile: "/home/owner/profile"}, h.step("host.Account")
}
func (h host) TargetBackend(evidence string) error {
	return h.step("host.TargetBackend " + evidence)
}
func (h host) PID() int { h.log = append(h.log, "host.PID"); return 42 }
func (h host) Nonce() ([16]byte, error) {
	return [16]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, h.step("host.Nonce")
}

type files struct{ *world }

func (f files) PrivateDirectory(path string) error { return f.step("files.PrivateDirectory " + path) }
func (f files) ReadManifest(path string) ([]byte, error) {
	return f.manifest, f.step("files.ReadManifest " + path)
}
func (f files) OpenPlacement(evidence, staged string) (client.InstallPlacement, error) {
	if err := f.step("files.OpenPlacement " + evidence + " " + staged); err != nil {
		return nil, err
	}
	return placement{f.world}, nil
}
func (f files) Signatures(_ context.Context, app string) error {
	return f.step("files.Signatures " + app)
}
func (f files) OpenCustody(dir string) (client.InstallCustody, error) {
	if err := f.step("files.OpenCustody " + dir); err != nil {
		return nil, err
	}
	return custody{f.world}, nil
}
func (f files) EmptySlot(path string) error { return f.step("files.EmptySlot " + path) }
func (f files) StagedBuild(staged string) ([]byte, bool) {
	return f.build, f.step("files.StagedBuild "+staged) == nil
}

type placement struct{ *world }

func (p placement) StageIdentity() (installdomain.Identity, error) {
	return installdomain.Identity{Device: "1", Inode: "20"}, p.step("placement.StageIdentity")
}
func (p placement) ApplicationsIdentity() (installdomain.Identity, error) {
	device := "1"
	if p.fail["other device"] != nil {
		device = "2"
	}
	return installdomain.Identity{Device: device, Inode: "30"}, p.step("placement.ApplicationsIdentity")
}
func (p placement) ParentIdentity() (installdomain.Identity, error) {
	return installdomain.Identity{Device: "1", Inode: "10"}, p.step("placement.ParentIdentity")
}
func (p placement) VerifyStage(_ context.Context, m installdomain.Manifest) error {
	if m.ArtifactSha256 != strings.Repeat("d", 64) || m.BuildVersion != "76" {
		p.t.Fatalf("stage verified against %+v", m)
	}
	name := "placement.VerifyStage"
	if p.fence != nil {
		name += " again"
	}
	return p.step(name)
}
func (p placement) Prepare(parent, stage, applications installdomain.Identity, until time.Time, fence func(context.Context) error) (client.InstallMove, error) {
	p.ids, p.until, p.fence = [3]installdomain.Identity{parent, stage, applications}, until, fence
	if err := p.step("placement.Prepare"); err != nil {
		return nil, err
	}
	return move{p.world}, nil
}
func (p placement) VerifyInstalled(_ context.Context, slot string, m installdomain.Manifest) error {
	return p.step("placement.VerifyInstalled " + slot + " " + m.Version)
}
func (p placement) Close() error { return p.step("placement.Close") }

type move struct{ *world }

func (m move) Run(ctx context.Context) (installdomain.MoveOutcome, error) {
	m.runs++
	if m.runFence {
		if err := m.fence(ctx); err != nil {
			m.log = append(m.log, "move.Run refused")
			return installdomain.MoveOutcome{Failure: true}, err
		}
	}
	if err := m.step("move.Run"); err != nil {
		return m.outcome, err
	}
	return installdomain.MoveOutcome{}, nil
}

type custody struct{ *world }

func (c custody) Previous() ([]byte, bool, error) {
	return c.previous, c.previous != nil, c.step("custody.Previous")
}
func (c custody) Write(id string, record []byte) error {
	var r installdomain.Record
	if err := json.Unmarshal(record, &r); err != nil || r.ID != id {
		c.t.Fatalf("record %s written as %s", record, id)
	}
	c.writes = append(c.writes, append([]byte(nil), record...))
	return c.step("custody.Write " + r.Phase)
}
func (c custody) Close() error { return c.step("custody.Close") }

type profile struct{ *world }

func (p profile) Acquire(root string) (client.InstallLease, error) {
	if err := p.step("profile.Acquire " + root); err != nil || p.noLease {
		return nil, err
	}
	return lease{p.world}, nil
}
func (p profile) Inspect(_ context.Context, root, slot string, candidate installdomain.Manifest) (installdomain.ProfileState, error) {
	p.inspects++
	if candidate.Version != "0.5.20" || candidate.BuildID != strings.Repeat("c", 64) {
		p.t.Fatalf("profile inspected for %+v", candidate)
	}
	state := p.state
	if p.inspects > 1 && p.changed {
		state.Fresh = false
	}
	name := "profile.Inspect"
	if p.inspects > 1 {
		name += " again"
	}
	return state, p.step(name + " " + root + " " + slot)
}

type lease struct{ *world }

func (l lease) Recheck() error { return l.step("lease.Recheck") }
func (l lease) Close() error   { return l.step("lease.Close") }

type processes struct{ *world }

func (p processes) List(context.Context) ([]byte, error) {
	return p.inventory, p.step("processes.List")
}
func (p processes) Resolve(_ context.Context, pid int) (string, error) {
	return "", p.step(fmt.Sprintf("processes.Resolve %d", pid))
}

var command = SwapCommand{Staged: "/e/staged.app", Manifest: "/e/farol-release.json", Installed: "/Applications/Farol.app", Evidence: "/e"}

// before is every step up to the pending record, in the order of
// installReleaseSwap lines 67-224.
var before = []string{
	"host.Platform",                                               // L67
	"host.Account",                                                // L72-73
	"host.TargetBackend /e",                                       // L78-83
	"files.PrivateDirectory /e",                                   // L85
	"files.ReadManifest /e/farol-release.json",                    // L88 (readInstallManifest)
	"files.OpenPlacement /e /e/staged.app",                        // L92-106
	"placement.StageIdentity",                                     // L107
	"placement.ApplicationsIdentity",                              // L111
	"placement.VerifyStage",                                       // L129
	"files.Signatures /e/staged.app",                              // L132
	"files.OpenCustody /home/owner/custody",                       // L137-161
	"custody.Previous",                                            // L162
	"files.EmptySlot /Applications/Farol.app",                     // L165
	"profile.Acquire /home/owner/profile",                         // L169
	"profile.Inspect /home/owner/profile /Applications/Farol.app", // L176
	"processes.List", "host.PID",                                  // L180
	"placement.ParentIdentity",        // L183
	"host.Nonce",                      // L188
	"files.StagedBuild /e/staged.app", // L192
	"placement.Prepare",               // L220
	"custody.Write pending",           // L224
}

// fence is the fence of lines 196-216, in order.
var fence = []string{
	"lease.Recheck",
	"processes.List", "host.PID",
	"profile.Inspect again /home/owner/profile /Applications/Farol.app",
	"placement.VerifyStage again",
	"files.EmptySlot /Applications/Farol.app",
}

// release is the deferred release order: lease (L174), the custody lock
// (L161 unlock, L149 close) and the three directories (L106, L101, L96).
var release = []string{"lease.Close", "custody.Close", "placement.Close"}

func join(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

func (w *world) expect(log []string) {
	w.t.Helper()
	if !reflect.DeepEqual(w.log, log) {
		w.t.Fatalf("calls\n%s\nwant\n%s", strings.Join(w.log, "\n"), strings.Join(log, "\n"))
	}
}

func (w *world) phases() []string {
	var phases []string
	for _, data := range w.writes {
		var r installdomain.Record
		if err := json.Unmarshal(data, &r); err != nil {
			w.t.Fatal(err)
		}
		phases = append(phases, r.Phase)
	}
	return phases
}

func swap(t *testing.T, w *world) error {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(2000000000, 0))
	defer cancel()
	result, err := w.service().Swap(ctx, command)
	if (err == nil) != (result != nil) {
		t.Fatalf("result=%v error=%v", result, err)
	}
	if !w.until.IsZero() && !w.until.Equal(time.Unix(2000000000, 0)) {
		t.Fatalf("prepared deadline %v is not the swap deadline", w.until)
	}
	return err
}

// L224-247: the pending record precedes the one move; the fence runs inside
// it; the tree is verified; the completed record replaces the pending one.
func TestSwapCompletesInOrder(t *testing.T) {
	w := newWorld(t)
	if err := swap(t, w); err != nil {
		t.Fatal(err)
	}
	w.expect(join(before, fence, []string{"move.Run", "placement.VerifyInstalled /Applications/Farol.app 0.5.20", "custody.Write completed"}, release))
	if w.runs != 1 || !reflect.DeepEqual(w.phases(), []string{"pending", "completed"}) {
		t.Fatalf("runs=%d phases=%v", w.runs, w.phases())
	}
	if w.ids != [3]installdomain.Identity{{Device: "1", Inode: "10"}, {Device: "1", Inode: "20"}, {Device: "1", Inode: "30"}} {
		t.Fatalf("prepared identities %v", w.ids)
	}
	// L195: the record's exact bytes for the pending phase.
	want := `{"schema":"farol.bootstrap-install/2","id":"0123456789abcdef0123456789abcdef","phase":"pending","version":"0.5.20","buildId":"` + strings.Repeat("c", 64) + `","digest":"` + strings.Repeat("d", 64) + `","installed":"/Applications/Farol.app","profile":"/home/owner/profile","manifest":` + string(manifestJSON(t)) + `}`
	if string(w.writes[0]) != want || string(w.writes[1]) != strings.Replace(want, `"pending"`, `"completed"`, 1) {
		t.Fatalf("records\n%s\n%s\nwant\n%s", w.writes[0], w.writes[1], want)
	}
}

// L173-175: an absent profile has no lease, so neither the fence nor the
// release touches one.
func TestSwapWithoutProfileLease(t *testing.T) {
	w := newWorld(t)
	w.noLease = true
	if err := swap(t, w); err != nil {
		t.Fatal(err)
	}
	w.expect(join(before, fence[1:], []string{"move.Run", "placement.VerifyInstalled /Applications/Farol.app 0.5.20", "custody.Write completed"}, release[1:]))
}

// Each refusal before the pending record (L67-224) returns its own code,
// stops the sequence there, writes no record and releases what it holds.
func TestSwapRefusesInOrderBeforeTheIntentRecord(t *testing.T) {
	stepErr := installdomain.New("STEP_REFUSED")
	for i, tc := range []struct {
		fail, want string
		release    []string
	}{
		{"host.Platform", "STEP_REFUSED", nil},
		{"host.Account", "INSTALL_IDENTITY_UNAVAILABLE", nil},
		{"host.TargetBackend /e", "STEP_REFUSED", nil},
		{"files.PrivateDirectory /e", "STEP_REFUSED", nil},
		{"files.ReadManifest /e/farol-release.json", "STEP_REFUSED", nil},
		{"files.OpenPlacement /e /e/staged.app", "STEP_REFUSED", nil},
		{"placement.StageIdentity", "STEP_REFUSED", release[2:]},
		{"placement.ApplicationsIdentity", "STEP_REFUSED", release[2:]},
		{"placement.VerifyStage", "INSTALL_STAGED_TREE_INVALID", release[2:]},
		{"files.Signatures /e/staged.app", "STEP_REFUSED", release[2:]},
		{"files.OpenCustody /home/owner/custody", "STEP_REFUSED", release[2:]},
		{"custody.Previous", "STEP_REFUSED", release[1:]},
		{"files.EmptySlot /Applications/Farol.app", "STEP_REFUSED", release[1:]},
		{"profile.Acquire /home/owner/profile", "STEP_REFUSED", release[1:]},
		{"profile.Inspect /home/owner/profile /Applications/Farol.app", "STEP_REFUSED", release},
		{"processes.List", "INSTALL_PROCESS_OBSERVATION_UNKNOWN", release},
		{"placement.ParentIdentity", "STEP_REFUSED", release},
		{"host.Nonce", "INSTALL_CUSTODY_UNAVAILABLE", release},
		{"files.StagedBuild /e/staged.app", "INSTALL_MANIFEST_INVALID", release},
		{"placement.Prepare", "INSTALL_SWAP_UNAVAILABLE", release},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			w := newWorld(t)
			w.fail[tc.fail] = stepErr
			err := swap(t, w)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
			index := i
			if tc.fail == "placement.ParentIdentity" || tc.fail == "host.Nonce" || tc.fail == "files.StagedBuild /e/staged.app" || tc.fail == "placement.Prepare" {
				index++ // processes.List is followed by host.PID
			}
			w.expect(join(before[:index+1], tc.release))
			if len(w.writes) != 0 || w.runs != 0 {
				t.Fatalf("writes=%d runs=%d", len(w.writes), w.runs)
			}
		})
	}
}

func TestSwapRefusesWithoutAnEffectiveIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*SwapCommand, *world)
		want string
	}{
		{"other slot", func(c *SwapCommand, _ *world) { c.Installed = "/Applications/Farol Dev.app" }, "INSTALL_IDENTITY_UNAVAILABLE"},
		{"other device", func(_ *SwapCommand, w *world) { w.fail["other device"] = errors.New("x") }, "INSTALL_FILESYSTEM_MISMATCH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			cmd := command
			tc.edit(&cmd, w)
			if _, err := w.service().Swap(context.Background(), cmd); err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v", err)
			}
			if len(w.writes) != 0 || w.runs != 0 {
				t.Fatal("refused swap wrote or moved")
			}
		})
	}
}

// L162: a previous record admits a new attempt when it is completed or
// refused. A pending one does only over an empty slot: this attempt holds the
// custody lock, so no installer is left to make that move, and nothing it would
// have placed is there.
func TestSwapAfterAnUnfinishedAttempt(t *testing.T) {
	record := func(phase string) []byte {
		return []byte(`{"schema":"farol.bootstrap-install/1","id":"` + strings.Repeat("a", 32) + `","phase":"` + phase + `"}`)
	}
	occupied := func(w *world) {
		w.fail["files.EmptySlot "+installdomain.Slot] = installdomain.New(installdomain.OccupiedSlotUnsupported)
	}
	w := newWorld(t)
	w.previous = record("pending")
	occupied(w)
	if err := swap(t, w); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
		t.Fatalf("error = %v", err)
	}
	w.expect(join(before[:13], release[1:]))
	w = newWorld(t)
	w.previous = record("pending")
	if err := swap(t, w); err != nil {
		t.Fatalf("a pending record over an empty slot blocked a new attempt: %v", err)
	}
	if got := w.phases(); !reflect.DeepEqual(got, []string{"pending", "completed"}) {
		t.Fatalf("written %v", got)
	}
	for name, previous := range map[string][]byte{"malformed": []byte("{"), "unknown phase": record("unknown")} {
		w = newWorld(t)
		w.previous = previous
		if err := swap(t, w); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" || len(w.writes) != 0 {
			t.Fatalf("%s: error = %v", name, err)
		}
	}
	w = newWorld(t)
	w.previous = record("refused")
	if err := swap(t, w); err != nil {
		t.Fatalf("refused previous record blocked a new attempt: %v", err)
	}
}

// L180, L376-384: the process inventory is unknown when it cannot be read,
// is empty or is too large; a production process refuses; a short title is
// resolved through the port with this process excluded.
func TestSwapProcessInventory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		inventory []byte
		want      string
	}{
		{"empty", nil, "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"oversized", bytes.Repeat([]byte("1 /sbin/launchd\n"), 4*1024*1024/16+1), "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"production", []byte("7 /Applications/Farol.app/Contents/MacOS/Farol\n"), "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"unresolved short title", []byte("7 Electron\n"), "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"self", []byte("42 /Applications/Farol.app/Contents/MacOS/Farol\n"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.inventory = tc.inventory
			if tc.name == "unresolved short title" {
				w.fail["processes.Resolve 7"] = errors.New("unreadable")
			}
			err := swap(t, w)
			if (err == nil) != (tc.want == "") || err != nil && err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if tc.want != "" && len(w.writes) != 0 {
				t.Fatal("record written after a process refusal")
			}
		})
	}
	w := newWorld(t)
	w.inventory = bytes.Repeat([]byte("1 /sbin/launchd\n"), 4*1024*1024/16)
	if err := swap(t, w); err != nil {
		t.Fatalf("inventory at the bound refused: %v", err)
	}
}

// L191-193: the full manifest check refuses before the staged build is read.
func TestSwapFullManifestCheckPrecedesTheStagedBuild(t *testing.T) {
	w := newWorld(t)
	var fields map[string]any
	if err := json.Unmarshal(w.manifest, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "product")
	w.manifest, _ = json.Marshal(fields)
	if err := swap(t, w); err == nil || err.Error() != "INSTALL_MANIFEST_INVALID" {
		t.Fatalf("error = %v", err)
	}
	w.expect(join(before[:19], release))
	w = newWorld(t)
	w.build = []byte(`{"version":"0.5.21"}`)
	if err := swap(t, w); err == nil || err.Error() != "INSTALL_MANIFEST_INVALID" {
		t.Fatalf("mismatched staged build: %v", err)
	}
	w.expect(join(before[:20], release))
}

// L196-216: each fence refusal is returned as its code, in order; a changed
// or unreadable profile is unconfirmed and a changed tree is
// STAGED_TREE_CHANGED. The move returns the refusal as a certain Failure.
func TestSwapFenceRefusals(t *testing.T) {
	stepErr := installdomain.New("STEP_REFUSED")
	for i, tc := range []struct {
		fail, want string
	}{
		{"lease.Recheck", "STEP_REFUSED"},
		{"processes.List", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"profile.Inspect again /home/owner/profile /Applications/Farol.app", "INSTALL_FRESH_STATE_UNCONFIRMED"},
		{"changed profile", "INSTALL_FRESH_STATE_UNCONFIRMED"},
		{"placement.VerifyStage again", "INSTALL_STAGED_TREE_CHANGED"},
		{"files.EmptySlot /Applications/Farol.app", "STEP_REFUSED"},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			w := newWorld(t)
			w.runFence = false
			if err := swap(t, w); err != nil {
				t.Fatal(err)
			}
			w.log, w.inspects = nil, 1
			if tc.fail == "changed profile" {
				w.changed = true
			} else {
				w.fail[tc.fail] = stepErr
			}
			// The first EmptySlot and List calls are past; fail only the fence's.
			err := w.fence(context.Background())
			if err == nil || err.Error() != tc.want {
				t.Fatalf("fence error = %v, want %s", err, tc.want)
			}
			steps := map[int]int{0: 1, 1: 2, 2: 4, 3: 4, 4: 5, 5: 6}[i]
			w.expect(fence[:steps])
		})
	}
	// A fence refusal inside the move is a known no-effect Failure: the
	// record becomes refused and the refusal is reported with its code.
	w := newWorld(t)
	w.changed = true
	err := swap(t, w)
	if err == nil || err.Error() != "INSTALL_SWAP_OUTCOME_UNKNOWN_OR_REFUSED: INSTALL_FRESH_STATE_UNCONFIRMED" {
		t.Fatalf("error = %v", err)
	}
	if !reflect.DeepEqual(w.phases(), []string{"pending", "refused"}) || w.runs != 1 {
		t.Fatalf("phases=%v runs=%d", w.phases(), w.runs)
	}
}

// L229-237: a move failure known to have no effect is recorded as refused;
// any other failure leaves the pending record. Both report the raw move
// error after INSTALL_SWAP_OUTCOME_UNKNOWN_OR_REFUSED and never move again.
func TestSwapMoveOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome installdomain.MoveOutcome
		phases  []string
	}{
		{"certain failure", installdomain.MoveOutcome{Failure: true}, []string{"pending", "refused"}},
		{"cancellation before dispatch", installdomain.MoveOutcome{Canceled: true}, []string{"pending", "refused"}},
		{"uncertain failure", installdomain.MoveOutcome{Failure: true, Uncertain: true}, []string{"pending"}},
		{"uncertain failure with cancellation", installdomain.MoveOutcome{Failure: true, Uncertain: true, Canceled: true}, []string{"pending"}},
		{"unclassified", installdomain.MoveOutcome{}, []string{"pending"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.fail["move.Run"] = errMove
			w.outcome = tc.outcome
			err := swap(t, w)
			if err == nil || err.Error() != "INSTALL_SWAP_OUTCOME_UNKNOWN_OR_REFUSED: move error" || !errors.Is(err, errMove) {
				t.Fatalf("error = %v", err)
			}
			tail := []string{"move.Run"}
			if len(tc.phases) == 2 {
				tail = append(tail, "custody.Write refused")
			}
			w.expect(join(before, fence, tail, release))
			if w.runs != 1 || !reflect.DeepEqual(w.phases(), tc.phases) {
				t.Fatalf("runs=%d phases=%v", w.runs, w.phases())
			}
			if len(tc.phases) == 2 && string(w.writes[1]) != strings.Replace(string(w.writes[0]), `"pending"`, `"refused"`, 1) {
				t.Fatalf("refused record %s", w.writes[1])
			}
		})
	}
}

// L232-234: a refused record that cannot be written leaves the outcome
// unknown, without another move.
func TestSwapRefusalRecordUnknown(t *testing.T) {
	w := newWorld(t)
	w.fail["move.Run"] = errMove
	w.outcome = installdomain.MoveOutcome{Failure: true}
	w.fail["custody.Write refused"] = installdomain.New(installdomain.CustodyOutcomeUnknown)
	if err := swap(t, w); err == nil || err.Error() != "INSTALL_REFUSAL_RECORD_UNKNOWN" {
		t.Fatalf("error = %v", err)
	}
	w.expect(join(before, fence, []string{"move.Run", "custody.Write refused"}, release))
	if w.runs != 1 {
		t.Fatalf("runs = %d", w.runs)
	}
}

// L224-226: a pending record that cannot be written stops before the move.
func TestSwapIntentRecordFailurePrecedesTheMove(t *testing.T) {
	for _, code := range []installdomain.Code{installdomain.CustodyUnavailable, installdomain.CustodyOutcomeUnknown} {
		w := newWorld(t)
		w.fail["custody.Write pending"] = installdomain.New(code)
		if err := swap(t, w); err == nil || err.Error() != string(code) {
			t.Fatalf("error = %v", err)
		}
		w.expect(join(before, release))
		if w.runs != 0 {
			t.Fatal("moved without a durable intent")
		}
	}
}

// L238-240: an installed tree that fails verification is an unknown result
// and the record stays pending.
func TestSwapInstalledVerificationUnknown(t *testing.T) {
	w := newWorld(t)
	w.fail["placement.VerifyInstalled /Applications/Farol.app 0.5.20"] = errors.New("tree")
	if err := swap(t, w); err == nil || err.Error() != "INSTALL_RESULT_UNKNOWN" {
		t.Fatalf("error = %v", err)
	}
	w.expect(join(before, fence, []string{"move.Run", "placement.VerifyInstalled /Applications/Farol.app 0.5.20"}, release))
	if !reflect.DeepEqual(w.phases(), []string{"pending"}) || w.runs != 1 {
		t.Fatalf("phases=%v runs=%d", w.phases(), w.runs)
	}
}

// L241-244: a completed record that cannot be written is unknown.
func TestSwapCompletionRecordUnknown(t *testing.T) {
	w := newWorld(t)
	w.fail["custody.Write completed"] = installdomain.New(installdomain.CustodyUnavailable)
	if err := swap(t, w); err == nil || err.Error() != "INSTALL_COMPLETION_RECORD_UNKNOWN" {
		t.Fatalf("error = %v", err)
	}
	w.expect(join(before, fence, []string{"move.Run", "placement.VerifyInstalled /Applications/Farol.app 0.5.20", "custody.Write completed"}, release))
	if w.runs != 1 {
		t.Fatalf("runs = %d", w.runs)
	}
}

// The installer checks a signature, and not yet whose it is.
func TestNoSignedReleaseIsPlaced(t *testing.T) {
	signed := func(t *testing.T) []byte {
		var m map[string]any
		if err := json.Unmarshal(manifestJSON(t), &m); err != nil {
			t.Fatal(err)
		}
		m["schema"], m["signing"], m["notarized"], m["teamId"] = "farol.github-release/2", "developer-id", true, "TESTTEAM00"
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, row := range map[string]struct {
		team     string
		manifest []byte
		code     installdomain.Code
	}{
		"signed, and nobody is pinned": {"", signed(t), installdomain.ManifestInvalid},
		"signed by another team":       {"OTHERTEAM0", signed(t), installdomain.ManifestInvalid},
		"signed by the pinned team":    {"TESTTEAM00", signed(t), installdomain.SignatureInvalid},
		"unsigned in a signed build":   {"TESTTEAM00", manifestJSON(t), installdomain.ManifestInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.pin, w.manifest = publisher.Of(row.team), row.manifest
			_, err := w.service().Swap(t.Context(), command)
			var failure *installdomain.Error
			if !errors.As(err, &failure) || failure.Code != row.code {
				t.Errorf("error = %v, want %s", err, row.code)
			}
			w.expect(before[:5])
		})
	}
}
