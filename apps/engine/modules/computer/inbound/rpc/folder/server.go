// Package folder is the typed inbound adapter of the owner's folder commands:
// the computer.folder.* methods over their one owner, one for each of its
// commands. A command that can change something spends its operation ID before
// it runs. An answer of a command carries the settings as they then stand.
package folder

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Approved is the owner of what is picked and added as the desktop reaches it.
type Approved interface {
	Discard(context.Context, foldercap.DiscardCommand) (*foldercap.DiscardResult, error)
	Pick(context.Context, foldercap.PickCommand) (*foldercap.PickResult, error)
	Check(context.Context, capabilityport.FolderCheckParams) (*capabilityport.FolderCheckResult, error)
}

// folders are the folder owner as the desktop reaches it.
type folders interface {
	ObserveFolder(context.Context, foldersvc.ObserveFolderCommand) (*foldersvc.ObserveFolderResult, error)
	AcknowledgeFolder(context.Context, foldersvc.AcknowledgeFolderCommand) (*foldersvc.AcknowledgeFolderResult, error)
}

var _ Approved = (*foldercap.Capability)(nil)

type guide interface {
	GuideFolder(context.Context, guidesvc.GuideFolderCommand) (*guidesvc.GuideFolderResult, error)
	ObserveGuide(context.Context, guidesvc.ObserveGuideCommand) (*guidesvc.ObserveGuideResult, error)
}

// Server holds the owners of the folders.
type Server struct {
	approved Approved
	folders  folders
	// state is the settings document as its owner now shows it.
	state func(context.Context) (*computerv1.SettingsState, error)
	guide guide
}

// New returns the server over the owners, whose answers carry what state reads.
func New(approved Approved, folders folders, state func(context.Context) (*computerv1.SettingsState, error), guided guide) *Server {
	return &Server{
		approved: approved,
		folders:  folders,
		state:    state,
		guide:    guided,
	}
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
