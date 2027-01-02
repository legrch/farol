//go:build unix

// Package role runs a role of the core inside the test's own process, through
// the constructors the product uses: container.NewNativeRuntime under the build
// of the core for serve, the inspection role of apps/engine/boot/container for
// the terminal record. The profile and its
// stores are real files in a private directory. No desktop, browser, network,
// account or installed state takes part, and the end of a host process is what
// the test says it was.
//
// It gives no access to a part of the runtime. A test acts through a method, a
// file or the start's own context (see Probe), and reads an answer, a file or a
// descriptor. The engine as a process of its own is the harness of tests/engine.
package role

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
)

// Launch is the trusted launch a runtime is composed from.
type Launch = computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]

const (
	// Generation, Host and Child name the first run over a profile.
	Generation = "generation-1"
	Host       = "host-1"
	Child      = "child-1"

	profileID  = "00000000-0000-4000-8000-000000000001"
	computerID = "00000000-0000-4000-8000-000000000002"
)

var native = flag.Bool("ingress-native", false, "Run the gated native journeys of this package")

// Native skips a test that runs only in the gated lane. A package with such a
// test is listed in tooling/check-ingress-native.mjs, which runs it.
func Native(t *testing.T) {
	t.Helper()
	if !*native {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
}

// Directory is a private directory for one test, removed at its end. It is below
// the checkout: a profile refuses an ancestor that everyone can write to, which
// the temporary directory of Linux is.
func Directory(t *testing.T) string {
	t.Helper()
	parent, err := os.Getwd()
	must(t, err)
	for {
		if _, err := os.Lstat(filepath.Join(parent, "go.mod")); err == nil {
			break
		}
		above := filepath.Dir(parent)
		if above == parent {
			t.Fatal("no checkout above the test")
		}
		parent = above
	}
	parent = filepath.Join(parent, "_output", "tmp")
	must(t, os.MkdirAll(parent, 0700))
	directory, err := os.MkdirTemp(parent, "role-")
	must(t, err)
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})
	directory, err = filepath.EvalSymlinks(directory)
	must(t, err)
	return directory
}

// First is the launch of a first run over a new, empty profile.
func First(t *testing.T) Launch {
	t.Helper()
	root := filepath.Join(Directory(t), "profile")
	for _, name := range []string{"", "computer", "chat", "task"} {
		must(t, os.Mkdir(filepath.Join(root, name), 0700))
	}
	var stat syscall.Stat_t
	must(t, syscall.Lstat(root, &stat))
	return Launch{
		Profile: profile.Binding{
			ProfileID: profileID,
			Root:      root,
			Device:    uint64(stat.Dev),
			Inode:     stat.Ino,
		},
		OwnerID:        "owner-desktop",
		ComputerID:     computerID,
		Home:           root,
		StoreMode:      "create",
		HostLifetimeID: Host,
		ChildLaunchID:  Child,
	}
}

// Mutable is launch over a profile qualified for mutation storage.
func Mutable(t *testing.T, launch Launch) Launch {
	t.Helper()
	must(t, os.Mkdir(filepath.Join(launch.Profile.Root, "computer", "mutations"), 0700))
	launch.SettingsMutations = true
	return launch
}

// Stateful is launch with the desktop's state directory, over which the settings
// document and the folder commands are served.
func Stateful(t *testing.T, launch Launch) Launch {
	t.Helper()
	launch.StateDirectory = filepath.Join(filepath.Dir(launch.Profile.Root), "state")
	must(t, os.Mkdir(launch.StateDirectory, 0700))
	return launch
}

// Next is launch as the run after it asks for the profile: number names its host
// and child, and the desktop confirms that the host before it is gone.
func Next(launch Launch, number string) Launch {
	launch.StoreMode, launch.PreviousHostDrainConfirmed = "open", true
	launch.HostLifetimeID, launch.ChildLaunchID = "host-"+number, "child-"+number
	return launch
}

// Runtime is one composed serve and the methods it offered.
type Runtime struct {
	launch     Launch
	generation string
	owner      computerlaunchcli.Application[map[string]envelope.Method]
	methods    map[string]envelope.Method
}

// Open composes the runtime of launch, or answers why it was refused.
func Open(ctx context.Context, launch Launch, generation string) (*Runtime, error) {
	client, desktop := container.Tunnel()
	owner, err := container.NewNativeRuntime(ctx, launch, generation, boot.BuildID, client, desktop)
	if err != nil {
		return nil, err
	}
	methods, err := owner.Methods()
	if err != nil {
		return nil, errors.Join(err, owner.Close())
	}
	return &Runtime{
		launch:     launch,
		generation: generation,
		owner:      owner,
		methods:    methods,
	}, nil
}

// Start is Open for a launch that must be admitted. The runtime is closed at the
// end of the test, if the test did not close it, and must close cleanly.
func Start(t *testing.T, launch Launch, generation string) *Runtime {
	t.Helper()
	runtime, err := Open(context.Background(), launch, generation)
	must(t, err)
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	return runtime
}

