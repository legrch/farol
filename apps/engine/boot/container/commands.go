package container

import (
	"os"
	"path/filepath"
	"time"

	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	inspectioncli "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	recoveryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	dispatchcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	logcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/log"
	registrycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/registry"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	profilesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/profile"
	runsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	evidencecli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	childclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/child"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	tunnelclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	clauderepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/claude"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	profilerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/profile"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	launchercli "github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	desktopclient "github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// ChatInspection wires the terminal recorder for the running build.
func ChatInspection(buildID string) inspectioncli.Deps {
	service := inspectionsvc.New(complete(inspectionsvc.Deps{
		Profiles:  recoveryrepo.Profiles{},
		Stores:    recoveryrepo.Stores{},
		Recorders: handoffcap.Recorders{},
		BuildID:   buildID,
		Now:       time.Now,
	}))
	dependencies := inspectioncli.Deps{Now: time.Now}
	inspectioncli.Bind(&dependencies, func(reply func(recovery.Acknowledgement) error) inspectionsvc.Recorder {
		return inspectionsvc.For(service, reply)
	})
	return dependencies
}

// SupportReport is the role of the one-shot report, for a computer whose core
// does not run: it opens no log, no settings and no state.
func SupportReport() evidencecli.Deps {
	publisher := evidencesvc.New(complete(evidencesvc.Deps{
		Log:      evidencesvc.Unread{},
		Settings: evidencesvc.Unread{},
		Files:    evidencerepo.Repo{},
		Timers:   systemclock.System{},
	}))
	return evidencecli.Deps{Export: evidencerpc.Export(publisher)}
}

// ComputerHost is the service of an engine without a desktop, which starts this
// binary as its child under the build that runs it.
func ComputerHost(buildID string) *runsvc.Service {
	return runsvc.New(complete(runsvc.Deps{
		Engines:  childclient.Client{BuildID: buildID},
		Programs: tunnelclient.Programs{},
		Timers:   systemclock.System{},
		Now:      time.Now,
	}))
}

// ComputerServer is the role of the command that serves the Computer tools to a
// client of the Model Context Protocol.
func ComputerServer() (*dispatchcap.Capability, error) {
	clock, ids := systemclock.System{}, connectorclient.IDs{}
	logs := logcap.New(complete(logcap.Deps{
		IDs:       ids,
		Timers:    clock,
		Clock:     clock,
		Deadlines: systemclock.System{},
	}))
	tools := registrycap.New(complete(registrycap.Deps{
		Client: identity.ChatGPT,
		Shapes: connectorclient.Shapes{},
		IDs:    ids,
		Timers: clock,
		Clock:  clock,
		Logs:   logs,
	}))
	deps := dispatchcap.Deps{
		Entry:     connectorclient.Entry{Timers: clock},
		Tools:     tools,
		Timers:    clock,
		Deadlines: systemclock.System{},
	}
	// Only the installed app serves a local profile. Dev and Preview have none yet.
	config, err := os.UserConfigDir()
	if err != nil {
		return dispatchcap.New(deps)
	}
	state := filepath.Join(config, "io.github.legrch.farol", "farol-state")
	current, err := clauderepo.New(state)
	if err != nil {
		return dispatchcap.New(deps)
	}
	deps.Current, deps.Root = current, lifecyclerepo.LocalRoot(state)
	return dispatchcap.New(deps)
}

// ComputerProfiles is the service that opens the profile of a launch.
func ComputerProfiles() *profilesvc.Service {
	return profilesvc.New(complete(profilesvc.Deps{
		Profiles: profilerepo.Repo{},
		Saved:    settingsrepo.Reader{},
	}))
}

func ReleaseLauncher() launchercli.Deps {
	return launchercli.Deps{
		Executable: os.Executable,
		Launch:     desktopclient.Run,
	}
}
