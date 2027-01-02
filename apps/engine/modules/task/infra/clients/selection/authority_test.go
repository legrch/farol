package selection

// CPU-only authority doubles. No native Verify, socket, process, filesystem
// qualification, account or serving catalogue is exercised by these tests.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type authorityVerifier func(context.Context, Selection) error

func (v authorityVerifier) Verify(ctx context.Context, s Selection) error { return v(ctx, s) }

func authoritySnapshot() AuthoritySnapshot {
	start := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	// Exact taskPolicyIdentity bytes for an explicit, single-model TS policy.
	policy := `["farol-task-policy/1","codex",[["codex","selected",[["selected","fixture-model","high"]]]]]`
	hash := sha256.Sum256([]byte(policy))
	s := Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:     task.Codex,
			ProfileID:    "cpu-profile",
			HostID:       "cpu-host",
			ProjectID:    "saved-project",
			WorkspaceID:  "writer",
			ModelAlias:   "selected",
			Model:        "fixture-model",
			Effort:       "high",
			ConfigDigest: hex.EncodeToString(hash[:]),
			Project: task.Root{
				Path:               "/cpu/project",
				Device:             "1",
				Inode:              "10",
				GitCommonDirectory: "/cpu/project/.git",
			},
			Writer: task.Root{
				Path:               "/cpu/writer",
				Device:             "1",
				Inode:              "11",
				GitCommonDirectory: "/cpu/project/.git",
			},
		},
		ExecutablePath:    "/cpu/bin/codex",
		ExecutableSHA256:  strings.Repeat("b", 64),
		SocketPath:        "/cpu/codex.sock",
		ExpectedCodexHome: "/cpu/provider-home",
		ScratchRoot:       "/cpu/scratch",
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "on-request",
		GrantedAt:         start,
		ExpiresAt:         start.Add(time.Hour),
	}
	return AuthoritySnapshot{
		State:                      AuthorityReady,
		Selection:                  s,
		HostGeneration:             3,
		ComputerGeneration:         7,
		GrantHostGeneration:        3,
		GrantComputerGeneration:    7,
		Approved:                   true,
		Access:                     WorkspaceWrite,
		VerifiedWorkspaceID:        "writer",
		VerifiedComputerGeneration: 7,
		Handoff: HandoffQualification{
			ExecutablePath:           s.ExecutablePath,
			ExecutableSHA256:         s.ExecutableSHA256,
			Protocol:                 s.Protocol,
			SchemaSHA256:             s.SchemaSHA256,
			HostGeneration:           3,
			ProjectBoundCreateStatus: true,
		},
	}
}

func authorityFollowup(s Selection) FollowupQualification {
	return FollowupQualification{
		Selection: s,
		Witness: FollowupSchemaWitness{
			Kind:             FollowupSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("d", 64),
		},
	}
}

func authorityInterrupt(s Selection) InterruptQualification {
	return InterruptQualification{
		Selection: s,
		Witness: InterruptSchemaWitness{
			Kind:             InterruptSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("f", 64),
		},
	}
}

func authorityRequest(s AuthoritySnapshot) task.Selection {
	b := s.Selection.Binding
	return task.Selection{
		Provider:    b.Provider,
		ProjectID:   b.ProjectID,
		WorkspaceID: b.WorkspaceID,
		ModelAlias:  b.ModelAlias,
		Effort:      b.Effort,
	}
}

// Mutable fixture state is locked so actual concurrent readers can be race-tested.
type authorityCPU struct {
	mu        sync.Mutex
	snapshot  AuthoritySnapshot
	now       time.Time
	reads     int
	verifies  int
	onRead    func(int)
	onVerify  func(context.Context)
	readErr   error
	verifyErr error
}

