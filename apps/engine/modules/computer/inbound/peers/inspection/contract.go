// Package inspection publishes Computer's closed store inspections to trusted
// recovery consumers. It is not registered with desktop IPC or any tool.
//
// Every operation runs one closed inspection of an existing store. The visitor
// is required and synchronous: it runs while the store holds its existing lock
// and pins, and the store's full final recheck follows it. To keep the original
// lock order a consumer calls a mutation inspection from inside its access
// visitor. Nothing here creates, repairs, syncs or deletes state, and no value
// conveys recovery, settlement, maintenance or process authority.
//
// Errors are returned unchanged, so callers keep the stores' own refusal and
// error classification.
package inspection

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type AccessBinding struct{ ProfileID, OwnerID, ComputerID string }

type AccessStatus struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}

type AccessInspection struct {
	Binding AccessBinding
	Digest  [32]byte
	Status  AccessStatus
}

type Root struct {
	Path          string
	Device, Inode uint64
	OwnerUID      uint32
}

type Selection struct{ OwnerID, ProfileID, ComputerID string }

type Identity struct {
	OperationID, OwnerID, SessionID, TaskID string
	TaskEpoch                               uint64
	ParticipantID                           string
	Scope, ProfileID, ComputerID            string
}

type ConnectorOrigin struct {
	BuildID, BackendGeneration, RuntimeID            string
	ConnectorGeneration                              uint64
	SessionID, TaskID, ParticipantID, TurnID, CallID string
	TaskEpoch, Generation                            uint64
	Operation                                        string
}

type DirectoryIdentity struct{ Device, Inode string }

type ScratchBinding struct {
	RunID, Root, Leaf string
	RootIdentity      DirectoryIdentity
	ExpectedInventory string
}

// Binding is the full immutable mutation binding a selected record must match.
type Binding struct {
	Identity                   Identity
	WorkspaceID, RequestDigest string
	ComputerGeneration         uint64
	RelativePath               string
	Connector                  ConnectorOrigin
	Scratch                    ScratchBinding
}

type SettledRecord struct {
	Key, SHA256 string
	Binding     Binding
}

type PreservedRecord struct {
	Key, SHA256  string
	OutputParent string `json:",omitempty"`
	Identity     Identity
}

type OwnerRecord struct {
	Key, SHA256 string
	Binding     Binding
}

type RetainedRecord struct {
	Key, SHA256 string
	Identity    Identity
}

type SettledInspection struct {
	Root                            Root
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [2]RetainedRecord
}

type InterruptedInspection struct {
	Root                            Root
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [5]RetainedRecord
}

type PreservedInspection struct {
	Root                            Root
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []RetainedRecord
	ReservedProcesses               int
}

type EmptyInspection struct {
	Root                            Root
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
}

type OwnerInspection struct {
	Root                            Root
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []RetainedRecord
}

type InspectAccessRequest struct {
	Root     string
	Binding  AccessBinding
	Expected [32]byte
	Visit    func(AccessInspection) error
}
type InspectAccessResponse struct{}

type InspectSettledRequest struct {
	Root      Root
	Selection Selection
	Expected  []SettledRecord
	Visit     func(SettledInspection) error
}
type InspectSettledResponse struct{}

type InspectInterruptedRequest struct {
	Root      Root
	Selection Selection
	Expected  []SettledRecord
	Visit     func(InterruptedInspection) error
}
type InspectInterruptedResponse struct{}

// A non-empty BeforeBootSession selects the machine-restart inspection pinned
// to that boot session; it remains unsupported where the store is unsupported.
type InspectPreservedRequest struct {
	Root              Root
	Selection         Selection
	Expected          []PreservedRecord
	BeforeBootSession string
	Visit             func(PreservedInspection) error
}
type InspectPreservedResponse struct{}

type InspectClosedEmptyRequest struct {
	Root  Root
	Visit func(EmptyInspection) error
}
type InspectClosedEmptyResponse struct{}

type InspectOwnerRequest struct {
	Root      Root
	Selection Selection
	Expected  []OwnerRecord
	Visit     func(OwnerInspection) error
}
type InspectOwnerResponse struct{}

// InspectEmptyRequest opens no writer lock and has no visitor.
type InspectEmptyRequest struct{ Root Root }
type InspectEmptyResponse struct{ Inspection EmptyInspection }

