package boot

import (
	"context"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	"github.com/legrch/farol/modules/chat/app/services/emptyrecovery"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/modules/chat/app/services/history"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	"github.com/legrch/farol/modules/chat/app/services/interruptedretirement"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/modules/chat/app/services/preservation"
	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	recoverycommand "github.com/legrch/farol/modules/chat/command/recovery"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	browser "github.com/legrch/farol/modules/chat/infra/browser"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	inspectionpeer "github.com/legrch/farol/modules/chat/infra/peer/inspection"
	"github.com/legrch/farol/modules/chat/infra/results"
	computerinspection "github.com/legrch/farol/modules/computer/app/services/inspection"
	inspectionct "github.com/legrch/farol/modules/computer/contracts/inspection"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// chatComputerInspection gives Chat's recovery and inspection commands their
// peer over Computer's published closed inspections, backed by the existing
// access and mutation stores. Every part is stateless, so each use builds one.
func chatComputerInspection() chatport.ComputerInspection {
	return inspectionpeer.New(inspectionct.New(computerinspection.New(accessrepo.Inspector{}, mutationrepo.Inspector{})))
}

// chatRecovery composes Chat's closed-profile and preserved-profile recovery
// commands over their Chat-owned ports and the Computer inspection peer.
func chatRecovery() recoverycommand.Dependencies {
	service := emptyrecovery.New(emptyrecovery.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: recoverynative.Journals{}, Archive: recoverynative.Archive{}, Stores: recoverynative.Stores{}, Retirement: chatlifecycle.Retirer{}, Handoffs: chathandoff.Opener{}, Interrupted: interruptedretirement.Planner{}, Records: chathandoff.RecordValidator{}, Computers: chatComputerInspection(), ValidID: desktop.ValidID, BuildID: BuildID})
	preserved := chatPreservation()
	return recoverycommand.Dependencies{Inspect: service.Inspect, Prepare: service.Prepare, InspectPrepared: service.InspectPrepared, Observe: preserved.Observe, Discover: preserved.Discover, Preserve: preserved.Preserve, BuildID: BuildID, Now: time.Now}
}

// chatInspection composes Chat's native inspection and terminal-record
// commands over their Chat-owned ports and the Computer inspection peer. The
// profile qualification's own Invalid and Unavailable refusals keep their
// codes.
func chatInspection() inspectioncommand.Dependencies {
	rules := chatinspection.Rules{Valid: recoverynative.Profiles{}.Valid, ValidID: desktop.ValidID, BuildID: BuildID}
	service := chatinspection.New(chatinspection.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: recoverynative.Journals{}, Handoffs: recoverynative.TerminatedHandoffs{}, Stores: recoverynative.Stores{}, Recorders: chathandoff.Recorder{}, Records: chathandoff.RecordValidator{}, Computers: chatComputerInspection(), Rules: rules, Now: time.Now, Invalid: profileFailure(ProfileInvalid), Unavailable: profileFailure(ProfileUnavailable)})
	return inspectioncommand.Dependencies{State: service.State, Terminated: service.Terminated, Record: service.Record, Admissible: rules.Terminated, BuildID: BuildID, Now: time.Now}
}

// chatPreservation composes Chat's preserved-profile recovery service over its
// Chat-owned ports and the Computer inspection peer.
func chatPreservation() *preservation.Service {
	return preservation.New(preservation.Dependencies{Profiles: recoverynative.Profiles{}, Namespaces: recoverynative.Inventory{}, Journals: recoverynative.PreservedJournals{}, Inventory: recoverynative.PreservedInventory{}, Archive: recoverynative.PreservedArchive{}, Stores: recoverynative.Stores{}, Retirement: chatlifecycle.Retirer{}, Handoffs: chathandoff.Opener{}, Empty: emptyrecovery.Planner{}, Records: chathandoff.RecordValidator{}, Computers: chatComputerInspection(), ValidID: desktop.ValidID, BuildID: BuildID, Now: time.Now})
}

// composeChat builds the browser exchange, result store, lifecycle service and
// conversation ingress, in the order NewNativeRuntime always built them. The
// caller owns the journal, the scope, the peer identity and the store mode.
func (r *NativeRuntime) composeChat(ctx, lifetime context.Context, launch NativeLaunch, chat NativeRoot, scope chatport.JournalScope, peer wire.Context, resultsMode string) error {
	var err error
	r.browser, err = browserdesktop.New(lifetime, peer)
	if err != nil {
		return err
	}
	physical, err := browser.New(lifetime, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, r.browser, browserClock{})
	if err != nil {
		return err
	}
	r.results, err = results.NewNative(ctx, lifetime, results.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: chatport.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}, scope, results.TextLimits(), resultsMode)
	if err != nil {
		return err
	}
	r.chat, err = chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: r.journal, Browser: physical, Results: r.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}})
	if err != nil {
		return err
	}
	r.conversations, err = NewChatIngress(conversation.New(r.chat), peer, launch.OwnerID)
	return err
}

// composeHistoryAuthority builds the reader authority that every historical
// Chat read and the retired archive share.
func (r *NativeRuntime) composeHistoryAuthority(lifetime context.Context, launch NativeLaunch, scope chatport.JournalScope, qualified *QualifiedProfile) error {
	var err error
	r.historyAuthority, err = chathistory.New(lifetime, chatport.HistoryReadScope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration, OwnerID: launch.OwnerID}, gate.New(), func() error {
		_, _, err := qualified.Roots()
		return err
	})
	return err
}

// composeEmptyHistory is the reader of a profile that has no earlier session.
func (r *NativeRuntime) composeEmptyHistory(scope chatport.JournalScope) error {
	var err error
	r.history, err = chathandoff.NewEmptyHistoryReader(scope, r.historyAuthority)
	return err
}

// composeRecordedHistory reads the sessions the retirement owner recorded.
func (r *NativeRuntime) composeRecordedHistory() error {
	var err error
	r.history, err = chathandoff.NewHistoryReader(r.retirement.history, chathandoff.HistoryDependencies{Authority: r.historyAuthority, Results: r.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit})
	return err
}

// composeRetiredArchive reads retired conversations from the profile root.
func (r *NativeRuntime) composeRetiredArchive(launch NativeLaunch, scope chatport.JournalScope, chat NativeRoot) error {
	var err error
	r.retiredArchive, err = chatarchive.New(scope, chatarchive.Dependencies{Authority: r.historyAuthority, Store: results.NewRetiredArchive(results.Root{Path: launch.Profile.Root, ProfileID: scope.ProfileID, Identity: chatport.JournalRoot{Device: launch.Profile.Device, Inode: launch.Profile.Inode, OwnerUID: chat.OwnerUID}})})
	return err
}

// Real time is read only in composition; the Chat application receives a port.
type browserClock struct{}

func (browserClock) NowMillis() uint64 { return uint64(time.Now().UnixMilli()) }
