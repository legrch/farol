package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// VerifyCommand is the owner's verification of one folder.
type VerifyCommand struct {
	Facts       Facts
	WorkspaceID string
	CheckID     string
	// ExpectedRevision narrows: the result is recorded over exactly that
	// document or not at all.
	ExpectedRevision *uint64
	// Generation pins a guide verification across unrelated settings revisions.
	Generation *uint64
	// Confirms is Farol's own check, which confirms and never grants: the folder
	// has to be the one it measured and the Git layout the one already saved.
	Confirms *authority.RootIdentity
	// Runtime names the desktop's runtime; empty is an offline one.
	Runtime string
}

// VerifyResult is its answer.
type VerifyResult struct {
	Outcome
	// WritableByOthers warns that other users of this machine can write.
	WritableByOthers bool
	// Drift says how the folder at the path compares with the saved pair.
	Drift rules.Drift
	// Unread: the folder was not read within the bound, so nothing about it was
	// judged.
	Unread bool
}

// Verify binds the folder by the owner's explicit act, inspects it under the
// exact published approval and records what it saw, only if the folder is still
// the one measured.
func (s *Service) Verify(ctx context.Context, command VerifyCommand) (*VerifyResult, error) {
	v := &verification{s: s, command: command}
	// Refused at once while a start or a change is under way, as while a
	// connector runs; none begins until this ends.
	if s.deps.Slot != nil {
		release, free := s.deps.Slot.Check()
		if !free {
			return v.refuse(rules.CodeConnector), nil
		}
		defer release()
	}
	state, shown := s.state(ctx)
	generation := state.Computer.Generation
	if shown && command.Generation != nil && *command.Generation != generation {
		return v.refuse(rules.CodeRootChanged), nil
	}
	w := find(state, command.WorkspaceID)
	if !shown || w == nil {
		return v.refuse(rules.CodeNotFound), nil
	}
	v.bound, v.unmarked = w.RootIdentity, !state.Step.OutcomeUnknown
	// Binding a folder is the owner's act: an unattended check only confirms.
	if command.Confirms != nil && v.bound == nil {
		return v.refuse(rules.CodeUnverified), nil
	}
	var measured *authority.RootIdentity
	// Both measurements and the inspection share one bound.
	waiting, stop := s.readBound(ctx)
	defer stop()
	switch identity, err := s.identity(ctx, waiting, w.Root); {
	case err == nil:
		measured = &identity
	// Not measured is not gone.
	case !errors.Is(err, repo.RootGone):
		return v.failed(err), nil
	}
	if own := command.Confirms; own != nil && (measured == nil || *measured != *own) {
		return v.refuse(rules.CodeRootChanged), nil
	}
	if v.bound != nil {
		v.evidence = settings.Observation{WorkspaceID: w.WorkspaceID, Root: w.Root, RootIdentity: *v.bound,
			AccessCheck: w.AccessCheck, Verified: state.Step.Verified}
	}
	if measured == nil {
		return v.stale(ctx, rules.CodeVerification), nil
	}
	// A changed device or inode at the same path is diagnostic only: the folder
	// at the path is the folder, and the saved pair is not rewritten.
	v.drift = rules.Classify(v.bound, measured)
	if v.bound == nil {
		if code := v.admission(); code != "" {
			return v.refuse(code), nil
		}
		kept, cancel := s.kept(ctx)
		defer cancel()
		bound := s.deps.Records.Bind(kept, settings.BindCommand{WorkspaceID: w.WorkspaceID,
			ExpectedRevision: state.Revision, ExpectedRoot: w.Root, RootIdentity: *measured})
		if bound.Status != Done {
			return v.answer(passed(bound)), nil
		}
		v.wrote = true
		state, shown = s.state(ctx)
		if w = find(state, command.WorkspaceID); !shown || w == nil {
			return v.refuse(rules.CodeNotFound), nil
		}
		// Binding can itself advance the approval. A guide may follow that
		// write, but never a later change to the approval.
		generation = state.Computer.Generation
		if command.Generation != nil && (bound.Document == nil || bound.Document.Count("computer.generation") != generation) {
			return v.refuse(rules.CodeRootChanged), nil
		}
	}
	seen, code, lost, skipped := s.inspect(ctx, waiting, generation, *w, *measured)
	switch {
	case skipped:
		return v.failed(errNotRead), nil
	case lost:
		return v.answer(unknown(rules.Reads.Code(code))), nil
	// The root can change, vanish or become unsafe between the measurement and
	// the inspection. Any other failure leaves the evidence alone.
	case rules.Withdraws(code):
		return v.stale(ctx, code), nil
	case code != "":
		return v.refuse(rules.Reads.Code(code)), nil
	}
	// The evidence is published only for the folder measured above, so that a
	// green check and its Git layout come from the same tree.
	switch after, err := s.identity(ctx, waiting, w.Root); {
	case errors.Is(err, repo.RootGone) || err == nil && after != *measured:
		return v.stale(ctx, rules.CodeRootChanged), nil
	case err != nil:
		return v.failed(err), nil
	}
	if command.Confirms != nil && !sameLayout(w.GitMetadata, seen.Git) {
		return v.refuse(rules.CodeVerification), nil
	}
	// The inspection takes a moment and a connector may have started meanwhile,
	// so the command is admitted again right before it commits.
	if code := v.admission(); code != "" {
		return v.refuse(code), nil
	}
	recorded, valid := v.record(ctx, *w, generation, *measured, seen)
	switch {
	case !valid:
		return v.refuse(rules.CodeInput), nil
	case recorded.Status != Done:
		return v.answer(passed(recorded)), nil
	}
	// A record that is done with a code says what of it could not be confirmed.
	out := v.answer(passed(recorded))
	out.WritableByOthers = seen.WritableByOthers
	return out, nil
}

