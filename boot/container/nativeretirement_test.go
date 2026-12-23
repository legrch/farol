//go:build darwin || linux

package container

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	"github.com/legrch/farol/modules/chat/domain/bridge"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	"github.com/legrch/farol/modules/computer/domain/authority"
	nativeprocess "github.com/legrch/farol/modules/computer/infra/process"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/cli"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

var ingressNative = flag.Bool("ingress-native", false, "Run the Lead-owned disposable normal CLI composition journey")

// recordNativeTerminal runs the composed terminal record under its former boot
// name and signature; the native fixtures record their terminal facts with it.
func recordNativeTerminal(ctx context.Context, profile profile.Binding, in wire.CoreTerminalObservation, acknowledge func(wire.CoreRetirementAcknowledged) error) error {
	var reply func(store.RecoveryAcknowledgement) error
	if acknowledge != nil {
		reply = func(a store.RecoveryAcknowledgement) error {
			return acknowledge(wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest})
		}
	}
	_, err := chatInspection().Record(ctx, chatinspection.RecordCommand{Profile: recovery.RecoveryProfile(profile), Acknowledge: reply,
		Observation: capability.TerminalObservation{HandoffID: in.HandoffId, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest, BackendGeneration: in.BackendGeneration,
			HostLifetimeID: in.HostLifetimeId, ChildLaunchID: in.ChildLaunchId, ExitCode: in.ExitCode, Signal: in.Signal, Forced: in.Forced}})
	return err
}

// Real disposable native stores and boot composition; terminal facts are explicit
// fixtures here. Actual child close/recorder is covered by the TS host integration.
func retirementFixture(t *testing.T) (NativeLaunch, *nativeRuntime) {
	return retirementStorageFixture(t, false)
}
func retirementStorageFixture(t *testing.T, mutations bool) (NativeLaunch, *nativeRuntime) {
	return retirementStorageFixtureAt(t, mutations, false)
}
func retirementStorageFixtureAt(t *testing.T, mutations, desktopLayout bool, desktopName ...string) (NativeLaunch, *nativeRuntime) {
	return retirementStorageFixtureOwnerAt(t, mutations, desktopLayout, "owner", false, desktopName...)
}

func retirementStorageFixtureOwnerAt(t *testing.T, mutations, desktopLayout bool, ownerID string, retain bool, desktopName ...string) (NativeLaunch, *nativeRuntime) {
	t.Helper()
	return retirementStorageFixtureAs(t, mutations, desktopLayout, ownerID, retain, func(*NativeLaunch) {}, desktopName...)
}

