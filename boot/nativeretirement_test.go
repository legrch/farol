//go:build darwin

package boot

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"golang.org/x/sys/unix"
)

// recordNativeTerminal runs the composed terminal record under its former boot
// name and signature; the native fixtures record their terminal facts with it.
func recordNativeTerminal(ctx context.Context, profile ProfileBinding, in wire.CoreTerminalObservation, acknowledge func(wire.CoreRetirementAcknowledged) error) error {
	var reply func(chatport.RecoveryAcknowledgement) error
	if acknowledge != nil {
		reply = func(a chatport.RecoveryAcknowledgement) error {
			return acknowledge(wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest})
		}
	}
	_, err := chatInspection().Record(ctx, chatinspection.RecordCommand{Profile: chatport.RecoveryProfile(profile), Acknowledge: reply,
		Observation: chatport.TerminalObservation{HandoffID: in.HandoffId, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest, BackendGeneration: in.BackendGeneration,
			HostLifetimeID: in.HostLifetimeId, ChildLaunchID: in.ChildLaunchId, ExitCode: in.ExitCode, Signal: in.Signal, Forced: in.Forced}})
	return err
}

// Real disposable native stores and boot composition; terminal facts are explicit
// fixtures here. Actual child close/recorder is covered by the TS host integration.
func retirementFixture(t *testing.T) (NativeLaunch, *NativeRuntime) {
	return retirementStorageFixture(t, false)
}
func retirementStorageFixture(t *testing.T, mutations bool) (NativeLaunch, *NativeRuntime) {
	return retirementStorageFixtureAt(t, mutations, false)
}
func retirementStorageFixtureAt(t *testing.T, mutations, desktopLayout bool, desktopName ...string) (NativeLaunch, *NativeRuntime) {
	return retirementStorageFixtureOwnerAt(t, mutations, desktopLayout, "owner", false, desktopName...)
}

