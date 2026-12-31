package codex

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type AuthorityState string

const (
	AuthorityJournal     AuthorityState = "journal"
	AuthorityReady       AuthorityState = "ready"
	AuthorityUnavailable AuthorityState = "unavailable"
	AuthorityUnknown     AuthorityState = "unknown"
	AuthorityRefused     AuthorityState = "refused"
)

type WorkspaceAccess string

const (
	WorkspaceRead  WorkspaceAccess = "read"
	WorkspaceWrite WorkspaceAccess = "write"
)

// HandoffQualification projects a real inspectCodexHandoffHostContract result.
// Trusted composition binds its selected executable/generation provenance. The
// ordinary base host digest is not this witness; none of these fields prove an
// account, serving permission or follow-up capability.
type HandoffQualification struct {
	ExecutablePath, ExecutableSHA256, Protocol, SchemaSHA256 string
	HostGeneration                                           uint64
	ProjectBoundCreateStatus                                 bool
}

// AuthoritySnapshot is a typed, non-secret current settings projection supplied
// by trusted composition. Selection includes the exact saved grant dates, roots,
// model/effort and unchanged TS semantic policy digest. Grant generations belong
// to the saved route; verified fields belong to current workspace setup. No
// browser/request input can issue approval by constructing this value.
type AuthoritySnapshot struct {
	State                                        AuthorityState
	Selection                                    Selection
	HostGeneration, ComputerGeneration           uint64
	GrantHostGeneration, GrantComputerGeneration uint64
	Approved                                     bool
	Access                                       WorkspaceAccess
	VerifiedWorkspaceID                          string
	VerifiedComputerGeneration                   uint64
	Handoff                                      HandoffQualification
	Followup                                     FollowupQualification
	// Zero unless the publication carries the proof of the stop.
	Interrupt InterruptQualification
	// Zero unless the publication carries the proof of the message ID.
	Message MessageQualification
	// Measured says that Codex was read and has no proof of the message ID:
	// without it a zero one is unknown.
	Measured bool
}

// SelectionVerifier is only the Verify portion of the existing Boundary. The
// authority cannot launch a proxy, discover an executor or inspect an account.
type SelectionVerifier interface {
	Verify(context.Context, Selection) error
}

type SelectionAuthorityOptions struct {
	Selected AuthoritySnapshot
	// ReadCurrent must freshly read the owning current settings/approval, not
	// return a cached startup grant. Unknown or refused reads must return errors
	// or non-ready states. Root owns parsing and current-reader invalidation.
	ReadCurrent func(context.Context) (AuthoritySnapshot, error)
	Verifier    SelectionVerifier
	Now         func() time.Time
}

// SelectionAuthority supplies only Resolve/Recheck. It deliberately does not
// implement peer.Authority: Root must compose the actual existing Parent peer.
// It owns no admission, provider client, journal, lifecycle or retry policy.
type SelectionAuthority struct {
	selected AuthoritySnapshot
	current  func(context.Context) (AuthoritySnapshot, error)
	verify   SelectionVerifier
	now      func() time.Time
}

// NewSelectionAuthority captures immutable values without reading settings,
// invoking the clock/verifier or acquiring native/provider resources.
func NewSelectionAuthority(o SelectionAuthorityOptions) (*SelectionAuthority, error) {
	if o.ReadCurrent == nil || o.Verifier == nil || o.Now == nil {
		return nil, task.ErrInvalid
	}
	if err := o.Selected.check(); err != nil {
		return nil, err
	}
	return &SelectionAuthority{o.Selected, o.ReadCurrent, o.Verifier, o.Now}, nil
}

// WithScratchIdentity names the directory the scratch owner qualified.
func (s AuthoritySnapshot) WithScratchIdentity(device, inode uint64) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.ScratchDevice, x.ScratchInode = device, inode })
}

