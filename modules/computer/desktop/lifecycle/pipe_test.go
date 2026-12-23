package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"

	"github.com/legrch/farol/modules/computer/app/services/fence"
	app "github.com/legrch/farol/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/modules/computer/app/services/receipt"
	execution "github.com/legrch/farol/modules/computer/domain/fence"
	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	markers "github.com/legrch/farol/modules/computer/infra/repos/lifecycle"
	files "github.com/legrch/farol/modules/computer/infra/repos/receipt"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

const operation = "00000000-0000-4000-8000-000000000001"

// pipe is the desktop's side of one composed launch root.
func (p *product) pipe(t *testing.T) (*Pipe, func(name string, body any) (string, string)) {
	t.Helper()
	receipts, err := files.Open(p.root)
	if err != nil {
		t.Fatal(err)
	}
	pipe := NewPipe(p.lifetime, p.fence, receipt.New(receipts))
	methods := pipe.Methods()
	reads := map[string]bool{"computer.launch.wait": true, "computer.launch.observe": true}
	return pipe, func(name string, body any) (string, string) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := desktop.Request{RequestID: "request", Body: raw}
		if !reads[name] {
			request.OperationID = "operation-desktop"
		}
		out, err := methods[name].Handle(ctx, request)
		if err != nil || out == nil {
			t.Fatal(name, err)
		}
		return strings.TrimSpace(out.Status + " " + out.Code), string(out.Data)
	}
}

func TestTheDesktopPreparesStopsAndProves(t *testing.T) {
	p := compose(t)
	_, ask := p.pipe(t)
	want := func(name string, body any, status, data string) {
		t.Helper()
		got, said := ask(name, body)
		if got != status || !strings.Contains(said, data) {
			t.Fatal(name, got, said)
		}
	}
	want("computer.launch.observe", struct{}{}, "ok", `"stopRevision":"0","stopping":false,"unconfirmed":false,"interrupted":false}`)
	want("computer.launch.wait", struct{}{}, "refused COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED", "")
	want("computer.launch.prepare", sent(t, ask, a), "ok", "{}")
	member := p.connect()
	expect(t, member.join(t, a), "ok")
	want("computer.launch.stop", struct{}{}, "ok", `"stopRevision":"1"}`)
	want("computer.launch.observe", struct{}{}, "ok", `"stopRevision":"1","stopping":true,"unconfirmed":true,"interrupted":false}`)
	expect(t, member.leave(t, false), "ok")
	want("computer.launch.wait", struct{}{}, "ok", "{}")
	// A wait proves nothing for good: the tunnel may still be running.
	want("computer.launch.observe", struct{}{}, "ok", `"stopping":true,"unconfirmed":true,"interrupted":false}`)
	want("computer.launch.confirm", sent(t, ask, ""), "ok", "{}")
	_, said := ask("computer.launch.observe", struct{}{})
	if !strings.Contains(said, `"unconfirmed":false`) || !strings.Contains(said, `"stopRevision":"1","preparationRevision":"1"`) {
		t.Fatal(said)
	}
}

// What waits for the members to leave is not served in the way of the other
// calls.
func TestWhatWaitsForTheMembersIsServedBesideOtherCalls(t *testing.T) {
	p := compose(t)
	pipe, _ := p.pipe(t)
	for name, method := range pipe.Methods() {
		beside := name == "computer.launch.prepare" || name == "computer.launch.wait" || name == "computer.launch.confirm"
		if method.Concurrent != beside {
			t.Fatal(name, method.Concurrent)
		}
	}
}

