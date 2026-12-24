//go:build darwin

package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	releaseclient "github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	releaserepo "github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	identitynative "github.com/legrch/farol/apps/engine/modules/release/infra/native/identity"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
)

var errSharedProbeWriteBarrier = errors.New("shared-read-only-probe-write-barrier")

// Reads are genuine. The first case rejects every CAS. The second forwards
// only the first prepared CAS into the disposable operation's real repository.
type sharedProbeJournal struct {
	releaserepo.UpdaterJournal
	calls         int
	value         release.Journal
	allowPrepared bool
}

func (j *sharedProbeJournal) CompareAndSwap(ctx context.Context, revision string, value release.Journal) (*release.JournalView, error) {
	j.calls++
	j.value = value
	if j.allowPrepared && j.calls == 1 && value.Phase == "prepared" {
		return j.UpdaterJournal.CompareAndSwap(ctx, revision, value)
	}
	return nil, errSharedProbeWriteBarrier
}

// Even an unexpected application branch cannot acquire a shared namespace
// effect through this wrapper. Journal writes stay in the disposable home;
// its launch port refuses as a barrier effect.
type sharedProbeRuntime struct {
	releaseclient.HelperInstallationObservation
	native                  releaseclient.HelperInstallationRuntime
	exchanges, otherEffects int
}

func (r *sharedProbeRuntime) Prepare(ctx context.Context) error { return r.native.Prepare(ctx) }
func (r *sharedProbeRuntime) Fence(ctx context.Context) error   { return r.native.Fence(ctx) }
func (r *sharedProbeRuntime) WritePhase(context.Context, string) error {
	r.otherEffects++
	return errSharedProbeWriteBarrier
}
func (r *sharedProbeRuntime) Exchange(context.Context, releaseclient.HelperRecoveryEntry, releaseclient.HelperRecoveryEntry, release.HelperIdentity, release.HelperIdentity) error {
	r.exchanges++
	return errSharedProbeWriteBarrier
}
func (r *sharedProbeRuntime) Rename(context.Context, releaseclient.HelperRecoveryEntry, releaseclient.HelperRecoveryEntry, release.HelperIdentity) error {
	r.otherEffects++
	return errSharedProbeWriteBarrier
}
func (r *sharedProbeRuntime) RejectTarget(context.Context, release.HelperIdentity) error {
	r.otherEffects++
	return errSharedProbeWriteBarrier
}

// The probe supplies no launch: any measurement or launch is a barrier effect.
func (r *sharedProbeRuntime) LaunchPrevious(context.Context) error {
	r.otherEffects++
	return errSharedProbeWriteBarrier
}
func (r *sharedProbeRuntime) SelfIdentity(context.Context) (release.HelperSelfIdentity, error) {
	r.otherEffects++
	return release.HelperSelfIdentity{}, errSharedProbeWriteBarrier
}
func (r *sharedProbeRuntime) LaunchTarget(context.Context, release.HelperSelfIdentity) error {
	r.otherEffects++
	return errSharedProbeWriteBarrier
}

type sharedProbeChannels struct {
	t       *testing.T
	fixture *liveNativeFixture
	ack     []byte
}

func (c *sharedProbeChannels) Emit(_ context.Context, _ time.Time, frame []byte) error {
	c.ack = append([]byte(nil), frame...)
	var value struct {
		Phase string `json:"phase"`
	}
	if json.Unmarshal(frame, &value) != nil || value.Phase != "waiting_for_exit" {
		return errors.New("shared probe did not admit its disposable predecessor")
	}
	c.fixture.quit(c.t)
	return nil
}
func (*sharedProbeChannels) Close() error { return nil }

// sharedProbeInput is the test-owned request.
type sharedProbeInput []byte

func (i sharedProbeInput) Read(context.Context, time.Time) ([]byte, error) {
	return append([]byte(nil), i...), nil
}
func (sharedProbeInput) Close() error { return nil }

// sharedProbeCustody is the production custody with the request and ACK
// descriptors replaced by test-owned values.
type sharedProbeCustody struct {
	updaternative.Custody
	input releaseclient.UpdaterInput
	ack   releaseclient.UpdaterAck
}

