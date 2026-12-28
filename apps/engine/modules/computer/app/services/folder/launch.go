package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Launches is the withdrawal of the saved folders that are gone as a launch of
// the connection asks for it. Facts is what this process knows of the desktop.
type Launches struct {
	Folders *Service
	Facts   func() Facts
}

var _ capability.LaunchFolders = Launches{}

// Withdraw makes it once. A failure says nothing about the settings, and nothing
// starts over it.
func (l Launches) Withdraw(ctx context.Context) connector.LaunchWithdrawal {
	result, err := l.Folders.Withdraw(ctx, WithdrawCommand{Facts: l.Facts})
	if err != nil {
		return connector.LaunchWithdrawal{Status: Unknown, Code: rules.CodeWriteFailed}
	}
	return connector.LaunchWithdrawal{Status: result.Status, Code: result.Code, Settled: result.Settled,
		Drifts: result.Drifts, Vanished: result.Vanished, Withdrawn: result.Withdrawn}
}
