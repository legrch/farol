package archive_test

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

type recordValidator struct{ err error }

func (v recordValidator) Validate(handoff.Record) error { return v.err }

type retiredInput struct {
	selection store.PreservedRecoverySelection
	observed  store.PreservedRecoveryObservation
	head      *repo.HandoffHead
	retired   *capability.RecordedEmptyRetirement
	validator capability.EmptyRecoveryRecordValidator
}

// Synthetic metadata only: a terminated, acknowledged, never-consumed empty
// retirement of the currently selected Chat.
func retiredFixture() retiredInput {
	s, o := fixture()
	s.HandoffDigest, o.HandoffDigest, o.HandoffSteps = [32]byte{3}, [32]byte{3}, 3
	o.RetirementPresent, o.WriteCount = true, 0
	publication := handoff.Publication{Binding: handoff.Binding{
		ProfileID: s.Current.Scope.ProfileID, BackendGeneration: s.Current.Scope.BackendGeneration,
		ParentRoot: s.Current.ParentRoot, ChatRoot: s.Current.ChatRoot,
		HostLifetimeID: "retired-host", ChildLaunchID: "retired-child",
	}}
	exit := 0
	record := &handoff.Record{
		Stage: handoff.Terminated, Publication: publication,
		Receipt:  journal.RetirementReceipt{Write: journal.RetirementWrite{Scope: o.Scope, Root: o.ChatRoot, PreviousRevision: 4, Revision: 5}},
		ACK:      &handoff.ACK{Publication: publication},
		Terminal: &handoff.Terminal{Publication: publication, KnownACKDigest: [32]byte{4}, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &exit},
	}
	return retiredInput{s, o, &repo.HandoffHead{Record: record, Digest: [32]byte{3}, EmptyRetirementChain: true}, &capability.RecordedEmptyRetirement{PreviousRevision: 4, Revision: 5}, recordValidator{}}
}

func (in retiredInput) run() (*store.PreservedRecoveryPlan, error) {
	return (archive.Policy{}).SelectRetiredEmpty(in.selection, in.observed, in.head, in.retired, in.validator)
}

func TestRetiredEmptySelectionRequiresEveryWitness(t *testing.T) {
	in := retiredFixture()
	if p, err := in.run(); err != nil || p == nil || p.ArchiveName != "chat-retired-"+in.selection.OperationID || p.Selection != in.selection {
		t.Fatalf("exact empty retirement refused: %+v %v", p, err)
	}
	failed := 1
	for name, change := range map[string]func(*retiredInput){
		"no retirement":      func(in *retiredInput) { in.observed.RetirementPresent = false },
		"write":              func(in *retiredInput) { in.observed.WriteCount = 1 },
		"turn":               func(in *retiredInput) { in.observed.TurnCount = 1 },
		"plan":               func(in *retiredInput) { in.observed.PlanCount = 1 },
		"result":             func(in *retiredInput) { in.observed.ResultCount = 1 },
		"unresolved results": func(in *retiredInput) { in.observed.ResultsUnresolved = true },
		"no metadata":        func(in *retiredInput) { in.retired = nil },
		"retired turn":       func(in *retiredInput) { in.retired.TurnCount = 1 },
		"no head":            func(in *retiredInput) { in.head = nil },
		"no record":          func(in *retiredInput) { in.head.Record = nil },
		"nonempty chain":     func(in *retiredInput) { in.head.EmptyRetirementChain = false },
		"no validator":       func(in *retiredInput) { in.validator = nil },
		"invalid record":     func(in *retiredInput) { in.validator = recordValidator{errors.New("invalid")} },
		"crossed head":       func(in *retiredInput) { in.head.Digest = [32]byte{9} },
		"short chain":        func(in *retiredInput) { in.observed.HandoffSteps = 2 },
		"not terminated":     func(in *retiredInput) { in.head.Record.Stage = "other" },
		"no acknowledgement": func(in *retiredInput) { in.head.Record.ACK = nil },
		"no terminal":        func(in *retiredInput) { in.head.Record.Terminal = nil },
		"consumed":           func(in *retiredInput) { in.head.Record.Consumption = &handoff.Consumption{} },
		"crossed ack":        func(in *retiredInput) { in.head.Record.ACK.Publication.Binding.ChildLaunchID = "other" },
		"unknown ack":        func(in *retiredInput) { in.head.Record.Terminal.KnownACKDigest = [32]byte{} },
		"failed exit":        func(in *retiredInput) { in.head.Record.Terminal.ExitCode = &failed },
		"no exit code":       func(in *retiredInput) { in.head.Record.Terminal.ExitCode = nil },
		"signal":             func(in *retiredInput) { in.head.Record.Terminal.Signal = "SIGKILL" },
		"crossed root":       func(in *retiredInput) { in.head.Record.Receipt.Write.Root.Inode++ },
		"written turns":      func(in *retiredInput) { in.head.Record.Receipt.Write.Turns = []journal.RetirementTurn{{}} },
		"crossed revision":   func(in *retiredInput) { in.retired.Revision++ },
		"crossed previous":   func(in *retiredInput) { in.retired.PreviousRevision++ },
		"same host":          func(in *retiredInput) { in.selection.HostLifetimeID = "retired-host" },
		"same child":         func(in *retiredInput) { in.selection.ChildLaunchID = "retired-child" },
	} {
		t.Run(name, func(t *testing.T) {
			in := retiredFixture()
			change(&in)
			if p, err := in.run(); p != nil || err != recovery.Refused {
				t.Fatalf("unsafe retirement selected: %+v %v", p, err)
			}
		})
	}
}
