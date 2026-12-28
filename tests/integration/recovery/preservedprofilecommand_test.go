package recovery_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/archive"
	chatcapability "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/preservation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	recoverycommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/recovery"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	inspectionpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/inspection"
	computerinspection "github.com/legrch/farol/apps/engine/modules/computer/app/services/inspection"
	inspectionct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/inspection"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Test-only renames of the family's values that moved to Chat, so the
// existing tests read unchanged.
type (
	preservedProfileInspectionInput = domainrecovery.PreservedRecoveryInput
	preservedProfileInspection      = domainrecovery.PreservedRecoveryInspection
)

// preservedProfileObservationReply is the observation's output line, as the
// adapter writes it.
type preservedProfileObservationReply struct {
	Schema             string                                    `json:"schema"`
	BuildID            string                                    `json:"buildId"`
	Selection          domainrecovery.PreservedRecoverySelection `json:"selection"`
	RecoveryAuthorized bool                                      `json:"recoveryAuthorized"`
}

// The family's entry points now live in the Chat recovery adapter and the
// preservation service, composed exactly as boot registers them. These
// test-only shims keep the existing tests' calls; each adds nothing but the
// composition.
func runPreservedProfilePreparation(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunPreserve(preservedRecovery(), args, in, out, diagnostics)
}

func runPreservedProfileObservation(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunObserve(preservedRecovery(), args, in, out, diagnostics)
}

func runPreservedProfileDiscovery(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunDiscover(preservedRecovery(), args, in, out, diagnostics)
}

// preservedRecovery is the preservation role as boot registers it.
func preservedRecovery() recoverycommand.Dependencies {
	return container.ChatPreservation(boot.BuildID)
}

// preservedDeadlineRecovery is the composition whose deadline starts at entry,
// Timeout before deadline. The removed private deadline seam compared its
// budget against the real clock, so every later read is the real clock.
func preservedDeadlineRecovery(deadline time.Time) recoverycommand.Dependencies {
	d := preservedRecovery()
	started := false
	d.Now = func() time.Time {
		if !started {
			started = true
			return deadline.Add(-recoverycommand.Timeout)
		}
		return time.Now()
	}
	return d
}

func runPreservedProfilePreparationDeadline(args []string, in io.Reader, out, diagnostics io.Writer, deadline time.Time) int {
	return recoverycommand.RunPreserve(preservedDeadlineRecovery(deadline), args, in, out, diagnostics)
}

func runPreservedProfileObservationDeadline(args []string, in io.Reader, out, diagnostics io.Writer, until time.Time) int {
	return recoverycommand.RunObserve(preservedDeadlineRecovery(until), args, in, out, diagnostics)
}

func runPreservedProfileDiscoveryDeadline(args []string, in io.Reader, out, diagnostics io.Writer, until time.Time) int {
	return recoverycommand.RunDiscover(preservedDeadlineRecovery(until), args, in, out, diagnostics)
}

func runPreservedProfileInspectionDeadline(args []string, in io.Reader, out, diagnostics io.Writer, until time.Time, discover bool) int {
	if discover {
		return runPreservedProfileDiscoveryDeadline(args, in, out, diagnostics, until)
	}
	return runPreservedProfileObservationDeadline(args, in, out, diagnostics, until)
}

func bindPreservedProfileContext(ctx context.Context) (context.Context, error) {
	return preservation.Bind(ctx, time.Now)
}

// chatPreservation composes the preservation service for the full inspection,
// which no command runs and so no role builds. Observation, discovery and
// preparation go through the preservation role.
func chatPreservation() *preservation.Service {
	computers := inspectionpeer.New(inspectionct.New(computerinspection.New(accessrepo.Inspector{}, mutationrepo.Inspector{})))
	return preservation.New(preservation.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: recoverynative.NewPreservedJournals(handoff.RecordValidator{}), Inventory: recoverynative.PreservedInventory{}, Archive: recoverynative.PreservedArchive{}, Stores: recoverynative.NewStores(handoff.RecordValidator{}), Retirement: chatlifecycle.Retirer{}, Handoffs: handoff.Opener{}, Empty: recovery.Planner{}, Records: handoff.RecordValidator{}, Policy: archive.New(), Computers: computers, ValidID: envelope.ValidID, BuildID: boot.BuildID, Now: time.Now})
}

