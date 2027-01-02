package access

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

func TestNativeBootstrapRootReplacementAndShortenedApprovalRefuseNextPhase(t *testing.T) {
	for _, kind := range []string{"root replacement", "identical root replacement", "approval expiry"} {
		t.Run(kind, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			writeInstruction(t, f, "AGENTS.md", "rules")
			l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
			n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
			n.hook = func(verb, _ string) {
				if verb == "read" && len(n.reads) == 1 {
					if kind != "approval expiry" {
						if err := os.Rename(f.workspace, f.workspace+"-replaced"); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(f.workspace, 0700); err != nil {
							t.Fatal(err)
						}
						if kind == "identical root replacement" {
							// Same instruction bytes in a different directory:
							// only the held physical identity can tell them apart.
							writeInstruction(t, f, "AGENTS.md", "rules")
						}
					} else {
						a := f.approval.Clone()
						a.ExpiresAt = f.clock.Now().Add(time.Millisecond)
						if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
							Revision: status(t, f.store).Revision,
							Approval: a,
						}); err != nil {
							t.Fatal(err)
						}
						f.clock.ms.Add(2)
					}
				}
			}
			out, err := leasedWorkspace(t, f, l, n).BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if out != nil {
				t.Fatal("stale chain disclosed")
			}
			code := map[string]string{
				"root replacement":           "COMPUTER_INSTRUCTIONS_CHANGED",
				"identical root replacement": "COMPUTER_WORKSPACE_CONTEXT_CHANGED",
				"approval expiry":            "AUTHORITY_EXPIRED",
			}[kind]
			expectContextFailure(t, err, code)
		})
	}
}

func TestNativeLeaseCurrentChangesDefeatDisclosureAndSurviveRestart(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		change func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), "main"); err != nil {
				t.Fatal(err)
			}
		}},
		{"approval revoke", "COMPUTER_APPROVAL_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeApproval(context.Background(), status(t, f.store).Revision); err != nil {
				t.Fatal(err)
			}
		}},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.Generation++
			if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
				Revision: status(t, f.store).Revision,
				Approval: a,
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"owner expiry", "AUTHORITY_EXPIRED", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.ExpiresAt = f.clock.Now().Add(time.Millisecond)
			if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
				Revision: status(t, f.store).Revision,
				Approval: a,
			}); err != nil {
				t.Fatal(err)
			}
			f.clock.ms.Add(2)
		}},
		{"lease deadline", "AUTHORITY_EXPIRED", func(t *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"trusted turn", "AUTHORITY_TASK_MISMATCH", func(t *testing.T, f stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "different" })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			issuer := issuerLeases(t, f.store, f, ceiling, tasks)
			l := admittedLease(t, issuer, authority.Read)
			n := &leaseNative{
				Workspace: filesystemclient.New(f.home),
				hook:      func() { test.change(t, f, tasks) },
			}
			out, err := leasedWorkspace(t, f, l, n).ReadFile(context.Background(), leaseRequest())
			if out != nil || n.reads != 1 {
				t.Fatal("disclosed/replayed")
			}
			failCode(t, err, test.code)
			s := restored(t, f)
			again := issuerLeases(t, s, f, ceiling, tasks)
			fresh, err := again.Admit(context.Background(), authority.Read)
			if test.name == "lease deadline" || test.name == "trusted turn" {
				if err != nil || fresh == nil {
					t.Fatal(err)
				}
				nativeLeaseRead(t, f, fresh)
			} else {
				if fresh != nil {
					t.Fatal("revoked/expired authority restored")
				}
				failCode(t, err, test.code)
			}
		})
	}
}

func TestUnknownAuthorityPublicationIsRetainedAcrossRenewalObservation(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	a := f.approval.Clone()
	a.ExpiresAt = a.ExpiresAt.Add(time.Hour)
	err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: a,
	})
	if !fault.OutcomeUnknown(err) {
		t.Fatalf("missing original unknown: %v", err)
	}
	original := err
	out, err := issuer.Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("poisoned owner issued lease")
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	s := restored(t, f)
	issuer = issuerLeases(t, s, f, ceiling, tasks)
	nativeLeaseRead(t, f, admittedLease(t, issuer, authority.Read))
	if !fault.OutcomeUnknown(original) {
		t.Fatal("renewal erased original unknown")
	}
	// The one authority publication is observed, never retried by reissue.
	if status(t, s).Revision != 3 {
		t.Fatal("renewal republished authority state")
	}
}