func TestAMalformedDesktopCallChangesNothing(t *testing.T) {
	p := compose(t)
	pipe, _ := p.pipe(t)
	for name, method := range pipe.Methods() {
		for _, request := range []desktop.Request{
			{RequestID: "request", OperationID: "operation-desktop", Body: []byte(`{"extra":true}`)},
			// An effect without its operation, a read with one.
			{RequestID: "request", OperationID: map[bool]string{true: "operation-desktop"}[name == "computer.launch.wait" || name == "computer.launch.observe"], Body: []byte("{}")},
		} {
			out, err := method.Handle(ctx, request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, out, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(p.root, "mcp-lifecycle")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused call changed the root", err)
	}
}

func TestADrainIsHeldUntilItIsReleasedOrTheDesktopGoes(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	member := p.connect()
	expect(t, member.join(t, a), "ok")
	pipe, ask := p.pipe(t)
	drain := func(want string) {
		t.Helper()
		got, _ := ask("computer.launch.drain", struct{}{})
		expect(t, got, want)
	}
	release := func() {
		t.Helper()
		got, _ := ask("computer.launch.release", struct{}{})
		expect(t, got, "ok")
	}
	// Under an effect nothing is drained.
	done := member.hold(t)
	drain("refused EXECUTION_FENCE_ACTIVE_COMPUTER_WORK")
	expect(t, done(), "ok")

	drain("ok")
	drain("refused EXECUTION_FENCE_ACTIVE_COMPUTER_WORK")
	expect(t, member.write(t), "refused COMPUTER_SUMMARY_PHASE_ACTIVE")
	release()
	release()
	expect(t, member.write(t), "ok")

	drain("ok")
	if err := pipe.Close(); err != nil {
		t.Fatal(err)
	}
	expect(t, member.write(t), "ok")
	if err := p.raise(); err != nil {
		t.Fatal("the drain outlived the desktop", err)
	}
	drain("unavailable COMPUTER_MCP_LIFECYCLE_UNAVAILABLE")
}

// sent is what a desktop sends back of the state it last read, with the
// digest of a preparation.
func sent(t *testing.T, ask func(string, any) (string, string), digest string) map[string]string {
	t.Helper()
	_, said := ask("computer.launch.observe", struct{}{})
	var state wire.ComputerLaunchState
	if err := json.Unmarshal([]byte(said), &state); err != nil {
		t.Fatal(err, said)
	}
	body := map[string]string{"lifecycleId": state.LifecycleId, "stopRevision": state.StopRevision}
	if digest != "" {
		body["digest"] = digest
	}
	return body
}

// late holds a preparation or a confirmation at its start, as a goroutine that
// has not run yet does.
type late struct {
	*app.Service
	held         string
	reached, let chan struct{}
	once         sync.Once
}

func (l *late) release() { l.once.Do(func() { close(l.let) }) }

func (l *late) hold(name string) {
	if l.held == name {
		close(l.reached)
		<-l.let
	}
}

func (l *late) Prepare(c context.Context, cmd app.PrepareCommand) (*app.PrepareResult, error) {
	l.hold("prepare")
	return l.Service.Prepare(c, cmd)
}

func (l *late) Confirm(c context.Context, cmd app.ConfirmCommand) (*app.ConfirmResult, error) {
	l.hold("confirm")
	return l.Service.Confirm(c, cmd)
}

// over serves a desktop pipe behind the transport. send writes one call and
// answers where its outcome arrives.
func over(t *testing.T, pipe *Pipe) (send func(method string, body any) <-chan wire.Outcome) {
	t.Helper()
	server, err := desktop.New(desktop.Config{BuildID: "build", ProfileID: "profile", Generation: "backend", Methods: pipe.Methods()})
	if err != nil {
		t.Fatal(err)
	}
	requests, write := io.Pipe()
	read, responses := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, requests, responses) }()
	var mu sync.Mutex
	waiting := map[string]chan wire.Outcome{}
	go func() {
		for {
			frame, err := ipc.ReadFrame(read)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(frame, &response) != nil || response.Result == nil || response.Id == nil {
				continue
			}
			mu.Lock()
			waiting[*response.Id] <- *response.Result
			mu.Unlock()
		}
	}()
	// Written beside the test, so that a server that reads nothing fails it
	// instead of holding it.
	frames := make(chan []byte, 16)
	go func() {
		for frame := range frames {
			_ = ipc.WriteFrame(write, frame)
		}
	}()
	t.Cleanup(func() {
		close(frames)
		_ = write.Close()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	sequence := 0
	send = func(method string, body any) <-chan wire.Outcome {
		t.Helper()
		sequence++
		id := "desktop-call:d0000000-0000-4000-8000-000000000001:" + strconv.Itoa(sequence)
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		params := wire.Call{Body: raw}
		if method != "core.handshake" {
			params.Context = &wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
		}
		if wire.RequiresOperationID(method) {
			id := "operation-desktop"
			params.OperationId = &id
		}
		frame, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: params})
		if err != nil {
			t.Fatal(err)
		}
		answered := make(chan wire.Outcome, 1)
		mu.Lock()
		waiting[id] = answered
		mu.Unlock()
		frames <- frame
		return answered
	}
	hello := <-send("core.handshake", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, BuildId: "build", ProfileId: "profile"})
	expect(t, hello.Status, "ok")
	return send
}