// retirementStorageFixtureAs changes the launch before its runtime is built.
func retirementStorageFixtureAs(t *testing.T, mutations, desktopLayout bool, ownerID string, retain bool, change func(*NativeLaunch), desktopName ...string) (NativeLaunch, *nativeRuntime) {
	t.Helper()
	if !*ingressNative {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
	parent := filepath.Join("..", "..", "_output", "tmp")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "retirement-boot-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	cleanupRoot := root
	t.Cleanup(func() {
		if !retain && !t.Failed() {
			if err := os.RemoveAll(cleanupRoot); err != nil {
				t.Error(err)
			}
		}
	})
	if desktopLayout {
		name := "Farol Dev"
		if len(desktopName) == 1 {
			name = desktopName[0]
		}
		root = filepath.Join(root, name, "farol-state", "go-core")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if mutations {
		if err := os.Mkdir(filepath.Join(root, "computer", "mutations"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch := NativeLaunch{Profile: profile.Binding{ProfileID: "retirement-profile", Root: root, Device: uint64(st.Dev), Inode: st.Ino}, OwnerID: ownerID, ComputerID: "computer", Home: root, StoreMode: "create", HostLifetimeID: "host-1", ChildLaunchID: "child-1"}
	launch.SettingsMutations = mutations
	if mutations {
		launch.Profile.ProfileID = "00000000-0000-4000-8000-000000000001"
		launch.ComputerID = "00000000-0000-4000-8000-000000000002"
		if desktopLayout {
			launch.Profile.ProfileID = freshEmptyRecoveryFixtureUUID(t)
			launch.ComputerID = freshEmptyRecoveryFixtureUUID(t)
		}
	}
	change(&launch)
	runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	if mutations {
		withDeliveryStore(t, runtime, &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}})
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	return launch, runtime
}
func preparedTerminal(t *testing.T, runtime *nativeRuntime) wire.CoreTerminalObservation {
	t.Helper()
	prepared := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if prepared.Status != "ok" {
		t.Fatalf("prepare: %+v", prepared)
	}
	var publication wire.CoreRetirementPrepared
	if json.Unmarshal(prepared.Data, &publication) != nil {
		t.Fatal("prepare decode")
	}
	ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
	if ack.Status != "ok" {
		t.Fatalf("ACK: %+v", ack)
	}
	var known wire.CoreRetirementAcknowledged
	if json.Unmarshal(ack.Data, &known) != nil {
		t.Fatal("ACK decode")
	}
	if repeated := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-2"}); repeated.Status == "ok" {
		t.Fatal("prepare replay")
	}
	if repeated := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest}); repeated.Status == "ok" {
		t.Fatal("ACK replay")
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	return wire.CoreTerminalObservation{HandoffId: known.HandoffId, ReceiptDigest: known.ReceiptDigest, AckDigest: known.AckDigest, BackendGeneration: "generation-1", HostLifetimeId: "host-1", ChildLaunchId: "child-1", ExitCode: "0", Signal: "", Forced: false}
}
func TestNativeRetirementRecorderReplyFailureFencesNextLifetime(t *testing.T) {
	for _, failure := range []string{"write", "late"} {
		t.Run(failure, func(t *testing.T) {
			launch, runtime := retirementFixture(t)
			observation := preparedTerminal(t, runtime)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := recordNativeTerminal(ctx, launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error {
				if failure == "late" {
					cancel()
					return nil
				}
				return io.ErrClosedPipe
			})
			if err == nil {
				t.Fatal("lost recorder reply accepted")
			}
			launch.StoreMode = "open"
			launch.HostLifetimeID, launch.ChildLaunchID = "host-2", "child-2"
			launch.PreviousHostDrainConfirmed = true // Even a bad caller cannot erase durable UNKNOWN.
			next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
			if next != nil {
				next.Close()
				t.Fatal("UNKNOWN reopened")
			}
			if err == nil {
				t.Fatal("missing refusal")
			}
		})
	}
}
func TestNativeRetirementRequiresIndependentPreviousHostDrain(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	if err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode = "open"
	launch.HostLifetimeID, launch.ChildLaunchID = "host-2", "child-2"
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if next != nil {
		next.Close()
		t.Fatal("terminal bytes replaced missing host drain witness")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
}
func TestNativeRetirementRefusesForcedTerminalAndMalformedDigest(t *testing.T) {
	for _, fault := range []string{"forced", "digest", "signal", "nonzero", "unknown"} {
		t.Run(fault, func(t *testing.T) {
			launch, runtime := retirementFixture(t)
			observation := preparedTerminal(t, runtime)
			switch fault {
			case "forced":
				observation.Forced = true
			case "digest":
				observation.AckDigest = "00"
			case "signal":
				observation.Signal = "SIGTERM"
			case "nonzero":
				observation.ExitCode = "1"
			case "unknown":
				observation.ExitCode = ""
			}
			calls := 0
			err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error { calls++; return errors.New("must not reply") })
			if err == nil || calls != 0 {
				t.Fatal("invalid terminal was published")
			}
		})
	}
}

// terminalCommandArgs are the host recorder's exact arguments for launch.
func terminalCommandArgs(launch NativeLaunch) []string {
	return []string{"record-native-terminal", "--profile", launch.Profile.ProfileID, "--profile-root", launch.Profile.Root, "--profile-device", strconv.FormatUint(launch.Profile.Device, 10), "--profile-inode", strconv.FormatUint(launch.Profile.Inode, 10), "--receipt-fd=3"}
}

// terminalCommandResult is one record-native-terminal return over real pipes.
type terminalCommandResult struct {
	code                int
	stdout, diagnostics string
	elapsed             time.Duration
}

// terminalEcho is what the host does with its confirmation stream once it has
// read the reply to its end.
type terminalEcho func(reply []byte, confirmation *os.File)

func echoReply(reply []byte, confirmation *os.File) {
	confirmation.Write(reply)
	confirmation.Close()
}

// runTerminalCommand is runTerminalHost with a host that confirms exactly.
func runTerminalCommand(t *testing.T, launch NativeLaunch, observation wire.CoreTerminalObservation, out string, drainAfter time.Duration) terminalCommandResult {
	t.Helper()
	return runTerminalHost(t, launch, observation, out, drainAfter, echoReply)
}

// runTerminalHost runs the composed record-native-terminal command with the
// observation on standard input, stdout on a real pipe the host drains after
// drainAfter (0: at once) and a real claimed pipe for the confirmation, which
// echo answers after the reply ended. With vanish the read end is closed
// first; with fill the pipe is full when the command starts. The descriptor
// table after the return is the one before it, by number and identity, without
// standard output, which the command closes after its reply.
func runTerminalHost(t *testing.T, launch NativeLaunch, observation wire.CoreTerminalObservation, out string, drainAfter time.Duration, echo terminalEcho) terminalCommandResult {
	t.Helper()
	raw, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	host, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	defer output.Close()
	prefill := 0
	switch out {
	case "vanish":
		if err := host.Close(); err != nil {
			t.Fatal(err)
		}
	case "fill":
		chunk := bytes.Repeat([]byte{'x'}, 4096)
		for {
			if err := output.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			n, err := output.Write(chunk)
			prefill += n
			if err != nil {
				break
			}
		}
		if err := output.SetWriteDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	drained := make(chan []byte, 1)
	claimed := make(chan *os.File, 1)
	var confirmation *os.File
	answered := make(chan struct{})
	if out != "vanish" {
		go func() {
			defer close(answered)
			time.Sleep(drainAfter)
			data, _ := io.ReadAll(host)
			drained <- data
			select {
			case confirmation = <-claimed:
				if len(data) > prefill {
					echo(data[prefill:], confirmation)
				}
			default:
			}
		}()
	} else {
		close(answered)
	}
	dependencies := chatInspection()
	dependencies.Confirmation = func() (inspectioncommand.Confirmation, error) {
		var ends [2]int
		if err := syscall.Pipe(ends[:]); err != nil {
			return nil, err
		}
		claimed <- os.NewFile(uintptr(ends[1]), "terminal-confirmation-host")
		return cli.Claim(ends[0], "terminal-confirmation")
	}
	var sink io.WriteCloser = output
	if out == "short" {
		sink = terminalShortCloser{}
	}
	var diagnostics bytes.Buffer
	// The command notifies SIGPIPE while it records. On Darwin the Go runtime
	// opens one close-on-exec pipe for its signal note the first time any
	// signal is notified in the process and never closes it; that pipe is set
	// up here, so the comparison judges only the command's own descriptors.
	settled := make(chan os.Signal, 1)
	signal.Notify(settled, syscall.SIGPIPE)
	signal.Stop(settled)
	var outputFD int
	connection, err := output.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	if err := connection.Control(func(fd uintptr) { outputFD = int(fd) }); err != nil {
		t.Fatal(err)
	}
	before, beforeErr := preservedDescriptors()
	started := time.Now()
	code := inspectioncommand.NewTerminal(dependencies).Run(terminalCommandArgs(launch)[1:], io.NopCloser(bytes.NewReader(raw)), sink, &diagnostics)
	elapsed := time.Since(started)
	// A reply that reached the host left standard output closed.
	closedByCommand := errors.Is(output.Close(), os.ErrClosed)
	<-answered
	select {
	case confirmation = <-claimed:
	default:
	}
	if confirmation != nil {
		confirmation.Close()
	}
	after, afterErr := preservedDescriptors()
	if err := errors.Join(beforeErr, afterErr); err != nil {
		t.Fatal(err)
	}
	requireSameDescriptors(t, before, after, []int{outputFD})
	result := terminalCommandResult{code: code, diagnostics: diagnostics.String(), elapsed: elapsed}
	if code == 0 && !closedByCommand {
		t.Fatal("a confirmed reply left standard output open")
	}
	if out != "vanish" {
		data := <-drained
		if len(data) < prefill {
			t.Fatal("prefill lost", len(data), prefill)
		}
		result.stdout = string(data[prefill:])
	}
	return result
}

type terminalShortCloser struct{}

func (terminalShortCloser) Write(p []byte) (int, error) { return len(p) - 1, nil }
func (terminalShortCloser) Close() error                { return nil }

// terminalHead reads the durable handoff head of the closed profile.
func terminalHead(t *testing.T, launch NativeLaunch, generation string) handoffrepo.ClosedInspection {
	t.Helper()
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	defer qualified.Close()
	_, chat, err := qualified.Roots()
	if err != nil {
		t.Fatal(err)
	}
	lease, err := handoffrepo.AcquireTerminatedRetirementInspection(context.Background(), handoffRoots(launch, chat), journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: generation})
	if err != nil {
		t.Fatal("terminated head unavailable", err)
	}
	defer lease.Close()
	value, err := lease.Observation()
	if err != nil || lease.Verify() != nil {
		t.Fatal(err)
	}
	return value
}

// The composed record-native-terminal command over real pipes. The exact
// CoreRetirementAcknowledged line is written once, after the terminal attempt
// is durable; the host echoes it, the step is committed and the command exits
// 0. Replaying the same observation refuses
// (exit 1, the diagnostic line, nothing on stdout) and leaves the head as it
// was. A vanished or short observer, or a full one that takes the line only
// after the 2 s deadline (the line then arrives whole), exits 1, leaves the
// attempt without its commit and fences the store: the exact record no longer succeeds and the next lifetime refuses. A
// crossed or malformed observation refuses with exit 1 and nothing on stdout
// and leaves the store unfenced: the exact record still succeeds afterwards.
// Every return leaves the descriptor table as it found it.
func TestNativeTerminalCommandDeliveryAndReplay(t *testing.T) {
	refused := "farol terminal record: refused or unknown\n"
	for _, kind := range []string{"exact", "vanished", "short", "full", "crossed-ack", "crossed-receipt", "crossed-handoff", "crossed-host", "crossed-generation", "zero-ack", "upper-ack", "short-receipt", "exit-leading-zero", "exit-range", "exit-unknown", "exit-nonzero", "signal", "forced"} {
		t.Run(kind, func(t *testing.T) {
			launch, runtime := retirementFixture(t)
			observation := preparedTerminal(t, runtime)
			exact := observation
			ackLine := fmt.Sprintf(`{"handoffId":%q,"receiptDigest":%q,"ackDigest":%q}`+"\n", exact.HandoffId, exact.ReceiptDigest, exact.AckDigest)
			out, drain := "pipe", time.Duration(0)
			switch kind {
			case "vanished":
				out = "vanish"
			case "short":
				out = "short"
			case "full":
				out, drain = "fill", 2500*time.Millisecond
			case "crossed-ack":
				observation.AckDigest = strings.Repeat("ab", 32)
			case "crossed-receipt":
				observation.ReceiptDigest = strings.Repeat("ab", 32)
			case "crossed-handoff":
				observation.HandoffId = "handoff-other"
			case "crossed-host":
				observation.HostLifetimeId = "host-other"
			case "crossed-generation":
				observation.BackendGeneration = "generation-other"
			case "zero-ack":
				observation.AckDigest = strings.Repeat("0", 64)
			case "upper-ack":
				observation.AckDigest = strings.ToUpper(observation.AckDigest)
			case "short-receipt":
				observation.ReceiptDigest = observation.ReceiptDigest[:62]
			case "exit-leading-zero":
				observation.ExitCode = "00"
			case "exit-range":
				observation.ExitCode = "2147483648"
			case "exit-unknown":
				observation.ExitCode = ""
			case "exit-nonzero":
				observation.ExitCode = "1"
			case "signal":
				observation.Signal = "SIGTERM"
			case "forced":
				observation.Forced = true
			}
			got := runTerminalCommand(t, launch, observation, out, drain)
			t.Logf("%s: exit %d after %s", kind, got.code, got.elapsed)
			switch kind {
			case "exact":
				if got.code != 0 || got.diagnostics != "" || got.stdout != ackLine {
					t.Fatalf("exit %d, stdout %q, diagnostics %q", got.code, got.stdout, got.diagnostics)
				}
				requireHandoffNames(t, launch, 3, "")
				head := terminalHead(t, launch, exact.BackendGeneration)
				terminal := head.Head.Record.Terminal
				if head.HeadStage != handoff.Terminated || terminal == nil || terminal.ExitCode == nil || *terminal.ExitCode != 0 || terminal.Signal != "" || terminal.StopMode != handoff.GracefulStop || terminal.Kind != handoff.NormalExit || hex.EncodeToString(terminal.KnownACKDigest[:]) != exact.AckDigest {
					t.Fatal("terminal record not durable as observed", head.HeadStage)
				}
				replay := runTerminalCommand(t, launch, exact, "pipe", 0)
				if replay.code != 1 || replay.stdout != "" || replay.diagnostics != refused {
					t.Fatalf("replay: exit %d, stdout %q, diagnostics %q", replay.code, replay.stdout, replay.diagnostics)
				}
				if again := terminalHead(t, launch, exact.BackendGeneration); again.HeadDigest != head.HeadDigest || len(again.Stages) != len(head.Stages) {
					t.Fatal("replay changed the durable head")
				}
				return
			case "vanished", "short", "full":
				wantStdout := ""
				if kind == "full" {
					wantStdout = ackLine
					if got.elapsed < 2*time.Second {
						t.Fatal("full observer returned before the deadline", got.elapsed)
					}
				}
				if got.code != 1 || got.diagnostics != refused || got.stdout != wantStdout {
					t.Fatalf("exit %d, stdout %q, diagnostics %q", got.code, got.stdout, got.diagnostics)
				}
				requireHandoffNames(t, launch, 2, "chat-handoff-0003.attempt chat-handoff.unknown")
				if again := runTerminalCommand(t, launch, exact, "pipe", 0); again.code != 1 || again.stdout != "" || again.diagnostics != refused {
					t.Fatalf("fenced store recorded: exit %d, stdout %q", again.code, again.stdout)
				}
				launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
				next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
				if next != nil {
					next.Close()
					t.Fatal("fenced store reopened")
				}
				if err == nil {
					t.Fatal("missing refusal")
				}
				return
			}
			if got.code != 1 || got.stdout != "" || got.diagnostics != refused {
				t.Fatalf("exit %d, stdout %q, diagnostics %q", got.code, got.stdout, got.diagnostics)
			}
			if after := runTerminalCommand(t, launch, exact, "pipe", 0); after.code != 0 || after.stdout != ackLine {
				t.Fatalf("refusal fenced the store: exit %d, stdout %q, diagnostics %q", after.code, after.stdout, after.diagnostics)
			}
		})
		if t.Failed() {
			return
		}
	}
}

// TestNativeTerminalCommandChild is the real command entry in its own process:
// boot.Run over the process's own standard streams, as cmd/farol calls it.
func TestNativeTerminalCommandChild(t *testing.T) {
	if os.Getenv("FAROL_TEST_TERMINAL_CHILD") != "1" {
		t.Skip("Only the vanished-host terminal parent launches this helper")
	}
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		os.Exit(2)
	}
	BuildID = os.Getenv("FAROL_TEST_TERMINAL_CHILD_BUILD")
	stop := os.Getenv("FAROL_TEST_TERMINAL_CHILD_STOP")
	if stop == "" {
		os.Exit(Run(os.Args[separator+1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(inspectioncommand.NewTerminal(stoppingInspection(stop)).Run(os.Args[separator+2:], os.Stdin, os.Stdout, os.Stderr))
}

// terminalEntered tells the parent on descriptor 4 that the child reached its
// stop, then holds it there until the parent kills it.
func terminalEntered() {
	os.NewFile(4, "terminal-entered").Write([]byte{1})
	time.Sleep(time.Hour)
}

type stoppingRecorders struct{ chathandoff.Recorder }

func (r stoppingRecorders) Open(store repo.HandoffStore) (capability.HandoffRecorder, error) {
	recorder, err := r.Recorder.Open(store)
	return stoppingRecorder{recorder}, err
}

type stoppingRecorder struct{ capability.HandoffRecorder }

func (stoppingRecorder) ObserveTerminal(context.Context, handoff.Terminal) (repo.HandoffPreparation, error) {
	terminalEntered()
	return nil, chathandoff.Refused
}

type stoppingConfirmation struct{ inspectioncommand.Confirmation }

func (c stoppingConfirmation) Read(deadline time.Time, maximum int64) ([]byte, error) {
	echo, err := c.Confirmation.Read(deadline, maximum)
	if err == nil && len(echo) != 0 {
		terminalEntered()
	}
	return nil, io.ErrUnexpectedEOF
}

// stoppingInspection is the composed command held at one point: with the store
// open before any attempt, after the attempt before the reply, or after the
// host's echo before the commit.
func stoppingInspection(stop string) inspectioncommand.Dependencies {
	dependencies := chatInspection()
	switch stop {
	case "before-attempt":
		service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Stores: recoverynative.NewStores(chathandoff.RecordValidator{}), Recorders: stoppingRecorders{}, Rules: chatinspection.Rules{BuildID: BuildID}, Now: time.Now})
		dependencies.Record = service.Record
	case "before-reply":
		record := dependencies.Record
		dependencies.Record = func(ctx context.Context, cmd chatinspection.RecordCommand) (*chatinspection.RecordResult, error) {
			cmd.Acknowledge = func(store.RecoveryAcknowledgement) error { terminalEntered(); return io.ErrClosedPipe }
			return record(ctx, cmd)
		}
	case "before-commit":
		dependencies.Confirmation = func() (inspectioncommand.Confirmation, error) {
			pipe, err := cli.Claim(3, "terminal-confirmation")
			if err != nil {
				return nil, err
			}
			return stoppingConfirmation{pipe}, nil
		}
	}
	return dependencies
}

// terminalProcess is record-native-terminal in its own process with the three
// pipes a host holds: its standard output, the confirmation on descriptor 3 and
// the child's "reached its stop" signal on descriptor 4.
type terminalProcess struct {
	command                       *exec.Cmd
	output, confirmation, entered *os.File
	diagnostics                   bytes.Buffer
}

func startTerminalProcess(t *testing.T, launch NativeLaunch, observation wire.CoreTerminalObservation, stop string, inherit, vanished bool) *terminalProcess {
	t.Helper()
	raw, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var ends [6]*os.File
	for i := 0; i < len(ends); i += 2 {
		if ends[i], ends[i+1], err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
	}
	output, childOutput, childConfirmation, confirmation, entered, childEntered := ends[0], ends[1], ends[2], ends[3], ends[4], ends[5]
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	p := &terminalProcess{output: output, confirmation: confirmation, entered: entered,
		command: exec.CommandContext(ctx, executable, append([]string{"-test.run=^TestNativeTerminalCommandChild$", "--"}, terminalCommandArgs(launch)...)...)}
	p.command.Env = []string{"FAROL_TEST_TERMINAL_CHILD=1", "FAROL_TEST_TERMINAL_CHILD_BUILD=" + BuildID, "FAROL_TEST_TERMINAL_CHILD_STOP=" + stop}
	p.command.Stdin, p.command.Stdout, p.command.Stderr = bytes.NewReader(raw), childOutput, &p.diagnostics
	p.command.WaitDelay = 2 * time.Second
	if inherit {
		p.command.ExtraFiles = []*os.File{childConfirmation, childEntered}
	}
	if vanished {
		if err := output.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.command.Start(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*os.File{childOutput, childConfirmation, childEntered} {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		output.Close()
		confirmation.Close()
		entered.Close()
	})
	return p
}

// reply reads the child's standard output to its end.
func (p *terminalProcess) reply(t *testing.T) []byte {
	t.Helper()
	if err := p.output.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(p.output)
	if err != nil || len(reply) == 0 {
		t.Fatalf("no whole reply: %q %v, diagnostics %q", reply, err, p.diagnostics.String())
	}
	return reply
}

func (p *terminalProcess) awaitStop(t *testing.T) {
	t.Helper()
	if err := p.entered.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(p.entered, make([]byte, 1)); err != nil {
		t.Fatalf("the child never reached its stop: %v, diagnostics %q", err, p.diagnostics.String())
	}
}

// kill ends the child with SIGKILL, as the desktop recorder's timeout or a
// crash would, and requires that this is what ended it.
func (p *terminalProcess) kill(t *testing.T) {
	t.Helper()
	if err := p.command.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	err := p.command.Wait()
	if !errors.As(err, &exit) {
		t.Fatalf("child: %v, diagnostics %q", err, p.diagnostics.String())
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("child was not ended by the kill: %v, diagnostics %q", err, p.diagnostics.String())
	}
}

// requireHandoffNames requires the Chat root's handoff names to be exactly the
// claim, pairs complete steps and the space-separated extra names.
func requireHandoffNames(t *testing.T, launch NativeLaunch, pairs int, extra string) {
	t.Helper()
	want := append([]string{"chat-handoff.claim"}, strings.Fields(extra)...)
	for index := 1; index <= pairs; index++ {
		want = append(want, fmt.Sprintf("chat-handoff-%04d.attempt", index), fmt.Sprintf("chat-handoff-%04d.commit", index))
	}
	entries, err := os.ReadDir(filepath.Join(launch.Profile.Root, "chat"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "chat-handoff") {
			got = append(got, entry.Name())
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("handoff names %v, want %v", got, want)
	}
}

// record-native-terminal in its own process, ended at each point of the
// handshake. Before the attempt nothing is published. From the attempt until
// the commit, a killed recorder leaves the attempt alone, without any fence,
// and every later owner refuses as UNKNOWN: before the reply, with the reply
// read and the echo withheld, and with the exact echo read. Only the finished
// command leaves a complete pair, which admits one successor.
func TestNativeTerminalCommandCrashTable(t *testing.T) {
	for _, point := range []string{"before-attempt", "before-reply", "echo-withheld", "before-commit", "finished"} {
		t.Run(point, func(t *testing.T) {
			launch, runtime := retirementFixture(t)
			observation := preparedTerminal(t, runtime)
			requireHandoffNames(t, launch, 2, "")
			stop := point
			if point == "echo-withheld" || point == "finished" {
				stop = ""
			}
			child := startTerminalProcess(t, launch, observation, stop, true, false)
			switch point {
			case "before-attempt", "before-reply":
				child.awaitStop(t)
			case "echo-withheld":
				child.reply(t)
			case "before-commit":
				if _, err := child.confirmation.Write(child.reply(t)); err != nil {
					t.Fatal(err)
				}
				if err := child.confirmation.Close(); err != nil {
					t.Fatal(err)
				}
				child.awaitStop(t)
			case "finished":
				if _, err := child.confirmation.Write(child.reply(t)); err != nil {
					t.Fatal(err)
				}
				if err := child.confirmation.Close(); err != nil {
					t.Fatal(err)
				}
				if err := child.command.Wait(); err != nil || child.diagnostics.Len() != 0 {
					t.Fatalf("confirmed record failed: %v, diagnostics %q", err, child.diagnostics.String())
				}
				requireHandoffNames(t, launch, 3, "")
				launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
				next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
				if err != nil {
					t.Fatal("the confirmed terminal admitted no successor", err)
				}
				if err := next.Close(); err != nil {
					t.Fatal(err)
				}
				launch.HostLifetimeID, launch.ChildLaunchID = "host-3", "child-3"
				if second, err := NewNativeRuntime(context.Background(), launch, "generation-3", BuildID); err == nil {
					second.Close()
					t.Fatal("one terminal admitted two successors")
				}
				return
			}
			child.kill(t)
			if point == "before-attempt" {
				requireHandoffNames(t, launch, 2, "")
				return
			}
			requireHandoffNames(t, launch, 2, "chat-handoff-0003.attempt")
			requireTerminalUnknown(t, launch, observation, 3)
		})
	}
}

// Without an inherited descriptor 3 the command exits 2 silently and leaves the
// profile as it was, even if the runtime took that number for itself.
func TestNativeTerminalCommandWithoutDescriptorDoesNothing(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	child := startTerminalProcess(t, launch, observation, "", false, false)
	var exit *exec.ExitError
	if err := child.command.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 2 || child.diagnostics.Len() != 0 {
		t.Fatalf("child: %v, diagnostics %q", err, child.diagnostics.String())
	}
	requireHandoffNames(t, launch, 2, "")
}

// Only the exact line, ended in time, completes the record. Every other answer
// leaves the attempt without its commit, fences the store and refuses the next
// lifetime.
func TestNativeTerminalCommandConfirmation(t *testing.T) {
	answers := map[string]terminalEcho{
		"exact": echoReply,
		"empty": func(_ []byte, confirmation *os.File) { confirmation.Close() },
		"wrong": func(reply []byte, confirmation *os.File) {
			echoReply(bytes.Replace(reply, []byte("handoff-1"), []byte("handoff-9"), 1), confirmation)
		},
		"doubled":     func(reply []byte, confirmation *os.File) { echoReply(bytes.Repeat(reply, 2), confirmation) },
		"missing-end": func(reply []byte, confirmation *os.File) { confirmation.Write(reply) },
		"late": func(reply []byte, confirmation *os.File) {
			time.Sleep(2500 * time.Millisecond)
			echoReply(reply, confirmation)
		},
	}
	for name, echo := range answers {
		t.Run(name, func(t *testing.T) {
			launch, runtime := retirementFixture(t)
			observation := preparedTerminal(t, runtime)
			got := runTerminalHost(t, launch, observation, "pipe", 0, echo)
			if name == "exact" {
				if got.code != 0 || got.diagnostics != "" {
					t.Fatalf("exit %d, diagnostics %q", got.code, got.diagnostics)
				}
				requireHandoffNames(t, launch, 3, "")
				return
			}
			if got.code != 1 || got.diagnostics != "farol terminal record: refused or unknown\n" {
				t.Fatalf("exit %d, diagnostics %q", got.code, got.diagnostics)
			}
			requireHandoffNames(t, launch, 2, "chat-handoff-0003.attempt chat-handoff.unknown")
			requireTerminalUnknown(t, launch, observation, 3)
		})
	}
}

// record-native-terminal in its own process, whose stdout is a pipe the host
// closed before the command started. Go ends such a process with SIGPIPE unless SIGPIPE
// is notified, after the terminal record is durable and before the store is
// fenced. The command must instead see the broken pipe as a failed reply: it
// exits 1 with its diagnostic line, the durable unknown fence exists, and the
// next owner of the profile is refused.
func TestNativeTerminalCommandVanishedHostProcessFences(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	child := startTerminalProcess(t, launch, observation, "", true, true)
	err := child.command.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("child: %v, diagnostics %q", err, child.diagnostics.String())
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		t.Fatalf("child ended by %v after the terminal record; diagnostics %q", status.Signal(), child.diagnostics.String())
	}
	if exit.ExitCode() != 1 || child.diagnostics.String() != "farol terminal record: refused or unknown\n" {
		t.Fatalf("exit %d, diagnostics %q", exit.ExitCode(), child.diagnostics.String())
	}
	if _, err := os.Stat(filepath.Join(launch.Profile.Root, "chat", "chat-handoff.unknown")); err != nil {
		t.Fatal("no durable unknown fence:", err)
	}
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if next != nil {
		next.Close()
		t.Fatal("fenced store reopened")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
}

// requireTerminalUnknown requires every reopening consumer of a store whose
// terminal step has its attempt and no commit to refuse as UNKNOWN: the
// read-only terminated inspection, and a next lifetime even with the host drain
// confirmed.
func requireTerminalUnknown(t *testing.T, launch NativeLaunch, observation wire.CoreTerminalObservation, terminalStep int) {
	t.Helper()
	chat := filepath.Join(launch.Profile.Root, "chat")
	if _, err := os.Lstat(filepath.Join(chat, fmt.Sprintf("chat-handoff-%04d.attempt", terminalStep))); err != nil {
		t.Fatal("terminal attempt not durable:", err)
	}
	if _, err := os.Lstat(filepath.Join(chat, fmt.Sprintf("chat-handoff-%04d.commit", terminalStep))); !os.IsNotExist(err) {
		t.Fatal("an unconfirmed terminal was committed:", err)
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	_, root, err := qualified.Roots()
	if err != nil {
		qualified.Close()
		t.Fatal(err)
	}
	lease, err := handoffrepo.AcquireTerminatedRetirementInspection(context.Background(), handoffRoots(launch, root), journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: observation.BackendGeneration})
	if lease != nil {
		lease.Close()
	}
	if err := qualified.Close(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(err, handoffrepo.Unknown) {
		t.Error("terminated inspection of an unconfirmed terminal was not UNKNOWN:", err)
	}
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if next != nil {
		next.Close()
		t.Error("a next lifetime consumed a terminal the host never confirmed")
	}
	if !errors.Is(err, handoffrepo.Unknown) {
		t.Error("next lifetime refusal was not UNKNOWN:", err)
	}
}

// creationRefusal makes every create directly in dir fail, as ENOSPC would,
// until restore. macOS sets the owner's immutable flag; Linux lets only root set
// one, so the write permission is withdrawn there.
func creationRefusal(dir string) (refuse, restore func() error) {
	if goruntime.GOOS == "darwin" {
		flags := func(value string) func() error {
			return func() error { return exec.Command("/usr/bin/chflags", value, dir).Run() }
		}
		return flags("uchg"), flags("nouchg")
	}
	mode := func(value os.FileMode) func() error {
		return func() error { return os.Chmod(dir, value) }
	}
	return mode(0500), mode(0700)
}

// The reply or the completion fails and the unknown fence cannot be written
// either (creation in the Chat directory is refused during the reply). Only the closed recorder's memory knew the outcome;
// the attempt without its commit still makes a fresh owner refuse as UNKNOWN.
func TestNativeTerminalFailureWithFailedFenceStaysUnknown(t *testing.T) {
	for _, failed := range []string{"reply", "completion"} {
		t.Run(failed, func(t *testing.T) {
			launch, runtime := retirementFixture(t)
			observation := preparedTerminal(t, runtime)
			refuse, allow := creationRefusal(filepath.Join(launch.Profile.Root, "chat"))
			restore := func() {
				if err := allow(); err != nil {
					t.Error("restore the Chat directory:", err)
				}
			}
			t.Cleanup(restore)
			replied := false
			err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error {
				replied = true
				if err := refuse(); err != nil {
					t.Error("refuse creation in the Chat directory:", err)
				}
				if failed == "reply" {
					return io.ErrClosedPipe
				}
				return nil
			})
			restore()
			if !replied || err == nil {
				t.Fatal("the failure was not reported", replied, err)
			}
			requireHandoffNames(t, launch, 2, "chat-handoff-0003.attempt")
			requireTerminalUnknown(t, launch, observation, 3)
		})
	}
}

// Each store mode opens the journal only over the handoff it was made for: a
// first provisioning needs a never-used handoff and every other start consumes
// the one terminated handoff, after the host drain, for a new generation. A
// refusal precedes every write, and a consumed handoff stays consumed even when
// its journal then fails to open.
func TestNativeRetirementOpensJournalOnlyForItsModeAndGeneration(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	observation := preparedTerminal(t, runtime)
	if err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
		t.Fatal(err)
	}
	open := func(t *testing.T, launch NativeLaunch, mode, generation string, drained bool) (bool, bool, error) {
		t.Helper()
		qualified, err := profile.Qualify(launch.Profile)
		if err != nil {
			t.Fatal(err)
		}
		defer qualified.Close()
		_, chat, err := qualified.Roots()
		if err != nil {
			t.Fatal(err)
		}
		launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "host-2", "child-2", drained
		state := &nativeRuntime{}
		launch.StoreMode = mode
		stores := &storageArea{buildID: BuildID, generation: generation, launch: launch, chat: chat, owned: &state.owners}
		err = stores.openHandoff(context.Background(), &chatArea{freeze: state.freezeForRetirement, release: state.closeCodexRead})
		opened := state.journal != nil
		if opened {
			if err := state.journal.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if err := state.handoffRepo.Close(); err != nil {
			t.Fatal(err)
		}
		return opened, state.historyOrigin != nil, err
	}
	before := recoverySnapshot(t, launch.Profile.Root)
	for name, c := range map[string]struct {
		mode, generation string
		drained          bool
	}{
		"create-over-history":  {"create", "generation-2", true},
		"open-without-drain":   {"open", "generation-2", false},
		"open-same-generation": {"open", "generation-1", true},
	} {
		opened, history, err := open(t, launch, c.mode, c.generation, c.drained)
		if opened || history || err != chathandoff.Refused {
			t.Fatal(name, opened, history, err)
		}
		if after := recoverySnapshot(t, launch.Profile.Root); !maps.Equal(before, after) {
			t.Fatal(name, "wrote before refusing")
		}
	}

	t.Run("open-never-used", func(t *testing.T) {
		unused, runtime := retirementFixture(t)
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
		// Beside the fixture's own root, whose ancestors a profile accepts.
		root, err := os.MkdirTemp(filepath.Dir(launch.Profile.Root), "retirement-unused-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		unused.Profile.Root, unused.Home = root, root
		if err := os.Chmod(root, 0700); err != nil {
			t.Fatal(err)
		}
		for _, child := range []string{"computer", "chat", "task"} {
			if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
				t.Fatal(err)
			}
		}
		var st unix.Stat_t
		if err := unix.Lstat(root, &st); err != nil {
			t.Fatal(err)
		}
		unused.Profile.Device, unused.Profile.Inode = uint64(st.Dev), st.Ino
		opened, history, err := open(t, unused, "open", "generation-2", true)
		if opened || history || err != chathandoff.Refused {
			t.Fatal("a never-used handoff was opened as a successor", opened, history, err)
		}
		if _, err := os.Lstat(filepath.Join(root, "chat", "chat-lifecycle.claim")); !os.IsNotExist(err) {
			t.Fatal("a refused opening reached the journal", err)
		}
		opened, history, err = open(t, unused, "create", "generation-2", false)
		if !opened || history || err != nil {
			t.Fatal("first provisioning", opened, history, err)
		}
	})

	// The terminated handoff is consumed before the journal is touched: a
	// journal that then fails reports its own failure and leaves no second try.
	journal := filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json")
	original, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	opened, history, err := open(t, launch, "open", "generation-2", true)
	var failure *chatrepo.Failure
	if opened || history || !errors.As(err, &failure) {
		t.Fatal("damaged journal", opened, history, err)
	}
	if err := os.WriteFile(journal, original, 0600); err != nil {
		t.Fatal(err)
	}
	opened, history, err = open(t, launch, "open", "generation-3", true)
	if opened || history || err != chathandoff.Refused {
		t.Fatal("a consumed handoff was consumed again", opened, history, err)
	}
}

// A consumed successor keeps the history origin of its predecessor.
func TestNativeRetirementSuccessorCarriesHistory(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	if err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if next.historyOrigin == nil || next.history == nil {
		t.Fatal("successor lost its predecessor")
	}
}

// openDescriptors counts this process's descriptors by number.
func openDescriptors() (open int) {
	var st unix.Stat_t
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &st) == nil {
			open++
		}
	}
	return open
}

// A composition that fails part way releases every descriptor it had opened and
// reports the constructor's own failure.
func TestNativeRuntimeFailedCompositionReleasesEverythingBuilt(t *testing.T) {
	for name, row := range map[string]struct {
		want  string
		fault func(*testing.T, *NativeLaunch)
	}{
		"access-store": {"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)", func(_ *testing.T, launch *NativeLaunch) { launch.StoreMode = "open" }},
		"journal": {"CHAT_LIFECYCLE_UNSETTLED", func(t *testing.T, launch *NativeLaunch) {
			if err := os.WriteFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		// The mutations directory is never provisioned: everything up to the
		// connector is built before this constructor refuses.
		"mutation-store": {"COMPUTER_MUTATION_STORE_UNAVAILABLE", func(_ *testing.T, launch *NativeLaunch) { launch.SettingsMutations = true }},
		// A fresh start reads retained process history before any method exists;
		// an unreadable record refuses the whole composition.
		"fresh-process-history": {"FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\nCOMPUTER_MUTATION_STORE_NOT_PRESERVED", func(t *testing.T, launch *NativeLaunch) {
			launch.StartupMode, launch.SettingsMutations = "fresh", true
			mutations := filepath.Join(launch.Profile.Root, "computer", "mutations")
			if err := os.Mkdir(mutations, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(mutations, strings.Repeat("a", 64)+".json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			seed, runtime := retirementFixture(t)
			if err := runtime.Close(); err != nil {
				t.Fatal(err)
			}
			root, err := os.MkdirTemp(filepath.Dir(seed.Profile.Root), "retirement-partial-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(root) })
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			for _, child := range []string{"computer", "chat", "task"} {
				if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
					t.Fatal(err)
				}
			}
			var st unix.Stat_t
			if err := unix.Lstat(root, &st); err != nil {
				t.Fatal(err)
			}
			launch := seed
			launch.Profile.ProfileID, launch.ComputerID = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
			launch.Profile.Root, launch.Home, launch.Profile.Device, launch.Profile.Inode = root, root, uint64(st.Dev), st.Ino
			row.fault(t, &launch)
			before := openDescriptors()
			failed, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if failed != nil {
				_ = failed.Close()
				t.Fatal("faulted composition admitted")
			}
			// The exact text names the constructor that failed and shows that
			// releasing the others added no failure of its own.
			if err == nil || err.Error() != row.want {
				t.Fatal("constructor failure", err)
			}
			if after := openDescriptors(); after != before {
				t.Fatalf("descriptors %d -> %d after %v", before, after, err)
			}
		})
	}
}

// A failed step in the middle of the freeze sequence ends it: no later owner is
// frozen, nothing is published and Close still releases every resource. The
// retirement and the fresh-session close share that sequence. The Settings
// freeze is its middle step, failed here by a store that cannot be read.
func TestNativeRetirementFailedMiddleStepPublishesNothingAndCloseReleasesEverything(t *testing.T) {
	// The first composition of a process may keep descriptors of its own.
	_, warm := retirementStorageFixture(t, true)
	if err := warm.Close(); err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct {
		name, method, code string
		fresh              bool
	}{
		{name: "retirement", method: "core.retirement.prepare", code: "NATIVE_RETIREMENT_UNKNOWN"},
		{name: "fresh-close", method: "core.fresh.close", code: "FRESH_SESSION_DRAIN_UNCONFIRMED", fresh: true},
	} {
		t.Run(route.name, func(t *testing.T) {
			var launch NativeLaunch
			if route.fresh {
				seed, seeded := retirementStorageFixture(t, true)
				if err := seeded.Close(); err != nil {
					t.Fatal(err)
				}
				launch = seed
				launch.StartupMode, launch.StoreMode = "fresh", "open"
			}
			before := openDescriptors()
			var runtime *nativeRuntime
			if route.fresh {
				composed, err := NewNativeRuntime(context.Background(), launch, "generation-fresh", BuildID)
				if err != nil {
					t.Fatal(err)
				}
				defer composed.Close()
				runtime = composed
			} else {
				launch, runtime = retirementStorageFixture(t, true)
			}
			withDeliveryStore(t, runtime, deliveryLoadFault{&deliveryStoreFixture{}, errors.New("controlled unsettled Settings snapshot")})
			chat := filepath.Join(launch.Profile.Root, "chat")
			if route.fresh {
				chat = runtime.fresh.Root().Path
			}
			journal, err := os.ReadFile(filepath.Join(chat, "chat-lifecycle.json"))
			if err != nil {
				t.Fatal(err)
			}
			methods, err := runtime.Methods()
			if err != nil {
				t.Fatal(err)
			}
			body := []byte(`{}`)
			if !route.fresh {
				body = []byte(`{"handoffId":"failed-middle-step"}`)
			}
			out, err := methods[route.method].Handle(context.Background(), desktop.Request{OperationID: "failed-step", Body: body})
			if err != nil || out == nil || out.Status != "unknown" || out.Code != route.code || out.Data != nil {
				t.Fatal("failed step answer", out, err)
			}
			// The steps before the failed one ran.
			if !runtime.ingress.rootState().Retiring() || runtime.ingress.rootState().Active() {
				t.Fatal("publication was not frozen")
			}
			if _, err := runtime.historyAuthority.AdmitHistoryRead(context.Background()); err == nil {
				t.Fatal("history reader stayed open")
			}
			// No step after it ran.
			if ledger := viewMutations(runtime.mutations).fixture().State(); ledger.Draining || ledger.Frozen {
				t.Fatal("the mutation ledger was drained or retired", ledger.Draining, ledger.Frozen)
			}
			if runtime.browser.State().Quiesced {
				t.Fatal("browser polling was quiesced")
			}
			if after, err := os.ReadFile(filepath.Join(chat, "chat-lifecycle.json")); err != nil || !bytes.Equal(journal, after) {
				t.Fatal("the Chat journal was retired", err)
			}
			if !route.fresh {
				head, err := runtime.handoffRepo.Load(context.Background())
				if err != nil || head == nil || head.Record != nil {
					t.Fatal("a clean receipt was published", head, err)
				}
				ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "failed-middle-step", ReceiptDigest: strings.Repeat("a", 64)})
				if ack.Status != "refused" || ack.Code != "CHAT_HANDOFF_REFUSED" {
					t.Fatal("nothing was published to acknowledge", ack)
				}
			}
			if err := runtime.Close(); err != nil {
				t.Fatal("close after the failed step", err)
			}
			if after := openDescriptors(); after != before {
				t.Fatalf("descriptors %d -> %d", before, after)
			}
		})
	}
}

// A launch without a host lifetime opens only the strict journal: it has no
// handoff, no retirement, no history and no archive.
func TestNativeLaunchWithoutHostLifetimeHasNoHandoffOrHistory(t *testing.T) {
	launch, seeded := retirementFixture(t)
	if err := seeded.Close(); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(filepath.Dir(launch.Profile.Root), "retirement-legacy-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch.Profile.Root, launch.Home, launch.Profile.Device, launch.Profile.Inode = root, root, uint64(st.Dev), st.Ino
	launch.HostLifetimeID, launch.ChildLaunchID = "", ""
	runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if runtime.journal == nil || runtime.handoffRepo != nil || runtime.retirement != nil || runtime.history != nil || runtime.retiredArchive != nil {
		t.Fatal("legacy launch gained a handoff")
	}
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	for name := range methods {
		if strings.HasPrefix(name, "core.") || strings.HasPrefix(name, "chat.history.") || strings.HasPrefix(name, "chat.archive.") {
			t.Fatal("legacy launch serves", name)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "chat", "chat-handoff.claim")); !os.IsNotExist(err) {
		t.Fatal("legacy launch claimed the handoff", err)
	}
}

// heldDescriptors identifies every open descriptor by number and file.
func heldDescriptors() map[[3]uint64]bool {
	held := map[[3]uint64]bool{}
	var st unix.Stat_t
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &st) == nil {
			held[[3]uint64{uint64(fd), uint64(st.Dev), st.Ino}] = true
		}
	}
	return held
}

// newDescriptors lists the numbers open now that before did not hold. A count
// would also move when the finalizer closes a file an earlier test dropped.
func newDescriptors(before map[[3]uint64]bool) (fds []uint64) {
	for held := range heldDescriptors() {
		if !before[held] {
			fds = append(fds, held[0])
		}
	}
	return fds
}

// startProbe is a start context that sees which module constructor consults
// it. It records the start as a trace and can act on, or end, exactly one
// step, so a step with no file of its own to damage still has a position
// without a production seam. The constructors are named by package and
// function, which a move of the composition keeps.
type startProbe struct {
	context.Context
	root   string
	cancel string // the step whose consultations are answered as cancelled
	on     string // the step whose first consultation runs act
	act    func()
	seen   map[string]bool
	trace  []string
}

// startSteps names each constructor's trace entry and function.
var startSteps = map[string]string{
	"fresh claim":      "modules/chat/infra/native/fresh.Start",
	"handoff store":    "modules/chat/infra/repos/handoff.New",
	"handoff open":     "modules/chat/app/services/handoff.(*Service).Open",
	"journal":          "modules/chat/infra/repos/lifecycle.New",
	"results":          "modules/chat/infra/result.NewNative",
	"chat lifecycle":   "modules/chat/app/services/lifecycle.New",
	"mutation store":   "modules/computer/infra/repos/mutation.New",
	"mutation history": "modules/computer/infra/repos/mutation.(*Repository).FreshHistory",
	"staging baseline": "modules/computer/infra/repos/mutation.(*Repository).StagingBaseline",
	// Only a retirement replaces a journal; no start reaches it.
	"journal replacement": "modules/chat/infra/repos/lifecycle.(*disk).replace",
}

func newStartProbe(root string) *startProbe {
	return &startProbe{Context: context.Background(), root: root, seen: map[string]bool{}}
}

// ignore keeps the files the profile already holds out of the trace.
func (p *startProbe) ignore(t *testing.T) {
	t.Helper()
	for _, name := range stateFiles(t, p.root) {
		p.seen[name] = true
	}
}

// Done is nil, so no context derived from the probe watches it.
func (p *startProbe) Done() <-chan struct{} { return nil }

func (p *startProbe) Err() error {
	var pcs [64]uintptr
	frames := goruntime.CallersFrames(pcs[:goruntime.Callers(2, pcs[:])])
	var stack []string
	for {
		frame, more := frames.Next()
		for step, function := range startSteps {
			if strings.HasSuffix(frame.Function, "/"+function) {
				stack = append(stack, step)
			}
		}
		if !more {
			break
		}
	}
	p.files()
	cancelled := false
	for _, step := range slices.Backward(stack) {
		if !p.seen[step] {
			p.seen[step] = true
			p.trace = append(p.trace, step)
			if step == p.on {
				p.act()
			}
		}
		cancelled = cancelled || step == p.cancel
	}
	if cancelled {
		return context.Canceled
	}
	return nil
}

// files appends what appeared under the profile since the last look. It runs
// inside the composition, so it reports nothing and ignores a vanished entry.
func (p *startProbe) files() {
	var found []string
	_ = filepath.WalkDir(p.root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if name, err := filepath.Rel(p.root, path); err == nil && !p.seen[name] {
				found = append(found, stateName(name))
				p.seen[name] = true
			}
		}
		return nil
	})
	slices.Sort(found)
	p.trace = append(p.trace, slices.Compact(found)...)
}

// stateName hides the per-run parts of a state file's path.
func stateName(name string) string {
	parts := strings.Split(name, string(filepath.Separator))
	for i, part := range parts {
		if i < len(parts)-1 && strings.HasPrefix(part, "fresh-") {
			parts[i] = "fresh-*"
		}
		if strings.HasSuffix(part, ".tmp") {
			parts[i] = "*.tmp"
		}
	}
	return strings.Join(parts, "/")
}

func stateFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, path)
		out = append(out, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// emptyProfileLaunch is a first-provisioning launch with Settings mutations
// over a never-used profile beside the seed's own.
func emptyProfileLaunch(t *testing.T, seed NativeLaunch) NativeLaunch {
	t.Helper()
	root, err := os.MkdirTemp(filepath.Dir(seed.Profile.Root), "retirement-empty-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			_ = os.RemoveAll(root)
		}
	})
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"computer", "chat", "task", filepath.Join("computer", "mutations")} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch := seed
	launch.Profile.ProfileID, launch.ComputerID = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	launch.Profile.Root, launch.Home, launch.Profile.Device, launch.Profile.Inode = root, root, uint64(st.Dev), st.Ino
	launch.SettingsMutations = true
	return launch
}