func (c sharedProbeCustody) TakeLive() (releaseclient.UpdaterInput, releaseclient.UpdaterAck, error) {
	return c.input, c.ack, nil
}

// sharedProbeInstallation is the production installation owner with the
// journal and runtime behind the barriers. It refuses every action but a
// non-relaunch apply before any effect.
type sharedProbeInstallation struct {
	updaternative.Installation
	allowPrepared bool
	barrier       *sharedProbeJournal
	runtime       *sharedProbeRuntime
	cause         bool
}

func (i *sharedProbeInstallation) OpenJournal(ctx context.Context, directory string, operation release.Operation, admission releaserepo.JournalAdmission) (releaserepo.UpdaterJournal, error) {
	repo, err := i.Installation.OpenJournal(ctx, directory, operation, admission)
	if err != nil {
		return nil, err
	}
	i.barrier = &sharedProbeJournal{UpdaterJournal: repo, allowPrepared: i.allowPrepared}
	return i.barrier, nil
}

func (i *sharedProbeInstallation) Install(ctx context.Context, c releaseclient.UpdaterConfig, fn func(releaseclient.UpdaterRuntime) error) error {
	if c.Request.Action != "apply" || c.Request.Relaunch {
		return errors.New("shared read-only probe action refused")
	}
	result := i.Installation.Install(ctx, c, func(native releaseclient.UpdaterRuntime) error {
		i.runtime = &sharedProbeRuntime{HelperInstallationObservation: native, native: native}
		return fn(i.runtime)
	})
	i.cause = errors.Is(result, errSharedProbeWriteBarrier)
	return result
}

// Explicit read-only shared-slot diagnosis. Only /Applications/Farol.app is
// read from the real installation; every state, lock, marker and repository is
// in a disposable home. Production admissions remain intact. The first case
// intercepts the journal write; both cases deny every shared namespace effect.
// This source-composed probe is not shipped-helper, Desktop or OTA acceptance.
func TestLiveHelperNativeSharedReadOnlyBeforeFirstCAS(t *testing.T) {
	sharedReadOnlyProbe(t, false)
}

func TestLiveHelperNativeSharedReadOnlyBeforeExchange(t *testing.T) {
	sharedReadOnlyProbe(t, true)
}

