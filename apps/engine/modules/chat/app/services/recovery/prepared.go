package recovery

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// InspectPreparedCommand selects one prepared recovery. Visit runs inside
// every held claim, between two complete rechecks.
type InspectPreparedCommand struct {
	Input recovery.PreparedEmptyInput
	Visit func(recovery.PreparedEmptyInspection) error
}

// InspectPreparedResult reports a completed inspection; the observation went
// to Visit.
type InspectPreparedResult struct{}

// PreparedObservation checks the new Chat against the prepared selection and
// projects the private diagnostic. observer is the inspecting build.
func PreparedObservation(in recovery.PreparedEmptyInput, chat recovery.RecoveryRoot, head *handoff.Head, life *recovery.LifecycleInspection, result repo.RecoveryResultsObservation, files map[string]store.RecoveryFile, records capability.EmptyRecoveryRecordValidator, digests store.PreparedDigests, observer string) (recovery.PreparedEmptyInspection, error) {
	s := in.Original.Selection
	root := domainjournal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	expected := handoff.Binding{ProfileID: in.Original.Profile.ProfileID, BackendGeneration: s.Next.BackendGeneration, BuildID: s.BuildID, HostLifetimeID: s.HostLifetimeID, ChildLaunchID: s.ChildLaunchID, ParentRoot: s.Current.ParentRoot, ChatRoot: root}
	if root == s.Current.ChatRoot || chat.ProfileID != expected.ProfileID || root.Device != expected.ParentRoot.Device || root.OwnerUID != expected.ParentRoot.OwnerUID || head == nil || head.Record == nil || !head.EmptyRetirementChain || head.Record.Stage != handoff.Acknowledged || head.Record.Publication.Binding != expected || head.Record.Publication.HandoffID != s.OperationID || records.Validate(*head.Record) != nil || life == nil {
		return recovery.PreparedEmptyInspection{}, handoff.Refused
	}
	w := head.Record.Receipt.Write
	if life.Scope != s.Next || life.Root != root || life.WriteCount != 0 || life.TurnCount != 0 || len(life.Incarnations) != 1 || life.Incarnations[0] != s.Next.BackendGeneration || life.Retirement == nil || life.Retirement.TurnCount != 0 || life.Retirement.PreviousRevision != w.PreviousRevision || life.Retirement.Revision != w.Revision || life.SnapshotDigest != head.Record.Receipt.PublicationDigest || result.Scope != s.Next || result.Root != root || result.ResultCount != 0 || result.ClaimDigest == ([32]byte{}) || result.StorageRoot.Device != root.Device || result.StorageRoot.Inode == 0 || result.StorageRoot.OwnerUID != root.OwnerUID || result.StorageRoot == root {
		return recovery.PreparedEmptyInspection{}, handoff.Refused
	}
	canonical, err := digests.RecordDigest(*head.Record)
	if err != nil || canonical != head.Digest {
		return recovery.PreparedEmptyInspection{}, handoff.Refused
	}
	digest, err := digests.FilesDigest(files)
	if err != nil {
		return recovery.PreparedEmptyInspection{}, handoff.Refused
	}
	p := head.Record.Publication
	return recovery.PreparedEmptyInspection{Schema: "farol-prepared-empty-inspection/1", ObserverBuildID: observer, ProfileID: expected.ProfileID, Publication: p, Acknowledgement: recovery.Acknowledgement{HandoffID: p.HandoffID, ReceiptDigest: hex.EncodeToString(p.ReceiptDigest[:]), AckDigest: hex.EncodeToString(head.Digest[:])}, LifecycleSHA: hex.EncodeToString(life.SnapshotDigest[:]), ArchiveDigest: hex.EncodeToString(digest[:]), NewChatRoot: root}, nil
}

// sameFiles is reflect.DeepEqual for two archive inventories.
func sameFiles(a, b map[string]store.RecoveryFile) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for name, file := range a {
		if other, ok := b[name]; !ok || other != file {
			return false
		}
	}
	return true
}

// InspectPrepared is the read-only prerequisite for one separately selected
// original partial operation. Access, ACK, results and mutation claims span
// the visitor and final rechecks; lifecycle uses its existing retired-snapshot
// inspector with the same SHA before and after. No owner, reset, ACK,
// terminal, Consume or recovery effect is invoked.
func (s *Service) InspectPrepared(ctx context.Context, cmd InspectPreparedCommand) (*InspectPreparedResult, error) {
	if err := s.inspectPrepared(ctx, cmd.Input, cmd.Visit); err != nil {
		return nil, err
	}
	return &InspectPreparedResult{}, nil
}

