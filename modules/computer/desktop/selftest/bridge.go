package selftest

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
)

// The module's contract and native bridges are infra the adapter cannot
// import: composition passes them in, and these types are their shapes.

// ShellStart starts one shell check's foreground process.
type ShellStart = func(context.Context, port.ShellInput) (*processct.StartResponse, error)

// ShellConfig is one shell check's process over its connector slot.
type ShellConfig struct {
	Input       port.ShellInput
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
type Select = func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding, kind authority.Capability, catalogue bool) (*workspacect.Contract, error)

// Workspace is what the workspace checks of one slot are made over.
type Workspace struct {
	Execution func() domain.Execution
	Native    port.Workspace
	Select    Select
}

// Checker makes the workspace checks of one slot.
type Checker interface {
	Bound(port.SelfTestCheckKind) bool
	Check(context.Context, port.SelfTestCheckInput) (*port.SelfTestCheck, error)
}

// Bridge is every bridge the self-test's steps need.
type Bridge struct {
	// Failure classifies one effect's error.
	Failure     func(error) error
	FileRequest func(port.SelfTestFileInput) mutationct.ConnectorRequest
	Outcome     func(*mutationct.ConnectorResponse) *port.SelfTestOutcome
	Checks      func(Workspace) Checker
	Shell       func(ShellConfig) Process
}
