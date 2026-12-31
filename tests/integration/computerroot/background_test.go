//go:build unix

package computerroot_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	native "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The engine normally serves this entry point. The test binary runs the same
// watchdog, with a disposable child and no app or provider.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == native.WatchdogCommand {
		if _, err := os.Stat("stall"); err == nil {
			os.Exit(stalledWatchdog())
		}
		os.Exit(native.Watchdog(nil))
	}
	os.Exit(m.Run())
}

// The double consumes the start order, never sends ready and records EOF on
// the exact inherited socket. It never launches a child.
func stalledWatchdog() int {
	channel := os.NewFile(3, "watchdog")
	defer channel.Close()
	decoder := json.NewDecoder(channel)
	var frame struct{ Type, ID string }
	if decoder.Decode(&frame) != nil || frame.Type == "" {
		return 1
	}
	if json.NewEncoder(channel).Encode(map[string]string{"type": "prepared", "id": frame.ID}) != nil {
		return 2
	}
	if decoder.Decode(&frame) != nil || frame.Type != "start" || os.WriteFile("started", nil, 0600) != nil {
		return 3
	}
	if decoder.Decode(&frame) != io.EOF || os.WriteFile("closed", nil, 0600) != nil {
		return 4
	}
	return 0
}

func fullSession(t *testing.T) (*computerConnector, *connectorJournalFixture, *connectorProcessJournalDouble, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, j, _, in := connectorProcessFixture(t)
	connectorClose(t, s)
	access.clock.now = time.Now().Truncate(time.Millisecond)
	a := &access.approval
	a.Workspaces, a.ExcludedPaths = nil, nil
	a.Commands, a.Network, a.Capabilities = authority.FullCommands, authority.ApprovedNetwork, []authority.Capability{authority.Shell}
	a.ExpiresAt = access.clock.Now().Add(time.Hour)
	access.PutApproval(*a)
	s.root.known().Approval = a.Clone()
	in.RuntimeId = "full"
	connectorOpen(t, s, "full-open", in)
	return s, access, j, in
}

func TestConfiguredSessionOwnsOnlyItsCommands(t *testing.T) {
	s, access, j, in := fullSession(t)
	slot := s.SlotPort(connectorSlotHandle(t, s))
	id := slot.ConnectionID()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	home := t.TempDir()
	original := processsvc.For(s.Runs(), slot, fullSelection(t, s, access, home))
	out, err := original.ForStart(confirmedStart).Start(ctx, fullStart(home))
	if err != nil {
		t.Fatal(err)
	}
	handle := out.Handle
	done := processCollectionDone(s, "job")
	connectorClose(t, s)
	in.RuntimeId = "resume"
	connectorOpen(t, s, "resume", in)
	if id == "" || id != s.SlotPort(connectorSlotHandle(t, s)).ConnectionID() {
		t.Fatal("lost configuration across reconnect")
	}
	connectorClose(t, s)
	in.RuntimeId, in.ConnectorGeneration = "replacement", "9007199254740994"
	connectorOpen(t, s, "replacement", in)
	replacement := s.SlotPort(connectorSlotHandle(t, s))
	if id == replacement.ConnectionID() || j.reserves != 1 {
		t.Fatal("configuration replacement kept the old connection")
	}
	on := processsvc.For(s.Runs(), replacement, nil)
	if list, err := on.List(ctx, processsvc.ListQuery{}); err != nil || len(list.Jobs) != 0 {
		t.Fatal("foreign list", list, err)
	}
	if _, err := on.Read(ctx, processsvc.ReadQuery{OperationID: "job", Handle: handle}); err == nil || err.Error() != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal("foreign read", err)
	}
	if _, err := on.Input(ctx, processsvc.InputCommand{OperationID: "job", InputOperationID: "write", Handle: handle, Text: "foreign"}); err == nil {
		t.Fatal("foreign input")
	}
	if _, err := on.Cancel(ctx, processsvc.CancelCommand{OperationID: "job", CancelOperationID: "stop", Handle: handle}); err == nil {
		t.Fatal("foreign cancellation")
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("replacement did not stop old command")
	}
}

// fullStart is the one full command of these tests.
func fullStart(cwd string) processsvc.StartCommand {
	return processsvc.StartCommand{OperationID: "job", CallID: "start", Full: true,
		Input: process.ShellInput{Command: "exec /bin/cat", RelativeCwd: cwd, KeepStdinOpen: true}}
}