// WithServer names the server that listens at the selection's socket.
func (s AuthoritySnapshot) WithServer(server domain.ServerIdentity) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.Server = server })
}

// rebound changes the selection. A bound follow-up, interrupt or message witness
// covers the whole selection, so it moves with it; any other witness is left as
// it was for check to judge.
func (s AuthoritySnapshot) rebound(change func(*Selection)) AuthoritySnapshot {
	followup, interrupt := s.Followup.Selection == s.Selection, s.Interrupt.Selection == s.Selection
	message := s.Message.Selection == s.Selection
	change(&s.Selection)
	if followup {
		s.Followup.Selection = s.Selection
	}
	if interrupt {
		s.Interrupt.Selection = s.Selection
	}
	if message {
		s.Message.Selection = s.Selection
	}
	return s
}

// sealed is the snapshot without the proofs of the controls of a turn. They
// arrive while an engine runs and say nothing of what a read may see, so a sealed
// read is held to everything else.
func (s AuthoritySnapshot) sealed() AuthoritySnapshot {
	s.Message, s.Interrupt, s.Measured = MessageQualification{}, InterruptQualification{}, false
	return s
}

// admits says current is this snapshot, or it with a proof where it had none.
// What was sealed without a proof keeps the rights it was sealed with; a proof
// that is gone or another one is refused, as any other difference is.
func (s AuthoritySnapshot) admits(current AuthoritySnapshot) bool {
	if s.Message == (MessageQualification{}) {
		current.Message = s.Message
	}
	if s.Interrupt == (InterruptQualification{}) {
		current.Interrupt = s.Interrupt
	}
	if !s.Measured {
		current.Measured = false
	}
	return current == s
}

func (s AuthoritySnapshot) check() error {
	switch s.State {
	case AuthorityUnknown:
		return task.ErrUnknown
	case AuthorityRefused:
		return task.ErrState
	case AuthorityJournal:
		if s.Approved || s.Selection.StopOnly || s.Selection.FullShell || s.GrantComputerGeneration == 0 || s.GrantComputerGeneration >= s.ComputerGeneration ||
			s.VerifiedComputerGeneration != 0 || s.VerifiedWorkspaceID != "" || s.Followup != (FollowupQualification{}) ||
			s.Message != (MessageQualification{}) || s.Interrupt != (InterruptQualification{}) {
			return task.ErrUnavailable
		}
	case AuthorityReady:
		if !s.Approved || s.GrantComputerGeneration != s.ComputerGeneration ||
			s.VerifiedWorkspaceID != s.Selection.Binding.WorkspaceID || s.VerifiedComputerGeneration != s.ComputerGeneration {
			return task.ErrUnavailable
		}
	default:
		return task.ErrUnavailable
	}
	x := s.Selection
	h := s.Handoff
	if !x.valid() || !digest.Valid(x.Binding.ConfigDigest) ||
		s.HostGeneration == 0 || s.ComputerGeneration == 0 ||
		s.GrantHostGeneration != s.HostGeneration ||
		(s.Access != WorkspaceRead && s.Access != WorkspaceWrite) ||
		(x.Sandbox == "workspace-write" && s.Access != WorkspaceWrite) ||
		!h.ProjectBoundCreateStatus || h.HostGeneration != s.HostGeneration ||
		h.ExecutablePath != x.ExecutablePath || h.ExecutableSHA256 != x.ExecutableSHA256 ||
		h.Protocol != x.Protocol || h.SchemaSHA256 != x.SchemaSHA256 ||
		(s.Followup != (FollowupQualification{}) && !s.Followup.valid(x)) ||
		(s.Interrupt != (InterruptQualification{}) && !s.Interrupt.valid(x)) ||
		(s.Message != (MessageQualification{}) && !s.Message.valid(x)) {
		return task.ErrUnavailable
	}
	return nil
}