// said is one outcome as these tests write it.
func said(t *testing.T, answered <-chan wire.Outcome) string {
	t.Helper()
	select {
	case out := <-answered:
		if out.Code == nil {
			return out.Status
		}
		return out.Status + " " + *out.Code
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
		return ""
	}
}

// The order of a preparation and a confirmation against the Stops is the
// revision they carry, whenever they are served.
func TestAStopSentAfterAPreparationOrAConfirmationWinsOverIt(t *testing.T) {
	ordered := func(t *testing.T, held string) (*product, *late, func(string, any) <-chan wire.Outcome) {
		p := compose(t)
		p.prepare(t, a)
		custody := &late{p.lifetime, held, make(chan struct{}), make(chan struct{}), sync.Once{}}
		send := over(t, NewPipe(custody, p.fence, nil))
		t.Cleanup(custody.release)
		return p, custody, send
	}
	revision := func(t *testing.T, p *product, digest string) map[string]string {
		seen := p.seen(t)
		body := map[string]string{"lifecycleId": seen.Lifetime, "stopRevision": strconv.Itoa(seen.Stop)}
		if digest != "" {
			body["digest"] = digest
		}
		return body
	}
	t.Run("a preparation that starts after a later Stop", func(t *testing.T) {
		p, custody, send := ordered(t, "prepare")
		prepared := send("computer.launch.prepare", revision(t, p, b))
		<-custody.reached
		expect(t, said(t, send("computer.launch.stop", struct{}{})), "ok")
		custody.release()
		expect(t, said(t, prepared), "refused COMPUTER_MCP_PREPARATION_STOPPED")
		member := p.connect()
		expect(t, member.join(t, b), "refused COMPUTER_MCP_LIFECYCLE_UNPREPARED")
	})
	t.Run("a confirmation delayed behind a second Stop", func(t *testing.T) {
		p, custody, send := ordered(t, "confirm")
		expect(t, said(t, send("computer.launch.stop", struct{}{})), "ok")
		confirmed := send("computer.launch.confirm", revision(t, p, ""))
		<-custody.reached
		expect(t, said(t, send("computer.launch.stop", struct{}{})), "ok")
		custody.release()
		expect(t, said(t, confirmed), "refused COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED")
		if proof, err := p.lifetime.Proof(ctx, app.ProofQuery{}); err != nil || proof.Proof != nil {
			t.Fatal("a newer Stop was acknowledged", proof, err)
		}
	})
	t.Run("a Stop is answered while a preparation waits for a member", func(t *testing.T) {
		p, _, send := ordered(t, "")
		member := p.connect()
		expect(t, member.join(t, a), "ok")
		prepared := send("computer.launch.prepare", revision(t, p, b))
		// The preparation is waiting for the lifetime by now.
		time.Sleep(60 * time.Millisecond)
		expect(t, said(t, send("computer.launch.stop", struct{}{})), "ok")
		select {
		case out := <-prepared:
			t.Fatal("the preparation did not wait for the member", out)
		default:
		}
		expect(t, member.leave(t, false), "ok")
		expect(t, said(t, prepared), "refused COMPUTER_MCP_PREPARATION_STOPPED")
	})
}

// A phase that stands refuses the drain with its own code.
func TestADrainIsRefusedUnderAPhase(t *testing.T) {
	p := compose(t)
	if err := p.raise(); err != nil {
		t.Fatal(err)
	}
	_, ask := p.pipe(t)
	got, _ := ask("computer.launch.drain", struct{}{})
	expect(t, got, "refused "+execution.ErrActive.Code())
}