func TestEmptyApprovalSurvivesRestoreWithoutCreatingAccess(t *testing.T) {
	f := emptyStateFixture(t)
	approve(t, f)
	p := admit(t, f)
	s := restored(t, f)
	v := snapshot(t, s, p.ParticipantID)
	if !status(t, s).ApprovalPresent || v.Approval == nil || !v.Approval.NoAccess() || v.Participant == nil || !v.Participant.Grant.Policy.NoAccess() || v.Participant.MutationOwnership != authority.NoOwnership {
		t.Fatal("empty approval confused with missing approval or gained access")
	}
	for _, kind := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Write, authority.Verify, authority.Shell, authority.NetworkUse} {
		if err := authority.AuthorizeComputer(*v.Participant, *v.Approval, authority.Action{
			Identity: f.admission.Identity,
			Operation: authority.Operation{
				Kind:        kind,
				WorkspaceID: "work",
				Path:        f.workspace,
			},
		}, f.clock.Now()); err == nil {
			t.Fatalf("restored empty authority permitted %s", kind)
		}
	}
	if err := s.RevokeApproval(context.Background(), status(t, s).Revision); err != nil {
		t.Fatal(err)
	}
	if snapshot(t, s, p.ParticipantID).Approval != nil {
		t.Fatal("revocation became a connection-only approval")
	}
	if err := s.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, s).Revision,
		Approval: f.approval,
	}); err == nil {
		t.Fatal("stale empty approval resurrected after revocation")
	}
}

func TestEmptyApprovalRequiresLaterGenerationForScopeChanges(t *testing.T) {
	f := fixtureState(t)
	full := f.approval.Clone()
	approve(t, f)
	f.approval.Workspaces = nil
	f.approval.Capabilities = nil
	if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: f.approval,
	}); err == nil {
		t.Fatal("scope removal reused current generation")
	}
	f.approval.Generation++
	approve(t, f)
	full.Generation = f.approval.Generation
	if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: full,
	}); err == nil {
		t.Fatal("scope addition reused empty approval generation")
	}
	full.Generation++
	if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: full,
	}); err != nil {
		t.Fatal("normal new owner grant refused", err)
	}
}

func TestEmptyApprovalAndAdmissionRefuseResidualPermissions(t *testing.T) {
	for name, change := range map[string]func(*authority.Approval){
		"capability": func(a *authority.Approval) { a.Capabilities = []authority.Capability{authority.Read} },
		"network":    func(a *authority.Approval) { a.Network = authority.ApprovedNetwork },
		"commands":   func(a *authority.Approval) { a.Commands = authority.WorkspaceCommands },
		"exclusions": func(a *authority.Approval) {
			a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work"}}
		},
		"generation": func(a *authority.Approval) { a.Generation = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			f := emptyStateFixture(t)
			a := f.approval.Clone()
			change(&a)
			if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
				Revision: 0,
				Approval: a,
			}); err == nil || status(t, f.store).Revision != 0 {
				t.Fatal("malformed empty approval persisted")
			}
		})
	}
	f := emptyStateFixture(t)
	approve(t, f)
	f.admission.Capabilities = []authority.Capability{authority.List}
	if _, err := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    status(t, f.store).Revision,
		Admission:   f.admission,
		Participant: f.participant,
	}); err == nil {
		t.Fatal("empty admission gained listing authority")
	}
}

func TestNativeContextDiscardsRootAfterCurrentOwnerOrLeaseChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		change func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), "main"); err != nil {
				t.Fatal(err)
			}
		}},
		{"approval revoke", "COMPUTER_APPROVAL_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeApproval(context.Background(), status(t, f.store).Revision); err != nil {
				t.Fatal(err)
			}
		}},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.Generation++
			if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
				Revision: status(t, f.store).Revision,
				Approval: a,
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"approval expiry", "AUTHORITY_EXPIRED", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			a := f.approval.Clone()
			a.ExpiresAt = f.clock.Now().Add(time.Millisecond)
			if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
				Revision: status(t, f.store).Revision,
				Approval: a,
			}); err != nil {
				t.Fatal(err)
			}
			f.clock.ms.Add(2)
		}},
		{"fixed deadline", "AUTHORITY_EXPIRED", func(_ *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"trusted task revoked", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) { o.mutex.Lock(); o.binding = nil; o.mutex.Unlock() }},
		{"trusted turn rebound", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "other-turn" })
		}},
		{"owner unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, ceiling, tasks := fixtureLeases(t)
			l := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.List)
			n := &contextNative{
				Workspace: filesystemclient.New(f.home),
				hook:      func() { test.change(t, f, tasks) },
			}
			out, err := leasedWorkspace(t, f, l, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
			if out != nil || n.inspections != 1 {
				t.Fatal("stale context disclosed")
			}
			expectContextFailure(t, err, test.code)
		})
	}
}

