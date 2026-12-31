package container

import (
	"context"
	"os"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	inspectioncli "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/registry"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	evidencecli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/child"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	"github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// ChatInspection wires the terminal recorder for the running build.
func ChatInspection(buildID string) inspectioncli.Dependencies {
	service := inspection.New(inspection.Dependencies{Profiles: recovery.Profiles{}, Stores: recovery.Stores{}, Recorders: handoff.Recorders{}, BuildID: buildID, Now: time.Now})
	dependencies := inspectioncli.Dependencies{Now: time.Now}
	dependencies.Bind(service)
	return dependencies
}

// SupportReport is the role of the one-shot report, for a computer whose core
// does not run: it opens no log, no settings and no state.
func SupportReport() evidencecli.Dependencies {
	publisher := evidence.New(evidence.Dependencies{Log: evidence.Unread{}, Settings: evidence.Unread{},
		Files: evidencerepo.File{}, Timers: systemclock.System{}})
	return evidencecli.Dependencies{Export: evidencerpc.Export(publisher)}
}

// ComputerHost is the service of an engine without a desktop, which starts this
// binary as its child under the build that runs it.
func ComputerHost(buildID string) *run.Service {
	return run.New(run.Dependencies{Engines: child.Entry{BuildID: buildID}, Programs: tunnel.Programs{}, Timers: systemclock.System{}, Now: time.Now})
}

// ComputerServer is the role of the command that serves the Computer tools to a
// client of the Model Context Protocol.
func ComputerServer() (*dispatch.Capability, error) {
	clock, ids := systemclock.System{}, connector.IDs{}
	journals := journal.New(journal.Dependencies{IDs: ids, Timers: clock, Clock: clock, WithTimeout: context.WithTimeout})
	tools := registry.New(registry.Dependencies{Shapes: connector.Shapes{}, IDs: ids, Timers: clock, Clock: clock, Journals: journals})
	return dispatch.New(dispatch.Dependencies{Entry: connector.Entry{Timers: clock}, Tools: tools, Timers: clock, WithTimeout: context.WithTimeout})
}

func ReleaseLauncher() launcher.Dependencies {
	return launcher.Dependencies{Executable: os.Executable, Launch: desktop.Run}
}