// startTraceSeed warms the process once, so later descriptor counts compare
// only what one composition owns.
func startTraceSeed(t *testing.T) NativeLaunch {
	t.Helper()
	seed, warm := retirementStorageFixture(t, true)
	if err := warm.Close(); err != nil {
		t.Fatal(err)
	}
	return seed
}

// requireOwnedRoutes requires the two routes with no other sign of their
// wiring to reach the owner the start composed: without one, each refuses
// every request as an unavailable store.
func requireOwnedRoutes(t *testing.T, runtime *nativeRuntime) {
	t.Helper()
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	// The check of an unknown operation is refused by the owner itself.
	for _, want := range []struct{ name, body, status, code string }{
		{"computer.stop.status", `{}`, "ok", ""},
		{"computer.check.observe", `{"operationId":"00000000-0000-4000-8000-000000000003"}`, "refused", "computer_connection_check_refused"},
	} {
		out, err := methods[want.name].Handle(context.Background(), desktop.Request{Body: []byte(want.body)})
		if err != nil || out.Status != want.status || out.Code != want.code {
			t.Error(want.name, out, err)
		}
	}
}

// The start of a host launch and of a fresh session, as the constructors and
// their state files appear. The order is the custody order: a move that
// changes it has to change this trace.
func TestNativeRuntimeStartOpensItsOwnersInCustodyOrder(t *testing.T) {
	seed := startTraceSeed(t)
	for name, want := range map[string][]string{
		"host": {
			"computer/computer-access.json", "computer/computer-access.lock",
			"handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim",
			"results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json",
			"mutation store", "computer/.mutation-writer.lock", "staging baseline",
		},
		"fresh": {
			"computer/computer-access.json", "computer/computer-access.lock",
			"fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim",
			"results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-*/chat/chat-lifecycle.json",
			"mutation store", "computer/.mutation-writer.lock", "mutation history", "staging baseline",
		},
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			// A fresh session admits no selected Codex read.
			if name == "fresh" {
				launch.StartupMode = "fresh"
			} else {
				launch.CodexRead = &NativeCodexReadSelection{HostID: "codex", TrustedTemp: filepath.Join(launch.Profile.Root, "tmp")}
			}
			probe := newStartProbe(launch.Profile.Root)
			probe.ignore(t)
			before := heldDescriptors()
			composed, err := NewNativeRuntime(probe, launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			probe.files()
			requireOwnedRoutes(t, composed)
			// The selected read and its offer to the connector, only when selected.
			if selected := launch.CodexRead != nil; (composed.codexRead != nil) != selected || (composed.ingress.codexRead != nil) != selected {
				t.Error("selected Codex read", selected, composed.codexRead, composed.ingress.codexRead)
			}
			if err := composed.Close(); err != nil {
				t.Fatal(err)
			}
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
			if !slices.Equal(probe.trace, want) {
				t.Fatalf("start trace:\n%q", probe.trace)
			}
		})
	}
}

