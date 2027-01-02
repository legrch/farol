package container

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	inspectioncli "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/log"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/registry"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	evidencecli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/child"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/claude"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	profilerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/profile"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	"github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// ChatInspection wires the terminal recorder for the running build.
func ChatInspection(buildID string) inspectioncli.Deps {
	service := inspection.New(inspection.Deps{Profiles: recovery.Profiles{}, Stores: recovery.Stores{}, Recorders: handoff.Recorders{}, BuildID: buildID, Now: time.Now})
	dependencies := inspectioncli.Deps{Now: time.Now}
	dependencies.Bind(service)
	return dependencies
}

// SupportReport is the role of the one-shot report, for a computer whose core
// does not run: it opens no log, no settings and no state.
func SupportReport() evidencecli.Deps {
	publisher := evidence.New(evidence.Deps{Log: evidence.Unread{}, Settings: evidence.Unread{},
		Files: evidencerepo.Repo{}, Timers: systemclock.System{}})
	return evidencecli.Deps{Export: evidencerpc.Export(publisher)}
}

// ComputerHost is the service of an engine without a desktop, which starts this
// binary as its child under the build that runs it.
func ComputerHost(buildID string) *run.Service {
	return run.New(run.Deps{Engines: child.Client{BuildID: buildID}, Programs: tunnel.Programs{}, Timers: systemclock.System{}, Now: time.Now})
}

// ComputerServer is the role of the command that serves the Computer tools to a
// client of the Model Context Protocol.
func ComputerServer() (*dispatch.Capability, error) {
	clock, ids := systemclock.System{}, connector.IDs{}
	logs := log.New(log.Deps{IDs: ids, Timers: clock, Clock: clock, WithTimeout: context.WithTimeout})
	tools := registry.New(registry.Deps{Client: identity.ChatGPT, Shapes: connector.Shapes{}, IDs: ids, Timers: clock, Clock: clock, Logs: logs})
	deps := dispatch.Deps{Entry: connector.Entry{Timers: clock}, Tools: tools, Timers: clock, WithTimeout: context.WithTimeout}
	// Only the installed app serves a local profile. Dev and Preview have none yet.
	config, err := os.UserConfigDir()
	if err != nil {
		return dispatch.New(deps)
	}
	state := filepath.Join(config, "io.github.legrch.farol", "farol-state")
	current, err := claude.New(state)
	if err != nil {
		return dispatch.New(deps)
	}
	deps.Current, deps.Root = current, lifecycle.LocalRoot(state)
	return dispatch.New(deps)
}

// ComputerProfiles is the service that opens the profile of a launch.
func ComputerProfiles() *profile.Service {
	return profile.New(profile.Deps{Profiles: profilerepo.Repo{}, Saved: settings.SavedComputer})
}

func ReleaseLauncher() launcher.Deps {
	return launcher.Deps{Executable: os.Executable, Launch: desktop.Run}
}