func (s *Service) inspectPrepared(ctx context.Context, in recovery.PreparedEmptyInput, visit func(recovery.PreparedEmptyInspection) error) (resultErr error) {
	if ctx == nil || ctx.Err() != nil || visit == nil || !recovery.PreparedNamed(in, s.deps.ValidID) || !recovery.PreparedPinned(in, s.deps.Profiles.Valid(in.Original.Profile)) {
		return handoff.Refused
	}
	in.Original.Mutations = append([]recovery.ComputerSettledRecord(nil), in.Original.Mutations...)
	o := in.Original
	q, err := s.deps.Profiles.Qualify(o.Profile)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, q.Close()) }()
	computer, chat, err := q.Roots()
	task, taskErr := q.TaskRoot()
	if err != nil || taskErr != nil {
		return errors.Join(err, taskErr)
	}
	newRoot := domainjournal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	if newRoot == o.Selection.Current.ChatRoot || newRoot.Device != o.Profile.Device || newRoot.OwnerUID != o.Selection.Current.ParentRoot.OwnerUID {
		return handoff.Refused
	}
	computers := s.deps.Computers
	return s.deps.Namespaces.WithTask(ctx, task, func() error {
		return computers.InspectAccess(ctx, computer.Path, recovery.ComputerAccessBinding{ProfileID: o.Profile.ProfileID, OwnerID: o.OwnerID, ComputerID: o.ComputerID}, o.AccessDigest, func(recovery.ComputerAccessInspection) (resultErr error) {
			expected := handoff.Binding{ProfileID: o.Profile.ProfileID, BackendGeneration: o.Selection.Next.BackendGeneration, BuildID: o.Selection.BuildID, HostLifetimeID: o.Selection.HostLifetimeID, ChildLaunchID: o.Selection.ChildLaunchID, ParentRoot: o.Selection.Current.ParentRoot, ChatRoot: newRoot}
			h, err := s.deps.Journals.Acknowledged(ctx, o.Profile, chat, expected, o.Selection.OperationID)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, h.Close()) }()
			r, err := s.deps.Journals.Results(ctx, chat, o.Selection.Next)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, r.Close()) }()
			pending, err := s.deps.Archive.Pending(in)
			if err != nil {
				return err
			}
			files, err := s.deps.Archive.Archived(ctx, in)
			if err != nil {
				return err
			}
			var baseline *recovery.LifecycleInspection
			var observed recovery.PreparedEmptyInspection
			verify := func() error {
				if ctx.Err() != nil {
					return handoff.Refused
				}
				c, ch, e := q.Roots()
				t, te := q.TaskRoot()
				if e != nil || te != nil || c != computer || ch != chat || t != task {
					return handoff.Refused
				}
				if err := errors.Join(h.Verify(), r.Verify()); err != nil {
					return err
				}
				if err := s.deps.Namespaces.Namespaces(ctx, computer, chat, task, 2); err != nil {
					return err
				}
				currentPending, e := s.deps.Archive.Pending(in)
				if e != nil || currentPending != pending {
					return handoff.Refused
				}
				currentFiles, e := s.deps.Archive.Archived(ctx, in)
				if e != nil || !sameFiles(files, currentFiles) {
					return handoff.Refused
				}
				life, e := s.deps.Journals.Inspect(ctx, chat)
				if e != nil || baseline != nil && life.SnapshotDigest != baseline.SnapshotDigest {
					return handoff.Refused
				}
				rv, e := r.Observation()
				if e != nil {
					return e
				}
				v, e := PreparedObservation(in, chat, h.Observation(), life, rv, files, s.deps.Records, s.deps.Archive, s.deps.BuildID)
				if e != nil {
					return e
				}
				if baseline == nil {
					baseline, observed = life, v
				}
				return nil
			}
			return computers.InspectSettled(ctx, recovery.ComputerRoot{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID}, peer.ComputerSelection{OwnerID: o.OwnerID, ProfileID: o.Profile.ProfileID, ComputerID: o.ComputerID}, o.Mutations, func(recovery.ComputerSettledInspection) error {
				if err := verify(); err != nil {
					return err
				}
				callbackErr := visit(observed)
				return errors.Join(callbackErr, verify())
			})
		})
	})
}
