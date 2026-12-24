// Package selftest bridges the Computer self-test service's ports to the
// module's own contracts: it maps each contract result and error to the
// port's facts exactly, and decides nothing a step reports.
package selftest

import (
	"errors"

	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	mutationdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Failure classifies one self-test effect's error: whether it is an
// unsettled connector mutation, and the mutation and workspace failures it
// carries. A nil error stays nil.
func Failure(err error) error {
	if err == nil {
		return nil
	}
	out := &mutationdomain.SelfTestFailure{Unsettled: mutationct.Unsettled(err)}
	var mutation *mutationct.Failure
	if errors.As(err, &mutation) && mutation != nil {
		out.Mutation = &mutationdomain.SelfTestCode{Code: mutation.Code, Retry: mutation.Retry}
	}
	var workspace *workspacect.Failure
	if errors.As(err, &workspace) && workspace != nil {
		out.Workspace = &mutationdomain.SelfTestCode{Code: workspace.Code, Retry: workspace.Retry}
	}
	return out
}