func authorityError(err error) error {
	// Never disclose raw settings/filesystem diagnostics from injected boundaries.
	for _, classified := range []error{task.ErrUnknown, task.ErrIdentity, task.ErrState} {
		if errors.Is(err, classified) {
			return classified
		}
	}
	return task.ErrUnavailable
}

func (a *SelectionAuthority) usable(ctx context.Context) error {
	if ctx == nil {
		return task.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a == nil || a.current == nil || a.verify == nil || a.now == nil {
		return task.ErrUnavailable
	}
	x := a.selected.Selection
	now := a.now()
	if now.Before(x.GrantedAt) || !now.Before(x.ExpiresAt) {
		return task.ErrUnavailable
	}
	return ctx.Err()
}

// read reads the current snapshot and holds it against the selected one. A read
// of stored work holds it to everything but the server.
func (a *SelectionAuthority) read(ctx context.Context, journal bool) error {
	if err := a.usable(ctx); err != nil {
		return err
	}
	current, err := a.current(ctx)
	// The read can await settings IO; neither expiry nor cancellation is waived.
	if denied := a.usable(ctx); denied != nil {
		return denied
	}
	if err != nil {
		return authorityError(err)
	}
	if err := current.check(); err != nil {
		return err
	}
	// Every captured value remains fixed, including approval/access, setup,
	// both generations and optional full-selection follow-up qualification. Only
	// a proof of a control may join a snapshot that had none.
	if journal {
		current = current.WithServer(a.selected.Selection.Server)
	}
	if !a.selected.admits(current) {
		return task.ErrIdentity
	}
	return nil
}

// Resolve matches the app's existing exact request semantics, including Effort.
// It cannot select another model, invent a default or adopt a newer snapshot.
// Service.Resolve separately performs the retained Client.Supports catalogue
// qualification and subsequent Recheck before publishing any resolved response.
func (a *SelectionAuthority) Resolve(ctx context.Context, req task.Selection) (task.Binding, error) {
	if err := a.usable(ctx); err != nil {
		return task.Binding{}, err
	}
	b := a.selected.Selection.Binding
	if req.Provider != b.Provider || req.ProjectID != b.ProjectID || req.WorkspaceID != b.WorkspaceID ||
		req.ModelAlias != b.ModelAlias || req.Effort != b.Effort {
		return task.Binding{}, task.ErrIdentity
	}
	if err := a.Recheck(ctx, b); err != nil {
		return task.Binding{}, err
	}
	return b, nil
}

// Recheck checks the original snapshot before and after awaited physical Verify.
// Success proves only these current reads; Root/client final dispatch fences
// remain required across subsequent awaits. There is no provider operation here.
func (a *SelectionAuthority) Recheck(ctx context.Context, binding task.Binding) error {
	return a.recheck(ctx, binding, false)
}

// RecheckJournal guards disclosure of stored work only. A missing physical
// verifier refuses the read. A failed provider check never selects this path.
func (a *SelectionAuthority) RecheckJournal(ctx context.Context, binding task.Binding) error {
	return a.recheck(ctx, binding, true)
}

func (a *SelectionAuthority) recheck(ctx context.Context, binding task.Binding, journal bool) error {
	if err := a.usable(ctx); err != nil {
		return err
	}
	if !journal && a.selected.State == AuthorityJournal {
		return task.ErrUnavailable
	}
	if binding != a.selected.Selection.Binding {
		return task.ErrIdentity
	}
	if err := a.read(ctx, journal); err != nil {
		return err
	}
	verify := a.verify.Verify
	if journal {
		physical, ok := a.verify.(interface {
			VerifyJournal(context.Context, Selection) error
		})
		if !ok {
			return task.ErrUnavailable
		}
		verify = physical.VerifyJournal
	}
	err := verify(ctx, a.selected.Selection)
	if denied := a.usable(ctx); denied != nil {
		return denied
	}
	if err != nil {
		return authorityError(err)
	}
	return a.read(ctx, journal)
}
