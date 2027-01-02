// Package launchroot composes the owners of one launch root as
// apps/engine/boot/container does for serve, for a composition that serves them
// without a runtime: the fence as the context owner raises it, and the members of
// the connector beside what the desktop asks of the root.
package launchroot

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chatfencepeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/fence"
	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	computerfencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
	lifecyclerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/socket"
)

// authority is the launch root under a state directory.
func authority(directory string) string {
	return filepath.Join(directory, "secure-mcp-connector", "computer-authority")
}

func openFence(directory string) (*fencecap.Capability, error) {
	files, err := fencerepo.New(authority(directory))
	if err != nil {
		return nil, err
	}
	return fencecap.New(files, time.Now), nil
}

// Fences is the execution fence of one state directory as the context owner
// raises it.
func Fences(directory string) (clientport.ContextFences, error) {
	held, err := openFence(directory)
	if err != nil {
		return nil, err
	}
	return chatfencepeer.New(computerfencepeer.New(held)), nil
}

// Open is the launch root of one state directory: the root's owner, which
// prepares a launch for a member, the sessions that admit members to it and what
// the desktop asks of it.
func Open(directory string) (*lifecyclecap.Capability, socket.Sessions, map[string]envelope.Method, error) {
	refused := func(err error) (*lifecyclecap.Capability, socket.Sessions, map[string]envelope.Method, error) {
		return nil, nil, nil, err
	}
	held, err := openFence(directory)
	if err != nil {
		return refused(err)
	}
	markers, err := lifecyclerepo.New(authority(directory))
	if err != nil {
		return refused(err)
	}
	lifetime, err := lifecyclecap.New(markers, held)
	if err != nil {
		return refused(err)
	}
	members := lifecyclerpc.Sessions(func() (lifecyclerpc.Membership, lifecyclerpc.Bind) {
		member := lifecyclesvc.New(lifecyclesvc.Deps{
			Gate:   &sync.Mutex{},
			Root:   lifetime,
			Fence:  held,
			Timers: systemclock.System{},
		})
		return member, func(run func(context.Context, lifecyclesvc.Under)) lifecyclesvc.Serving {
			return lifecyclesvc.For(member, run)
		}
	}, container.MemberCalls)
	asked, err := invocation.Open(container.LaunchCalls(lifetime, held))
	return lifetime, members, asked, err
}