// A start that fails at any step releases every owner an earlier step opened,
// opens nothing later and reports that step's own failure. Where two steps
// are damaged at once, the reported one is the step that runs first.
func TestNativeRuntimeStartStopsAtTheFailedStepAndReleasesEarlierOwners(t *testing.T) {
	seed := startTraceSeed(t)
	chmod := func(t *testing.T, launch NativeLaunch, child string) {
		if err := os.Chmod(filepath.Join(launch.Profile.Root, child), 0750); err != nil {
			t.Error(err)
		}
	}
	write := func(t *testing.T, path, data string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	pending := func(t *testing.T, launch NativeLaunch) {
		write(t, recoverynative.PendingPath(launch.Profile.Root), "{}", 0600)
	}
	fresh := func(launch *NativeLaunch) { launch.StartupMode = "fresh" }
	loseClaim := func(t *testing.T, launch NativeLaunch) func() {
		return func() {
			claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
			if err := os.Rename(claim, claim+".retained"); err != nil {
				t.Error(err)
			}
		}
	}
	for name, row := range map[string]struct {
		fault func(*testing.T, *NativeLaunch, *startProbe)
		want  string
		trace []string
	}{
		"launch-before-pending-recovery": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			launch.OwnerID = ""
			pending(t, *launch)
		}, want: "PROFILE_BINDING_INVALID"},
		"pending-recovery-before-profile": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			pending(t, *launch)
			chmod(t, *launch, "chat")
		}, want: "CHAT_HANDOFF_REFUSED"},
		"profile-before-access-store": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			chmod(t, *launch, "task")
			launch.StoreMode = "open"
		}, want: "PROFILE_ROOT_REFUSED"},
		"access-store-before-fresh-claim": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			fresh(launch)
			launch.StoreMode = "open"
			write(t, filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.claim"), "", 0644)
		}, want: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)", trace: []string{"computer/computer-access.lock"}},
		"fresh-claim": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			fresh(launch)
			write(t, filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.claim"), "", 0644)
		}, want: "FRESH_SESSION_CLAIM_UNCONFIRMED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim"}},
		"fresh-journal": {fault: func(t *testing.T, launch *NativeLaunch, probe *startProbe) {
			fresh(launch)
			probe.cancel = "journal"
		}, want: "CHAT_JOURNAL_CANCELLED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal"}},
		"handoff-store": {fault: func(_ *testing.T, _ *NativeLaunch, probe *startProbe) { probe.cancel = "handoff store" }, want: "CHAT_HANDOFF_STORE_CANCELLED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store"}},
		// The handoff store is recorded before it opens the journal.
		"handoff-open": {fault: func(_ *testing.T, _ *NativeLaunch, probe *startProbe) { probe.cancel = "journal" }, want: "CHAT_JOURNAL_CANCELLED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal"}},
		"profile-recheck-after-journal": {fault: func(t *testing.T, launch *NativeLaunch, probe *startProbe) {
			probe.on, probe.act = "journal", func() { chmod(t, *launch, "task") }
		}, want: "PROFILE_ROOT_REFUSED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim"}},
		"results": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			write(t, filepath.Join(launch.Profile.Root, "chat", "chat-results"), "", 0600)
		}, want: "CHAT_RESULT_STORAGE_REFUSED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results"}},
		"chat-lifecycle": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			write(t, filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"), "{}", 0600)
		}, want: "CHAT_LIFECYCLE_UNSETTLED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle"}},
		"file-policies": {fault: func(_ *testing.T, launch *NativeLaunch, _ *startProbe) {
			launch.Home = filepath.Join(launch.Profile.Root, `back\slash`)
		}, want: "WORKSPACE_INVALID_REQUEST (native-workspace)", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json"}},
		"mutation-store": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			if err := os.Remove(filepath.Join(launch.Profile.Root, "computer", "mutations")); err != nil {
				t.Fatal(err)
			}
		}, want: "COMPUTER_MUTATION_STORE_UNAVAILABLE", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json", "mutation store"}},
		"mutation-history": {fault: func(t *testing.T, launch *NativeLaunch, _ *startProbe) {
			fresh(launch)
			write(t, filepath.Join(launch.Profile.Root, "computer", "mutations", strings.Repeat("a", 64)+".json"), "{}", 0600)
		}, want: "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\nCOMPUTER_MUTATION_STORE_NOT_PRESERVED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim", "results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-*/chat/chat-lifecycle.json", "mutation store", "computer/.mutation-writer.lock", "mutation history"}},
		"profile-recheck-after-settings": {fault: func(t *testing.T, launch *NativeLaunch, probe *startProbe) {
			probe.on, probe.act = "staging baseline", func() { chmod(t, *launch, "task") }
		}, want: "PROFILE_ROOT_REFUSED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "handoff store", "chat/chat-handoff.claim", "handoff open", "journal", "chat/chat-lifecycle.claim", "results", "chat/chat-results/chat-results.claim", "chat lifecycle", "chat/chat-lifecycle.json", "mutation store", "computer/.mutation-writer.lock", "staging baseline"}},
		"claim-lost-during-settings": {fault: func(t *testing.T, launch *NativeLaunch, probe *startProbe) {
			fresh(launch)
			probe.on, probe.act = "staging baseline", loseClaim(t, *launch)
		}, want: "FRESH_SESSION_CLAIM_UNCONFIRMED\nFRESH_SESSION_CLAIM_UNCONFIRMED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim", "results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-*/chat/chat-lifecycle.json", "mutation store", "computer/.mutation-writer.lock", "mutation history", "staging baseline", "chat/fresh-session.claim.retained"}},
		"claim-lost-without-settings": {fault: func(t *testing.T, launch *NativeLaunch, probe *startProbe) {
			fresh(launch)
			launch.SettingsMutations = false
			probe.on, probe.act = "chat lifecycle", loseClaim(t, *launch)
		}, want: "FRESH_SESSION_CLAIM_UNCONFIRMED\nFRESH_SESSION_CLAIM_UNCONFIRMED", trace: []string{"computer/computer-access.json", "computer/computer-access.lock", "fresh claim", "chat/fresh-session.claim", "journal", "chat/fresh-*/chat/chat-lifecycle.claim", "results", "chat/fresh-*/chat/chat-results/chat-results.claim", "chat lifecycle", "chat/fresh-session.claim.retained", "chat/fresh-*/chat/chat-lifecycle.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			probe := newStartProbe(launch.Profile.Root)
			row.fault(t, &launch, probe)
			probe.ignore(t)
			before := heldDescriptors()
			failed, err := NewNativeRuntime(probe, launch, "generation-1", BuildID)
			if failed != nil {
				_ = failed.Close()
				t.Fatalf("faulted start admitted: %q", probe.trace)
			}
			probe.files()
			if err == nil || err.Error() != row.want {
				t.Errorf("failure %q", err)
			}
			if !slices.Equal(probe.trace, row.trace) {
				t.Errorf("trace %q", probe.trace)
			}
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v after %v", leaked, err)
			}
		})
	}
}

