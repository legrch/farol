//go:build darwin || linux

package retirement_test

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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
)

// terminalCommandArgs are the host recorder's exact arguments for launch.
func terminalCommandArgs(launch role.Launch) []string {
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
func runTerminalCommand(t *testing.T, launch role.Launch, observation wire.CoreTerminalObservation, out string, drainAfter time.Duration) terminalCommandResult {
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
func runTerminalHost(t *testing.T, launch role.Launch, observation wire.CoreTerminalObservation, out string, drainAfter time.Duration, echo terminalEcho) terminalCommandResult {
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
	dependencies := container.ChatInspection(boot.BuildID)
	dependencies.Confirmation = func() (inspectioncommand.Confirmation, error) {
		var ends [2]int
		if err := syscall.Pipe(ends[:]); err != nil {
			return nil, err
		}
		claimed <- os.NewFile(uintptr(ends[1]), "terminal-confirmation-host")
		return pipe.Claim(ends[0], "terminal-confirmation")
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
	before := role.Descriptors()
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
	role.SameDescriptors(t, before, role.Descriptors(), outputFD)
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
func terminalHead(t *testing.T, launch role.Launch, generation string) *handoff.Head {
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
	store, err := handoffrepo.New(context.Background(), handoffrepo.RootsOf(launch.Profile, chat))
	if err != nil {
		t.Fatal(err)
	}
	head, err := store.Load(context.Background())
	if closeErr := store.Close(); err != nil || closeErr != nil || head == nil || head.Record == nil {
		t.Fatal(err, closeErr)
	}
	b := head.Record.Publication.Binding
	if !head.EmptyRetirementChain || b.ProfileID != launch.Profile.ProfileID || b.BackendGeneration != generation || b.ParentRoot != handoffrepo.RootsOf(launch.Profile, chat).Parent.Identity || b.ChatRoot != handoffrepo.RootsOf(launch.Profile, chat).Chat.Identity {
		t.Fatal("terminal chain or roots changed")
	}
	return head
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
			launch, observation := closed(t)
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
				terminal := head.Record.Terminal
				if head.Record.Stage != handoff.Terminated || terminal == nil || terminal.ExitCode == nil || *terminal.ExitCode != 0 || terminal.Signal != "" || terminal.StopMode != handoff.GracefulStop || terminal.Kind != handoff.NormalExit || hex.EncodeToString(terminal.KnownACKDigest[:]) != exact.AckDigest {
					t.Fatal("terminal record not durable as observed", head.Record.Stage)
				}
				replay := runTerminalCommand(t, launch, exact, "pipe", 0)
				if replay.code != 1 || replay.stdout != "" || replay.diagnostics != refused {
					t.Fatalf("replay: exit %d, stdout %q, diagnostics %q", replay.code, replay.stdout, replay.diagnostics)
				}
				if again := terminalHead(t, launch, exact.BackendGeneration); again.Digest != head.Digest {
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
				_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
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
// App.Run over the process's own standard streams, as apps/engine/cmd/farol calls it.
func TestNativeTerminalCommandChild(t *testing.T) {
	if os.Getenv("FAROL_TEST_TERMINAL_CHILD") != "1" {
		t.Skip("Only the vanished-host terminal parent launches this helper")
	}
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		os.Exit(2)
	}
	boot.BuildID = os.Getenv("FAROL_TEST_TERMINAL_CHILD_BUILD")
	stop := os.Getenv("FAROL_TEST_TERMINAL_CHILD_STOP")
	if stop == "" {
		os.Exit(runEngine(os.Args[separator+1:], os.Stdin, os.Stdout, os.Stderr))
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

func (stoppingRecorder) ObserveTerminal(context.Context, handoff.Terminal, func(context.Context) error) error {
	terminalEntered()
	return chathandoff.Refused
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
	dependencies := container.ChatInspection(boot.BuildID)
	switch stop {
	case "before-attempt":
		service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Stores: recoverynative.Stores{}, Recorders: stoppingRecorders{}, BuildID: boot.BuildID, Now: time.Now})
		dependencies.Bind(service)
	case "before-reply":
		record := dependencies.Record
		dependencies.Record = func(ctx context.Context, cmd chatinspection.RecordCommand, _ func(domainrecovery.Acknowledgement) error) (*chatinspection.RecordResult, error) {
			return record(ctx, cmd, func(domainrecovery.Acknowledgement) error { terminalEntered(); return io.ErrClosedPipe })
		}
	case "before-commit":
		dependencies.Confirmation = func() (inspectioncommand.Confirmation, error) {
			pipe, err := pipe.Claim(3, "terminal-confirmation")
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

func startTerminalProcess(t *testing.T, launch role.Launch, observation wire.CoreTerminalObservation, stop string, inherit, vanished bool) *terminalProcess {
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
	p.command.Env = []string{"FAROL_TEST_TERMINAL_CHILD=1", "FAROL_TEST_TERMINAL_CHILD_BUILD=" + boot.BuildID, "FAROL_TEST_TERMINAL_CHILD_STOP=" + stop}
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
func requireHandoffNames(t *testing.T, launch role.Launch, pairs int, extra string) {
	t.Helper()
	want := append([]string{"chat-handoff.claim"}, strings.Fields(extra)...)
	for index := 1; index <= pairs; index++ {
		want = append(want, fmt.Sprintf("chat-handoff-%04d.attempt", index), fmt.Sprintf("chat-handoff-%04d.commit", index))
	}
	got := role.Handoff(t, launch)
	slices.Sort(want)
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
			launch, observation := closed(t)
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
				if err := role.Start(t, role.Next(launch, "2"), "generation-2").Close(); err != nil {
					t.Fatal(err)
				}
				// One recorded exit admits one successor.
				_ = role.Refused(t, role.Next(launch, "3"), "generation-3")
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
	launch, observation := closed(t)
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
			launch, observation := closed(t)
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
	launch, observation := closed(t)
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
	_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
}

// requireTerminalUnknown checks the durable attempt, the read-only claim and
// the next lifetime. No caller may reuse an unconfirmed terminal.
func requireTerminalUnknown(t *testing.T, launch role.Launch, observation wire.CoreTerminalObservation, terminalStep int) {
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
	roots := handoffrepo.RootsOf(launch.Profile, root)
	binding := handoff.Binding{ProfileID: launch.Profile.ProfileID, BackendGeneration: observation.BackendGeneration, BuildID: boot.BuildID, HostLifetimeID: observation.HostLifetimeId, ChildLaunchID: observation.ChildLaunchId, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
	lease, err := handoffrepo.AcquireAcknowledgedInspection(context.Background(), roots, binding, observation.HandoffId)
	if lease != nil {
		t.Error("an unconfirmed terminal was admitted as an acknowledged head")
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if err := qualified.Close(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(err, handoffrepo.Unknown) {
		t.Error("reading the prefix of an unconfirmed terminal was not UNKNOWN:", err)
	}
	if err := role.Refused(t, role.Next(launch, "2"), "generation-2"); !errors.Is(err, handoffrepo.Unknown) {
		t.Error("next lifetime refusal was not UNKNOWN:", err)
	}
}

// creationRefusal makes every create directly in dir fail, as ENOSPC would,
// until restore. macOS sets the owner's immutable flag; Linux lets only root set
// one, so the write permission is withdrawn there.
func creationRefusal(dir string) (refuse, restore func() error) {
	if runtime.GOOS == "darwin" {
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
			launch, observation := closed(t)
			refuse, allow := creationRefusal(filepath.Join(launch.Profile.Root, "chat"))
			restore := func() {
				if err := allow(); err != nil {
					t.Error("restore the Chat directory:", err)
				}
			}
			t.Cleanup(restore)
			replied := false
			err := role.Record(context.Background(), launch, observation, func(wire.CoreRetirementAcknowledged) error {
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

// runEngine runs one application over these arguments and streams, as
// apps/engine/cmd/farol does.
func runEngine(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	app, err := boot.New()
	if err != nil {
		app = new(boot.App)
	}
	return app.Run(args, in, out, diagnostics)
}
