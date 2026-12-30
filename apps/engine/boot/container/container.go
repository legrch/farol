package container

import (
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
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
	fresh     *fresh.Session
	launch    launchOwners
	chats     chatOwners
	computers computerOwners
	tasks     taskOwners
}

// required checks the owners selected for this launch before it can serve.
// A tunnel is joined later by Connect. No startup requires a live connection.
func (r *container) required(launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]) error {
	stateless := launch.StateDirectory == ""
	return assembly.Require(
		assembly.Part{Name: "a qualified profile", Present: r.profile != nil},
		assembly.Part{Name: "an access store", Present: r.computer().store != nil},
		assembly.Part{Name: "a Chat journal", Present: r.chat().journal != nil},
		assembly.Part{Name: "a browser exchange", Present: r.chat().browser != nil},
		assembly.Part{Name: "a result store", Present: r.chat().results != nil},
		assembly.Part{Name: "a Chat lifecycle", Present: r.chat().lifecycle != nil},
		assembly.Part{Name: "a conversation registry", Present: r.chat().conversations != nil},
		assembly.Part{Name: "a Computer ingress", Present: r.computer().ingress != nil},
		assembly.Part{Name: "a connector", Present: r.computer().connector != nil},
		assembly.Part{Name: "a ChatGPT tab registry", Present: r.chat().tabs != nil},
		assembly.Part{Name: "a fresh session", Present: r.fresh != nil, Optional: !launch.Fresh()},
		assembly.Part{Name: "a settings writer", Present: r.computer().settings != nil, Optional: stateless},
		assembly.Part{Name: "a folder service", Present: r.computer().folders != nil, Optional: stateless},
		assembly.Part{Name: "a connection service", Present: r.computer().connection != nil, Optional: stateless},
		assembly.Part{Name: "a mutation owner", Present: r.computer().mutations != nil, Optional: !launch.SettingsMutations},
		assembly.Part{Name: "an operations ledger", Present: r.chat().operations != nil, Optional: stateless},
		assembly.Part{Name: "a conversation store", Present: r.chat().savedChat != nil, Optional: stateless},
		assembly.Part{Name: "a prepared task owner", Present: r.chat().prepared != nil, Optional: stateless},
		assembly.Part{Name: "a read-only task owner", Present: r.chat().reads != nil, Optional: stateless},
		assembly.Part{Name: "a selected read", Present: r.task().codexRead != nil, Optional: launch.CodexRead == nil},
		assembly.Part{Name: "a task handoff", Present: r.task().handoff != nil, Optional: launch.CodexRead == nil},
	)
}