// A new holder's larger approval is saved though the earlier members fill the
// store.
func TestNativeStoreSavesALargerApprovalOverEarlierMembers(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission, larger, _ := twoApprovals(f)
	if err := f.store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: approval,
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < document.MaxParticipants && admitAs(f, t, admission, i) == nil; i++ {
	}
	reopen(t, &f)
	if err := f.store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: larger,
	}); err != nil {
		t.Fatal("the owner's approval is refused for members that are gone", err)
	}
	if len(f.store.current.Participants) != 0 {
		t.Fatal("gone members stayed", len(f.store.current.Participants))
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// Real disposable Store/disk; current-consent withdrawal and lost guard replies
// are controlled. This does not prove an Electron or external connector journey.
func TestApprovalPublicationRefusalLeavesOriginalStateKnown(t *testing.T) {
	for _, mode := range []string{"withdrawn", "missing-publish", "nil-guard"} {
		t.Run(mode, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			before := status(t, f.store)
			path := filepath.Join(f.root, stateName)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			renewed := f.approval.Clone()
			renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
			guard := func(func() error) error {
				if mode == "withdrawn" {
					return errors.New("current consent withdrawn")
				}
				return nil
			}
			if mode == "nil-guard" {
				guard = nil
			}
			err = f.store.UpdateApprovalWithPublication(context.Background(), repoport.UpdateApprovalWithPublicationParams{
				Approval: repoport.ApprovalParams{
					Revision: before.Revision,
					Approval: renewed,
				},
				Publish: guard,
			})
			if err == nil || fault.OutcomeUnknown(err) || f.store.poisoned || status(t, f.store) != before {
				t.Fatal("known refusal changed state or fenced observation", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, after) {
				t.Fatal("withdrawn approval was published", err)
			}
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 2 {
				t.Fatal("approval staging residue", entries, err)
			}
		})
	}
}

func TestApprovalPublicationDoesNotHoldGuardDuringDurability(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	revision := status(t, f.store).Revision
	renewed := f.approval.Clone()
	renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
	inGuard, calls, syncs := false, 0, 0
	f.faults.SyncDirectory = func(fd int) error {
		if inGuard {
			t.Fatal("durability held current authority guard")
		}
		syncs++
		return unix.Fsync(fd)
	}
	err := f.store.UpdateApprovalWithPublication(context.Background(), repoport.UpdateApprovalWithPublicationParams{
		Approval: repoport.ApprovalParams{
			Revision: revision,
			Approval: renewed,
		},
		Publish: func(publish func() error) error {
			inGuard = true
			defer func() { inGuard = false }()
			calls++
			return publish()
		},
	})
	if err != nil || calls != 1 || syncs != 1 || status(t, f.store).Revision != revision+1 ||
		!f.store.current.Approval.ExpiresAt.Equal(renewed.ExpiresAt) {
		t.Fatal("guarded approval publication not acknowledged", calls, syncs, err)
	}
}

func TestApprovalPublicationLostOrRepeatedReplyRemainsUnknown(t *testing.T) {
	for _, mode := range []string{"lost-reply", "double-publish", "durability"} {
		t.Run(mode, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			renewed := f.approval.Clone()
			renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
			if mode == "durability" {
				f.faults.SyncDirectory = func(int) error { return unix.EIO }
			}
			err := f.store.UpdateApprovalWithPublication(context.Background(), repoport.UpdateApprovalWithPublicationParams{
				Approval: repoport.ApprovalParams{
					Revision: status(t, f.store).Revision,
					Approval: renewed,
				},
				Publish: func(publish func() error) error {
					if err := publish(); err != nil {
						return err
					}
					switch mode {
					case "lost-reply":
						return errors.New("guard response lost after publication")
					case "double-publish":
						_ = publish()
					}
					return nil
				},
			})
			if !fault.OutcomeUnknown(err) || !f.store.poisoned {
				t.Fatal("publication uncertainty became known", err)
			}
			if _, err = f.store.Status(context.Background()); err == nil {
				t.Fatal("uncertain Store enabled observation")
			}
		})
	}
}

