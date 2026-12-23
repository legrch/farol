package lifecycle

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/services/fence"
	app "github.com/legrch/farol/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/modules/computer/app/services/receipt"
	execution "github.com/legrch/farol/modules/computer/domain/fence"
	markers "github.com/legrch/farol/modules/computer/infra/repos/lifecycle"
	files "github.com/legrch/farol/modules/computer/infra/repos/receipt"
	"github.com/legrch/farol/transport/desktop"
)

const operation = "00000000-0000-4000-8000-000000000001"

// pipe is the desktop's side of one composed launch root.
func (p *product) pipe(t *testing.T) (*Pipe, func(name string, body any) (string, string)) {
	t.Helper()
	receipts, err := files.New(p.root)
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
		if got != status || (data != "" && said != data) {
			t.Fatal(name, got, said)
		}
	}
	idle := `{"stopping":false,"unconfirmed":false,"interrupted":false}`
	want("computer.launch.observe", struct{}{}, "ok", idle)
	want("computer.launch.wait", struct{}{}, "refused COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED", "")
	want("computer.launch.prepare", map[string]string{"digest": a}, "ok", "{}")
	member := p.connect()
	expect(t, member.join(t, a), "ok")
	want("computer.launch.stop", struct{}{}, "ok", "{}")
	want("computer.launch.observe", struct{}{}, "ok", `{"stopping":true,"unconfirmed":true,"interrupted":false}`)
	expect(t, member.leave(t, false), "ok")
	want("computer.launch.wait", struct{}{}, "ok", "{}")
	// A wait proves nothing for good: the tunnel may still be running.
	want("computer.launch.observe", struct{}{}, "ok", `{"stopping":true,"unconfirmed":true,"interrupted":false}`)
	want("computer.launch.confirm", struct{}{}, "ok", "{}")
	_, said := ask("computer.launch.observe", struct{}{})
	if !strings.Contains(said, `"unconfirmed":false`) || !strings.Contains(said, `"stopRevision":"1","preparationRevision":"1"`) {
		t.Fatal(said)
	}
}

// A confirmation holds for every member to have left, so it is not served in
// the way of the other calls.
func TestAWaitAndAConfirmationAreServedBesideOtherCalls(t *testing.T) {
	p := compose(t)
	pipe, _ := p.pipe(t)
	for name, method := range pipe.Methods() {
		beside := name == "computer.launch.wait" || name == "computer.launch.confirm"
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
	if err := pipe.Begin(ctx, false); err != nil || !unconfirmed() {
		t.Fatal("an ordinary start passed the Stop", err)
	}
	if err := pipe.Begin(ctx, true); err != nil || unconfirmed() {
		t.Fatal("a fresh start left the Stop unconfirmed", err)
	}
	// A launch without a state directory has no root to pass anything in.
	if err := (*Pipe)(nil).Begin(ctx, true); err != nil {
		t.Fatal(err)
	}
}