// The last steps of a start open no file, so a failed start is read from the
// owners it had recorded. The Settings step rechecks the profile roots before
// it connects the ingress, history runs before the Codex read, and both run
// before a fresh session rechecks its claim.
func TestNativeRuntimeLateStartStepsRunInOrder(t *testing.T) {
	seed := startTraceSeed(t)
	damageRoots := func(t *testing.T, launch NativeLaunch) {
		if err := os.Chmod(filepath.Join(launch.Profile.Root, "task"), 0750); err != nil {
			t.Error(err)
		}
	}
	loseClaim := func(t *testing.T, launch NativeLaunch) {
		claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
		if err := os.Rename(claim, claim+".retained"); err != nil {
			t.Error(err)
		}
	}
	type recorded struct{ delivery, connected, history, read bool }
	for name, row := range map[string]struct {
		settings, fresh bool
		at, want        string
		damage          func(*testing.T, NativeLaunch)
		recorded        recorded
	}{
		"settings-recheck":            {settings: true, at: "staging baseline", damage: damageRoots, want: "PROFILE_ROOT_REFUSED", recorded: recorded{delivery: true}},
		"history-before-codex-read":   {at: "chat lifecycle", damage: damageRoots, want: "PROFILE_ROOT_REFUSED"},
		"codex-read-before-the-claim": {fresh: true, at: "chat lifecycle", damage: loseClaim, want: "FRESH_SESSION_CLAIM_UNCONFIRMED", recorded: recorded{history: true, read: true}},
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			launch.SettingsMutations = row.settings
			launch.CodexRead = &NativeCodexReadSelection{HostID: "codex", TrustedTemp: filepath.Join(launch.Profile.Root, "tmp")}
			if row.fresh {
				launch.StartupMode = "fresh"
			}
			probe := newStartProbe(launch.Profile.Root)
			probe.on, probe.act = row.at, func() { row.damage(t, launch) }
			probe.ignore(t)
			before := heldDescriptors()
			qualified, err := profile.Qualify(launch.Profile)
			if err != nil {
				t.Fatal(err)
			}
			state := &nativeRuntime{buildID: BuildID, owners: owners{profile: qualified}, lifetime: desktop.NewLifetime(probe)}
			if err := state.start(probe, launch, "generation-1"); err == nil || err.Error() != row.want {
				t.Errorf("failure %v", err)
			}
			got := recorded{delivery: state.settingsDelivery != nil, connected: state.ingress.mutations != nil, history: state.history != nil, read: state.codexRead != nil}
			if got != row.recorded || (state.ingress.codexRead != nil) != got.read || (state.historyAuthority != nil) != got.history || (state.retiredArchive != nil) != got.history {
				t.Errorf("recorded %+v", got)
			}
			// The lost claim or the damaged root may also fail Close.
			_ = state.Close()
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v", leaked)
			}
		})
	}
}

