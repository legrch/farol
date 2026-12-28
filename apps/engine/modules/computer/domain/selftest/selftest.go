// Package selftest holds the facts of one self-test of a connected folder: what
// its effects on the scratch fixture answered and what its history lists.
package selftest

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Scratch is the ordinary owner engine's answer for one scratch: its
// operation, workspace and generation, phase and publication, whether it has a
// receipt with the receipt's directory, its binding, and the code of its
// recorded failure, empty when it has none.
type Scratch struct {
	OperationID, WorkspaceID string
	ComputerGeneration       uint64
	Phase, Publication       string
	Receipt                  bool
	Directory                mutation.DirectoryIdentity
	Scratch                  mutation.ScratchBinding
	FailureCode              string
}

// Removal is the ordinary owner engine's answer for one removal of a
// scratch.
type Removal struct{ Phase, Publication, FailureCode string }

// Outcome is the durable outcome of one self-test effect on a
// scratch fixture: its operation, phase, publication and path, whether it
// has a receipt with the receipt's kind and after digest, and the code of
// its recorded failure, empty when it has none.
type Outcome struct {
	OperationID, Phase, Publication string
	RelativePath                    string
	Receipt                         bool
	ReceiptKind                     string
	AfterSHA256                     string
	FailureCode                     string
}

type HistoryEntry struct {
	Binding mutation.SelfTestBinding
	Phase   mutation.Phase
}

type MarkerHistoryEntry struct {
	Binding mutation.SelfTestBinding
	Phase   mutation.SelfTestMarkerPhase
}
