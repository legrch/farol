package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/envelope"
)

// pipe is the desktop's side of one composed launch root.
func (p *product) pipe(t *testing.T) (*Pipe, func(name string, body any) (string, string)) {
	t.Helper()
	return p.over(t, mutation.Retired{Records: mutationrepo.Retired{Root: p.root}})
}

func (p *product) over(t *testing.T, left Records) (*Pipe, func(name string, body any) (string, string)) {
	t.Helper()
	pipe := NewPipe(p.lifetime, p.fence, left)
	methods := pipe.Methods()
	return pipe, func(name string, body any) (string, string) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := envelope.Request{RequestID: "request", Body: raw}
		if name != "computer.launch.observe" {
			request.OperationID = "operation-desktop"
		}
		out, err := methods[name].Handle(ctx, request)
		if err != nil || out == nil {
			t.Fatal(name, err)
		}
		return strings.TrimSpace(out.Status + " " + out.Code), string(out.Data)
	}
}

// The desktop reads the state of the launch as this process moves it on, and
// can move none of it itself.
func TestTheDesktopObservesTheLaunch(t *testing.T) {
	p := compose(t)
	pipe, ask := p.pipe(t)
	if names := slices.Sorted(maps.Keys(pipe.Methods())); !slices.Equal(names,
		[]string{"computer.launch.drain", "computer.launch.observe", "computer.launch.release"}) {
		t.Fatal(names)
	}
	observed := func(data string) {
		t.Helper()
		got, said := ask("computer.launch.observe", struct{}{})
		if got != "ok" || !strings.Contains(said, data) {
			t.Fatal(got, said)
		}
	}
	observed(`"stopRevision":"0","stopping":false,"unconfirmed":false,"interrupted":false,"fenced":false}`)
	p.prepare(t, a)
	member := p.connect()
	expect(t, member.join(t, a), "ok")
	p.stop(t)
	observed(`"stopRevision":"1","stopping":true,"unconfirmed":true,"interrupted":false,"fenced":false}`)
	expect(t, member.leave(t, false), "ok")
	// A wait proves nothing for good: the tunnel may still be running.
	if err := (Owner{Custody: p.lifetime}).WaitForStop(ctx); err != nil {
		t.Fatal(err)
	}
	observed(`"stopping":true,"unconfirmed":true,"interrupted":false,"fenced":false}`)
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
	observed(`"unconfirmed":false`)
	observed(`"stopRevision":"1","preparationRevision":"1"`)
}

// A desktop that would leave the context store alone asks this first.
func TestTheDesktopSeesARecordInTheFence(t *testing.T) {
	p := compose(t)
	_, ask := p.pipe(t)
	if _, err := p.fence.Raise(ctx, fence.RaiseCommand{Operation: execution.Operation{ID: "summary", Task: "task"}}); err != nil {
		t.Fatal(err)
	}
	if got, said := ask("computer.launch.observe", struct{}{}); got != "ok" || !strings.Contains(said, `"fenced":true`) {
		t.Fatal(got, said)
	}
}

