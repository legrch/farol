package inspection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// TerminatedQuery selects one terminated-profile inspection. Visit is trusted
// observation code, not an effect callback: it runs once inside every held
// claim, between two complete rechecks, and must not change the inspected
// roots or journals, reenter their owners or defer work.
type TerminatedQuery struct {
	Input store.TerminatedProfileInput
	Visit func(recovery.TerminatedProfileInspection) error
}

// TerminatedResult reports a completed inspection; the observation went to
// Visit.
type TerminatedResult struct{}

// Terminated observes one existing normally terminated, completely empty Chat
// history and its exact settled File outcomes. The Task directory pin, the
// access lock, the handoff, lifecycle and results claims and the mutation
// writer lock span the visitor and every final recheck. Opening owners,
// Consume, recovery preparation, settings writes, profile replacement and
// helper dispatch are absent. A successful return attests storage only.
func (s *Service) Terminated(ctx context.Context, query TerminatedQuery) (*TerminatedResult, error) {
	if err := s.terminated(ctx, query.Input, query.Visit); err != nil {
		return nil, err
	}
	return &TerminatedResult{}, nil
}

// Terminated reports whether in is an admissible selection: canonical
// identifiers, a valid profile binding, the running build, the publication's
// roots under the selected profile, nonzero digests and exactly two mutations.
func (r Rules) Terminated(in store.TerminatedProfileInput) bool {
	b := in.Publication.Binding
	for _, id := range []string{in.OwnerID, in.ComputerID, b.ProfileID, b.BackendGeneration, b.BuildID, b.HostLifetimeID, b.ChildLaunchID, in.Publication.HandoffID} {
		if !r.ValidID(id) {
			return false
		}
	}
	return r.Valid(in.Profile) && b.BuildID == r.BuildID && b.ProfileID == in.Profile.ProfileID &&
		b.ParentRoot.Device == in.Profile.Device && b.ParentRoot.Inode == in.Profile.Inode &&
		b.ChatRoot.Device == b.ParentRoot.Device && b.ChatRoot.Inode != 0 && b.ChatRoot != b.ParentRoot && b.ChatRoot.OwnerUID == b.ParentRoot.OwnerUID &&
		in.Publication.ReceiptDigest != ([32]byte{}) && in.KnownACKDigest != ([32]byte{}) && in.AccessDigest != ([32]byte{}) && len(in.Mutations) == 2
}

// matches joins the module scanners' canonical observations, made under their
// original claims, to the independently selected original facts.
func (s *Service) matches(in store.TerminatedProfileInput, chat recovery.RecoveryRoot, h repo.TerminatedHandoffObservation, l repo.RecoveryLifecycleObservation, r repo.RecoveryResultsObservation) bool {
	b := in.Publication.Binding
	scope := journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	root := journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	if !s.deps.Rules.Terminated(in) || chat.ProfileID != b.ProfileID || root != b.ChatRoot || h.Scope != scope || h.ParentRoot != b.ParentRoot || h.ChatRoot != root ||
		h.Publication != in.Publication || h.HeadStage != handoff.Terminated || h.NextBinding != (handoff.Binding{}) || h.AttemptID != "" ||
		h.Head == nil || h.Head.Record == nil || !h.Head.EmptyRetirementChain || h.Head.Digest != h.HeadDigest || h.HeadDigest == ([32]byte{}) || h.Steps < 3 || h.Steps > 1024 || h.Steps%4 != 3 {
		return false
	}
	record := h.Head.Record
	if s.deps.Records.Validate(*record) != nil || record.Stage != handoff.Terminated || record.Publication != in.Publication || record.Terminal.KnownACKDigest != in.KnownACKDigest || record.Consumption != nil ||
		l.Scope != scope || l.Root != root || l.Retirement == nil || l.Revision != 1 || l.SnapshotDigest != in.Publication.ReceiptDigest ||
		!journal.SameRetirement(record.Receipt.Write, *l.Retirement) || len(l.Incarnations) != (h.Steps+1)/4 || l.Incarnations[len(l.Incarnations)-1] != scope.BackendGeneration ||
		r.Scope != scope || r.Root != root || r.ResultCount != 0 || r.ClaimDigest == ([32]byte{}) || r.StorageRoot.Device != root.Device || r.StorageRoot.Inode == 0 || r.StorageRoot == root || r.StorageRoot.OwnerUID != root.OwnerUID {
		return false
	}
	return true
}

func (s *Service) terminated(ctx context.Context, in store.TerminatedProfileInput, visit func(recovery.TerminatedProfileInspection) error) (resultErr error) {
	if ctx == nil || ctx.Err() != nil || visit == nil || !s.deps.Rules.Terminated(in) {
		return handoff.Refused
	}
	in.Mutations = append([]recovery.ComputerSettledRecord(nil), in.Mutations...)
	qualified, err := s.deps.Profiles.Qualify(in.Profile)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, qualified.Close()) }()
	computer, chat, err := qualified.Roots()
	if err != nil {
		return err
	}
	task, err := qualified.TaskRoot()
	if err != nil {
		return err
	}
	b := in.Publication.Binding
	if (journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}) != b.ChatRoot || chat.OwnerUID != b.ParentRoot.OwnerUID {
		return handoff.Refused
	}
	scope := journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	return s.deps.Namespaces.WithTask(ctx, task, func() error {
		return s.deps.Computers.InspectAccess(ctx, computer.Path, recovery.ComputerAccessBinding{ProfileID: in.Profile.ProfileID, OwnerID: in.OwnerID, ComputerID: in.ComputerID}, in.AccessDigest, func(access recovery.ComputerAccessInspection) (resultErr error) {
			h, err := s.deps.Handoffs.Handoff(ctx, in.Profile, chat, scope)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, h.Close()) }()
			// The interrupted-retirement lifecycle inspector accepts exactly the
			// retired-empty snapshot shape; it supplies no recovery action.
			l, err := s.deps.Journals.Lifecycle(ctx, chat, scope, true)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, l.Close()) }()
			r, err := s.deps.Journals.Results(ctx, chat, scope)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, r.Close()) }()
			hv, he := h.Observation()
			lv, le := l.Observation()
			rv, re := r.Observation()
			if err := errors.Join(he, le, re); err != nil {
				return err
			}
			if !s.matches(in, chat, hv, lv, rv) {
				return handoff.Refused
			}
			verify := func() error {
				c, ch, e := qualified.Roots()
				t, te := qualified.TaskRoot()
				if ctx.Err() != nil || e != nil || te != nil || c != computer || ch != chat || t != task {
					return handoff.Refused
				}
				if err := errors.Join(h.Verify(), l.Verify(), r.Verify()); err != nil {
					return err
				}
				return s.deps.Namespaces.Namespaces(ctx, computer, chat, task, hv.Steps)
			}
			return s.deps.Computers.InspectSettled(ctx, recovery.ComputerRoot{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID}, peer.ComputerSelection{OwnerID: in.OwnerID, ProfileID: in.Profile.ProfileID, ComputerID: in.ComputerID}, in.Mutations, func(retained recovery.ComputerSettledInspection) error {
				if err := verify(); err != nil {
					return err
				}
				callbackErr := visit(recovery.TerminatedProfileInspection{Scope: scope, Computer: computer, Chat: chat, Task: task, Access: access, Retained: retained,
					HandoffDigest: hv.HeadDigest, HandoffSteps: hv.Steps, LifecycleDigest: lv.SnapshotDigest, ResultClaimDigest: rv.ClaimDigest})
				return errors.Join(callbackErr, verify())
			})
		})
	})
}
