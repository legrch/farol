//go:build darwin || linux

package launch

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// The desktop reads the state of the launch as this process moves it on, and
// can move none of it itself.
func TestTheDesktopObservesTheLaunch(t *testing.T) {
	p := compose(t)
	methods := p.methods(t)
	observed := func(data string) {
		t.Helper()
		got, said := ask(t, methods, "computer.launch.observe")
		if got != "ok" || !strings.Contains(said, data) {
			t.Fatal(got, said)
		}
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	seen := func() connector.StartRevision {
		t.Helper()
		now, err := p.lifetime.Revision(ctx)
		check(err)
		return now
	}
	observed(`"stopRevision":"0","stopping":false,"unconfirmed":false,"interrupted":false,"fenced":false}`)
	digest := strings.Repeat("a", 64)
	err := p.lifetime.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: digest,
		Seen:   seen(),
	})
	check(err)
	member := lifecyclesvc.New(lifecyclesvc.Deps{
		Gate: &sync.Mutex{},
		Root: p.lifetime,
	})
	err = member.AdmitMember(ctx, lifecyclesvc.AdmitMemberCommand{Digest: digest})
	check(err)
	_, err = p.lifetime.BeginStop(ctx)
	check(err)
	observed(`"stopRevision":"1","stopping":true,"unconfirmed":true,"interrupted":false,"fenced":false}`)
	err = member.DepartMember(ctx, lifecyclesvc.DepartMemberCommand{})
	check(err)
	// A wait proves nothing for good: the tunnel may still be running.
	err = p.lifetime.WaitForStop(ctx)
	check(err)
	observed(`"stopping":true,"unconfirmed":true,"interrupted":false,"fenced":false}`)
	bounded, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err = p.lifetime.ConfirmStop(bounded, seen())
	check(err)
	observed(`"unconfirmed":false`)
	observed(`"stopRevision":"1","preparationRevision":"1"`)
}

// A desktop that would leave the context store alone asks this first.
func TestTheDesktopSeesARecordInTheFence(t *testing.T) {
	p := compose(t)
	if err := p.fence.Raise(ctx, fence.Operation{
		ID:   "summary",
		Task: "task",
	}); err != nil {
		t.Fatal(err)
	}
	if got, said := ask(t, p.methods(t), "computer.launch.observe"); got != "ok" || !strings.Contains(said, `"fenced":true`) {
		t.Fatal(got, said)
	}
}

func TestTheStateIsSpelledAsTheWireHasIt(t *testing.T) {
	quiet := &owners{now: capabilityport.LaunchState{Revision: connector.StartRevision{Lifetime: "lifetime"}}}
	proven := &owners{
		recorded: true,
		now: capabilityport.LaunchState{
			Stopping:    true,
			Unconfirmed: true,
			Interrupted: true,
			Revision: connector.StartRevision{
				Lifetime: "lifetime",
				Stop:     2,
			},
			Proof: &capabilityport.ProvenStop{
				Lifetime:    "lifetime",
				Stop:        2,
				Preparation: 3,
			},
		},
	}
	// A fence that cannot be listed counts as fenced.
	unlisted := &owners{
		standing: errors.New("disk"),
		now:      quiet.now,
	}
	for want, o := range map[string]*owners{
		`{"lifecycleId":"lifetime","stopRevision":"0","stopping":false,"unconfirmed":false,"interrupted":false,"fenced":false}`: quiet,
		`{"lifecycleId":"lifetime","stopRevision":"2","stopping":true,"unconfirmed":true,"interrupted":true,"fenced":true,` +
			`"proof":{"lifecycleId":"lifetime","stopRevision":"2","preparationRevision":"3"}}`: proven,
		`{"lifecycleId":"lifetime","stopRevision":"0","stopping":false,"unconfirmed":false,"interrupted":false,"fenced":true}`: unlisted,
	} {
		if got, said := ask(t, faked(t, o), "computer.launch.observe"); got != "ok" || said != want {
			t.Fatal(got, said, want)
		}
	}
}

// Every failure these calls can meet keeps its status and code through the
// method, whichever owner answers it.
func TestEveryRefusalKeepsItsStatusAndCode(t *testing.T) {
	disk := errors.New("disk")
	for _, row := range []struct {
		err  error
		want string
	}{
		{domain.ErrLifecycleAbsent, "unavailable COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		{domain.ErrFenceBusy, "refused EXECUTION_FENCE_ACTIVE_COMPUTER_WORK"},
		// A lock that could not be given up beside the refusal: not known.
		{errors.Join(domain.ErrFenceBusy, disk), "unknown EXECUTION_FENCE_ACTIVE_COMPUTER_WORK"},
		{domain.ErrFenceHeld, "refused EXECUTION_FENCE_MUTATION_HELD"},
		{domain.ErrFenceRoot, "refused EXECUTION_FENCE_ROOT_NOT_ABSOLUTE"},
		{domain.ErrFenceUnsafe, "refused COMPUTER_EXECUTION_FENCE_ROOT_UNSAFE"},
		{domain.ErrFenceLock, "refused EXECUTION_FENCE_LOCK_UNSAFE"},
		{domain.ErrFenceSupport, "refused EXECUTION_FENCE_LOCK_UNSUPPORTED"},
		{domain.ErrFenceShell, "refused EXECUTION_FENCE_UNVERIFIED_SHELL"},
		{domain.ErrFenceRecord, "refused EXECUTION_FENCE_RECORD_INVALID"},
		{domain.ErrFenceActive, "refused COMPUTER_SUMMARY_PHASE_ACTIVE"},
		{domain.ErrFenceUnread, "refused COMPUTER_EXECUTION_FENCE_UNREADABLE"},
		{domain.ErrFenceRelease, "unknown COMPUTER_EXECUTION_FENCE_RELEASE_FAILED"},
		{fence.Refused(disk), "refused EXECUTION_FENCE_UNAVAILABLE"},
		{fence.Doubtful(disk), "unknown EXECUTION_FENCE_UNCONFIRMED"},
		{domain.ErrLifecycleRoot, "refused COMPUTER_MCP_LIFECYCLE_ROOT_INVALID"},
		{domain.ErrLifecycleUnsafe, "refused COMPUTER_MCP_LIFECYCLE_ROOT_UNSAFE"},
		{domain.ErrLifecycleSupport, "refused COMPUTER_MCP_LIFECYCLE_UNSUPPORTED"},
		{domain.ErrLifecycleLock, "refused COMPUTER_MCP_LIFECYCLE_LOCK_UNSAFE"},
		{domain.ErrLifecycleMarker, "refused COMPUTER_MCP_LIFECYCLE_MARKER_UNSAFE"},
		{lifecycle.Refused(disk), "refused COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		{lifecycle.Doubtful(disk), "unknown COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"},
	} {
		for name, o := range map[string]*owners{
			"computer.launch.observe": {observe: row.err},
		} {
			if got, data := ask(t, faked(t, o), name); got != row.want || data != "" {
				t.Fatal(name, got, row.want)
			}
		}
	}
	// Any other error stays one: the outcome is not known.
	for name, method := range faked(t, &owners{observe: disk}) {
		if out, err := method.Handle(ctx, request(name, "{}")); out != nil || !errors.Is(err, disk) {
			t.Fatal(name, out, err)
		}
	}
}