// Refused requires that launch composes no runtime and answers why.
func Refused(t *testing.T, launch Launch, generation string) error {
	t.Helper()
	runtime, err := Open(context.Background(), launch, generation)
	if runtime != nil {
		_ = runtime.Close()
		t.Fatal("the launch was admitted")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
	return err
}

// Close ends the runtime once; every call gets the answer of that one run.
func (r *Runtime) Close() error { return r.owner.Close() }

// Methods are the offered methods, for a test of the set or of a raw request.
func (r *Runtime) Methods() map[string]envelope.Method { return maps.Clone(r.methods) }

// Ask sends one request to method under ctx; operation is empty for a read. It
// may be called from any goroutine.
func (r *Runtime) Ask(ctx context.Context, method, operation string, body any) (*envelope.Outcome, error) {
	served, offered := r.methods[method]
	if !offered {
		return nil, errors.New("the runtime does not serve " + method)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return served.Handle(ctx, envelope.Request{
		OperationID: operation,
		Body:        raw,
	})
}

// Call is Ask for a request that must be answered, whatever the answer.
func (r *Runtime) Call(t *testing.T, method, operation string, body any) *envelope.Outcome {
	t.Helper()
	outcome, err := r.Ask(context.Background(), method, operation, body)
	if err != nil || outcome == nil {
		t.Fatal(method, outcome, err)
	}
	return outcome
}

// Data is the body of an outcome that must be ok.
func Data[T any](t *testing.T, outcome *envelope.Outcome) (out T) {
	t.Helper()
	if outcome == nil || outcome.Status != "ok" {
		t.Fatalf("outcome: %+v", outcome)
	}
	must(t, json.Unmarshal(outcome.Data, &out))
	return out
}

// Prepare asks for the retirement of the run under this handoff.
func (r *Runtime) Prepare(t *testing.T, handoff string) *envelope.Outcome {
	t.Helper()
	return r.Call(t, "core.retirement.prepare", "prepare-"+handoff, wire.CoreRetirementPrepare{HandoffId: handoff})
}

// Acknowledge confirms the receipt that the host was given for this handoff.
func (r *Runtime) Acknowledge(t *testing.T, handoff, receipt string) *envelope.Outcome {
	t.Helper()
	return r.Call(t, "core.retirement.ack", "ack-"+handoff, wire.CoreRetirementACK{
		HandoffId:     handoff,
		ReceiptDigest: receipt,
	})
}

// Retire is the desktop's graceful Quit up to the end of the process: the
// retirement, its acknowledgement and the close. Neither is granted twice. The
// answer is what the desktop then observes of a clean exit.
func (r *Runtime) Retire(t *testing.T, handoff string) wire.CoreTerminalObservation {
	t.Helper()
	prepared := Data[wire.CoreRetirementPrepared](t, r.Prepare(t, handoff))
	known := Data[wire.CoreRetirementAcknowledged](t, r.Acknowledge(t, prepared.HandoffId, prepared.ReceiptDigest))
	if again := r.Prepare(t, handoff+"-again"); again.Status == "ok" {
		t.Fatal("prepare replay")
	}
	if again := r.Acknowledge(t, prepared.HandoffId, prepared.ReceiptDigest); again.Status == "ok" {
		t.Fatal("ACK replay")
	}
	must(t, r.Close())
	return wire.CoreTerminalObservation{
		HandoffId:         known.HandoffId,
		ReceiptDigest:     known.ReceiptDigest,
		AckDigest:         known.AckDigest,
		BackendGeneration: r.generation,
		HostLifetimeId:    r.launch.HostLifetimeID,
		ChildLaunchId:     r.launch.ChildLaunchID,
		ExitCode:          "0",
	}
}

// Record writes the observed exit into the closed profile, as the command
// record-native-terminal does; reply is what the host does with the answer.
func Record(ctx context.Context, launch Launch, observed wire.CoreTerminalObservation, reply func(wire.CoreRetirementAcknowledged) error) error {
	_, err := container.ChatInspection(boot.BuildID).Record(ctx, inspectionsvc.RecordTerminalCommand{Profile: recovery.RecoveryProfile(launch.Profile),
		Observation: recovery.TerminalObservation{
			HandoffID:         observed.HandoffId,
			ReceiptDigest:     observed.ReceiptDigest,
			AckDigest:         observed.AckDigest,
			BackendGeneration: observed.BackendGeneration,
			HostLifetimeID:    observed.HostLifetimeId,
			ChildLaunchID:     observed.ChildLaunchId,
			ExitCode:          observed.ExitCode,
			Signal:            observed.Signal,
			Forced:            observed.Forced,
		}}, func(a recovery.Acknowledgement) error {
		return reply(wire.CoreRetirementAcknowledged{
			HandoffId:     a.HandoffID,
			ReceiptDigest: a.ReceiptDigest,
			AckDigest:     a.AckDigest,
		})
	})
	return err
}

// Known is the reply of a host that got the answer.
func Known(wire.CoreRetirementAcknowledged) error { return nil }

// Handoff names the files of the profile's handoff, sorted.
func Handoff(t *testing.T, launch Launch) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(launch.Profile.Root, "chat"))
	must(t, err)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "chat-handoff") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