func authorityFixture(t *testing.T, s AuthoritySnapshot) (*SelectionAuthority, *authorityCPU) {
	t.Helper()
	f := &authorityCPU{
		snapshot: s,
		now:      s.Selection.GrantedAt.Add(time.Minute),
	}
	a, err := NewSelectionAuthority(SelectionAuthorityOptions{
		Selected: s,
		ReadCurrent: func(ctx context.Context) (AuthoritySnapshot, error) {
			f.mu.Lock()
			f.reads++
			n, hook := f.reads, f.onRead
			f.mu.Unlock()
			if hook != nil {
				hook(n)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.snapshot, f.readErr
		},
		Verifier: authorityVerifier(func(ctx context.Context, actual Selection) error {
			if actual != s.Selection {
				return domain.ErrIdentity
			}
			f.mu.Lock()
			f.verifies++
			hook, err := f.onVerify, f.verifyErr
			f.mu.Unlock()
			if hook != nil {
				hook(ctx)
			}
			return err
		}),
		Now: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a, f
}

func (f *authorityCPU) change(fn func(*AuthoritySnapshot)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.snapshot)
}
func (f *authorityCPU) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads, f.verifies
}

func TestSelectionAuthorityConstructorIsInertAndParentIsAbsent(t *testing.T) {
	s := authoritySnapshot()
	a, err := NewSelectionAuthority(SelectionAuthorityOptions{Selected: s,
		ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { panic("constructor read") },
		Verifier:    authorityVerifier(func(context.Context, Selection) error { panic("constructor Verify") }),
		Now:         func() time.Time { panic("constructor clock") }})
	if err != nil || a == nil {
		t.Fatalf("constructor: %v", err)
	}
}

// Mutations include internally valid alternative selections: equality to the
// original, not merely current validity, must reject them on BOTH current reads.
func authorityChanges() map[string]func(*AuthoritySnapshot) {
	return map[string]func(*AuthoritySnapshot){
		"unknown":                   func(s *AuthoritySnapshot) { s.State = AuthorityUnknown },
		"refused":                   func(s *AuthoritySnapshot) { s.State = AuthorityRefused },
		"unavailable":               func(s *AuthoritySnapshot) { s.State = AuthorityUnavailable },
		"unknown-state":             func(s *AuthoritySnapshot) { s.State = "invented" },
		"approval-withdrawn":        func(s *AuthoritySnapshot) { s.Approved = false },
		"full-shell-withdrawn":      func(s *AuthoritySnapshot) { s.Selection.FullShell = false },
		"write-access-withdrawn":    func(s *AuthoritySnapshot) { s.Access = WorkspaceRead },
		"unknown-access":            func(s *AuthoritySnapshot) { s.Access = "unknown" },
		"host-generation":           func(s *AuthoritySnapshot) { s.HostGeneration++ },
		"computer-generation":       func(s *AuthoritySnapshot) { s.ComputerGeneration++ },
		"grant-host-generation":     func(s *AuthoritySnapshot) { s.GrantHostGeneration++ },
		"grant-computer-generation": func(s *AuthoritySnapshot) { s.GrantComputerGeneration++ },
		"valid-new-host-generation": func(s *AuthoritySnapshot) { s.HostGeneration++; s.GrantHostGeneration++; s.Handoff.HostGeneration++ },
		"valid-new-computer-generation": func(s *AuthoritySnapshot) {
			s.ComputerGeneration++
			s.GrantComputerGeneration++
			s.VerifiedComputerGeneration++
		},
		"setup-workspace":  func(s *AuthoritySnapshot) { s.VerifiedWorkspaceID = "another" },
		"setup-generation": func(s *AuthoritySnapshot) { s.VerifiedComputerGeneration++ },
		"profile":          func(s *AuthoritySnapshot) { s.Selection.Binding.ProfileID = "another" },
		"host-id":          func(s *AuthoritySnapshot) { s.Selection.Binding.HostID = "another" },
		"project-id":       func(s *AuthoritySnapshot) { s.Selection.Binding.ProjectID = "another" },
		"workspace-id": func(s *AuthoritySnapshot) {
			s.Selection.Binding.WorkspaceID = "another"
			s.VerifiedWorkspaceID = "another"
		},
		"project-path":   func(s *AuthoritySnapshot) { s.Selection.Binding.Project.Path = "/cpu/other-project" },
		"project-device": func(s *AuthoritySnapshot) { s.Selection.Binding.Project.Device = "2" },
		"project-inode":  func(s *AuthoritySnapshot) { s.Selection.Binding.Project.Inode = "12" },
		"writer-path":    func(s *AuthoritySnapshot) { s.Selection.Binding.Writer.Path = "/cpu/other-writer" },
		"writer-device":  func(s *AuthoritySnapshot) { s.Selection.Binding.Writer.Device = "2" },
		"writer-inode":   func(s *AuthoritySnapshot) { s.Selection.Binding.Writer.Inode = "12" },
		"git-common": func(s *AuthoritySnapshot) {
			s.Selection.Binding.Project.GitCommonDirectory = "/cpu/other/.git"
			s.Selection.Binding.Writer.GitCommonDirectory = "/cpu/other/.git"
		},
		"alias":                 func(s *AuthoritySnapshot) { s.Selection.Binding.ModelAlias = "another" },
		"model":                 func(s *AuthoritySnapshot) { s.Selection.Binding.Model = "another-model" },
		"effort":                func(s *AuthoritySnapshot) { s.Selection.Binding.Effort = "low" },
		"policy-digest":         func(s *AuthoritySnapshot) { s.Selection.Binding.ConfigDigest = strings.Repeat("e", 64) },
		"invalid-policy-digest": func(s *AuthoritySnapshot) { s.Selection.Binding.ConfigDigest = "not-a-digest" },
		"executable-path": func(s *AuthoritySnapshot) {
			s.Selection.ExecutablePath = "/cpu/other-bin"
			s.Handoff.ExecutablePath = s.Selection.ExecutablePath
		},
		"executable-hash": func(s *AuthoritySnapshot) {
			s.Selection.ExecutableSHA256 = strings.Repeat("e", 64)
			s.Handoff.ExecutableSHA256 = s.Selection.ExecutableSHA256
		},
		"socket":  func(s *AuthoritySnapshot) { s.Selection.SocketPath = "/cpu/other.sock" },
		"home":    func(s *AuthoritySnapshot) { s.Selection.ExpectedCodexHome = "/cpu/other-home" },
		"scratch": func(s *AuthoritySnapshot) { s.Selection.ScratchRoot = "/cpu/other-scratch" },
		"schema": func(s *AuthoritySnapshot) {
			s.Selection.SchemaSHA256 = strings.Repeat("e", 64)
			s.Handoff.SchemaSHA256 = s.Selection.SchemaSHA256
		},
		"sandbox":                 func(s *AuthoritySnapshot) { s.Selection.Sandbox = "read-only" },
		"approval-policy":         func(s *AuthoritySnapshot) { s.Selection.ApprovalPolicy = "untrusted" },
		"grant-start":             func(s *AuthoritySnapshot) { s.Selection.GrantedAt = s.Selection.GrantedAt.Add(time.Second) },
		"grant-expiry":            func(s *AuthoritySnapshot) { s.Selection.ExpiresAt = s.Selection.ExpiresAt.Add(time.Second) },
		"missing-handoff":         func(s *AuthoritySnapshot) { s.Handoff = HandoffQualification{} },
		"handoff-not-qualified":   func(s *AuthoritySnapshot) { s.Handoff.ProjectBoundCreateStatus = false },
		"handoff-executable":      func(s *AuthoritySnapshot) { s.Handoff.ExecutablePath = "/cpu/wrong" },
		"handoff-executable-hash": func(s *AuthoritySnapshot) { s.Handoff.ExecutableSHA256 = strings.Repeat("e", 64) },
		"handoff-protocol":        func(s *AuthoritySnapshot) { s.Handoff.Protocol = "wrong" },
		"handoff-generation":      func(s *AuthoritySnapshot) { s.Handoff.HostGeneration++ },
		"handoff-digest":          func(s *AuthoritySnapshot) { s.Handoff.SchemaSHA256 = strings.Repeat("e", 64) },
		"followup-added":          func(s *AuthoritySnapshot) { s.Followup = authorityFollowup(s.Selection) },
	}
}

func TestSelectionAuthorityMissingQualificationAndInvalidDependencies(t *testing.T) {
	base := authoritySnapshot()
	options := func(s AuthoritySnapshot) SelectionAuthorityOptions {
		return SelectionAuthorityOptions{Selected: s,
			ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { panic("invalid constructor read") },
			Verifier:    authorityVerifier(func(context.Context, Selection) error { panic("invalid constructor Verify") }),
			Now:         func() time.Time { panic("invalid constructor clock") }}
	}
	changes := authorityChanges()
	for _, name := range []string{"unknown", "refused", "unavailable", "unknown-state", "approval-withdrawn",
		"write-access-withdrawn", "unknown-access", "host-generation", "computer-generation",
		"grant-host-generation", "grant-computer-generation", "setup-workspace", "setup-generation",
		"invalid-policy-digest", "missing-handoff", "handoff-not-qualified", "handoff-executable",
		"handoff-executable-hash", "handoff-protocol", "handoff-generation", "handoff-digest"} {
		s := base
		changes[name](&s)
		t.Run(name, func(t *testing.T) {
			a, err := NewSelectionAuthority(options(s))
			if err == nil || a != nil {
				t.Fatal("unqualified constructor accepted")
			}
		})
	}
	for _, missing := range []string{"reader", "verifier", "clock"} {
		t.Run(missing, func(t *testing.T) {
			o := options(base)
			switch missing {
			case "reader":
				o.ReadCurrent = nil
			case "verifier":
				o.Verifier = nil
			case "clock":
				o.Now = nil
			}
			if a, err := NewSelectionAuthority(o); !errors.Is(err, domain.ErrInvalid) || a != nil {
				t.Fatalf("missing dependency: %v", err)
			}
		})
	}
}

func TestSelectionAuthorityRetainsExactReadOnlyGrantAndCapturedValues(t *testing.T) {
	s := authoritySnapshot()
	s.Selection.Sandbox = "read-only"
	s.Access = WorkspaceRead
	a, f := authorityFixture(t, s)
	// Caller mutation of its original value does not rewrite captured options.
	original := s
	s.Selection.Binding.Model = "another"
	s.Approved = false
	got, err := a.Resolve(context.Background(), authorityRequest(original))
	if err != nil || got != original.Selection.Binding {
		t.Fatalf("captured values changed: %v", err)
	}
	f.change(func(s *AuthoritySnapshot) { s.Access = WorkspaceWrite })
	if err := a.Recheck(context.Background(), original.Selection.Binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatalf("adopted changed access even though new access suffices: %v", err)
	}
}

func TestSelectionAuthorityFollowupBindsFullOriginalSelection(t *testing.T) {
	s := authoritySnapshot()
	s.Followup = authorityFollowup(s.Selection)
	a, f := authorityFixture(t, s)
	if err := a.Recheck(context.Background(), s.Selection.Binding); err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*AuthoritySnapshot){
		"removed":                func(s *AuthoritySnapshot) { s.Followup = FollowupQualification{} },
		"kind":                   func(s *AuthoritySnapshot) { s.Followup.Witness.Kind = "base" },
		"protocol":               func(s *AuthoritySnapshot) { s.Followup.Witness.Protocol = "wrong" },
		"baseline":               func(s *AuthoritySnapshot) { s.Followup.Witness.BaseSchemaSHA256 = strings.Repeat("e", 64) },
		"same-digest":            func(s *AuthoritySnapshot) { s.Followup.Witness.SchemaSHA256 = s.Selection.SchemaSHA256 },
		"new-independent-digest": func(s *AuthoritySnapshot) { s.Followup.Witness.SchemaSHA256 = strings.Repeat("e", 64) },
		"partial-selection":      func(s *AuthoritySnapshot) { s.Followup.Selection.Binding.Effort = "low" },
		"other-socket":           func(s *AuthoritySnapshot) { s.Followup.Selection.SocketPath = "/cpu/other.sock" },
		"other-grant":            func(s *AuthoritySnapshot) { s.Followup.Selection.ExpiresAt = s.Selection.ExpiresAt.Add(time.Second) },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			a, f := authorityFixture(t, s)
			f.onVerify = func(context.Context) { f.change(change) }
			if err := a.Recheck(context.Background(), s.Selection.Binding); err == nil {
				t.Fatal("changed follow-up authorized")
			}
		})
	}
	if reads, verifies := f.counts(); reads != 2 || verifies != 1 {
		t.Fatal("valid follow-up missing current checks")
	}
}

