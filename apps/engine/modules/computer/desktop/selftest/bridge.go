package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The module's contract and native bridges are infra the adapter cannot
// import: composition passes them in, and these types are their shapes.

// ShellStart starts one shell check's foreground process.
type ShellStart = func(context.Context, client.ShellInput) (*processct.StartResponse, error)

// ShellConfig is one shell check's process over its connector slot.
type ShellConfig struct {
	Input       client.ShellInput
	Cancellable bool
	Start       ShellStart
	Confirm     func(context.Context) error
	Read        func(context.Context, processct.ReadRequest) (*processct.ReadResponse, error)
	Cancel      func(ctx context.Context, handle string) (*processct.CancelResponse, error)
}

// Process is one check's process: it binds its start to a run at most once,
// before it starts.
type Process interface {
	selftestsvc.ShellProcess
	Bind(ShellStart) bool
}

// Select selects the workspace contract of one check over workspace.
type Select = func(ctx context.Context, workspace store.Workspace, binding peer.TaskBinding, kind authority.Capability, catalogue bool) (*workspacect.Contract, error)

// Workspace is what the workspace checks of one slot are made over.
type Workspace struct {
	Execution func() domain.Execution
	Native    store.Workspace
	Select    Select
}

// Checker makes the workspace checks of one slot.
type Checker interface {
	Bound(client.SelfTestCheckKind) bool
	Check(context.Context, client.SelfTestCheckInput) (*client.SelfTestCheck, error)
}

// Bridge is every bridge the self-test's steps need.
type Bridge struct {
	// Failure classifies one effect's error.
	Failure     func(error) error
	FileRequest func(client.SelfTestFileInput) mutationct.ConnectorRequest
	Outcome     func(*mutationct.ConnectorResponse) *client.SelfTestOutcome
	Checks      func(Workspace) Checker
	Shell       func(ShellConfig) Process
}
