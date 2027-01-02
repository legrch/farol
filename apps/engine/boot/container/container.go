package container

import (
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/pkg/assembly"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// container is the composed serve of one launch: what every module shares and
// the owners of each. What Close, the retirement freeze, Methods or a request
// reads is here or in a module's owners. The start records an owner as soon as it
// exists, so a later failure releases it.
type container struct {
	buildID   string
	lifetime  desktoplifetime.Lifetime
	profile   *profile.Qualified
	fresh     *freshrepo.Repo
	launch    launchOwners
	chats     chatOwners
	computers computerOwners
	tasks     taskOwners
}

// complete reports every absent dependency before handing a module its inputs.
func complete[D any](deps D) D {
	return assembly.Complete(deps)
}

// required checks the owners of this launch before it can serve.
func (r *container) required(launch computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]) error {
	needs := launch.Required()
	return assembly.Require(
		assembly.Part{
			Name:    "a qualified profile",
			Present: r.profile != nil,
		},
		assembly.Part{
			Name:    "an access store",
			Present: r.computer().store != nil,
		},
		assembly.Part{
			Name:    "a Chat journal",
			Present: r.chat().records != nil,
		},
		assembly.Part{
			Name:    "a browser exchange",
			Present: r.chat().browser != nil,
		},
		assembly.Part{
			Name:    "a result store",
			Present: r.chat().results != nil,
		},
		assembly.Part{
			Name:    "a Chat lifecycle",
			Present: r.chat().lifecycle != nil,
		},
		assembly.Part{
			Name:    "a conversation registry",
			Present: r.chat().conversations != nil,
		},
		assembly.Part{
			Name:    "a Computer ingress",
			Present: r.computer().ingress != nil,
		},
		assembly.Part{
			Name:    "a connector",
			Present: r.computer().chatGPT != nil,
		},
		assembly.Part{
			Name:     "a local connector",
			Present:  r.computer().local != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:    "a ChatGPT tab registry",
			Present: r.chat().tabs != nil,
		},
		assembly.Part{
			Name:     "a fresh session",
			Present:  r.fresh != nil,
			Optional: !needs.Session,
		},
		assembly.Part{
			Name:     "a settings writer",
			Present:  r.computer().settings != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a folder service",
			Present:  r.computer().folders != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a connection service",
			Present:  r.computer().connection != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a mutation owner",
			Present:  r.computer().mutations != nil,
			Optional: !needs.Mutations,
		},
		assembly.Part{
			Name:     "an operations ledger",
			Present:  r.chat().operations != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a conversation store",
			Present:  r.chat().savedChat != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a prepared task owner",
			Present:  r.chat().prepared != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a read-only task owner",
			Present:  r.chat().reads != nil,
			Optional: !needs.State,
		},
		assembly.Part{
			Name:     "a task handoff",
			Present:  r.task().handoff != nil,
			Optional: !needs.Read,
		},
	)
}