// verification is one attempt of a command.
type verification struct {
	s       *Service
	command VerifyCommand
	// bound and evidence are the folder's as it was before it was measured: a
	// withdrawal never erases a newer check made meanwhile.
	bound    *authority.RootIdentity
	evidence settings.Observation
	drift    rules.Drift
	// unmarked: no unknown file effect was marked as the check began.
	unmarked bool
	// wrote: the folder was bound, so nothing that follows is a refusal.
	wrote bool
}

func (v *verification) answer(outcome Outcome) *VerifyResult {
	if v.wrote && outcome.Status == Refused {
		outcome.Status = Done
	}
	return &VerifyResult{Outcome: outcome, Drift: v.drift}
}

func (v *verification) refuse(code string) *VerifyResult { return v.answer(refused(code)) }

// stale answers a refusal of a bound folder and withdraws its evidence first, so
// that a row cannot keep claiming access that will be refused. That only reduces
// authority. It never runs while a connector holds the approval, and
// a withdrawal that fails is answered instead of the refusal.
func (v *verification) stale(ctx context.Context, code string) *VerifyResult {
	facts := v.command.Facts
	if v.bound == nil || v.s.running(facts) {
		return v.refuse(code)
	}
	before := v.s.deps.Records.Current(ctx)
	kept, cancel := v.s.kept(ctx)
	defer cancel()
	recorded := v.s.deps.Records.Withdraw(kept, []settings.Observation{v.evidence}, facts.Closed)
	switch {
	// The saved evidence moved on: the refusal itself stands.
	case recorded.Status != Done && recorded.Code == rules.CodeRootChanged:
		return v.refuse(code)
	// A save with a code says what of it could not be recorded, which the owner
	// is told over the folder's own refusal.
	case recorded.Status != Done || recorded.Code != "":
		return v.answer(passed(recorded))
	case before != nil && recorded.Document != nil && recorded.Document.Count("revision") == before.Count("revision"):
		return v.refuse(code)
	}
	return v.answer(Outcome{Status: Done, Code: code})
}

// failed answers a folder that could not be measured: nothing is withdrawn or
// recorded.
func (v *verification) failed(err error) *VerifyResult {
	out := v.refuse(rules.CodeVerification)
	out.Unread = unread(err)
	return out
}

// admission judges the command as the desktop facts and the connector now are.
func (v *verification) admission() string {
	if v.s.running(v.command.Facts) {
		return rules.CodeConnector
	}
	return ""
}

func sameLayout(saved, seen *authority.GitMetadata) bool {
	return saved == nil && seen == nil || saved != nil && seen != nil && *saved == *seen
}

// record writes one verification, false for values the document cannot carry.
func (v *verification) record(ctx context.Context, w snapshot.Workspace, generation uint64,
	measured authority.RootIdentity, seen capability.FolderInspection) (connector.Recorded, bool) {
	s, command := v.s, v.command
	runtime := command.Runtime
	if runtime == "" {
		runtime = "runtime-offline"
	}
	runtime += ":" + s.deps.BuildID
	if command.CheckID != "" && !rules.Identifier(command.CheckID) || !rules.Digest(s.deps.BuildID) ||
		!rules.Measured(measured) || len(runtime) > 160 || !canonical(seen.Git) {
		return connector.Recorded{}, false
	}
	protocol := "readonly-workspace/1"
	if w.Access == authority.WriteAccess {
		protocol = "mutable-workspace/1"
	}
	at := moment(s.deps.Now())
	root := w.Root
	kept, cancel := s.kept(ctx)
	defer cancel()
	return s.deps.Records.Verify(kept, capability.FolderVerification{
		Revision: command.ExpectedRevision,
		Command: settings.VerifyCommand{
			WorkspaceID: w.WorkspaceID, Profile: "computer.local." + string(w.Access) + "/1", RuntimeGeneration: runtime,
			BuildID: s.deps.BuildID, Protocol: protocol, CheckID: command.CheckID, CheckedAt: at, VerifiedAt: at,
			RootIdentity: measured, WritableByOthers: seen.WritableByOthers,
			GitMetadata: &settings.Next[authority.GitMetadata]{Value: seen.Git}, ExpectedGeneration: &generation, ExpectedRoot: &root, Unmarked: v.unmarked,
		},
	}), true
}

func canonical(found *authority.GitMetadata) bool {
	return found == nil || authority.CanonicalPath(found.GitDirectory) && authority.CanonicalPath(found.CommonDirectory)
}
