package container

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	auditsvc "github.com/legrch/farol/modules/computer/app/services/audit"
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	auditdesktop "github.com/legrch/farol/modules/computer/desktop/audit"
	"github.com/legrch/farol/modules/computer/domain/audit"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/modules/computer/infra/repos/audit"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
)

// storageArea is what one start keeps on disk: the profile roots and the owners
// over them.
type storageArea struct {
	buildID, generation string
	launch              launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]
	owned               *owners
	// computer and chat are the profile roots the start verified; a fresh
	// session replaces chat.
	computer, chat profile.Root
	stageOwners    assembly.Lazy[*stageinfra.Owner]
}

// binding is who the Access Store belongs to.
func (a *storageArea) binding() accessrepo.Binding {
	return accessrepo.Binding{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID, ComputerID: a.launch.ComputerID}
}

func (a *storageArea) journalRoot() chatrepo.Root {
	return chatrepo.Root{Path: a.chat.Path, ProfileID: a.chat.ProfileID, Device: a.chat.Device, Inode: a.chat.Inode, OwnerUID: a.chat.OwnerUID}
}

func (a *storageArea) journalLimits() chatrepo.Limits {
	return chatrepo.Limits{Bytes: 1048576, Records: 4096}
}

// openJournal opens this start's journal the one way Chat selects for it.
func (a *storageArea) openJournal(ctx context.Context, chats *chatArea) error {
	return chathandoff.OpenJournal(ctx, chathandoff.JournalCommand{Fresh: a.owned.fresh != nil, HostLifetimeID: a.launch.HostLifetimeID,
		Strict: func(ctx context.Context) (err error) {
			a.owned.journal, err = chatrepo.New(ctx, a.journalRoot(), a.journalLimits())
			return err
		},
		Handoff: func(ctx context.Context) error { return a.openHandoff(ctx, chats) }})
}

// openHandoff opens this backend's handoff, wires its retirement, then opens
// the journal through the handoff owner's rule and keeps the history origin of
// a consumed predecessor. The repository is recorded from its construction, so
// a later failure still closes it.
func (a *storageArea) openHandoff(ctx context.Context, chats *chatArea) error {
	roots := handoffrepo.RootsOf(a.launch.Profile, a.chat, chathandoff.RecordValidator{})
	var err error
	a.owned.handoffRepo, err = handoffrepo.New(ctx, roots)
	if err != nil {
		return err
	}
	owner, err := chathandoff.New(a.owned.handoffRepo)
	if err != nil {
		return err
	}
	binding := handoff.Binding{ProfileID: roots.ProfileID, BackendGeneration: a.generation, BuildID: a.buildID, HostLifetimeID: a.launch.HostLifetimeID, ChildLaunchID: a.launch.ChildLaunchID, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
	chats.handoffs, chats.binding = owner, binding
	a.owned.retirement = chats.retirement()
	journal := &chatrepo.Opening{Root: a.journalRoot(), Limits: a.journalLimits()}
	opened, err := owner.Open(ctx, chathandoff.OpenCommand{Mode: repo.StoreMode(a.launch.StoreMode), Binding: binding, PreviousHostDrainConfirmed: a.launch.PreviousHostDrainConfirmed, NewAttempt: desktop.NewID, Journal: journal})
	if err != nil {
		return err
	}
	a.owned.historyOrigin, a.owned.journal = opened.History, journal.Journal
	return nil
}

func (a *storageArea) mutationRoot() mutationrepo.Root {
	return mutationrepo.Root{Path: a.computer.Path, Device: a.computer.Device, Inode: a.computer.Inode, OwnerUID: a.computer.OwnerUID}
}

// stage is the stage owner over the qualified profile; it holds no descriptor
// until a stage runs.
func (a *storageArea) stage() (*stageinfra.Owner, error) {
	return a.stageOwners.Get(func() (*stageinfra.Owner, error) { return stageinfra.New(a.owned.profile) })
}

// operationsLog is the log of this launch's state directory, with the reading
// of process ends over it. A launch without one has a log that refuses every
// call and runs nothing.
func (a *storageArea) operationsLog(lifetime context.Context, ends auditdesktop.Ends) auditdesktop.Log {
	parts := auditsvc.Dependencies{Ends: ends, Clock: accessrepo.Clock{}, Limits: audit.Kept, Generation: a.generation, Gate: &sync.Mutex{}}
	_ = a.launch.State(func(directory string) error {
		parts.Repository = auditrepo.New(filepath.Join(directory, "operations"), audit.Kept, time.Now)
		return nil
	})
	served := auditsvc.New(parts)
	return auditdesktop.Log{Service: served, Runner: auditdesktop.Run(lifetime, served)}
}
