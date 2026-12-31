package container

import (
	"context"
	"os"
	"time"

	handoffowner "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/registry"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	evidencecommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	childinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/child"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	desktoplauncher "github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// ChatInspection wires the terminal recorder for the running build.
func ChatInspection(buildID string) inspectioncommand.Dependencies {
	service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Stores: recoverynative.Stores{}, Recorders: handoffowner.Recorders{}, BuildID: buildID, Now: time.Now})
	dependencies := inspectioncommand.Dependencies{Now: time.Now}
	dependencies.Bind(service)
	return dependencies
}

// SupportReport is the role of the one-shot report, for a computer whose core
// does not run: it opens no log, no settings and no state.
func SupportReport() evidencecommand.Dependencies {
	publisher := evidencesvc.New(evidencesvc.Dependencies{Log: evidencesvc.Unread{}, Settings: evidencesvc.Unread{},
		Files: evidencerepo.File{}, Timers: systemclock.System{}})
	return evidencecommand.Dependencies{Export: evidencerpc.Export(publisher)}
}

// ComputerHost is the service of an engine without a desktop, which starts this
// binary as its child under the build that runs it.
func ComputerHost(buildID string) *run.Service {
	return run.New(run.Dependencies{Engines: childinfra.Entry{BuildID: buildID}, Programs: tunnelinfra.Programs{}, Timers: systemclock.System{}, Now: time.Now})
}

// ComputerServer is the role of the command that serves the Computer tools to a
// client of the Model Context Protocol.
func ComputerServer() (*dispatch.Capability, error) {
	clock, ids := systemclock.System{}, connectorinfra.IDs{}
	journals := journal.New(journal.Dependencies{IDs: ids, Timers: clock, Clock: clock, WithTimeout: context.WithTimeout})
	tools := registry.New(registry.Dependencies{Shapes: connectorinfra.Shapes{}, IDs: ids, Timers: clock, Clock: clock, Journals: journals})
	return dispatch.New(dispatch.Dependencies{Entry: connectorinfra.Entry{Timers: clock}, Tools: tools, Timers: clock, WithTimeout: context.WithTimeout})
}

func ReleaseLauncher() launcher.Dependencies {
	return launcher.Dependencies{Executable: os.Executable, Launch: desktoplauncher.Run}
}