func TestApprovalGenerationAndRevocationDefeatCachedReissueAcrossRestart(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	stale := document.CopyApproval(f.approval)
	stale.Generation--
	failCode(t, f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: 2,
		Approval: stale,
	}), "AUTHORITY_COMPUTER_MISMATCH")
	widened := document.CopyApproval(f.approval)
	widened.Capabilities = append(widened.Capabilities, authority.Shell)
	failCode(t, f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: 2,
		Approval: widened,
	}), "AUTHORITY_COMPUTER_MISMATCH")
	renewed := document.CopyApproval(f.approval)
	renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
	if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: 2,
		Approval: renewed,
	}); err != nil {
		t.Fatal(err)
	}
	if v := snapshot(t, f.store, "main"); !v.Participant.Grant.ExpiresAt.Equal(f.admission.ExpiresAt) {
		t.Fatal("approval renewal extended admitted grant")
	}
	if err := f.store.RevokeApproval(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	s := restored(t, f)
	if v := snapshot(t, s, "main"); v.Participant == nil || v.Approval != nil {
		t.Fatal("revocation disappeared across restart")
	}
	failCode(t, s.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: 4,
		Approval: renewed,
	}), "AUTHORITY_COMPUTER_MISMATCH")
	renewed.Generation = 4
	if err := s.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: 4,
		Approval: renewed,
	}); err != nil {
		t.Fatal(err)
	}
	// The old grant is still present, but the current approval generation wins.
	v := snapshot(t, s, "main")
	action := authority.Action{
		Identity: f.admission.Identity,
		Operation: authority.Operation{
			Kind:        authority.Read,
			WorkspaceID: "work",
			Path:        f.workspace + "/README.md",
		},
	}
	failCode(t, authority.AuthorizeComputer(*v.Participant, *v.Approval, action, f.clock.Now()), "AUTHORITY_COMPUTER_MISMATCH")
}

func TestPublishedUpdateErrorNeedsQualifiedRestoreAndDoesNotReplay(t *testing.T) {
	for _, kind := range []string{"approval", "participant", "revocation"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			if kind == "revocation" {
				admit(t, f)
			}
			revision := status(t, f.store).Revision
			published := 0
			f.faults.SyncDirectory = func(int) error { published++; return unix.EIO }
			var err error
			switch kind {
			case "approval":
				a := document.CopyApproval(f.approval)
				a.Generation++
				err = f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
					Revision: revision,
					Approval: a,
				})
			case "participant":
				var p *authority.Participant
				p, err = f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
					Revision:    revision,
					Admission:   f.admission,
					Participant: f.participant,
				})
				if p != nil {
					t.Fatal("unknown commit returned admitted authority")
				}
			case "revocation":
				err = f.store.RevokeApproval(context.Background(), revision)
			}
			if !fault.OutcomeUnknown(err) || published != 1 {
				t.Fatalf("lost possible publication: %v", err)
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			called := 0
			failCode(t, f.store.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
				ParticipantID: "main",
				Inspect:       func(authority.Snapshot) error { called++; return nil },
			}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if called != 0 {
				t.Fatal("poisoned owner disclosed cached authority")
			}
			s := restored(t, f)
			v := status(t, s)
			if v.Revision != revision+1 {
				t.Fatal("published update was lost or replayed")
			}
			if kind == "approval" && v.Generation != 4 || kind == "participant" && snapshot(t, s, "main").Participant == nil || kind == "revocation" && v.ApprovalPresent {
				t.Fatal("restart did not observe published state")
			}
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 2 {
				t.Fatalf("temporary state leaked: %v", err)
			}
		})
	}
}