func TestSelectionAuthorityInterruptBindsFullOriginalSelection(t *testing.T) {
	plain := authoritySnapshot()
	granted := plain
	granted.Interrupt = authorityInterrupt(plain.Selection)
	a, _ := authorityFixture(t, granted)
	if err := a.Recheck(context.Background(), granted.Selection.Binding); err != nil {
		t.Fatal(err)
	}
	unbound := granted
	unbound.Interrupt.Selection.SocketPath = "/cpu/other.sock"
	if a, err := NewSelectionAuthority(SelectionAuthorityOptions{
		Selected:    unbound,
		ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return unbound, nil },
		Verifier:    authorityVerifier(func(context.Context, Selection) error { return nil }),
		Now:         time.Now,
	}); a != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("unbound interrupt grant accepted", err)
	}
	// A lifetime keeps the right it was sealed with: withdrawing stop is a
	// change of the publication like any other.
	a, f := authorityFixture(t, granted)
	f.change(func(s *AuthoritySnapshot) { *s = plain })
	if err := a.Recheck(context.Background(), plain.Selection.Binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("withdrawn stop right authorized", err)
	}
}

// The proofs arrive while an engine runs. One that joins where there was none
// ends nothing that was sealed before it; one that is gone or changed does.
func TestSelectionAuthorityAdmitsAProofThatJoins(t *testing.T) {
	plain := authoritySnapshot()
	proven := plain
	proven.Message, proven.Interrupt, proven.Measured = messageQualification(plain.Selection), authorityInterrupt(plain.Selection), true
	another := proven
	another.Message.Witness.SchemaSHA256 = strings.Repeat("7", 64)
	stopless := proven
	stopless.Interrupt = InterruptQualification{}
	unread := proven
	unread.Measured = false
	moved := proven
	moved.HostGeneration, moved.GrantHostGeneration, moved.Handoff.HostGeneration = moved.HostGeneration+1, moved.HostGeneration+1, moved.HostGeneration+1
	for name, c := range map[string]struct {
		sealed  AuthoritySnapshot
		current AuthoritySnapshot
		refused bool
	}{
		"joined":              {sealed: plain, current: proven},
		"one joined":          {sealed: stopless, current: proven},
		"read since":          {sealed: unread, current: proven},
		"gone":                {sealed: proven, current: plain, refused: true},
		"one gone":            {sealed: proven, current: stopless, refused: true},
		"forgotten":           {sealed: proven, current: unread, refused: true},
		"changed":             {sealed: proven, current: another, refused: true},
		"joined with another": {sealed: plain, current: moved, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, f := authorityFixture(t, c.sealed)
			f.change(func(s *AuthoritySnapshot) { *s = c.current })
			err := a.Recheck(context.Background(), plain.Selection.Binding)
			if c.refused != errors.Is(err, domain.ErrIdentity) || !c.refused && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSelectionAuthorityMessageBindsFullOriginalSelection(t *testing.T) {
	plain := authoritySnapshot()
	proven := plain
	proven.Message = messageQualification(plain.Selection)
	a, _ := authorityFixture(t, proven)
	if err := a.Recheck(context.Background(), proven.Selection.Binding); err != nil {
		t.Fatal(err)
	}
	// The proof moves with a route that is bound to the snapshot, and only then.
	if moved := proven.WithRoute("another-host", "/cpu/scratch"); moved.Message.Selection != moved.Selection {
		t.Fatal("route left the message proof behind")
	}
	unbound := proven
	unbound.Message.Selection.SocketPath = "/cpu/other.sock"
	if a, err := NewSelectionAuthority(SelectionAuthorityOptions{
		Selected:    unbound,
		ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return unbound, nil },
		Verifier:    authorityVerifier(func(context.Context, Selection) error { return nil }),
		Now:         time.Now,
	}); a != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("unbound message proof accepted", err)
	}
}

// An authority is sealed to everything but the proofs: it holds when they join
// and not when the publication is another one.
func TestSelectionAuthorityHoldsWhenProofsJoin(t *testing.T) {
	ctx := context.Background()
	plain := authoritySnapshot()
	current := plain
	a, err := NewSelectionAuthority(SelectionAuthorityOptions{
		Selected:    plain,
		ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return current, nil },
		Verifier:    authorityVerifier(func(context.Context, Selection) error { return nil }),
		Now:         func() time.Time { return plain.Selection.GrantedAt.Add(time.Minute) },
	})
	if err != nil {
		t.Fatal(err)
	}
	current.Message, current.Interrupt, current.Measured = messageQualification(plain.Selection), authorityInterrupt(plain.Selection), true
	if err := a.Recheck(ctx, plain.Selection.Binding); err != nil {
		t.Fatal("a joined proof took the grant away", err)
	}
	current = plain
	current.ComputerGeneration++
	current.GrantComputerGeneration, current.VerifiedComputerGeneration = current.ComputerGeneration, current.ComputerGeneration
	if err := a.Recheck(ctx, plain.Selection.Binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("another publication kept the authority", err)
	}
}

func messageQualification(s Selection) MessageQualification {
	return MessageQualification{
		Selection: s,
		Witness: MessageSchemaWitness{
			Kind:             MessageSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("9", 64),
		},
	}
}