// A launch with trusted Shell support connects its selection to the ingress;
// one with unusable support starts without a Shell. The support names the test
// binary as backend and watchdog: a start only verifies it and runs no Shell.
func TestNativeRuntimeStartConnectsTheLaunchShell(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS: the Shell support pins Seatbelt, its profiles and the macOS build")
	}
	seed := startTraceSeed(t)
	if goruntime.GOARCH != "arm64" {
		t.Skip("the Shell factory admits arm64 only")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FAROL_TEST_START_SHELL") == "" {
		runShellStartChild(t, filepath.Dir(seed.Profile.Root), self)
		return
	}
	pin := func(path string) nativeprocess.ExecutablePin {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return nativeprocess.ExecutablePin{Path: path, SHA256: hex.EncodeToString(sum[:])}
	}
	version, err := exec.Command("/usr/sbin/sysctl", "-n", "kern.osversion").Output()
	if err != nil {
		t.Fatal(err)
	}
	build := strings.TrimSpace(string(version))
	bundle := filepath.Dir(self)
	var st unix.Stat_t
	if err := unix.Lstat(bundle, &st); err != nil {
		t.Fatal(err)
	}
	source := []byte("fixture watchdog source; never run")
	sum := sha256.Sum256(source)
	sourceSHA := hex.EncodeToString(sum[:])
	binary := pin(self)
	support := nativeprocess.RootScopedPlatformSupport{ReleaseID: "native-fixture-not-release", QualificationSHA256: sourceSHA, CompilerSHA256: sourceSHA,
		OS: "darwin", OSBuild: build, Architecture: goruntime.GOARCH, Compiler: "approved-roots-seatbelt-v1", FilesystemClass: "system-apfs-kernel-mount-boundaries-v1", HostTrust: "protected-host-pathnames-v1",
		Backend: binary, Watchdog: binary, Mechanism: pin("/usr/bin/sandbox-exec"), WatchdogSourceSHA256: sourceSHA,
		Imports: []nativeprocess.ExecutablePin{pin("/System/Library/Sandbox/Profiles/dyld-support.sb")}, Executables: []nativeprocess.ExecutablePin{pin("/bin/bash")},
		ProtectedBundle: &nativeprocess.ProtectedBundle{Path: bundle, Identity: authority.RootIdentity{Device: fmt.Sprint(st.Dev), Inode: fmt.Sprint(st.Ino)}}}
	for name, usable := range map[string]bool{"usable": true, "unusable": false} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			launch.Shell = &shellinfra.Config{}
			if usable {
				launch.Shell = &shellinfra.Config{RuntimeID: launch.ChildLaunchID, Home: launch.Home, Support: support,
					Watchdog: nativeprocess.WatchdogSelection{Executable: binary, Source: source, SourceSHA256: sourceSHA}}
			}
			runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Error(err)
				}
			}()
			if (runtime.ingress.processes != nil) != usable {
				t.Error("Shell selection", usable)
			}
		})
	}
}