// Step one of the two-step bound release: this build READS a snapshot with
// more than 256 participants, as the release after it may write. After such a
// rollback, revocation and other writes that do not grow the count keep
// working and stay canonical; an admission removes what the later release left
// behind and brings the snapshot back within the write bounds.
func TestNativeStoreAboveTheWriteBoundRevokesAndComesBackWithinIt(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	const participants = 300
	raw := laterReleaseSnapshot(t, f, participants)
	t.Logf("%d participants: %d bytes, %d bytes each", participants, len(raw), len(raw)/participants)
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal("larger snapshot refused", err)
	}
	if len(store.current.Participants) != participants || snapshot(t, store, "participant-299").Participant == nil || snapshot(t, store, "participant-298").Participant != nil {
		t.Fatal("larger snapshot misread")
	}
	if err = store.RevokeParticipant(context.Background(), "participant-299"); err != nil {
		t.Fatal("revocation blocked above the write bound", err)
	}
	if err = store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, store).Revision,
		Approval: f.approval,
	}); err != nil {
		t.Fatal("approval renewal blocked above the write bound", err)
	}
	if err = store.RevokeApproval(context.Background(), status(t, store).Revision); err != nil {
		t.Fatal("approval revocation blocked above the write bound", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal("rewritten snapshot refused", err)
	}
	t.Cleanup(func() { store.Close() })
	written, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := document.EncodeNextState(testBinding, store.current, store.current)
	if err != nil || !bytes.Equal(canonical, written) || len(store.current.Participants) != participants || !store.current.Participants["participant-299"].Revoked || store.current.Approval != nil || status(t, store).Revision != 12 {
		t.Fatal("non-growing rewrite not durable or not canonical", err)
	}
	// The revocation of the approval keeps its generation, so a later one admits.
	later := f.approval
	later.Generation++
	if err = store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, store).Revision,
		Approval: later,
	}); err != nil {
		t.Fatal(err)
	}
	admission := f.admission
	admission.ComputerGeneration = later.Generation
	if _, err = store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    status(t, store).Revision,
		Admission:   admission,
		Participant: f.participant,
	}); err != nil {
		t.Fatal("admission refused for members that are gone", err)
	}
	if len(store.current.Participants) != 1 {
		t.Fatal("gone members stayed", len(store.current.Participants))
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// A later release may leave a snapshot above the byte bound with few
// participants. There too a revocation and a renewal are written, and nothing
// is removed for them.
func TestNativeStoreAboveTheByteBoundRevokesAndRenews(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission := longApproval(f, f.approval.Generation, 32, func(int) int { return 1000 })
	if err := f.store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: approval,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	const participants = 40
	s := f.store.current
	g, err := authority.Derive(*s.Approval, admission, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := range participants {
		p, err := authority.Create(*g, authority.ParticipantAdmission{
			ParticipantID:     fmt.Sprintf("participant-%d", i),
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		})
		if err != nil {
			t.Fatal(err)
		}
		s.Participants[p.ParticipantID] = document.RetainedParticipant{Value: *p}
	}
	raw, err := document.EncodeNextState(testBinding, s, s)
	if err != nil {
		t.Fatal(err)
	}
	// Above the write bound of 1 MiB, without the newline that ends a snapshot.
	if len(raw)-1 <= 1024*1024 {
		t.Fatal("not above the byte bound", len(raw))
	}
	if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal("larger snapshot refused", err)
	}
	t.Cleanup(func() { store.Close() })
	// Through revision numbers of one digit more than the snapshot's own.
	for i := range 10 {
		if err = store.RevokeParticipant(ctx, fmt.Sprintf("participant-%d", i)); err != nil {
			t.Fatal("revocation blocked above the byte bound", err)
		}
	}
	renewed := approval
	renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
	if err = store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: status(t, store).Revision,
		Approval: renewed,
	}); err != nil {
		t.Fatal("renewal blocked above the byte bound", err)
	}
	if len(store.current.Participants) != participants {
		t.Fatal("removed for a write that adds nothing", len(store.current.Participants))
	}
	admission.AuthorityID = "authority-next"
	member := f.participant
	member.ParticipantID = "next"
	if _, err = store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    status(t, store).Revision,
		Admission:   admission,
		Participant: member,
	}); err != nil || len(store.current.Participants) != 1 {
		t.Fatal("admission refused for members that are gone", err, len(store.current.Participants))
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}