func inspectPreservedProfile(ctx context.Context, in preservedProfileInspectionInput, visit func(preservedProfileInspection) error) error {
	_, err := chatPreservation().Inspect(ctx, preservation.InspectQuery{Input: in, Visit: visit})
	return err
}

func observePreservedProfile(ctx context.Context, in preservedProfileInspectionInput, visit func(preservedProfileInspection) error) error {
	_, err := preservedRecovery().Observe(ctx, preservation.ObserveQuery{Input: in, Visit: visit})
	return err
}

func discoverPreservedProfile(ctx context.Context, in preservedProfileInspectionInput, visit func(preservedProfileInspection) error) error {
	_, err := preservedRecovery().Discover(ctx, preservation.DiscoverQuery{Input: in, Visit: visit})
	return err
}

// The host callback acknowledges the publication it was given; a nil callback
// stays nil.
func preparePreservedProfileRecovery(ctx context.Context, in preservedProfileInspectionInput, hostACK func(domainhandoff.Publication) error) (wire.CoreRetirementAcknowledged, error) {
	cmd := preservation.PreserveCommand{Input: in}
	if hostACK != nil {
		cmd.Host = func(p domainhandoff.Publication) (domainhandoff.Publication, error) { return p, hostACK(p) }
	}
	result, err := preservedRecovery().Preserve(ctx, cmd)
	if err != nil {
		return wire.CoreRetirementAcknowledged{}, err
	}
	a := result.Acknowledgement
	return wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest}, nil
}

func selectPreservedProfilePlan(s domainrecovery.PreservedRecoverySelection, o store.PreservedRecoveryObservation, head *domainhandoff.Head, retired *chatcapability.RecordedEmptyRetirement) (*domainrecovery.PreservedRecoveryPlan, error) {
	return preservation.Select(s, o, head, retired, handoff.RecordValidator{}, recovery.Planner{}, archive.New())
}

type preservedCommandInput struct {
	io.Reader
	deadline time.Time
	calls    int
	failure  bool
}

func (r *preservedCommandInput) SetReadDeadline(deadline time.Time) error {
	r.deadline, r.calls = deadline, r.calls+1
	if r.failure {
		return errors.New("private input failure")
	}
	return nil
}

type preservedCommandOutput struct {
	bytes.Buffer
	deadline time.Time
	calls    int
	failure  bool
}

func (w *preservedCommandOutput) SetWriteDeadline(deadline time.Time) error {
	w.deadline, w.calls = deadline, w.calls+1
	if w.failure {
		return errors.New("private output failure")
	}
	return nil
}

func preservedCommandArgs() []string {
	return []string{"--profile", "synthetic", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
}

type preservedCommandUntouched struct{}

func (preservedCommandUntouched) Read([]byte) (int, error)  { panic("unexpected input") }
func (preservedCommandUntouched) Write([]byte) (int, error) { panic("unexpected output") }
func (preservedCommandUntouched) Close() error              { panic("unexpected caller stream close") }

// preservedSelectionDigest is nonzero and ends in zero, so its truncated and
// null-element variants decoded as itself before the length check.
var preservedSelectionDigest = [32]byte{7}

// preservedSelectionDigests place it in each digest of a preserved selection.
var preservedSelectionDigests = []struct{ key, raw string }{
	{"AccessDigest", `{"AccessDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}`},
	{"HandoffDigest", `{"Selection":{"HandoffDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`},
	{"LifecycleDigest", `{"Selection":{"LifecycleDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`},
	{"ResultsDigest", `{"Selection":{"ResultsDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`},
}

type preservedCommandLateInput struct{ until time.Time }

func (r preservedCommandLateInput) Read(b []byte) (int, error) {
	time.Sleep(time.Until(r.until) + time.Millisecond)
	return copy(b, "{}\n"), nil
}
