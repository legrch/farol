package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

// Launches is the withdrawal of the saved folders that are gone as a launch of
// the connection asks for it. Facts is what this process knows of the desktop.
type Launches struct {
	Folders *Service
	Facts   func() rules.Facts
}

var _ capability.LaunchFolders = Launches{}

// Withdraw makes it once. A failure says nothing about the settings, and nothing
// starts over it.
func (l Launches) Withdraw(ctx context.Context) connector.LaunchWithdrawal {
	result, err := For(l.Folders, l.Facts).Withdraw(ctx, WithdrawCommand{})
	if err != nil {
		return connector.LaunchWithdrawal{Status: connector.RecordUnknown, Code: rules.CodeWriteFailed}
	}
	return connector.LaunchWithdrawal{Status: result.Status, Code: result.Code, Settled: result.Settled,
		Drifts: result.Drifts, Vanished: result.Vanished, Withdrawn: result.Withdrawn}
}

// Admissions samples the desktop before the connector reservation.
func Admissions(facts func() host.Facts, busy func() bool) func() rules.Facts {
	return func() rules.Facts {
		held := facts()
		return rules.Facts{Closed: held.Closed, Connecting: busy()}
	}
}
