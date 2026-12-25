// Package connection publishes the connection that a Full check would go over to
// the owner of that check. It maps values only, and it is not registered with
// desktop IPC or any tool.
//
// Asking may renew the approval that the settings still grant, as every admission
// does, and changes nothing else. So every failure is of kind failure.Refused and
// carries the code the owner of the app is answered with.
package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// owner is what this contract asks of the owner of the connection checks.
type owner interface {
	Current(context.Context, app.CurrentQuery) (*app.CurrentResult, error)
}

// Contract is the connection of one launch root.
type Contract struct{ owner owner }

// New publishes the owner that also judges a Ping.
func New(service owner) *Contract { return &Contract{owner: service} }

type CurrentRequest struct{}

// CurrentResponse names the running connection and the ChatGPT app chosen for it.
type CurrentResponse struct {
	App                                     string
	RuntimeGeneration                       string
	ConnectorGeneration, ComputerGeneration uint64
}

// Current is the connection now, or the first cause that there is none to check.
func (c *Contract) Current(ctx context.Context, _ CurrentRequest) (*CurrentResponse, error) {
	got, err := c.owner.Current(ctx, app.CurrentQuery{})
	if err != nil {
		cause := domain.CheckUnreadable
		errors.As(err, &cause)
		return nil, failure.Wrap(failure.Refused, cause.Error(), err)
	}
	return &CurrentResponse{App: got.App, RuntimeGeneration: got.RuntimeGeneration,
		ConnectorGeneration: got.ConnectorGeneration, ComputerGeneration: got.ComputerGeneration}, nil
}
