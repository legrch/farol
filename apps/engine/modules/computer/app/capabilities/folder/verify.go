package folder

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Verify binds the folder by the owner's explicit act, inspects it under the
// exact published approval and records what it saw, only if the folder is still
// the one measured.
func (s *Capability) Verify(ctx context.Context, params capabilityport.FolderVerifyParams) (connector.AuthorityVerified, error) {
	facts := params.Facts
	asked := params.Verification

	v := &verification{
		s:     s,
		facts: facts,
		asked: asked,
	}
	// Refused at once while a start or a change is under way, as while a
	// connector runs; none begins until this ends.
	if s.deps.Slot != nil {
		release := s.deps.Slot.Check()
		if release == nil {
			return v.refuse(folder.CodeConnector), nil
		}
		defer release()
	}
	state, shown := s.state(ctx)
	generation := state.Computer.Generation
	if shown && asked.Generation != nil && *asked.Generation != generation {
		return v.refuse(folder.CodeRootChanged), nil
	}
	w := state.Folder(asked.WorkspaceID)
	if !shown || w == nil {
		return v.refuse(folder.CodeNotFound), nil
	}
	v.evidence, v.unmarked = state.Evidence(w), !state.Step.OutcomeUnknown
	// Binding a folder is the owner's act: an unattended check only confirms.
	if asked.Confirms != nil && v.evidence == nil {
		return v.refuse(folder.CodeUnverified), nil
	}
	var measured *authority.RootIdentity
	// Both measurements and the inspection share one bound.
	waiting, stop := s.readBound(ctx)
	defer stop()
	switch identity, err := s.identity(ctx, waiting, w.Root); {
	case err == nil:
		measured = &identity
	// Not measured is not gone.
	case !errors.Is(err, repoport.RootGone):
		return v.failed(err), nil
	}
	if own := asked.Confirms; own != nil && (measured == nil || *measured != *own) {
		return v.refuse(folder.CodeRootChanged), nil
	}
	if measured == nil {
		return v.stale(ctx, folder.CodeVerification), nil
	}
	// A changed device or inode at the same path is diagnostic only: the folder
	// at the path is the folder, and the saved pair is not rewritten.
	v.drift = folder.Classify(w.RootIdentity, measured)
	if v.evidence == nil {
		if code := v.admission(); code != "" {
			return v.refuse(code), nil
		}
		kept, cancel := s.kept(ctx)
		defer cancel()
		bound := s.deps.Records.Record(kept, request.Bound(settings.BindCommand{
			WorkspaceID:      w.WorkspaceID,
			ExpectedRevision: state.Revision,
			ExpectedRoot:     w.Root,
			RootIdentity:     *measured,
		}))
		if bound.Status != connector.RecordDone {
			return v.answer(bound.Outcome()), nil
		}
		v.wrote = true
		state, shown = s.state(ctx)
		if w = state.Folder(asked.WorkspaceID); !shown || w == nil {
			return v.refuse(folder.CodeNotFound), nil
		}
		// Binding can itself advance the approval. A guide may follow that
		// write, but never a later change to the approval.
		generation = state.Computer.Generation
		if asked.Generation != nil {
			saved, err := settings.Read(bound.Document)
			binding := saved.Folder(asked.WorkspaceID)
			if err != nil || saved.Computer.Generation != generation || binding == nil ||
				binding.RootIdentity == nil || *binding.RootIdentity != *measured ||
				w.RootIdentity == nil || *w.RootIdentity != *measured || w.Root != binding.Root {
				return v.refuse(folder.CodeRootChanged), nil
			}
		}
	}
	seen, code, lost, failed := s.inspect(ctx, waiting, generation, *w, *measured)
	switch {
	case failed != nil:
		return v.failed(failed), nil
	case lost:
		return v.answer(connector.Uncertain(folder.Reads.Code(code))), nil
	// The root can change, vanish or become unsafe between the measurement and
	// the inspection. Any other failure leaves the evidence alone.
	case folder.Withdraws(code):
		return v.stale(ctx, code), nil
	case code != "":
		return v.refuse(folder.Reads.Code(code)), nil
	}
	if asked.Confirms != nil && !folder.SameLayout(w.GitMetadata, seen.Git) {
		return v.refuse(folder.CodeVerification), nil
	}
	// The inspection takes a moment and a connector may have started meanwhile,
	// so the command is admitted again right before it commits.
	if code := v.admission(); code != "" {
		return v.refuse(code), nil
	}
	recorded, valid := v.record(ctx, *w, generation, *measured, seen)
	switch {
	case !valid:
		return v.refuse(folder.CodeInput), nil
	case recorded.Status != connector.RecordDone:
		return v.answer(recorded.Outcome()), nil
	}
	// A record that is done with a code says what of it could not be confirmed.
	out := v.answer(recorded.Outcome())
	if v.wrote && asked.Generation != nil && recorded.Code == "" {
		out.Binding = &folder.Binding{
			WorkspaceID:        w.WorkspaceID,
			CheckID:            asked.CheckID,
			RootIdentity:       *measured,
			Generation:         generation,
			VerifiedGeneration: recorded.Document.Count("computer.generation"),
		}
	}
	out.WritableByOthers = seen.WritableByOthers
	return out, nil
}