func retirementStorageFixtureOwnerAt(t *testing.T, mutations, desktopLayout bool, ownerID string, retain bool, desktopName ...string) (NativeLaunch, *NativeRuntime) {
	t.Helper()
	if !*ingressNative {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
	parent := filepath.Join("..", "_output", "tmp")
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
	launch := NativeLaunch{Profile: ProfileBinding{ProfileID: "retirement-profile", Root: root, Device: uint64(st.Dev), Inode: st.Ino}, OwnerID: ownerID, ComputerID: "computer", Home: root, StoreMode: "create", HostLifetimeID: "host-1", ChildLaunchID: "child-1"}
	launch.SettingsMutations = mutations
	if mutations {
		launch.Profile.ProfileID = "00000000-0000-4000-8000-000000000001"
		launch.ComputerID = "00000000-0000-4000-8000-000000000002"
		if desktopLayout {
			launch.Profile.ProfileID = freshEmptyRecoveryFixtureUUID(t)
			launch.ComputerID = freshEmptyRecoveryFixtureUUID(t)
		}
	}
	runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	if mutations {
		runtime.settingsDelivery.store = &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	return launch, runtime
}
func preparedTerminal(t *testing.T, runtime *NativeRuntime) wire.CoreTerminalObservation {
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
			next, err := NewNativeRuntime(context.Background(), launch, "generation-2")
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
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2")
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
	return []string{"record-native-terminal", "--profile", launch.Profile.ProfileID, "--profile-root", launch.Profile.Root, "--profile-device", strconv.FormatUint(launch.Profile.Device, 10), "--profile-inode", strconv.FormatUint(launch.Profile.Inode, 10)}
}

// terminalCommandResult is one record-native-terminal return over real pipes.
type terminalCommandResult struct {
	code                int
	stdout, diagnostics string
	elapsed             time.Duration
}

// runTerminalCommand runs record-native-terminal through Run with the
// observation on standard input and stdout on a real pipe the test drains
// after drainAfter (0: at once). With vanish the read end is closed first;
// with fill the pipe is full when the command starts. The descriptor table
// after the return is the one before it, by number and identity.
func runTerminalCommand(t *testing.T, launch NativeLaunch, observation wire.CoreTerminalObservation, out string, drainAfter time.Duration) terminalCommandResult {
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
	if out != "vanish" {
		go func() {
			time.Sleep(drainAfter)
			data, _ := io.ReadAll(host)
			drained <- data
		}()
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
	before, beforeErr := preservedDescriptors()
	started := time.Now()
	code := Run(terminalCommandArgs(launch), io.NopCloser(bytes.NewReader(raw)), sink, &diagnostics)
	elapsed := time.Since(started)
	after, afterErr := preservedDescriptors()
	if err := errors.Join(beforeErr, afterErr); err != nil {
		t.Fatal(err)
	}
	requireSameDescriptors(t, before, after, nil)
	result := terminalCommandResult{code: code, diagnostics: diagnostics.String(), elapsed: elapsed}
	if out != "vanish" {
		if err := output.Close(); err != nil {
			t.Fatal(err)
		}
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
	qualified, err := QualifyProfile(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	defer qualified.Close()
	_, chat, err := qualified.Roots()
	if err != nil {
		t.Fatal(err)
	}
	lease, err := handoffrepo.AcquireTerminatedRetirementInspection(context.Background(), handoffRoots(launch, chat), chatport.JournalScope{ProfileID: launch.Profile.ProfileID, BackendGeneration: generation})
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

// record-native-terminal through Run over real pipes. The exact
// CoreRetirementAcknowledged line is written once, after the terminal record
// is durable, and the command exits 0. Replaying the same observation refuses
// (exit 1, the diagnostic line, nothing on stdout) and leaves the head as it
// was. A vanished or short observer, or a full one that takes the line only
// after the 2 s deadline (the line then arrives whole), exits 1 and fences the
// store: the exact record no longer succeeds and the next lifetime refuses. A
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
				if _, err := os.Lstat(filepath.Join(launch.Profile.Root, "chat", "chat-handoff.pending")); !os.IsNotExist(err) {
					t.Fatal("a delivered terminal kept its pending-delivery barrier", err)
				}
				head := terminalHead(t, launch, exact.BackendGeneration)
				terminal := head.Head.Record.Terminal
				if head.HeadStage != chatport.HandoffTerminated || terminal == nil || terminal.ExitCode == nil || *terminal.ExitCode != 0 || terminal.Signal != "" || terminal.StopMode != chatport.HandoffGracefulStop || terminal.Kind != chatport.HandoffNormalExit || hex.EncodeToString(terminal.KnownACKDigest[:]) != exact.AckDigest {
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
				if _, err := os.Lstat(filepath.Join(launch.Profile.Root, "chat", "chat-handoff.pending")); err != nil {
					t.Fatal("an unconfirmed terminal lost its pending-delivery barrier", err)
				}
				if again := runTerminalCommand(t, launch, exact, "pipe", 0); again.code != 1 || again.stdout != "" || again.diagnostics != refused {
					t.Fatalf("fenced store recorded: exit %d, stdout %q", again.code, again.stdout)
				}
				launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
				next, err := NewNativeRuntime(context.Background(), launch, "generation-2")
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
	os.Exit(Run(os.Args[separator+1:], os.Stdin, os.Stdout, os.Stderr))
}

// record-native-terminal in its own process, whose stdout is a pipe the host
// closed before the reply. Go ends such a process with SIGPIPE unless SIGPIPE
// is notified, after the terminal record is durable and before the store is
// fenced. The command must instead see the broken pipe as a failed reply: it
// exits 1 with its diagnostic line, the durable unknown fence exists, and the
// next owner of the profile is refused.
func TestNativeTerminalCommandVanishedHostProcessFences(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	raw, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, append([]string{"-test.run=^TestNativeTerminalCommandChild$", "--"}, terminalCommandArgs(launch)...)...)
	cmd.Env = []string{"FAROL_TEST_TERMINAL_CHILD=1", "FAROL_TEST_TERMINAL_CHILD_BUILD=" + BuildID}
	cmd.WaitDelay = 2 * time.Second
	var diagnostics bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(raw), output, &diagnostics
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("child: %v, diagnostics %q", err, diagnostics.String())
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		t.Fatalf("child ended by %v after the terminal record; diagnostics %q", status.Signal(), diagnostics.String())
	}
	if exit.ExitCode() != 1 || diagnostics.String() != "farol terminal record: refused or unknown\n" {
		t.Fatalf("exit %d, diagnostics %q", exit.ExitCode(), diagnostics.String())
	}
	if _, err := os.Stat(filepath.Join(launch.Profile.Root, "chat", "chat-handoff.unknown")); err != nil {
		t.Fatal("no durable unknown fence:", err)
	}
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2")
	if next != nil {
		next.Close()
		t.Fatal("fenced store reopened")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
}

// requireTerminalUnknown requires every reopening consumer of a handoff store
// whose terminal reply the host never confirmed to refuse as UNKNOWN: the
// read-only terminated inspection, and a next lifetime even with the host
// drain confirmed. The terminal stage itself must be durable, so the refusal
// cannot come from a missing publication.
func requireTerminalUnknown(t *testing.T, launch NativeLaunch, observation wire.CoreTerminalObservation, terminalStep int) {
	t.Helper()
	chat := filepath.Join(launch.Profile.Root, "chat")
	if _, err := os.Stat(filepath.Join(chat, fmt.Sprintf("chat-handoff-%04d.commit", terminalStep))); err != nil {
		t.Fatal("terminal stage not durable:", err)
	}
	qualified, err := QualifyProfile(launch.Profile)
	if err != nil {
		t.Fatal(err)
	}
	_, root, err := qualified.Roots()
	if err != nil {
		qualified.Close()
		t.Fatal(err)
	}
	lease, err := handoffrepo.AcquireTerminatedRetirementInspection(context.Background(), handoffRoots(launch, root), chatport.JournalScope{ProfileID: launch.Profile.ProfileID, BackendGeneration: observation.BackendGeneration})
	if lease != nil {
		lease.Close()
	}
	if err := qualified.Close(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(err, handoffrepo.Unknown) {
		t.Error("terminated inspection of an unconfirmed terminal reply was not UNKNOWN:", err)
	}
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2")
	if next != nil {
		next.Close()
		t.Error("a next lifetime consumed a terminal whose reply the host never confirmed")
	}
	if !errors.Is(err, handoffrepo.Unknown) {
		t.Error("next lifetime refusal was not UNKNOWN:", err)
	}
}

// committedSteps counts the committed handoff steps of the Chat root.
func committedSteps(t *testing.T, chat string) int {
	t.Helper()
	steps := 0
	for {
		if _, err := os.Lstat(filepath.Join(chat, fmt.Sprintf("chat-handoff-%04d.commit", steps+1))); err != nil {
			if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			return steps
		}
		steps++
	}
}

// B-C3-FENCE-DURABLE (a). The terminal stage is durable, the reply fails, and
// creating the unknown fence marker fails too (the Chat directory is made
// immutable during the reply, as ENOSPC would refuse the create). Only the
// closed recorder's memory knew the outcome was unknown; a fresh owner of the
// store, even with the host drain confirmed, must still refuse as UNKNOWN.
func TestNativeTerminalReplyFailureWithFailedFenceStaysUnknown(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	chat := filepath.Join(launch.Profile.Root, "chat")
	terminalStep := committedSteps(t, chat) + 1
	var st unix.Stat_t
	if err := unix.Lstat(chat, &st); err != nil {
		t.Fatal(err)
	}
	original := int(st.Flags)
	restore := func() {
		if err := unix.Chflags(chat, original); err != nil {
			t.Error("restore Chat directory flags:", err)
		}
	}
	t.Cleanup(restore)
	replied := false
	err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error {
		replied = true
		if err := unix.Chflags(chat, original|unix.UF_IMMUTABLE); err != nil {
			t.Error("make Chat directory immutable:", err)
		}
		return io.ErrClosedPipe
	})
	restore()
	if !replied || err == nil {
		t.Fatal("failed reply was not reported", replied, err)
	}
	if _, err := os.Lstat(filepath.Join(chat, "chat-handoff.unknown")); !os.IsNotExist(err) {
		t.Fatal("the fence marker was created; the injected failure did not apply:", err)
	}
	requireTerminalUnknown(t, launch, observation, terminalStep)
}

// B-C3-FENCE-DURABLE (b). record-native-terminal in its own process is killed
// (SIGKILL, as the desktop recorder's timeout or a crash would end it) after
// the terminal stage is durable and before its reply completes: its standard
// output is a full pipe nobody drains, so the reply blocks. No code of the
// child runs after the kill, so no fence can exist; a fresh owner of the
// store, even with the host drain confirmed, must still refuse as UNKNOWN.
func TestNativeTerminalCommandKilledBeforeReplyStaysUnknown(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	chat := filepath.Join(launch.Profile.Root, "chat")
	terminalStep := committedSteps(t, chat) + 1
	commit := filepath.Join(chat, fmt.Sprintf("chat-handoff-%04d.commit", terminalStep))
	raw, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	defer output.Close()
	chunk := bytes.Repeat([]byte{'x'}, 4096)
	for {
		if err := output.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := output.Write(chunk); err != nil {
			break
		}
	}
	if err := output.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, append([]string{"-test.run=^TestNativeTerminalCommandChild$", "--"}, terminalCommandArgs(launch)...)...)
	cmd.Env = []string{"FAROL_TEST_TERMINAL_CHILD=1", "FAROL_TEST_TERMINAL_CHILD_BUILD=" + BuildID}
	var diagnostics bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(raw), output, &diagnostics
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	durable := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if st, err := os.Lstat(commit); err == nil && st.Size() == 64 {
			durable = true
			break
		}
		select {
		case err := <-exited:
			t.Fatalf("child ended before the kill: %v, diagnostics %q", err, diagnostics.String())
		default:
		}
	}
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	err = <-exited
	if !durable {
		t.Fatalf("terminal stage never became durable; diagnostics %q", diagnostics.String())
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("child: %v", err)
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("child was not ended by the kill: %v, diagnostics %q", err, diagnostics.String())
	}
	if _, err := os.Lstat(filepath.Join(chat, "chat-handoff.unknown")); !os.IsNotExist(err) {
		t.Fatal("a fence marker exists although the child was killed before fencing:", err)
	}
	requireTerminalUnknown(t, launch, observation, terminalStep)
}

// B-C3-FENCE-DURABLE. The reply is delivered in time, but clearing the
// pending-delivery barrier fails (the Chat directory is made immutable during
// the reply, so neither the barrier's removal nor the fence marker's creation
// succeeds). The barrier stays, the record reports unknown, and a fresh owner
// of the store, even with the host drain confirmed, refuses as UNKNOWN.
func TestNativeTerminalDeliveryClearFailureStaysUnknown(t *testing.T) {
	launch, runtime := retirementFixture(t)
	observation := preparedTerminal(t, runtime)
	chat := filepath.Join(launch.Profile.Root, "chat")
	terminalStep := committedSteps(t, chat) + 1
	var st unix.Stat_t
	if err := unix.Lstat(chat, &st); err != nil {
		t.Fatal(err)
	}
	original := int(st.Flags)
	restore := func() {
		if err := unix.Chflags(chat, original); err != nil {
			t.Error("restore Chat directory flags:", err)
		}
	}
	t.Cleanup(restore)
	err := recordNativeTerminal(context.Background(), launch.Profile, observation, func(wire.CoreRetirementAcknowledged) error {
		if err := unix.Chflags(chat, original|unix.UF_IMMUTABLE); err != nil {
			t.Error("make Chat directory immutable:", err)
		}
		return nil
	})
	restore()
	if err == nil {
		t.Fatal("a failed barrier clear was reported as delivered")
	}
	if _, err := os.Lstat(filepath.Join(chat, "chat-handoff.pending")); err != nil {
		t.Fatal("the barrier was removed although its clear failed:", err)
	}
	requireTerminalUnknown(t, launch, observation, terminalStep)
}