// confirmedStart is an execution nothing has crossed.
func confirmedStart(context.Context) error { return nil }

func fullSelection(t *testing.T, s *computerConnector, access *connectorJournalFixture, home string) computercapability.ShellSelection {
	t.Helper()
	return func(ctx context.Context, lease capability.Execution, _ process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		var snapshot port.AccessSnapshot
		err := lease.WithSnapshot(ctx, lease.Binding().ParticipantID, func(v port.AccessSnapshot) error { snapshot = v; return nil })
		if err != nil {
			return nil, nil, err
		}
		launch, err := native.Full(s.Lifetime, access.clock, snapshot, process.ShellInput{Command: "exec /bin/cat", KeepStdinOpen: true}, home, "/bin/bash", []string{"HOME=" + home, "PATH=/bin:/usr/bin"})
		return launch, nil, err
	}
}

func TestFullSessionKeepsNativeCommandAcrossCleanClose(t *testing.T) {
	s, access, j, in := fullSession(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first := s.SlotPort(connectorSlotHandle(t, s))
	home := t.TempDir()
	original := processsvc.For(s.Runs(), first, fullSelection(t, s, access, home))
	out, err := original.ForStart(confirmedStart).Start(ctx, fullStart(home))
	if err != nil {
		t.Fatal("start", err)
	}
	done := processCollectionDone(s, "job")
	connectorClose(t, s)
	if _, err := original.List(ctx, processsvc.ListQuery{}); err == nil {
		t.Fatal("withdrawn slot disclosed commands")
	}
	// Let the native 100 ms authority watcher run with no transport.
	select {
	case <-done:
		t.Fatal("clean close stopped command")
	case <-time.After(300 * time.Millisecond):
	}
	in.RuntimeId = "resume"
	connectorOpen(t, s, "resume", in)
	next := s.SlotPort(connectorSlotHandle(t, s))
	on := processsvc.For(s.Runs(), next, nil)
	handle := out.Handle
	list, err := on.List(ctx, processsvc.ListQuery{})
	if err != nil || len(list.Jobs) != 1 || list.Jobs[0].Handle != handle || list.Jobs[0].State != process.Running || first.Execution().ParticipantID != next.Execution().ParticipantID || j.scope.ConnectionID != next.ConnectionID() {
		t.Fatal("resume", list, err)
	}
	if _, err := on.Input(ctx, processsvc.InputCommand{OperationID: "job", Handle: handle, InputOperationID: "write", Text: "hello\n"}); err != nil {
		t.Fatal("input", err)
	}
	for {
		result, err := on.Read(ctx, processsvc.ReadQuery{OperationID: "job", Handle: handle})
		if err != nil {
			t.Fatal("read", err)
		}
		if string(result.Reading.Observation.Stdout) == "hello\n" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("no echo")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := on.Cancel(ctx, processsvc.CancelCommand{OperationID: "job", Handle: handle, CancelOperationID: "stop"}); err != nil {
		t.Fatal("cancel", err)
	}
	awaitProcessCollectionDone(t, done)
	if j.reserves != 1 {
		t.Fatal("command repeated")
	}
}

func TestDrainInterruptsWatchdogAfterStart(t *testing.T) {
	s, access, j, _ := fullSession(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "stall"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	on := processsvc.For(s.Runs(), s.SlotPort(connectorSlotHandle(t, s)), fullSelection(t, s, access, home))
	result := make(chan error, 1)
	go func() {
		_, err := on.ForStart(confirmedStart).Start(ctx, fullStart(home))
		result <- err
	}()
	await := func(marker string) {
		t.Helper()
		for {
			if _, err := os.Stat(filepath.Join(home, marker)); err == nil {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("no watchdog event", marker)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	await("started")
	if _, err := s.Runs().Drain(ctx, processsvc.DrainCommand{}); err == nil || ctx.Err() != nil {
		t.Fatal("drain failed to fence promptly", err)
	}
	if err := <-result; err == nil || err.Error() != "PROCESS_OUTCOME_UNKNOWN" || j.reserves != 1 {
		t.Fatal("lost start", err, j.reserves)
	}
	await("closed")
}
