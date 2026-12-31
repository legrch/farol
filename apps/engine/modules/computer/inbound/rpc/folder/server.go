// Package folder is the typed inbound adapter of the owner's folder commands:
// the computer.folder.* methods over their one owner, one for each of its
// commands. A command that can change something spends its operation ID before
// it runs. An answer of a command carries the settings as they then stand.
package folder

import (
	"context"
	"sync"

	"connectrpc.com/connect/v2"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Approved is the owner of what is picked and added as the desktop reaches it.
type Approved interface {
	Discard(context.Context, foldercap.DiscardCommand) (*foldercap.DiscardResult, error)
	Pick(context.Context, foldercap.PickCommand) (*foldercap.PickResult, error)
	Check(context.Context, capability.FolderCheckCommand) (*capability.FolderCheckResult, error)
}

// Commands is the folder owner as the desktop reaches it.
type Commands interface {
	List(context.Context, foldersvc.ListQuery) (*foldersvc.ListResult, error)
	Search(context.Context, foldersvc.SearchQuery) (*foldersvc.SearchResult, error)
	Prepare(context.Context, foldersvc.PrepareCommand) (*foldersvc.PrepareResult, error)
	Preview(context.Context, foldersvc.PreviewCommand) (*foldersvc.PreviewResult, error)
	Cancel(context.Context, foldersvc.CancelCommand) (*foldersvc.CancelResult, error)
	Apply(context.Context, foldersvc.ApplyCommand) (*foldersvc.ApplyResult, error)
	Observe(context.Context, foldersvc.ObserveQuery) (*foldersvc.ObserveResult, error)
	Acknowledge(context.Context, foldersvc.AcknowledgeCommand) (*foldersvc.AcknowledgeResult, error)
}

var (
	_ Approved = (*foldercap.Capability)(nil)
	_ Commands = (*foldersvc.Service)(nil)
)

// Admissions is what a command asks of the composition around the folder owner.
type Admissions struct {
	Guide *guide.Service
	// Facts is what the desktop pushed of itself and what holds the connector's
	// slot. No request says any of it. An edit under way is not in it, for every
	// edit is made by the owner of the folders, who sees it.
	Facts func() folder.Facts
	// Enter enters one edit beside the desktop's tasks; false where nothing is
	// admitted or a drain holds edits off.
	Enter func(operation string) (leave func(), entered bool)
}

// Server holds the owners of the folders.
type Server struct {
	approved Approved
	folders  Commands
	// state is the settings document as its owner now shows it.
	state    func(context.Context) (*computerv1.SettingsState, error)
	admitted Admissions
	// editing is held by the one edit that may be entered.
	editing sync.Mutex
}

// New returns the server over the owners, whose answers carry what state reads.
func New(approved Approved, folders Commands, state func(context.Context) (*computerv1.SettingsState, error), admitted Admissions) *Server {
	return &Server{approved: approved, folders: folders, state: state, admitted: admitted}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterFolderServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. claim spends an effect's
// operation ID before the command, and a repeated one runs nothing. A command
// waits for a picker's file, a read or the settings owner's turn, so all run
// beside the other calls.
func Methods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.folder.discard":     discarding.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.pick":        picking.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.check":       checking.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.list":        listing.Read(invocation.Refused).Beside(),
		"computer.folder.search":      searching.Read(invocation.Refused).Beside(),
		"computer.folder.prepare":     preparing.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.preview":     previewing.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.cancel":      cancelling.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.apply":       applying.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.observe":     observing.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.acknowledge": acknowledging.Once(claim, codeRepeated, invocation.Refused).Beside(),
	})
}

// GuideMethods opens the owner's changes and their read-only progress together.
func GuideMethods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.folder.guide":         guiding.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.folder.guide.observe": watching.Read(invocation.Refused).Beside(),
	})
}