func TestAMalformedDesktopCallChangesNothing(t *testing.T) {
	p := compose(t)
	pipe, _ := p.pipe(t)
	for name, method := range pipe.Methods() {
		for _, request := range []envelope.Request{
			{RequestID: "request", OperationID: "operation-desktop", Body: []byte(`{"extra":true}`)},
			// An effect without its operation, a read with one.
			{RequestID: "request", OperationID: map[bool]string{true: "operation-desktop"}[name == "computer.launch.observe"], Body: []byte("{}")},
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
	expect(t, member.write(t), "refused COMPUTER_UPDATE_DRAIN_ACTIVE")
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

// leftover is what the mutations of an earlier release answer.
type leftover func() (bool, error)

func (l leftover) Settled(context.Context, mutation.SettledQuery) (*mutation.SettledResult, error) {
	settled, err := l()
	if err != nil {
		return nil, err
	}
	return &mutation.SettledResult{Settled: settled}, nil
}

// A mutation of an earlier release that is not settled, or that cannot be read,
// refuses the drain, each with its own answer. No fence stays behind: a member
// works on, a phase can be raised, and the drain is taken once all is settled.
func TestADrainRefusedOverAnEarlierMutationHoldsNothing(t *testing.T) {
	for want, left := range map[string]leftover{
		"refused UPDATE_WORK_PENDING":                     func() (bool, error) { return false, nil },
		"unavailable COMPUTER_MUTATION_STORE_UNAVAILABLE": func() (bool, error) { return true, errDisk },
	} {
		t.Run(want, func(t *testing.T) {
			p := compose(t)
			p.prepare(t, a)
			member := p.connect()
			expect(t, member.join(t, a), "ok")
			now := left
			_, ask := p.over(t, leftover(func() (bool, error) {
				// It is asked while nobody else can work.
				expect(t, member.write(t), "refused COMPUTER_UPDATE_DRAIN_ACTIVE")
				return now()
			}))
			for range 2 {
				got, _ := ask("computer.launch.drain", struct{}{})
				expect(t, got, want)
				expect(t, member.write(t), "ok")
			}
			if err := p.raise(); err != nil {
				t.Fatal("a refused drain kept the fence", err)
			}
			if _, err := p.fence.Lower(ctx, fence.LowerCommand{OperationID: "summary"}); err != nil {
				t.Fatal(err)
			}
			now = func() (bool, error) { return true, nil }
			got, _ := ask("computer.launch.drain", struct{}{})
			expect(t, got, "ok")
			got, _ = ask("computer.launch.release", struct{}{})
			expect(t, got, "ok")
			expect(t, member.write(t), "ok")
		})
	}
}

// The records are those under the launch root itself.
func TestADrainReadsTheRecordsOfTheLaunchRoot(t *testing.T) {
	p := compose(t)
	_, ask := p.pipe(t)
	directory := filepath.Join(p.root, "mutations")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	drain := func(want string) {
		t.Helper()
		got, _ := ask("computer.launch.drain", struct{}{})
		expect(t, got, want)
	}
	if err := os.WriteFile(filepath.Join(directory, ".pending.tmp"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	drain("refused UPDATE_WORK_PENDING")
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	drain("unavailable COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if err := errors.Join(os.Chmod(directory, 0o700), os.Remove(filepath.Join(directory, ".pending.tmp"))); err != nil {
		t.Fatal(err)
	}
	drain("ok")
}

// A fence that could not be given up after the refusal is not called released.
func TestARefusedDrainSaysWhenItsFenceStays(t *testing.T) {
	p := compose(t)
	_, ask := p.over(t, leftover(func() (bool, error) {
		return false, os.WriteFile(filepath.Join(p.root, execution.Mutation, "kept"), nil, 0o600)
	}))
	got, _ := ask("computer.launch.drain", struct{}{})
	expect(t, got, "unknown "+execution.ErrRelease.Code())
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

// A closed-lifetime claim excludes a fresh core before its admission callback.
// This uses the real lifecycle repository and service, with a private root.
func TestFreshBeginWaitsForClosedLifetimeClaim(t *testing.T) {
	p := compose(t)
	repo, err := markers.New(p.root)
	if err != nil {
		t.Fatal(err)
	}
	// ClaimClosed only accepts an existing lifetime; establish it through the
	// repository just as an earlier owner would, then release that owner.
	previous, err := repo.Lock(context.Background(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := previous.Release(); err != nil {
		t.Fatal(err)
	}
	claim, err := repo.ClaimClosed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = claim.Release() })
	pipe, _ := p.pipe(t)
	called := 0
	admit := func(context.Context) error { called++; return nil }
	deadline, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := pipe.Begin(deadline, Earlier{Fresh: true}, admit); err == nil {
		t.Fatal("fresh begin succeeded while closed lifetime was claimed")
	}
	if called != 0 {
		t.Fatal("admission ran while closed lifetime was claimed", called)
	}
	if err := claim.Check(); err != nil {
		t.Fatal("begin disturbed the closed claim", err)
	}
	if err := claim.Release(); err != nil {
		t.Fatal(err)
	}
	if err := pipe.Begin(context.Background(), Earlier{Fresh: true}, admit); err != nil {
		t.Fatal("fresh begin after claim release", err)
	}
	if called != 1 {
		t.Fatal("admission did not run exactly once after release", called)
	}
}