func sharedReadOnlyProbe(t *testing.T, allowPrepared bool) {
	t.Helper()
	if os.Getenv("FAROL_SHARED_READONLY_NATIVE") != "1" {
		t.Skip("explicit Lead allocation of read-only shared-slot probe required")
	}
	source := "/Applications/Farol.app"
	expectedDigest := os.Getenv("FAROL_TEST_SHARED_SOURCE_DIGEST")
	targetRoot := os.Getenv("FAROL_TEST_TARGET_PACKAGE")
	if len(expectedDigest) != 64 || !filepath.IsAbs(targetRoot) {
		t.Fatal("explicit pinned source digest and target package required")
	}
	var identity struct{ Version, BuildID string }
	bytes, err := os.ReadFile(filepath.Join(source, "Contents/Resources/app/build-identity.json"))
	if err != nil || json.Unmarshal(bytes, &identity) != nil {
		t.Fatal("shared source identity unreadable", err)
	}
	var artifact struct {
		Version string `json:"version"`
		BuildID string `json:"buildId"`
		Digest  string `json:"artifactSha256"`
		App     string `json:"artifactPath"`
	}
	bytes, err = os.ReadFile(filepath.Join(targetRoot, "_output/package/artifact.json"))
	if err != nil || json.Unmarshal(bytes, &artifact) != nil || artifact.App != filepath.Join(targetRoot, "_output/package/Farol.app") {
		t.Fatal("target package identity unreadable", err)
	}
	before, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	f := newLiveNativeFixture(t, false)
	f.removeAfterSuccess(t)
	copy := exec.Command("/usr/bin/ditto", artifact.App, filepath.Join(f.operation, "staged.app"))
	copy.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	if out, err := copy.CombinedOutput(); err != nil {
		t.Fatal("owned target copy failed", err, string(out))
	}
	f.arm(t, "")
	request := f.request("apply", false)
	request["installLocation"] = "shared"
	request["waitSeconds"] = 10
	request["source"] = map[string]any{"digest": expectedDigest, "version": identity.Version, "buildId": identity.BuildID}
	request["target"] = map[string]any{"digest": artifact.Digest, "version": artifact.Version, "buildId": artifact.BuildID}
	request["drain"] = map[string]any{"status": "reconciled", "acceptedSource": identity.BuildID, "acceptedTarget": artifact.BuildID}
	input := closedHelperJSON(t, request)
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	slot, err := protocol.BuildSlotBinding(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.operation, "slot-binding.json"), slot, 0600); err != nil {
		t.Fatal(err)
	}
	channel := &sharedProbeChannels{t: t, fixture: f}
	installation := &sharedProbeInstallation{allowPrepared: allowPrepared}
	// The production updater, with only the descriptors and the execution
	// owners wrapped: the request and ACK are test-owned, and the journal and
	// runtime pass through the barriers above.
	service := updaterapp.New(updaterapp.Dependencies{
		Custody:      sharedProbeCustody{Custody: updaternative.Custody{Waits: wait.Waits{}}, input: sharedProbeInput(input), ack: channel},
		Installation: installation, Clock: updaternative.Clock{}, Gates: updaternative.Gates{},
		Protocols:  protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}},
		Milestones: executionapp.Milestones{}, Recovery: recovery.Policies{}, Waits: wait.Waits{},
	})
	// Emit ends only the test-owned cat after real pre-ACK readiness. Neither
	// the installed Farol nor its marker is the predecessor or a cleanup target.
	result, err := service.Live(context.Background(), updaterapp.LiveCommand{Until: time.Now().Add(30 * time.Second)})
	if err != nil || result == nil {
		t.Fatal("no outcome", result, err)
	}
	line := fmt.Sprintf("%+v", result.Outcome)
	exit := map[updaterdomain.Kind]int{updaterdomain.Succeeded: 0, updaterdomain.Refused: 70, updaterdomain.Unknown: 79}[result.Outcome.Kind]
	barrier, runtimeBarrier, barrierCause := installation.barrier, installation.runtime, installation.cause
	f.wantWaitingFrame(t, request, channel.ack)
	if barrier == nil || barrier.calls != 1 || barrier.value.Phase != "prepared" || exit != 79 || !barrierCause {
		t.Fatalf("read-only barrier not reached: barrier=%+v exit=%d line=%s", barrier, exit, line)
	}
	wantExchange := 0
	if allowPrepared {
		wantExchange = 1
	}
	if runtimeBarrier == nil || runtimeBarrier.exchanges != wantExchange || runtimeBarrier.otherEffects != 0 {
		t.Fatal("shared namespace barrier not reached as expected", runtimeBarrier)
	}
	if allowPrepared {
		if phase := f.phase(t); phase != "prepared" {
			t.Fatal("disposable journal did not complete real CAS", phase)
		}
	} else if _, err = os.Lstat(filepath.Join(f.operation, "journal.json")); !os.IsNotExist(err) {
		t.Fatal("intercepted journal write reached disk", err)
	}
	after, err := os.Lstat(source)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("shared app identity changed", err)
	}
	parent, err := os.Open("/Applications")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := parent.Close(); err != nil {
			t.Error(err)
		}
	}()
	app, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	}()
	verifier, err := tree.New(parent, app, "Farol.app", tree.Expected{TreeSHA256: expectedDigest, Version: identity.Version, BuildID: identity.BuildID}, identitynative.Verify)
	if err != nil {
		t.Fatal(err)
	}
	verifyContext, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err = verifier.Verify(verifyContext); err != nil {
		t.Fatal("shared source bytes changed", err)
	}
	t.Logf("shared-route read-only probe: realPreparedCAS=%t exchangeAttemptsIntercepted=%d expected terminal exit=%d line=%s", allowPrepared, runtimeBarrier.exchanges, exit, line)
}
