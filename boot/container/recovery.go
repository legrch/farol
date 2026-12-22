package container

import (
	"time"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/ports/peer"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	"github.com/legrch/farol/modules/chat/app/services/interrupted"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/modules/chat/app/services/preservation"
	"github.com/legrch/farol/modules/chat/app/services/recovery"
	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	recoverycommand "github.com/legrch/farol/modules/chat/command/recovery"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	inspectionpeer "github.com/legrch/farol/modules/chat/infra/peer/inspection"
	computerinspection "github.com/legrch/farol/modules/computer/app/services/inspection"
	inspectionct "github.com/legrch/farol/modules/computer/contracts/inspection"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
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
	service := preservation.New(preservation.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: recoverynative.NewPreservedJournals(chathandoff.RecordValidator{}), Inventory: recoverynative.PreservedInventory{}, Archive: recoverynative.PreservedArchive{}, Stores: a.stores(), Retirement: chatlifecycle.Retirer{}, Handoffs: chathandoff.Opener{}, Empty: recovery.Planner{}, Records: chathandoff.RecordValidator{}, Policy: archive.Policy{}, Computers: a.computers(), ValidID: desktop.ValidID, BuildID: a.buildID, Now: time.Now})
	return recoverycommand.Dependencies{Observe: service.Observe, Discover: service.Discover, Preserve: service.Preserve, BuildID: a.buildID, Now: time.Now}
}

func (a *recoveryArea) recovery() recoverycommand.Dependencies {
	service := recovery.New(recovery.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: a.journals(), Archive: recoverynative.NewArchive(chathandoff.RecordValidator{}), Stores: a.stores(), Retirement: chatlifecycle.Retirer{}, Handoffs: chathandoff.Opener{}, Interrupted: interrupted.Planner{}, Records: chathandoff.RecordValidator{}, Computers: a.computers(), ValidID: desktop.ValidID, BuildID: a.buildID})
	return recoverycommand.Dependencies{Inspect: service.Inspect, Prepare: service.Prepare, InspectPrepared: service.InspectPrepared, BuildID: a.buildID, Now: time.Now}
}

// inspection keeps the profile qualification's own Invalid and Unavailable
// refusals under their codes.
func (a *recoveryArea) inspection() inspectioncommand.Dependencies {
	rules := chatinspection.Rules{Valid: recoverynative.Profiles{}.Valid, ValidID: desktop.ValidID, BuildID: a.buildID}
	service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: a.journals(), Handoffs: recoverynative.NewTerminatedHandoffs(chathandoff.RecordValidator{}), Stores: a.stores(), Recorders: chathandoff.Recorder{}, Records: chathandoff.RecordValidator{}, Computers: a.computers(), Rules: rules, Now: time.Now, Invalid: profile.Fail(profile.Invalid), Unavailable: profile.Fail(profile.Unavailable)})
	return inspectioncommand.Dependencies{State: service.State, Terminated: service.Terminated, Record: service.Record, Admissible: rules.Terminated, BuildID: a.buildID, Now: time.Now}
}
