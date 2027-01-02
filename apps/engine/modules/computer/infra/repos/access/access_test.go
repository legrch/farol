//go:build unix

package access

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// This bounded witness uses disposable native Store persistence and actual
// Mutable link/swap. It does not qualify
// boot activation/host guards, sockets, providers or an installed application.
type nativePublicationApproval struct {
	store *Repo
}

func (a nativePublicationApproval) WithCurrent(ctx context.Context, inspect func(*authority.Approval) error) error {
	return a.store.WithOwnerApproval(ctx, func(_ Status, a *authority.Approval) error { return inspect(a) })
}

type nativePublicationTask struct {
	binding authority.Binding
	gate    sync.Mutex
}

func (a *nativePublicationTask) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	a.gate.Lock()
	defer a.gate.Unlock()
	b := a.binding
	return inspect(&b)
}

type nativePublicationRecords struct {
	repoport.MutationRepository
	record *mutation.State
}

func (j *nativePublicationRecords) AdmitMutation(_ context.Context, s *mutation.State) (repoport.MutationAdmission, error) {
	status := repoport.MutationAdmitted
	if j.record != nil {
		status = repoport.MutationExisting
	} else {
		c := s.Clone()
		j.record = &c
	}
	c := j.record.Clone()
	return repoport.MutationAdmission{
		Status: status,
		Record: &c,
	}, nil
}
func (j *nativePublicationRecords) LoadMutation(_ context.Context, _ mutation.Identity) (*mutation.State, error) {
	if j.record == nil {
		return nil, nil
	}
	c := j.record.Clone()
	return &c, nil
}
func (j *nativePublicationRecords) SaveMutation(_ context.Context, s *mutation.State) error {
	c := s.Clone()
	j.record = &c
	return nil
}

type nativePublicationBoundary struct {
	producer *filesystemclient.Mutable
	store    *Repo
	t        *testing.T
	revision uint64
	done     chan error
	calls    int
	// Join withdrawal after the first authorized parent effect and before
	// returning its guard, so no later mkdir can race the test scheduler.
	waitBeforeNext bool
}