// verification is one attempt of a command.
type verification struct {
	s     *Capability
	facts folder.Facts
	asked authority.Verification
	// Only evidence held before measurement can be withdrawn.
	evidence *settings.Observation
	drift    folder.Drift
	// unmarked: no unknown file effect was marked as the check began.
	unmarked bool
	// wrote: the folder was bound, so nothing that follows is a refusal.
	wrote bool
}

func (v *verification) answer(outcome connector.Outcome) connector.AuthorityVerified {
	if v.wrote && outcome.Status == connector.RecordRefused {
		outcome.Status = connector.RecordDone
	}
	return connector.AuthorityVerified{
		Recorded: connector.Recorded{
			Status: outcome.Status,
			Code:   outcome.Code,
		},
		Drift: v.drift,
	}
}

func (v *verification) refuse(code string) connector.AuthorityVerified {
	return v.answer(connector.Declined(code))
}

// stale answers a refusal of a bound folder and withdraws its evidence first, so
// that a row cannot keep claiming access that will be refused. That only reduces
// authority. It never runs while a connector holds the approval, and
// a withdrawal that fails is answered instead of the refusal.
func (v *verification) stale(ctx context.Context, code string) connector.AuthorityVerified {
	facts := v.facts
	if v.evidence == nil || v.s.running(facts) {
		return v.refuse(code)
	}
	before := v.s.deps.Records.Current(ctx)
	kept, cancel := v.s.kept(ctx)
	defer cancel()
	recorded := v.s.deps.Records.Record(kept, request.Withdrawn([]settings.Observation{*v.evidence}, facts.Closed))
	switch {
	// The saved evidence moved on: the refusal itself stands.
	case recorded.Status != connector.RecordDone && recorded.Code == folder.CodeRootChanged:
		return v.refuse(code)
	// A save with a code says what of it could not be recorded, which the owner
	// is told over the folder's own refusal.
	case recorded.Status != connector.RecordDone || recorded.Code != "":
		return v.answer(recorded.Outcome())
	case before != nil && recorded.Document != nil && recorded.Document.Count("revision") == before.Count("revision"):
		return v.refuse(code)
	}
	return v.answer(connector.Outcome{
		Status: connector.RecordDone,
		Code:   code,
	})
}

// failed answers a folder that could not be measured: nothing is withdrawn or
// recorded.
func (v *verification) failed(err error) connector.AuthorityVerified {
	out := v.refuse(folder.CodeVerification)
	out.Unread = unread(err)
	return out
}

// admission judges the command as the desktop facts and the connector now are.
func (v *verification) admission() string {
	if v.s.running(v.facts) {
		return folder.CodeConnector
	}
	return ""
}

// record writes one verification, false for values the document cannot carry.
func (v *verification) record(ctx context.Context, w snapshot.Workspace, generation uint64,
	measured authority.RootIdentity, seen capabilityport.FolderInspection) (connector.Recorded, bool) {
	s, asked := v.s, v.asked
	verification, valid := folder.VerificationOf(w.Access, asked.Runtime, s.deps.BuildID, asked.CheckID, measured, seen.Git)
	if !valid {
		return connector.Recorded{}, false
	}
	at := settings.Moment(s.deps.Now())
	root := w.Root
	kept, cancel := s.kept(ctx)
	defer cancel()
	return s.deps.Records.Record(kept, request.Verified(settings.VerifyCommand{
		WorkspaceID:        w.WorkspaceID,
		Profile:            verification.Profile,
		RuntimeGeneration:  verification.RuntimeGeneration,
		BuildID:            s.deps.BuildID,
		Protocol:           verification.Protocol,
		CheckID:            asked.CheckID,
		CheckedAt:          at,
		VerifiedAt:         at,
		RootIdentity:       measured,
		WritableByOthers:   seen.WritableByOthers,
		GitMetadata:        &settings.Next[authority.GitMetadata]{Value: seen.Git},
		ExpectedGeneration: &generation,
		ExpectedRoot:       &root,
		Unmarked:           v.unmarked,
	}, asked.Revision)), true
}