// inspector is what this contract asks of the inspection service.
type inspector interface {
	InspectAccess(context.Context, service.InspectAccessQuery) (*service.InspectAccessResult, error)
	InspectSettled(context.Context, service.InspectSettledQuery) (*service.InspectSettledResult, error)
	InspectInterrupted(context.Context, service.InspectInterruptedQuery) (*service.InspectInterruptedResult, error)
	InspectPreserved(context.Context, service.InspectPreservedQuery) (*service.InspectPreservedResult, error)
	InspectClosedEmpty(context.Context, service.InspectClosedEmptyQuery) (*service.InspectClosedEmptyResult, error)
	InspectOwner(context.Context, service.InspectOwnerQuery) (*service.InspectOwnerResult, error)
	InspectEmpty(context.Context, service.InspectEmptyQuery) (*service.InspectEmptyResult, error)
}

type Contract struct{ service inspector }

func New(s inspector) *Contract { return &Contract{service: s} }

func (c *Contract) InspectAccess(ctx context.Context, r InspectAccessRequest) (*InspectAccessResponse, error) {
	var visit func(inspection.AccessInspection) error
	if r.Visit != nil {
		visit = func(v inspection.AccessInspection) error {
			return r.Visit(AccessInspection{Binding: AccessBinding{ProfileID: v.Binding.ProfileID, OwnerID: v.Binding.OwnerID, ComputerID: v.Binding.ComputerID}, Digest: v.Digest, Status: AccessStatus{Revision: v.Status.Revision, Generation: v.Status.Generation, ApprovalPresent: v.Status.ApprovalPresent}})
		}
	}
	if _, err := c.app().InspectAccess(ctx, service.InspectAccessQuery{Root: r.Root, Binding: inspection.AccessBinding{ProfileID: r.Binding.ProfileID, OwnerID: r.Binding.OwnerID, ComputerID: r.Binding.ComputerID}, Expected: r.Expected, Visit: visit}); err != nil {
		return nil, err
	}
	return &InspectAccessResponse{}, nil
}

