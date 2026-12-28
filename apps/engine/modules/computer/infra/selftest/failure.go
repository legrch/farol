// Package selftest bridges the Computer self-test to the module's own
// contracts: it gives the self-test the failures it hands on, classifies each
// effect's error and makes each workspace check's call. It maps every fact
// exactly, and decides nothing a step reports.
package selftest

import (
	"errors"

	mutationdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// Invalid is the mutation contract's refusal of a request.
func Invalid() error {
	return &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
}

// Failure classifies one self-test effect's error: whether it is an
// unsettled connector mutation, and the mutation and workspace failures it
// carries. An error that the owner of the mutations marked for its contract is
// first mapped as that contract maps it; any other passes unchanged. A nil
// error stays nil.
func Failure(err error) error {
	if err == nil {
		return nil
	}
	err = mutationct.ConnectorFailure(err)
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