func (n *nativePublicationBoundary) Mutate(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
	n.calls++
	guard := r.WithPublication
	r.WithPublication = func(ctx context.Context, publish func() error) error {
		err := guard(ctx, func() error {
			// Validation finished; Mutable's exact link/swap follows in publish.
			if n.store.mutex.TryLock() {
				n.store.mutex.Unlock()
				n.t.Error("sole Store owner released before native publication")
			}
			attempted := make(chan struct{})
			n.done = make(chan error, 1)
			go func() { close(attempted); n.done <- n.store.RevokeApproval(context.Background(), n.revision) }()
			<-attempted
			return publish()
		})
		if n.waitBeforeNext && n.done != nil {
			if withdrawErr := <-n.done; withdrawErr != nil {
				n.t.Fatal(withdrawErr)
			}
		}
		return err
	}
	return n.producer.Mutate(ctx, r)
}
func TestNativeMutationPublicationSerializesSoleStoreWithdrawal(t *testing.T) {
	for _, route := range []string{"settings", "connector"} {
		for _, kind := range []string{"create", "replace", "edit", "parents"} {
			// The settings write is an edit of texts: it makes no other change.
			if route == "settings" && kind != "edit" {
				continue
			}
			t.Run(route+"/"+kind, func(t *testing.T) {
				f := fixtureState(t)
				ctx := context.Background()
				f.approval.Workspaces[0].Access = authority.WriteAccess
				f.approval.Capabilities = []authority.Capability{authority.Write}
				f.admission.Policy.Workspaces[0].Access = authority.WriteAccess
				f.admission.Policy.Capabilities = []authority.Capability{authority.Write}
				f.participant.MutationOwnership = authority.TaskOwnership
				approve(t, f)
				var op mutation.Operation = mutation.Write{
					RelativePath: "note.md",
					Content:      "new",
				}
				operation := mutation.WriteKind
				if kind == "parents" {
					op = mutation.Write{
						RelativePath: "nested/deeper/note.md",
						Content:      "new",
					}
				}
				if kind != "create" && kind != "parents" {
					if err := os.WriteFile(filepath.Join(f.workspace, "note.md"), []byte("old"), 0600); err != nil {
						t.Fatal(err)
					}
					hash := fmt.Sprintf("%x", sha256.Sum256([]byte("old")))
					op = mutation.Write{
						RelativePath:   "note.md",
						Content:        "new",
						ExpectedSHA256: &hash,
					}
					if kind == "edit" {
						operation = mutation.EditKind
						op = mutation.Edit{
							RelativePath:   "note.md",
							ExpectedSHA256: hash,
							Edits: []mutation.TextEdit{{
								OldText: "old",
								NewText: "new",
							}},
						}
					}
				}
				journal := &nativePublicationRecords{}
				producer, err := filesystemclient.NewMutableWithFilePolicy(f.home, authority.LegacyProtectedFiles)
				if err != nil {
					t.Fatal(err)
				}
				native := &nativePublicationBoundary{
					producer:       producer,
					store:          f.store,
					t:              t,
					waitBeforeNext: kind == "parents",
				}
				engine := mutationcap.New(mutationcap.Deps{
					Writes: capabilityport.MutationOwners{
						Repository: struct {
							repoport.MutationRepository
							repoport.ProcessJournal
						}{MutationRepository: journal},
						Native:   native,
						Digester: filesystemclient.Digester{},
					},
					Gate:  computerfixture.Gate(func() gate.Gate { return &sync.Mutex{} }),
					Clock: computerfixture.Clock(func() clock.Clock { return f.clock }),
					Identity: computerfixture.Identity(func() authority.PublicationIdentity {
						return authority.PublicationIdentity{
							ProfileID:  testBinding.ProfileID,
							OwnerID:    "owner",
							ComputerID: "computer",
						}
					}),
					Authority: computerfixture.Approval(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
						return nativePublicationApproval{f.store}, nil
					}),
				})
				var execute func() error
				if route == "settings" {
					s, err := engine.Open(ctx, capabilityport.SettingsOpenParams{
						Operation:   "op",
						Generation:  3,
						Publication: identity.Publication{},
					})
					if err != nil {
						t.Fatal(err)
					}
					execute = func() error {
						_, err := s.Execute(ctx, capabilityport.SettingsExecutionExecuteParams{
							Workspace: "work",
							Edit:      op.(mutation.Edit),
						})
						return err
					}
				} else {
					p := admit(t, f)
					binding := authority.Binding{
						Identity:      p.Grant.Identity,
						ParticipantID: p.ParticipantID,
						TurnID:        "turn",
					}
					issuer, err := executioncap.New(f.store, &nativePublicationTask{binding: binding}, f.clock, connector.ExecutionCeiling{
						Participant: *p,
						Approval:    f.approval,
					})
					if err != nil {
						t.Fatal(err)
					}
					lease, err := issuer.Admit(ctx, authority.Write)
					if err != nil {
						t.Fatal(err)
					}
					selected := mutation.Selection{
						Owner: mutation.Owner{
							OperationID: "op",
							OwnerID:     "owner",
							ProfileID:   testBinding.ProfileID,
							ComputerID:  "computer",
						},
						ComputerGeneration: 3,
						Origin: mutation.ConnectorOrigin{
							Client:              identity.ChatGPT,
							BuildID:             "build",
							BackendGeneration:   "backend",
							RuntimeID:           "runtime",
							ConnectorGeneration: 1,
							SessionID:           binding.SessionID,
							TaskID:              binding.TaskID,
							TaskEpoch:           binding.TaskEpoch,
							ParticipantID:       binding.ParticipantID,
							TurnID:              binding.TurnID,
							CallID:              "call",
							Generation:          1,
							Operation:           operation,
						},
					}
					s, err := engine.Attempt(capabilityport.AttemptParams{
						Selected: selected,
						Lease:    lease,
					})
					if err != nil {
						t.Fatal(err)
					}
					execute = func() error {
						edit, err := folder.NewEdit("work", op)
						if err != nil {
							return err
						}
						_, err = s.Execute(ctx, edit)
						return err
					}
				}
				native.revision = status(t, f.store).Revision
				_ = execute() // Disclosure may lose to withdrawal; known completion must survive.
				if native.done == nil {
					t.Fatal("publication was not entered")
				}
				if kind == "parents" {
					if journal.record == nil || journal.record.Phase() != mutation.OutcomeUnknown {
						t.Fatal("partial native directory effect lost")
					}
					parent, err := os.Stat(filepath.Join(f.workspace, "nested"))
					if err != nil || !parent.IsDir() {
						t.Fatal("authorized first parent not retained", err)
					}
					if _, err := os.Lstat(filepath.Join(f.workspace, "nested/deeper")); !os.IsNotExist(err) {
						t.Fatal("a later parent was created after completed withdrawal", err)
					}
					if err := execute(); err == nil || native.calls != 1 {
						t.Fatal("partial native directory effect retried")
					}
					return
				}
				if err := <-native.done; err != nil {
					t.Fatal(err)
				}
				if journal.record == nil || journal.record.Phase() != mutation.Completed {
					t.Fatal("native result not retained")
				}
				data, err := os.ReadFile(filepath.Join(f.workspace, "note.md"))
				if err != nil || string(data) != "new" {
					t.Fatal("native publication not observed", err)
				}
				if err := execute(); err == nil || native.calls != 1 {
					t.Fatal("withdrawn authority retried/disclosed result")
				}
			})
		}
	}
}
