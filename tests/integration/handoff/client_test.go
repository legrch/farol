//go:build darwin || linux

package handoff_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// An ordinary connector lease lasts this long. The check of one create against
// it holds for the stand-in only: its executable is far smaller than a real one.
const lease = 15 * time.Second

func observe(t *testing.T, driver clientport.Provider, f *fixture, ref task.Reference) clientport.Observation {
	t.Helper()
	observed, err := driver.Observe(context.Background(), clientport.ObserveParams{
		Binding: f.selection.Binding,
		At:      ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	return observed
}

func create(t *testing.T, driver *codexclient.Client, f *fixture) task.Reference {
	t.Helper()
	receipt, err := driver.Dispatch(context.Background(), f.dispatch(task.Create, "create-1", "goal", task.Reference{}), keep)
	if err != nil || receipt.State != task.Known || receipt.Lifecycle != task.Running || !receipt.Reference.Complete(task.Codex) {
		t.Fatal(receipt, err)
	}
	return receipt.Reference
}

func TestNativeClientCreatesObservesSteersAndContinues(t *testing.T) {
	f := newFixture(t)
	driver, _ := f.client(t)
	ctx := context.Background()
	events := make(chan task.ExecutionEvent, 8)

	began := time.Now()
	created, err := driver.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: f.dispatch(task.Create, "create-1", "goal", task.Reference{}),
		Progress: keep,
		Record:   func(_ context.Context, event task.ExecutionEvent) error { events <- event; return nil },
	})
	took := time.Since(began)
	if err != nil || created.State != task.Known || created.Lifecycle != task.Running || !created.Reference.Complete(task.Codex) {
		t.Fatal(created, err)
	}
	info, err := os.Stat(f.selection.ExecutablePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("one create over the stand-in: its executable %d bytes, %s of a %s lease", info.Size(), took, lease)
	if took >= lease {
		t.Fatal("one create outlasted the lease: ", took)
	}
	ref := created.Reference
	if got := observe(t, driver, f, ref); got.Lifecycle != task.Running || got.Result != "" {
		t.Fatal(got)
	}

	steered, err := driver.Dispatch(ctx, f.dispatch(task.Message, "message-1", "correction", ref), keep)
	if err != nil || steered.State != task.Known || steered.Reference != ref {
		t.Fatal(steered, err)
	}
	f.server.finish(t, ref.ThreadID, "first answer")
	for _, kind := range []task.EventKind{task.ProviderStarted, task.ProviderTerminal} {
		select {
		case event := <-events:
			if event.Kind != kind || event.Reference != ref {
				t.Fatal(event)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no event", kind)
		}
	}
	if got := observe(t, driver, f, ref); got.Lifecycle != task.Completed || got.Result != "first answer" {
		t.Fatal(got)
	}

	continued, err := driver.Dispatch(ctx, f.dispatch(task.Continue, "continue-1", "next", ref), keep)
	if err != nil || continued.State != task.Known || continued.Reference.ThreadID != ref.ThreadID || continued.Reference.TurnID == ref.TurnID {
		t.Fatal(continued, err)
	}
	f.server.finish(t, ref.ThreadID, "second answer")
	if got := observe(t, driver, f, continued.Reference); got.Lifecycle != task.Completed || got.Result != "second answer" {
		t.Fatal(got)
	}

	if got, want := f.server.mutations(), (map[string]int{
		"thread/start":  1,
		"thread/resume": 1,
		"turn/start":    2,
		"turn/steer":    1,
	}); !maps.Equal(got, want) {
		t.Fatal(got)
	}
	turns := f.server.turns(ref.ThreadID)
	if len(turns) != 2 || !slices.Equal(turns[0].inputs, []string{"goal", "correction"}) || !slices.Equal(turns[1].inputs, []string{"next"}) {
		t.Fatal(turns)
	}
}

func TestAcceptedTurnOutlivesALostReplyAndTheEngine(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	f.server.drop("turn/start")
	lost, err := first.Dispatch(context.Background(), f.dispatch(task.Create, "create-1", "goal", task.Reference{}), keep)
	if err != nil || lost.State != task.Uncertain || lost.Reference.ThreadID == "" || lost.Reference.TurnID != "" {
		t.Fatal(lost, err)
	}
	stop(t, first)

	turns := f.server.turns(lost.Reference.ThreadID)
	if len(turns) != 1 || turns[0].status != "inProgress" {
		t.Fatal(turns)
	}
	f.server.finish(t, lost.Reference.ThreadID, "done without an engine")
	second, _ := f.client(t)
	got := observe(t, second, f, task.Reference{
		ThreadID: lost.Reference.ThreadID,
		TurnID:   turns[0].id,
	})
	if got.Lifecycle != task.Completed || got.Result != "done without an engine" {
		t.Fatal(got)
	}
	if got, want := f.server.mutations(), (map[string]int{
		"thread/start": 1,
		"turn/start":   1,
	}); !maps.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestScriptedEndsAreObserved(t *testing.T) {
	for name, end := range map[string]struct {
		script func(*appServer, *testing.T, string)
		want   task.Lifecycle
	}{
		"failed":      {(*appServer).fail, task.Failed},
		"interrupted": {(*appServer).interrupt, task.Interrupted},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			driver, _ := f.client(t)
			ref := create(t, driver, f)
			end.script(f.server, t, ref.ThreadID)
			if got := observe(t, driver, f, ref); got.Lifecycle != end.want {
				t.Fatal(got)
			}
		})
	}
}

func TestLostConnectionIsFinalForItsClient(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	ref := create(t, first, f)
	f.server.disconnect()
	if got, err := first.Observe(context.Background(), clientport.ObserveParams{
		Binding: f.selection.Binding,
		At:      ref,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(got, err)
	}
	// The first read may be the one that finds the loss: what follows it shows
	// that the client does not reconnect.
	if got, err := first.Observe(context.Background(), clientport.ObserveParams{
		Binding: f.selection.Binding,
		At:      ref,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(got, err)
	}
	receipt, err := first.Dispatch(context.Background(), f.dispatch(task.Message, "message-1", "correction", ref), keep)
	if err != nil || receipt.State != task.Rejected || f.server.mutations()["turn/steer"] != 0 {
		t.Fatal(receipt, err)
	}
	if n := f.server.connections(); n != 1 {
		t.Fatal("the lost client launched another proxy", n)
	}
	second, _ := f.client(t)
	if got := observe(t, second, f, ref); got.Lifecycle != task.Running {
		t.Fatal(got)
	}
}

func TestApprovalRequestStaysUnanswered(t *testing.T) {
	f := newFixture(t)
	driver, _ := f.client(t)
	ref := create(t, driver, f)
	f.server.askApproval(t, ref.ThreadID)
	// An answer would be written before the client reads the first read's reply,
	// so the server has it by the time it answers the second.
	for range 2 {
		if got := observe(t, driver, f, ref); got.Lifecycle != task.Running {
			t.Fatal(got)
		}
	}
	if n := f.server.answered(); n != 0 {
		t.Fatal("the client answered a consent request of another owner", n)
	}
}

func TestAccountChangeRefusesASteer(t *testing.T) {
	f := newFixture(t)
	driver, _ := f.client(t)
	ref := create(t, driver, f)
	arrived, release := f.server.hold("thread/read")
	answer := make(chan task.Receipt, 1)
	message := f.dispatch(task.Message, "message-1", "correction", ref)
	go func() {
		receipt, _ := driver.Dispatch(context.Background(), message, keep)
		answer <- receipt
	}()
	select {
	case <-arrived:
	case <-time.After(lease):
		t.Fatal("the steer never read its thread")
	}
	select {
	case receipt := <-answer:
		t.Fatal("answered while the reply was held", receipt)
	case <-time.After(50 * time.Millisecond):
	}
	f.server.changeAccount()
	release()
	if receipt := <-answer; receipt.State != task.Rejected || receipt.Code != "CODEX_SELECTION_CHANGED" {
		t.Fatal(receipt)
	}
	if n := f.server.mutations()["turn/steer"]; n != 0 {
		t.Fatal("steered across an account change", n)
	}
}

func TestInterruptIsAcknowledgedBeforeTheTurnEnds(t *testing.T) {
	f := newFixture(t)
	driver, _ := f.client(t)
	ref := create(t, driver, f)
	stopped, err := driver.Dispatch(context.Background(), f.dispatch(task.Cancel, "cancel-1", "", ref), keep)
	if err != nil || stopped.State != task.Known || !stopped.CancelRequested || stopped.Lifecycle != task.Running || stopped.Reference != ref {
		t.Fatal(stopped, err)
	}
	if got := observe(t, driver, f, ref); got.Lifecycle != task.Running {
		t.Fatal(got)
	}
	// It may still finish first.
	f.server.finish(t, ref.ThreadID, "finished first")
	if got := observe(t, driver, f, ref); got.Lifecycle != task.Completed {
		t.Fatal(got)
	}
	if n := f.server.mutations()["turn/interrupt"]; n != 1 {
		t.Fatal("interrupts sent", n)
	}
}

func TestOneCreateReadsTheExecutableTwiceAndNothingAfterReadsIt(t *testing.T) {
	f := newFixture(t)
	f.install(t)
	driver, native := f.client(t)
	ctx := context.Background()
	events := make(chan task.ExecutionEvent, 8)
	created, err := driver.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: f.dispatch(task.Create, "create-1", "goal", task.Reference{}),
		Progress: keep,
		Record:   func(_ context.Context, event task.ExecutionEvent) error { events <- event; return nil },
	})
	if err != nil || created.State != task.Known {
		t.Fatal(created, err)
	}
	// Once by the grant, which had read nothing yet, and once before the start:
	// the client's own checks rest on what the grant read.
	if n := native.Reads(); n != 2 {
		t.Fatal("one create read the executable", n)
	}
	f.server.finish(t, created.Reference.ThreadID, "answer")
	for range 2 {
		select {
		case <-events:
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
	}
	observe(t, driver, f, created.Reference)
	continued, err := driver.Dispatch(ctx, f.dispatch(task.Continue, "continue-1", "next", created.Reference), keep)
	if err != nil || continued.State != task.Known {
		t.Fatal(continued, err)
	}
	if n := native.Reads(); n != 2 {
		t.Fatal("an event or a later step read the executable", n)
	}

	// Another file of the same size takes the name while the proxy runs.
	data, err := os.ReadFile(f.selection.ExecutablePath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] = 1
	if err := os.WriteFile(f.selection.ExecutablePath+".new", data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.selection.ExecutablePath+".new", f.selection.ExecutablePath); err != nil {
		t.Fatal(err)
	}
	steered, err := driver.Dispatch(ctx, f.dispatch(task.Message, "message-1", "correction", continued.Reference), keep)
	if err != nil || steered.State != task.Rejected || f.server.mutations()["turn/steer"] != 0 {
		t.Fatal("steered after the executable was replaced", steered, err)
	}
}

// An engine that dies closes its ends of the streams and signals nothing.
func TestProxyLeavesWhenItsEngineIsGone(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), lease)
	defer cancel()
	orphan := exec.CommandContext(ctx, f.selection.ExecutablePath, "app-server", "proxy", "--sock", f.selection.SocketPath)
	// The proxy makes a folder under HOME, never the one of whoever runs the test.
	orphan.Dir, orphan.Env = f.selection.ScratchRoot, []string{"HOME=" + f.selection.ScratchRoot}
	stdin, err := orphan.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := orphan.Start(); err != nil {
		t.Fatal(err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := orphan.Wait(); err != nil {
		t.Fatal("the proxy stayed or failed: ", err)
	}
	if _, err := os.Stat(filepath.Join(f.selection.ScratchRoot, ".codex", "tmp", "arg0")); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	other := exec.CommandContext(ctx, f.selection.ExecutablePath, "app-server", "--sock", f.selection.SocketPath)
	if err := other.Run(); !errors.As(err, &exit) || exit.ExitCode() != 64 {
		t.Fatal("accepted another command line: ", err)
	}
}

// The last check of the caller may wait, and the server is replaced meanwhile
// while the connections to the former one stay open: nothing is written on them.
func TestAServerReplacedDuringTheLastCheckGetsNothing(t *testing.T) {
	f := newFixture(t)
	selected := func() {
		f.selection.Server = boundaryclient.ServerOf(f.selection.SocketPath)
		f.followup.Selection, f.interrupt.Selection, f.message.Selection = f.selection, f.selection, f.selection
	}
	selected()
	former, _ := f.client(t)
	ref := create(t, former, f)
	arrived, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.stall = func(intent task.Intent) {
		if intent.Action == task.Message {
			once.Do(func() { close(arrived); <-release })
		}
	}
	open := f.server.peers()
	answer := make(chan task.Receipt, 1)
	// A handed off task has no parent, and is told that nothing was sent.
	message := f.dispatch(task.Message, "message-1", "correction", ref)
	message.Intent.Parent = task.Parent{}
	go func() {
		receipt, _ := former.Dispatch(context.Background(), message, keep)
		answer <- receipt
	}()
	select {
	case <-arrived:
	case <-time.After(lease):
		t.Fatal("the steer never reached its last check")
	}
	f.server.replace(t, f.selection.SocketPath)
	if len(open) == 0 || f.server.left(open) {
		t.Fatal("no connection to the former server stays open")
	}
	close(release)
	receipt := <-answer
	// Both servers count what reaches them in one place.
	if n := f.server.mutations()["turn/steer"]; receipt.State != task.Rejected || receipt.Code != task.NotSent || n != 0 {
		t.Fatal(receipt, n)
	}
	selected()
	next, _ := f.client(t)
	steered, err := next.Dispatch(context.Background(), f.dispatch(task.Message, "message-2", "another correction", ref), keep)
	if err != nil || steered.State != task.Known || f.server.mutations()["turn/steer"] != 1 {
		t.Fatal(steered, err, f.server.mutations())
	}
}
