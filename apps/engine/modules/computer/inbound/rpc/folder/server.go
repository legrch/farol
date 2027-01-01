// Package folder is the typed inbound adapter of the owner's folder commands:
// the computer.folder.* methods over their one owner, one for each of its
// commands. A command that can change something spends its operation ID before
// it runs. An answer of a command carries the settings as they then stand.
package folder

import (
	"context"

	"connectrpc.com/connect/v2"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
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
	List(context.Context, folder.ListQuery) (*folder.ListResult, error)
	Search(context.Context, folder.SearchQuery) (*folder.SearchResult, error)
	Prepare(context.Context, folder.PrepareCommand) (*folder.PrepareResult, error)
	Preview(context.Context, folder.PreviewCommand) (*folder.PreviewResult, error)
	Cancel(context.Context, folder.CancelCommand) (*folder.CancelResult, error)
	Apply(context.Context, folder.ApplyCommand) (*folder.ApplyResult, error)
	Observe(context.Context, folder.ObserveCommand) (*folder.ObserveResult, error)
	Acknowledge(context.Context, folder.AcknowledgeCommand) (*folder.AcknowledgeResult, error)
}

var (
	_ Approved = (*foldercap.Capability)(nil)
	_ Commands = (*folder.Service)(nil)
)

// Server holds the owners of the folders.
type Server struct {
	approved Approved
	folders  Commands
	// state is the settings document as its owner now shows it.
	state func(context.Context) (*computerv1.SettingsState, error)
	guide *guide.Service
}

// New returns the server over the owners, whose answers carry what state reads.
func New(approved Approved, folders Commands, state func(context.Context) (*computerv1.SettingsState, error), guided *guide.Service) *Server {
	return &Server{approved: approved, folders: folders, state: state, guide: guided}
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
