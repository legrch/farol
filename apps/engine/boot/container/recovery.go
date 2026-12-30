package container

import (
	"context"
	"time"

	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/dispatch"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	evidencecommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	childinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/child"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// ChatInspection wires the terminal recorder for the running build.
func ChatInspection(buildID string) inspectioncommand.Dependencies {
	service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Stores: recoverynative.Stores{}, Recorders: chathandoff.Recorder{}, BuildID: buildID, Now: time.Now})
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
func ComputerServer() (*dispatch.Service, error) {
	clock, ids := systemclock.System{}, connectorinfra.IDs{}
	journals := journal.NewEntry(journal.Dependencies{IDs: ids, Timers: clock, Clock: clock, WithTimeout: context.WithTimeout})
	tools := registry.NewEntry(registry.Dependencies{Shapes: connectorinfra.Shapes{}, IDs: ids, Timers: clock, Clock: clock, Journals: journals})
	return dispatch.New(dispatch.Dependencies{Entry: connectorinfra.Entry{Timers: clock}, Tools: tools, Timers: clock, WithTimeout: context.WithTimeout})
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *owners) supportOver(log *auditsvc.Service) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidencesvc.New(evidencesvc.Dependencies{Log: auditsvc.Evidence{Log: log},
			Settings: settingssvc.Evidence{Settings: o.settings}, Files: evidencerepo.File{}, Timers: systemclock.System{}}))
	}
}