// runShellStartChild runs the Shell start from a copy of this binary beside the
// profiles: the Shell support refuses a backend under a world-writable
// directory, which is where go test may have built it.
func runShellStartChild(t *testing.T, parent, self string) {
	t.Helper()
	bundle, err := os.MkdirTemp(parent, "retirement-shell-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(bundle); err != nil {
			t.Error(err)
		}
	})
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(bundle, "farol-backend")
	if err := os.WriteFile(backend, data, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	child := exec.CommandContext(ctx, backend, "-test.run=^TestNativeRuntimeStartConnectsTheLaunchShell$", "-test.v", "-ingress-native")
	child.Env = append(os.Environ(), "FAROL_TEST_START_SHELL=1")
	output, err := child.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("--- PASS: TestNativeRuntimeStartConnectsTheLaunchShell/usable")) {
		t.Fatalf("the Shell start did not pass in its own process: %v\n%s", err, output)
	}
}

// ownDescriptor is the one descriptor of this process that refers to path.
func ownDescriptor(t *testing.T, path string) int {
	t.Helper()
	var named, held unix.Stat_t
	if err := unix.Lstat(path, &named); err != nil {
		t.Fatal(err)
	}
	var found []int
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &held) == nil && held.Dev == named.Dev && held.Ino == named.Ino {
			found = append(found, fd)
		}
	}
	if len(found) != 1 {
		t.Fatal("descriptors of", path, found)
	}
	return found[0]
}

// Every owner of a composed runtime whose release can fail is made to fail, by
// losing its own descriptor beneath it. Each later owner is still released and
// Close reports every failure in the order of the steps, which is therefore
// the release order: stage, self-test custody, ingress withdrawal, results,
// journal, access store, mutation store, handoff store or fresh claim, profile.
func TestNativeRuntimeCloseReleasesEveryOwnerInOrder(t *testing.T) {
	seed := startTraceSeed(t)
	// The stage owner and the profile report the same lost close.
	const profileClose, custodyClose = "PROFILE_CLEANUP_UNKNOWN", "custody close unconfirmed"
	stores := []string{profileClose, custodyClose, "CHAT_RESULT_STORAGE_UNKNOWN", "CHAT_JOURNAL_UNAVAILABLE",
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)", "COMPUTER_MUTATION_STORE_UNAVAILABLE"}
	for name, want := range map[string][]string{
		"host":  append(slices.Clone(stores), "CHAT_HANDOFF_STORE_UNKNOWN", profileClose),
		"fresh": append(slices.Clone(stores), "FRESH_SESSION_CLAIM_UNCONFIRMED", "close fresh-session-claim: bad file descriptor", profileClose),
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			if name == "fresh" {
				launch.StartupMode = "fresh"
			}
			before := heldDescriptors()
			composed, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			root := launch.Profile.Root
			chat := filepath.Join(root, "chat")
			custody := filepath.Join(chat, "chat-handoff.claim")
			if composed.fresh != nil {
				chat, custody = composed.fresh.Root().Path, filepath.Join(chat, "fresh-session.claim")
			}
			// The stage owner keeps the close failure of a descriptor it lent.
			if err := composed.stageOwner.Run(context.Background(), func(_ context.Context, fd int, _ port.Root) error {
				return unix.Close(fd)
			}); err == nil {
				t.Fatal("lost stage descriptor accepted")
			}
			ledger := viewMutations(composed.mutations)
			underLedgerGate(ledger, func() {
				held := selftestsvc.RunFixtureFor(context.Background(), ledger.selftest, "", "", func() {})
				editRun(held, func(r *selftestsvc.RunFixture) { r.ScratchCustody = closeFailingCustody{} })
				ledger.staging().SetRun(held)
			})
			var owned []int
			for _, path := range []string{
				filepath.Join(chat, "chat-results", "chat-results.claim"),
				filepath.Join(chat, "chat-lifecycle.claim"),
				filepath.Join(root, "computer", "computer-access.lock"),
				filepath.Join(root, "computer", ".mutation-writer.lock"),
				custody,
				filepath.Join(root, "task"),
			} {
				owned = append(owned, ownDescriptor(t, path))
			}
			for _, fd := range owned {
				if err := unix.Close(fd); err != nil {
					t.Fatal(err)
				}
			}
			closed := composed.Close()
			if closed == nil || closed.Error() != strings.Join(want, "\n") {
				t.Errorf("close failures:\n%q", strings.Split(fmt.Sprint(closed), "\n"))
			}
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
		})
	}
}

// gatedDeliveryStore holds the Settings freeze's read until release and then
// answers it, so the freeze itself does not fail.
type gatedDeliveryStore struct {
	*deliveryStoreFixture
	entered, release chan struct{}
}

func (s gatedDeliveryStore) Load(ctx context.Context) (delivery.Snapshot, error) {
	close(s.entered)
	<-s.release
	return s.deliveryStoreFixture.Load(ctx)
}

func currentDeliveryStore(launch NativeLaunch) *deliveryStoreFixture {
	return &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
}

func chatJournalBytes(t *testing.T, launch NativeLaunch) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// requireNoSuccessor requires that the closed runtime's profile admits no next
// generation, even with the previous host's drain confirmed.
func requireNoSuccessor(t *testing.T, launch NativeLaunch) {
	t.Helper()
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if next != nil {
		_ = next.Close()
		t.Fatal("a successor was admitted without a handoff")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
}

// requireSpentRetirement requires the one attempt to stay claimed with nothing
// to acknowledge and no handoff step on disk.
func requireSpentRetirement(t *testing.T, launch NativeLaunch, runtime *nativeRuntime) {
	t.Helper()
	if again := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "second-handoff"}); again.Status != "refused" || again.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("second prepare", again)
	}
	ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "handoff-1", ReceiptDigest: strings.Repeat("a", 64)})
	if ack.Status != "refused" || ack.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("nothing was published to acknowledge", ack)
	}
	requireHandoffNames(t, launch, 0, "")
}

// settingsPollingQuiesced offers the exchange one command and one poll: only a
// quiesced exchange answers the poll without it.
func settingsPollingQuiesced(t *testing.T, runtime *nativeRuntime) bool {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runtime.settingsStore.Load(ctx)
	}()
	defer func() { cancel(); <-done }()
	started := time.Now()
	out, err := settingsStoreNext(context.Background(), runtime)
	if err != nil || out.Status != "ok" {
		t.Fatal("poll", out, err)
	}
	// A poll that expires after its five seconds answers the same as a quiesced one.
	if waited := time.Since(started); waited > 4*time.Second {
		t.Fatal("poll expired instead of answering", waited)
	}
	return string(out.Data) == "{}"
}