func (c *Contract) InspectSettled(ctx context.Context, r InspectSettledRequest) (*InspectSettledResponse, error) {
	var visit func(inspection.SettledInspection) error
	if r.Visit != nil {
		visit = func(v inspection.SettledInspection) error {
			out := SettledInspection{Root: root(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
			for i, record := range v.Retained {
				out.Retained[i] = retained(record)
			}
			return r.Visit(out)
		}
	}
	if _, err := c.app().InspectSettled(ctx, service.InspectSettledQuery{Root: portRoot(r.Root), Selection: selection(r.Selection), Expected: settled(r.Expected), Visit: visit}); err != nil {
		return nil, err
	}
	return &InspectSettledResponse{}, nil
}

func (c *Contract) InspectInterrupted(ctx context.Context, r InspectInterruptedRequest) (*InspectInterruptedResponse, error) {
	var visit func(inspection.InterruptedInspection) error
	if r.Visit != nil {
		visit = func(v inspection.InterruptedInspection) error {
			out := InterruptedInspection{Root: root(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
			for i, record := range v.Retained {
				out.Retained[i] = retained(record)
			}
			return r.Visit(out)
		}
	}
	if _, err := c.app().InspectInterrupted(ctx, service.InspectInterruptedQuery{Root: portRoot(r.Root), Selection: selection(r.Selection), Expected: settled(r.Expected), Visit: visit}); err != nil {
		return nil, err
	}
	return &InspectInterruptedResponse{}, nil
}

func (c *Contract) InspectPreserved(ctx context.Context, r InspectPreservedRequest) (*InspectPreservedResponse, error) {
	var visit func(inspection.PreservedInspection) error
	if r.Visit != nil {
		visit = func(v inspection.PreservedInspection) error {
			return r.Visit(PreservedInspection{Root: root(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode, Retained: retainedList(v.Retained), ReservedProcesses: v.ReservedProcesses})
		}
	}
	var expected []inspection.PreservedRecord
	if r.Expected != nil {
		expected = make([]inspection.PreservedRecord, len(r.Expected))
		for i, record := range r.Expected {
			expected[i] = inspection.PreservedRecord{Key: record.Key, SHA256: record.SHA256, OutputParent: record.OutputParent, Identity: identity(record.Identity)}
		}
	}
	if _, err := c.app().InspectPreserved(ctx, service.InspectPreservedQuery{Root: portRoot(r.Root), Selection: selection(r.Selection), Expected: expected, BeforeBootSession: r.BeforeBootSession, Visit: visit}); err != nil {
		return nil, err
	}
	return &InspectPreservedResponse{}, nil
}

func (c *Contract) InspectClosedEmpty(ctx context.Context, r InspectClosedEmptyRequest) (*InspectClosedEmptyResponse, error) {
	var visit func(inspection.EmptyInspection) error
	if r.Visit != nil {
		visit = func(v inspection.EmptyInspection) error { return r.Visit(empty(v)) }
	}
	if _, err := c.app().InspectClosedEmpty(ctx, service.InspectClosedEmptyQuery{Root: portRoot(r.Root), Visit: visit}); err != nil {
		return nil, err
	}
	return &InspectClosedEmptyResponse{}, nil
}

func (c *Contract) InspectOwner(ctx context.Context, r InspectOwnerRequest) (*InspectOwnerResponse, error) {
	var visit func(inspection.OwnerInspection) error
	if r.Visit != nil {
		visit = func(v inspection.OwnerInspection) error {
			return r.Visit(OwnerInspection{Root: root(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode, Retained: retainedList(v.Retained)})
		}
	}
	var expected []inspection.OwnerRecord
	if r.Expected != nil {
		expected = make([]inspection.OwnerRecord, len(r.Expected))
		for i, record := range r.Expected {
			expected[i] = inspection.OwnerRecord{Key: record.Key, SHA256: record.SHA256, Binding: binding(record.Binding)}
		}
	}
	if _, err := c.app().InspectOwner(ctx, service.InspectOwnerQuery{Root: portRoot(r.Root), Selection: selection(r.Selection), Expected: expected, Visit: visit}); err != nil {
		return nil, err
	}
	return &InspectOwnerResponse{}, nil
}

func (c *Contract) InspectEmpty(ctx context.Context, r InspectEmptyRequest) (*InspectEmptyResponse, error) {
	result, err := c.app().InspectEmpty(ctx, service.InspectEmptyQuery{Root: portRoot(r.Root)})
	if err != nil {
		return nil, err
	}
	return &InspectEmptyResponse{Inspection: empty(result.Inspection)}, nil
}

// A contract without a service delegates to a nil one, which reports
// ErrUnavailable.
func (c *Contract) app() inspector {
	if c == nil || c.service == nil {
		return (*service.Service)(nil)
	}
	return c.service
}

func portRoot(r Root) inspection.MutationRoot {
	return inspection.MutationRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func root(r inspection.MutationRoot) Root {
	return Root{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func selection(s Selection) inspection.MutationSelection {
	return inspection.MutationSelection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func identity(i Identity) mutation.Identity {
	return mutation.Identity{OperationID: i.OperationID, OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TaskEpoch: i.TaskEpoch, ParticipantID: i.ParticipantID, Scope: i.Scope, ProfileID: i.ProfileID, ComputerID: i.ComputerID}
}

func identityDTO(i mutation.Identity) Identity {
	return Identity{OperationID: i.OperationID, OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TaskEpoch: i.TaskEpoch, ParticipantID: i.ParticipantID, Scope: i.Scope, ProfileID: i.ProfileID, ComputerID: i.ComputerID}
}

func binding(b Binding) mutation.Binding {
	c, s := b.Connector, b.Scratch
	return mutation.Binding{Identity: identity(b.Identity), WorkspaceID: b.WorkspaceID, RequestDigest: b.RequestDigest, ComputerGeneration: b.ComputerGeneration, RelativePath: b.RelativePath,
		Connector: mutation.ConnectorOrigin{BuildID: c.BuildID, BackendGeneration: c.BackendGeneration, RuntimeID: c.RuntimeID, ConnectorGeneration: c.ConnectorGeneration, SessionID: c.SessionID, TaskID: c.TaskID, ParticipantID: c.ParticipantID, TurnID: c.TurnID, CallID: c.CallID, TaskEpoch: c.TaskEpoch, Generation: c.Generation, Operation: mutation.Kind(c.Operation)},
		Scratch:   mutation.ScratchBinding{RunID: s.RunID, Root: s.Root, Leaf: s.Leaf, RootIdentity: mutation.DirectoryIdentity{Device: s.RootIdentity.Device, Inode: s.RootIdentity.Inode}, ExpectedInventory: s.ExpectedInventory}}
}

// A nil selection stays nil so each store keeps its own empty-set refusal.
func settled(records []SettledRecord) []inspection.SettledRecord {
	if records == nil {
		return nil
	}
	out := make([]inspection.SettledRecord, len(records))
	for i, record := range records {
		out[i] = inspection.SettledRecord{Key: record.Key, SHA256: record.SHA256, Binding: binding(record.Binding)}
	}
	return out
}

func retained(r inspection.RetainedRecord) RetainedRecord {
	return RetainedRecord{Key: r.Key, SHA256: r.SHA256, Identity: identityDTO(r.Identity)}
}

func retainedList(records []inspection.RetainedRecord) []RetainedRecord {
	if records == nil {
		return nil
	}
	out := make([]RetainedRecord, len(records))
	for i, record := range records {
		out[i] = retained(record)
	}
	return out
}

func empty(v inspection.EmptyInspection) EmptyInspection {
	return EmptyInspection{Root: root(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
}
