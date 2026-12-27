package container

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/interrupted"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/preservation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/command/inspection"
	recoverycommand "github.com/legrch/farol/apps/engine/modules/chat/command/recovery"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	inspectionpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peer/inspection"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/dispatch"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	computerinspection "github.com/legrch/farol/apps/engine/modules/computer/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	evidencecommand "github.com/legrch/farol/apps/engine/modules/computer/command/evidence"
	inspectionct "github.com/legrch/farol/apps/engine/modules/computer/contracts/inspection"
	evidencedesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/evidence"
	childinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/child"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
)

// recoveryArea is what Chat's recovery and inspection commands are built from:
// Chat's own ports over a closed profile and the peer over Computer.
type recoveryArea struct {
	buildID      string
	computerPeer assembly.Once[peer.ComputerInspection]
}

// ChatRecovery is the role of the closed-profile recovery commands; buildID is
// the running build.
func ChatRecovery(buildID string) recoverycommand.Dependencies {
	return (&recoveryArea{buildID: buildID}).recovery()
}

// ChatPreservation is the role of the preserved-profile recovery commands;
// buildID is the running build.
func ChatPreservation(buildID string) recoverycommand.Dependencies {
	return (&recoveryArea{buildID: buildID}).preservation()
}

// ChatInspection is the role of the native inspection and terminal-record
// commands; buildID is the running build.
func ChatInspection(buildID string) inspectioncommand.Dependencies {
	return (&recoveryArea{buildID: buildID}).inspection()
}

// computers reaches Computer through its published closed inspections, backed
// by the existing access and mutation stores.
func (a *recoveryArea) computers() peer.ComputerInspection {
	return a.computerPeer.Get(func() peer.ComputerInspection {
		return inspectionpeer.New(inspectionct.New(computerinspection.New(accessrepo.Inspector{}, mutationrepo.Inspector{})))
	})
}

func (a *recoveryArea) journals() recoverynative.Journals {
	return recoverynative.NewJournals(chathandoff.RecordValidator{})
}

func (a *recoveryArea) stores() recoverynative.Stores {
	return recoverynative.NewStores(chathandoff.RecordValidator{})
}

func (a *recoveryArea) preservation() recoverycommand.Dependencies {
	service := preservation.New(preservation.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: recoverynative.NewPreservedJournals(chathandoff.RecordValidator{}), Inventory: recoverynative.PreservedInventory{}, Archive: recoverynative.PreservedArchive{}, Stores: a.stores(), Retirement: chatlifecycle.Retirer{}, Handoffs: chathandoff.Opener{}, Empty: recovery.Planner{}, Records: chathandoff.RecordValidator{}, Policy: archive.Policy{}, Computers: a.computers(), ValidID: envelope.ValidID, BuildID: a.buildID, Now: time.Now})
	return recoverycommand.Dependencies{Observe: service.Observe, Discover: service.Discover, Preserve: service.Preserve, BuildID: a.buildID, Now: time.Now}
}

func (a *recoveryArea) recovery() recoverycommand.Dependencies {
	service := recovery.New(recovery.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: a.journals(), Archive: recoverynative.NewArchive(chathandoff.RecordValidator{}), Stores: a.stores(), Retirement: chatlifecycle.Retirer{}, Handoffs: chathandoff.Opener{}, Interrupted: interrupted.Planner{}, Records: chathandoff.RecordValidator{}, Computers: a.computers(), ValidID: envelope.ValidID, BuildID: a.buildID})
	return recoverycommand.Dependencies{Inspect: service.Inspect, Prepare: service.Prepare, InspectPrepared: service.InspectPrepared, BuildID: a.buildID, Now: time.Now}
}

// inspection keeps the profile qualification's own Invalid and Unavailable
// refusals under their codes.
func (a *recoveryArea) inspection() inspectioncommand.Dependencies {
	rules := chatinspection.Rules{Valid: recoverynative.Profiles{}.Valid, ValidID: envelope.ValidID, BuildID: a.buildID}
	service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: a.journals(), Handoffs: recoverynative.NewTerminatedHandoffs(chathandoff.RecordValidator{}), Stores: a.stores(), Recorders: chathandoff.Recorder{}, Records: chathandoff.RecordValidator{}, Computers: a.computers(), Rules: rules, Now: time.Now, Invalid: profile.Fail(profile.Invalid), Unavailable: profile.Fail(profile.Unavailable)})
	return inspectioncommand.Dependencies{State: service.State, Terminated: service.Terminated, Record: service.Record, Admissible: rules.Terminated, BuildID: a.buildID, Now: time.Now}
}

// SupportReport is the role of the one-shot report, for a computer whose core
// does not run: it opens no log, no settings and no state.
func SupportReport() evidencecommand.Dependencies {
	publisher := evidencesvc.New(evidencesvc.Dependencies{Log: evidencesvc.Unread{}, Settings: evidencesvc.Unread{},
		Files: evidencerepo.File{}, Timers: systemclock.System{}})
	return evidencecommand.Dependencies{Read: evidencedesktop.Read, Publish: publisher.Publish}
}

// ComputerHost is the service of an engine without a desktop, which starts this
// binary as its child under the build that runs it.
func ComputerHost(buildID string) *run.Service {
	return run.New(run.Dependencies{Engines: childinfra.Entry{BuildID: buildID}, Programs: tunnelinfra.Programs{}, Timers: systemclock.System{}, Now: time.Now})
}

// ComputerServer is the role of the command that serves the Computer tools to a
// client of the Model Context Protocol.
func ComputerServer() *dispatch.Service {
	clock, ids := systemclock.System{}, connectorinfra.IDs{}
	journals := journal.NewEntry(journal.Dependencies{IDs: ids, Timers: clock, Clock: clock, WithTimeout: context.WithTimeout})
	tools := registry.NewEntry(registry.Dependencies{Shapes: connectorinfra.Shapes{}, IDs: ids, Timers: clock, Clock: clock, Journals: journals})
	return dispatch.New(dispatch.Dependencies{Entry: connectorinfra.Entry{Timers: clock}, Tools: tools, Timers: clock, WithTimeout: context.WithTimeout})
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *owners) supportOver(log *auditsvc.Service) func() map[string]envelope.Method {
	return func() map[string]envelope.Method {
		return evidencedesktop.Methods(evidencesvc.New(evidencesvc.Dependencies{Log: evidencedesktop.Log{Service: log},
			Settings: evidencedesktop.Settings{Owner: o.document.Owner}, Files: evidencerepo.File{}, Timers: systemclock.System{}}), o.document.Claim)
	}
}