// A failure at each position of the freeze sequence ends it there: the steps
// before it ran, none after it did, the Chat journal is retired only by a
// failure after its retirement, nothing is published and no successor is
// admitted. Step 7, the freeze of Chat admissions, fails only where step 8
// would fail too, so it leaves no trace of its own here:
// TestRetirementFreezesChatAdmissionsBeforeItsRetirement observes it.
func TestNativeRetirementFailedStepAtEachPositionEndsTheSequence(t *testing.T) {
	seed := startTraceSeed(t)
	const none = 11
	type owners struct {
		launch  NativeLaunch
		runtime *nativeRuntime
		reader  *nativeCodexReadFixture
		store   *deliveryStoreFixture
	}
	for name, row := range map[string]struct {
		failed int
		fault  func(*testing.T, *owners)
	}{
		"none": {failed: none},
		"task-reads": {failed: 1, fault: func(t *testing.T, o *owners) {
			o.reader.profiles.open = func() (*TaskProfile, error) {
				o.reader.opens.Add(1)
				return o.reader.source.publication.f.profile, task.ErrUnknown
			}
			out, err := o.runtime.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
		}},
		"computer-ingress": {failed: 2, fault: func(_ *testing.T, o *owners) {
			o.runtime.ingress.guard.mu.Lock()
			defer o.runtime.ingress.guard.mu.Unlock()
			o.runtime.ingress.rootState().SetRevision(math.MaxUint64)
		}},
		"settings-delivery": {failed: 4, fault: func(t *testing.T, o *owners) {
			withDeliveryStore(t, o.runtime, deliveryLoadFault{o.store, errors.New("controlled unsettled Settings snapshot")})
		}},
		"process-drain": {failed: 5, fault: func(_ *testing.T, o *owners) {
			ledger := viewMutations(o.runtime.mutations)
			// An attempt without a collector cannot be joined.
			underLedgerGate(ledger, func() {
				ledger.fixture().Put("unjoined", &settingsMutationOperation{Process: processsvc.Fixture{}.Attempt()})
			})
		}},
		"mutations": {failed: 6, fault: func(t *testing.T, o *owners) {
			parent := viewMutations(o.runtime.mutations).selftest
			if !beginParent(parent, "unknown-parent", func() {}) {
				t.Fatal("parent refused")
			}
			finishParent(parent, true)
		}},
		"chat-admissions": {failed: 7, fault: func(t *testing.T, o *owners) {
			reader := newNativeCodexReadFixture(t)
			lost, _ := nativeReadEmptyRetirement(t, reader)
			peer := reader.source.publication.ingress.peer
			scope := journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}
			physical, err := browser.New(context.Background(), browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
			if err != nil {
				t.Fatal(err)
			}
			memory, err := result.NewMemory(context.Background(), scope, result.TextLimits())
			if err != nil {
				t.Fatal(err)
			}
			unsettled, err := chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: refusingRetirementJournal{lost}, Browser: physical, Results: memory, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := retired(unsettled, context.Background()); err == nil {
				t.Fatal("retirement settled")
			}
			if _, err := unsettled.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{}); err == nil {
				t.Fatal("unsettled admissions froze")
			}
			o.runtime.chat = unsettled
		}},
		"chat-retirement": {failed: 8, fault: func(t *testing.T, o *owners) {
			refuse, allow := creationRefusal(filepath.Join(o.launch.Profile.Root, "chat"))
			t.Cleanup(func() {
				if err := allow(); err != nil {
					t.Error("restore the Chat directory:", err)
				}
			})
			if err := refuse(); err != nil {
				t.Fatal(err)
			}
		}},
		"browser-polling": {failed: 9, fault: func(t *testing.T, o *owners) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			t.Cleanup(func() { cancel(); <-done })
			lease := bridge.Lease{Identity: bridge.Identity{ProfileID: o.launch.Profile.ProfileID, OwnerID: o.launch.OwnerID, SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}, BackendGeneration: "generation-1", SlotOrdinal: 1, SlotGeneration: 1}
			var refused error
			go func() {
				defer close(done)
				_, refused = o.runtime.browser.Exchange(ctx, bridge.DisposeCommand{Lease: lease, DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())})
			}()
			deadline := time.Now().Add(5 * time.Second)
			for o.runtime.browser.State().Live == 0 {
				select {
				case <-done:
					t.Fatal("browser call refused", refused)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("browser call never registered")
				}
				time.Sleep(time.Millisecond)
			}
		}},
		"settings-polling": {failed: 10, fault: func(t *testing.T, o *owners) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			t.Cleanup(func() { cancel(); <-done })
			go func() {
				defer close(done)
				_, _ = o.runtime.settingsStore.Load(ctx)
			}()
			// A read the host took and has not answered is still live.
			out, err := settingsStoreNext(context.Background(), o.runtime)
			if err != nil || out.Status != "ok" || string(out.Data) == "{}" {
				t.Fatal("host did not take the read", out, err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			// Composed here: an injected fault may also fail Close.
			launch := emptyProfileLaunch(t, seed)
			before := heldDescriptors()
			runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = runtime.Close() })
			o := &owners{launch: launch, runtime: runtime, reader: newNativeCodexReadFixture(t), store: currentDeliveryStore(launch)}
			runtime.codexRead = o.reader.run.codexRead
			withDeliveryStore(t, runtime, o.store)
			journal := chatJournalBytes(t, launch)
			if row.fault != nil {
				row.fault(t, o)
			}
			opened := o.reader.opens.Load()
			out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
			status, code := "unknown", "NATIVE_RETIREMENT_UNKNOWN"
			if row.failed == none {
				status, code = "ok", ""
			}
			if out.Status != status || out.Code != code {
				t.Errorf("answer %q %q", out.Status, out.Code)
			}
			ledger := viewMutations(runtime.mutations)
			ran := map[int]bool{}
			ran[2] = runtime.ingress.rootState().Retiring()
			_, admitted := runtime.historyAuthority.AdmitHistoryRead(context.Background())
			ran[3] = admitted != nil
			ran[4] = o.store.reads > 0
			ran[5] = ledger.fixture().State().Draining
			// A drained or frozen ledger refuses a parent by itself; without
			// those marks only the retired parent does.
			underLedgerGate(ledger, func() {
				state := ledger.fixture().State()
				state.Draining, state.Frozen, state.Retired = false, false, nil
			})
			ran[6] = !beginParent(ledger.selftest, "probe", func() {})
			finishParent(ledger.selftest, false)
			ran[8] = !bytes.Equal(journal, chatJournalBytes(t, launch))
			ran[9] = runtime.browser.State().Quiesced
			if row.failed != 10 {
				ran[10] = settingsPollingQuiesced(t, runtime)
			}
			if row.failed != 1 {
				_, _ = runtime.ReadSelectedCodex(context.Background(), thread.Request{})
				ran[1] = o.reader.opens.Load() == opened
			}
			for step, got := range ran {
				if step != row.failed && got != (step < row.failed) {
					t.Errorf("step %d ran: %v", step, got)
				}
			}
			if row.failed == none {
				requireHandoffNames(t, launch, 1, "")
				return
			}
			requireSpentRetirement(t, launch, runtime)
			_ = runtime.Close()
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v", leaked)
			}
			requireNoSuccessor(t, launch)
		})
	}
}

// preparedOutcome is the answer of a released prepare, which must not hang.
func preparedOutcome(t *testing.T, prepared <-chan *desktop.Outcome) *desktop.Outcome {
	t.Helper()
	select {
	case out := <-prepared:
		return out
	case <-time.After(10 * time.Second):
		t.Fatal("the released prepare did not answer")
		return nil
	}
}

// Close takes no part in the retirement gate: it finishes while a prepare is
// blocked in Settings delivery. Releasing that freeze afterwards, even with a
// successful read, publishes nothing and starts no second attempt.
func TestNativeRuntimeCloseDuringABlockedSettingsFreezePublishesNothing(t *testing.T) {
	launch, runtime := retirementStorageFixtureAt(t, true, false)
	store := gatedDeliveryStore{currentDeliveryStore(launch), make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(store.release) })
	defer release()
	withDeliveryStore(t, runtime, store)
	journal := chatJournalBytes(t, launch)
	handle := runtime.retirementMethods()["core.retirement.prepare"].Handle
	prepared := make(chan *desktop.Outcome, 1)
	go func() {
		out, err := handle(context.Background(), desktop.Request{OperationID: "pending-prepare", Body: []byte(`{"handoffId":"handoff-1"}`)})
		if err != nil {
			t.Error(err)
		}
		prepared <- out
	}()
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("prepare did not reach its freeze")
	}
	closed := make(chan error, 1)
	go func() { closed <- runtime.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("close waited for the pending prepare")
	}
	release()
	if out := preparedOutcome(t, prepared); out == nil || out.Status != "unknown" || out.Data != nil {
		t.Fatal("freeze released after close", out)
	}
	if !bytes.Equal(journal, chatJournalBytes(t, launch)) {
		t.Fatal("the Chat journal changed after close")
	}
	requireSpentRetirement(t, launch, runtime)
	requireNoSuccessor(t, launch)
}

// Close cannot release the journal that the Chat retirement is replacing: it
// waits for the replacement, which then stays durable, while the handoff of
// the closed runtime is never published.
func TestNativeRuntimeCloseWaitsForTheJournalReplacement(t *testing.T) {
	launch, runtime := retirementStorageFixtureAt(t, true, false)
	journal := chatJournalBytes(t, launch)
	entered, proceed := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	defer release()
	probe := newStartProbe(launch.Profile.Root)
	probe.ignore(t)
	probe.on, probe.act = "journal replacement", func() { close(entered); <-proceed }
	handle := runtime.retirementMethods()["core.retirement.prepare"].Handle
	prepared := make(chan *desktop.Outcome, 1)
	go func() {
		out, err := handle(probe, desktop.Request{OperationID: "pending-prepare", Body: []byte(`{"handoffId":"handoff-1"}`)})
		if err != nil {
			t.Error(err)
		}
		prepared <- out
	}()
	select {
	case <-entered:
	case out := <-prepared:
		t.Fatal("prepare ended before the replacement", out)
	case <-time.After(5 * time.Second):
		t.Fatal("prepare did not reach the replacement")
	}
	closed := make(chan error, 1)
	go func() { closed <- runtime.Close() }()
	// The result store gives up its claim in the step before the journal.
	deadline := time.Now().Add(5 * time.Second)
	for !claimUnlocked(t, filepath.Join(launch.Profile.Root, "chat", "chat-results", "chat-results.claim")) {
		if time.Now().After(deadline) {
			t.Fatal("close did not reach the journal")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-closed:
		t.Fatal("close passed a journal that is being replaced", err)
	case <-time.After(100 * time.Millisecond):
	}
	if claimUnlocked(t, filepath.Join(launch.Profile.Root, "computer", "computer-access.lock")) {
		t.Fatal("an owner after the journal was released first")
	}
	if !bytes.Equal(journal, chatJournalBytes(t, launch)) {
		t.Fatal("the journal was replaced before the release")
	}
	release()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("close did not finish")
	}
	if out := preparedOutcome(t, prepared); out == nil || out.Status != "unknown" || out.Data != nil {
		t.Fatal("prepare across close", out)
	}
	if bytes.Equal(journal, chatJournalBytes(t, launch)) {
		t.Fatal("the durable retirement was lost")
	}
	requireSpentRetirement(t, launch, runtime)
	requireNoSuccessor(t, launch)
}

func freshEmptyRecoveryFixtureUUID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}
