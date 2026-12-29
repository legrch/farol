package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	mutation "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/files"
)

func connectorMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	var err error
	s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.open(t, s, "open", in)
	return s, access, journal, native, in
}

func connectorWriteFixture() mutationct.ConnectorRequest {
	return mutationct.ConnectorRequest{WorkspaceID: "work", Operation: mutationct.Write{RelativePath: "note.md", Content: "new"}}
}

// mutate and observeMutation drive one connector mutation through the
// mutation service, as the desktop methods and the self-test steps do.
func (s *computerConnector) mutate(ctx context.Context, slot *session.Slot[*ConnectorParts], operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	var command mutationsvc.ConnectorCommand
	mutationct.FillConnectorCommand(&command, request)
	return mutationct.ConnectorMutate(mutationsvc.For(s.Edits().Connector(), s.SlotPort(slot)).Mutate(ctx, mutationsvc.MutateCommand{OperationID: operation, CallID: call,
		Request: command}))
}

// computerMutationDependencies is the write owners a test composes over.
type computerMutationDependencies = computercapability.MutationOwners

// unservedJournal holds what a journal double does not serve, one level below
// what it does.
type unservedJournal struct{ computerrepo.MutationJournal }

// emptyProcessJournal is a working journal that holds no process: it reserves
// and publishes none, and has none to read.
type emptyProcessJournal struct{}

func (emptyProcessJournal) ConnectorProcessReservation(processdomain.ConnectorScope) (computerrepo.ProcessReservation, error) {
	return nil, errors.New("no reservation")
}

func (emptyProcessJournal) PublishProcessTerminal(context.Context, processdomain.Completion) (string, error) {
	return "", errors.New("no publication")
}

func (emptyProcessJournal) LoadProcessTerminal(context.Context, mutation.Identity) (*processdomain.Completion, error) {
	return nil, nil
}

func (emptyProcessJournal) LoadProcessOutput(context.Context, mutation.Identity, string, []processdomain.OutputChunk) ([][]byte, error) {
	return nil, errors.New("no such output")
}

type chatMutationJournal struct {
	// The self-test's records are no part of this double.
	unservedJournal
	emptyProcessJournal
	records               map[mutation.Identity]mutation.State
	admits, saves, loads  int
	admitFault, saveFault string
	beforeAdmit           func()
}

func (j *chatMutationJournal) Admit(_ context.Context, input *mutation.State) (computerrepo.MutationAdmission, error) {
	j.admits++
	if j.beforeAdmit != nil {
		j.beforeAdmit()
	}
	if j.admitFault == "before" {
		return computerrepo.MutationAdmission{}, errors.New("controlled uncertain admit")
	}
	key := input.Binding().Identity
	if old, ok := j.records[key]; ok {
		copy := old.Clone()
		return computerrepo.MutationAdmission{Status: computerrepo.MutationExisting, Record: &copy}, nil
	}
	j.records[key] = input.Clone()
	if j.admitFault == "after" {
		return computerrepo.MutationAdmission{}, errors.New("controlled lost admit ACK")
	}
	copy := input.Clone()
	status := computerrepo.MutationAdmitted
	if j.admitFault == "existing" {
		status = computerrepo.MutationExisting
	}
	return computerrepo.MutationAdmission{Status: status, Record: &copy}, nil
}

func (j *chatMutationJournal) Save(_ context.Context, input *mutation.State) error {
	j.saves++
	if j.saveFault == "before" {
		return errors.New("controlled uncertain Save")
	}
	key := input.Binding().Identity
	old, ok := j.records[key]
	if !ok {
		return errors.New("missing controlled intent")
	}
	next, err := old.Apply(*input)
	if err != nil {
		return err
	}
	j.records[key] = next.Clone()
	if j.saveFault == "after" {
		return errors.New("controlled lost Save ACK")
	}
	return nil
}

func (j *chatMutationJournal) Load(_ context.Context, key mutation.Identity) (*mutation.State, error) {
	j.loads++
	old, ok := j.records[key]
	if !ok {
		return nil, nil
	}
	copy := old.Clone()
	return &copy, nil
}

type chatMutationNative struct {
	files.Unasked
	calls int
	after func()
	seen  computerstore.MutationRequest
}

func (n *chatMutationNative) Mutate(ctx context.Context, input computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
	n.calls++
	n.seen = input
	if input.BeforePublish == nil {
		return nil, errors.New("missing original lease check")
	}
	if err := input.BeforePublish(ctx); err != nil {
		return nil, err
	}
	receipt := &computerstore.MutationReceipt{Operation: string(input.Operation.Kind()), RelativePath: input.Operation.Path()}
	var text string
	switch value := input.Operation.(type) {
	case mutation.Write:
		receipt.BeforeSHA256 = value.ExpectedSHA256
		text = value.Content
	case mutation.Edit:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		receipt.Replacements = uint32(len(value.Edits))
		for _, edit := range value.Edits {
			text += edit.NewText
		}
	case mutation.Remove:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		if n.after != nil {
			n.after()
		}
		return receipt, nil
	default:
		return nil, errors.New("unexpected controlled operation")
	}
	receipt.Bytes = uint64(len(text))
	digest := sha256.Sum256([]byte(text))
	receipt.AfterSHA256 = hex.EncodeToString(digest[:])
	if n.after != nil {
		n.after()
	}
	return receipt, nil
}

func chatMutationDependencies() (computerMutationDependencies, *chatMutationJournal, *chatMutationNative) {
	journal := &chatMutationJournal{records: map[mutation.Identity]mutation.State{}}
	native := &chatMutationNative{}
	return computerMutationDependencies{Repository: journal, Native: native, Scratch: native, Digester: filesystem.Digester{}}, journal, native
}