func TestTheDesktopClearsTheReceipt(t *testing.T) {
	p := compose(t)
	_, ask := p.pipe(t)
	name := filepath.Join(p.root, "connector-verification-receipt.json")
	write := func() {
		t.Helper()
		if err := os.WriteFile(name, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gone := func() {
		t.Helper()
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the receipt stayed", err)
		}
	}
	write()
	got, _ := ask("computer.receipt.clear", struct{}{})
	expect(t, got, "ok")
	gone()
	cleanup := map[string]string{"parentOperationId": operation, "effectId": operation}
	got, said := ask("computer.receipt.confirm", cleanup)
	expect(t, got, "ok")
	if !strings.Contains(said, `"readback":"verified-absent"`) || !strings.Contains(said, operation) {
		t.Fatal(said)
	}
	got, _ = ask("computer.receipt.confirm", map[string]string{"parentOperationId": "parent", "effectId": operation})
	expect(t, got, "refused CONNECTOR_VERIFICATION_CLEANUP_INVALID")
	// A receipt that cannot be read stays.
	write()
	got, _ = ask("computer.receipt.confirm", cleanup)
	expect(t, got, "refused CONNECTOR_VERIFICATION_RECEIPT_INVALID")
}

// A fresh start of the core is past the Stop an earlier owner left; any other
// start leaves it standing.
func TestAFreshStartPassesAnInheritedStop(t *testing.T) {
	earlier := compose(t)
	earlier.prepare(t, a)
	earlier.stop(t)
	repo, err := markers.New(earlier.root)
	if err != nil {
		t.Fatal(err)
	}
	lifetime, err := app.New(repo, fence.Borrow(earlier.fence))
	if err != nil {
		t.Fatal(err)
	}
	p := &product{earlier.root, lifetime, earlier.fence}
	pipe, ask := p.pipe(t)
	unconfirmed := func() bool {
		t.Helper()
		_, said := ask("computer.launch.observe", struct{}{})
		return strings.Contains(said, `"unconfirmed":true`)
	}
	started := 0
	start := func(context.Context) error { started++; return nil }
	if err := pipe.Begin(ctx, Earlier{}, start); err != nil || !unconfirmed() {
		t.Fatal("an ordinary start passed the Stop", err)
	}
	held := func(context.Context) error {
		if _, err := lifetime.Join(ctx, app.JoinCommand{Digest: a}); !errors.Is(err, domain.ErrMember) {
			t.Fatal("a member was not kept out of the start", err)
		}
		return errDisk
	}
	if err := pipe.Begin(ctx, Earlier{Fresh: true}, held); !errors.Is(err, errDisk) || !unconfirmed() {
		t.Fatal("a failed start passed the Stop", err)
	}
	if err := pipe.Begin(ctx, Earlier{Fresh: true}, start); err != nil || unconfirmed() {
		t.Fatal("a fresh start left the Stop unconfirmed", err)
	}
	// A launch without a state directory has no root to pass anything in.
	if err := (*Pipe)(nil).Begin(ctx, Earlier{Fresh: true, Drained: true}, start); err != nil || started != 3 {
		t.Fatal(started, err)
	}
}

// The successor of a run whose drain its start has proven is past that run's
// Stop. One that failed to start, or that finds a member alive, is not.
func TestTheSuccessorOfADrainedRunPassesItsStop(t *testing.T) {
	earlier := compose(t)
	earlier.prepare(t, a)
	joined, err := earlier.lifetime.Join(ctx, app.JoinCommand{Digest: a})
	if err != nil {
		t.Fatal(err)
	}
	earlier.stop(t)
	repo, err := markers.New(earlier.root)
	if err != nil {
		t.Fatal(err)
	}
	lifetime, err := app.New(repo, fence.Borrow(earlier.fence))
	if err != nil {
		t.Fatal(err)
	}
	pipe, ask := (&product{earlier.root, lifetime, earlier.fence}).pipe(t)
	expected := func(name string, started error, unconfirmed bool) {
		t.Helper()
		if err := pipe.Begin(ctx, Earlier{Drained: true}, func(context.Context) error { return started }); !errors.Is(err, started) {
			t.Fatal(name, err)
		}
		if _, said := ask("computer.launch.observe", struct{}{}); strings.Contains(said, `"unconfirmed":true`) != unconfirmed {
			t.Fatal(name, said)
		}
	}
	expected("a member lives", nil, true)
	if _, err := earlier.lifetime.Leave(ctx, app.LeaveCommand{Member: joined.Member}); err != nil {
		t.Fatal(err)
	}
	expected("the drain was not proven", errDisk, true)
	expected("the drain was proven", nil, false)
	// What is stopped from here on is this run's to confirm.
	if _, err := lifetime.Stop(ctx, app.StopCommand{}); err != nil {
		t.Fatal(err)
	}
	expected("a Stop of this run", nil, true)
}
