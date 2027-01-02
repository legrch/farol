package mutation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type executionFixture struct {
	service   *connectorService
	selection mutation.Selection
	lease     *testLease
	store     *testStore
	native    *testNative
	clock     *testClock
	request   command
}

// restart is another engine of the same attempt over the same journal.
func (f executionFixture) restart(t *testing.T) *connectorService {
	t.Helper()
	s, err := newForConnectorExecution(f.selection, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newExecutionFixture(t *testing.T) executionFixture {
	t.Helper()
	now := time.Unix(1700000000, 0)
	clock := &testClock{now: now}
	binding := authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		ParticipantID: "participant",
		TurnID:        "turn",
	}
	policy := authority.Policy{
		ExpiresAt: now.Add(15 * time.Second),
		Workspaces: []authority.Scope{{
			WorkspaceID: "work",
			Root:        "/work",
			Mode:        authority.Subtree,
			Access:      authority.WriteAccess,
		}},
		Capabilities: []authority.Capability{authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
	}
	lease := &testLease{
		binding:  binding,
		deadline: now.Add(15 * time.Second),
		p: authority.Participant{
			ParticipantID:     binding.ParticipantID,
			Role:              authority.Main,
			MutationOwnership: authority.TaskOwnership,
			Grant: authority.Grant{
				Identity:           binding.Identity,
				AuthorityID:        "grant",
				ComputerID:         "computer",
				ComputerGeneration: 7,
				Policy:             policy,
			},
		},
		a: authority.Approval{
			OwnerID:    "owner",
			ComputerID: "computer",
			Generation: 7,
			ExpiresAt:  now.Add(time.Hour),
			Workspaces: []authority.ApprovedWorkspace{{
				WorkspaceID: "work",
				Root:        "/work",
				Access:      authority.WriteAccess,
				RootIdentity: authority.RootIdentity{
					Device: "7",
					Inode:  "2",
				},
			}},
			Capabilities: []authority.Capability{authority.Write},
		},
	}
	store := &testStore{lease: lease}
	native := &testNative{lease: lease}
	selection := mutation.Selection{
		Owner: mutation.Owner{
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		Origin: mutation.ConnectorOrigin{
			Client:              identity.ChatGPT,
			BuildID:             "build",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: 2,
			SessionID:           binding.SessionID,
			TaskID:              binding.TaskID,
			TaskEpoch:           binding.TaskEpoch,
			ParticipantID:       binding.ParticipantID,
			TurnID:              binding.TurnID,
			CallID:              "call",
			Generation:          90,
			Operation:           mutation.WriteKind,
		},
	}
	f := executionFixture{
		selection: selection,
		lease:     lease,
		store:     store,
		native:    native,
		clock:     clock,
		request: command{
			WorkspaceID: "work",
			Operation: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		},
	}
	f.service = f.restart(t)
	return f
}

func TestMutationExecutionExactlyOnceAndOwnedValues(t *testing.T) {
	f := newExecutionFixture(t)
	out, err := execute(context.Background(), f.service, f.request)
	if err != nil || out.Phase != "completed" || out.Publication != "durable" || f.native.calls != 1 || f.store.saves != 1 || f.store.admissions != 1 {
		t.Fatalf("%#v %v", out, err)
	}
	out.Receipt.AfterSHA256 = "corrupt"
	second, err := execute(context.Background(), f.service, f.request)
	if err != nil || second.Receipt.AfterSHA256 != writtenHash || f.native.calls != 1 || f.store.saves != 1 {
		t.Fatalf("%#v %v", second, err)
	}
	f.request.Operation = mutation.Write{
		RelativePath: "note.md",
		Content:      "different",
	}
	_, err = execute(context.Background(), f.service, f.request)
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
}

func TestMutationExecutionAdmissionDelayExpiryAndGenerationWin(t *testing.T) {
	for _, name := range []string{"expiry", "generation", "scope", "exclusion"} {
		t.Run(name, func(t *testing.T) {
			f := newExecutionFixture(t)
			f.store.admitHook = func() {
				switch name {
				case "expiry":
					f.clock.now = f.lease.deadline
				case "generation":
					f.lease.a.Generation++
				case "scope":
					f.lease.p.Grant.Capabilities = nil
				case "exclusion":
					f.lease.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/note.md"}}
				}
			}
			out, err := execute(context.Background(), f.service, f.request)
			if out != nil || err == nil || f.native.calls != 0 || f.store.saves != 1 || f.store.record.Phase() != mutation.Failed {
				t.Fatalf("revocation/expiry bypass: %#v %v", out, err)
			}
		})
	}
}

func TestMutationExecutionGuardBeforeEffectAndDisclosure(t *testing.T) {
	f := newExecutionFixture(t)
	f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		f.lease.a.Generation++
		return nil, r.BeforePublish(ctx)
	}
	out, err := execute(context.Background(), f.service, f.request)
	if out != nil || err == nil || f.native.calls != 1 || f.store.record.Phase() != mutation.Failed {
		t.Fatalf("guard bypass %#v %v", out, err)
	}
	f = newExecutionFixture(t)
	f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		if err := r.BeforePublish(ctx); err != nil {
			return nil, err
		}
		f.lease.a.Generation++
		return &mutation.Receipt{
			Operation:    "write",
			RelativePath: "note.md",
			Bytes:        3,
			AfterSHA256:  writtenHash,
		}, nil
	}
	out, err = execute(context.Background(), f.service, f.request)
	if out != nil || err == nil || f.store.record.Phase() != mutation.Completed || f.native.calls != 1 {
		t.Fatalf("lost known completion %#v %v", out, err)
	}
	_, err = execute(context.Background(), f.service, f.request)
	if err == nil || f.native.calls != 1 {
		t.Fatal("redispatched after lost disclosure")
	}
}

func TestMutationExecutionUncertainAdmissionNeverDispatches(t *testing.T) {
	f := newExecutionFixture(t)
	f.store.admitErr = errors.New("lost admission acknowledgement")
	for i := 0; i < 2; i++ {
		_, err := execute(context.Background(), f.service, f.request)
		requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	}
	if f.store.admissions != 1 || f.native.calls != 0 || f.store.saves != 0 {
		t.Fatal("retried admission/effect")
	}
}

func TestMutationExecutionMemoryOnlyAndRestartPrepared(t *testing.T) {
	f := newExecutionFixture(t)
	f.store.saveErr = errors.New("lost publication ACK")
	for i := 0; i < 2; i++ {
		out, err := execute(context.Background(), f.service, f.request)
		if err != nil || out.Phase != "completed" || out.Publication != "memory_only" {
			t.Fatalf("%#v %v", out, err)
		}
	}
	if f.native.calls != 1 || f.store.saves != 1 || f.store.record.Phase() != mutation.Prepared {
		t.Fatal("retried terminal save/native")
	}
	out, err := execute(context.Background(), f.restart(t), f.request)
	if err != nil || out.Phase != "outcome_unknown" || f.native.calls != 1 || f.store.saves != 1 || f.store.record.Phase() != mutation.Prepared {
		t.Fatalf("replayed prepared or tombstoned peer %#v %v", out, err)
	}
}

func TestMutationExecutionUnknownMalformedReceiptAndRefusalNoReplay(t *testing.T) {
	for _, name := range []string{"unknown", "malformed", "refused", "hash", "another text", "another size"} {
		t.Run(name, func(t *testing.T) {
			f := newExecutionFixture(t)
			f.native.run = func(context.Context, clientport.MutateParams) (*mutation.Receipt, error) {
				switch name {
				case "unknown":
					return nil, errors.New("lost receipt")
				case "refused":
					return nil, authority.Fail("WORKSPACE_MUTATION_CONFLICT", "native-workspace")
				case "hash":
					hash := strings.Repeat("d", 64)
					return &mutation.Receipt{
						Operation:    "write",
						RelativePath: "note.md",
						BeforeSHA256: &hash,
						AfterSHA256:  hash,
					}, nil
				case "another text":
					return &mutation.Receipt{
						Operation:    "write",
						RelativePath: "note.md",
						Bytes:        3,
						AfterSHA256:  strings.Repeat("d", 64),
					}, nil
				case "another size":
					return &mutation.Receipt{
						Operation:    "write",
						RelativePath: "note.md",
						Bytes:        4,
						AfterSHA256:  writtenHash,
					}, nil
				default:
					return &mutation.Receipt{
						Operation:    "edit",
						RelativePath: "other.md",
						AfterSHA256:  "invalid",
					}, nil
				}
			}
			for i := 0; i < 2; i++ {
				out, err := execute(context.Background(), f.service, f.request)
				want := "outcome_unknown"
				if name == "refused" {
					want = "failed"
				}
				if err != nil || out.Phase != want {
					t.Fatalf("%#v %v", out, err)
				}
			}
			if f.native.calls != 1 || f.store.saves != 1 {
				t.Fatal("replayed")
			}
			// A later read has the record alone: it may not tell of a file as written.
			if held := f.store.record; (held.Receipt() != nil) || held.Phase() == mutation.Completed {
				t.Fatal("a receipt of another file was kept", held.Phase())
			}
		})
	}
}

func TestMutationExecutionPendingAndCrossServicePrepared(t *testing.T) {
	f := newExecutionFixture(t)
	f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		_, err := execute(ctx, f.service, f.request)
		requireCode(t, err, "COMPUTER_MUTATION_IN_PROGRESS")
		out, err := execute(ctx, f.restart(t), f.request)
		if err != nil || out.Phase != "outcome_unknown" || f.store.saves != 0 || f.store.record.Phase() != mutation.Prepared {
			t.Fatalf("peer tampered active prepared %#v %v", out, err)
		}
		return &mutation.Receipt{
			Operation:    "write",
			RelativePath: "note.md",
			Bytes:        3,
			AfterSHA256:  writtenHash,
		}, nil
	}
	out, err := execute(context.Background(), f.service, f.request)
	if err != nil || out.Phase != "completed" || f.native.calls != 1 {
		t.Fatalf("%#v %v", out, err)
	}
}

func TestMutationExecutionBodyCannotSelectOwnerOrExtendDeadline(t *testing.T) {
	f := newExecutionFixture(t)
	f.lease.deadline = f.clock.now.Add(time.Hour)
	f.clock.now = f.service.engine.deadline
	_, err := execute(context.Background(), f.service, f.request)
	requireCode(t, err, "AUTHORITY_EXPIRED")
	if f.native.calls != 0 {
		t.Fatal("extended selected deadline")
	}
	another := f.selection
	another.OperationID = "another"
	_, err = newForConnectorExecution(another, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
	requireCode(t, err, "AUTHORITY_EXPIRED")
}

type callbackLease struct {
	*testLease
	mode string
}

func (l callbackLease) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	p, a := l.p.Clone(), l.a.Clone()
	snapshot := authority.Snapshot{
		Participant: &p,
		Approval:    &a,
	}
	switch l.mode {
	case "zero":
		return nil
	case "twice":
		_ = inspect(snapshot)
		_ = inspect(snapshot)
		return nil
	case "ignored rejection":
		snapshot.Participant = nil
		_ = inspect(snapshot)
		return nil
	case "late error":
		_ = inspect(snapshot)
		return errors.New("owner unavailable after callback")
	}
	return inspect(snapshot)
}

func TestMutationExecutionOwnerCallbackMustBeExactlyOnceAndSettled(t *testing.T) {
	for _, mode := range []string{"zero", "twice", "ignored rejection", "late error"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecutionFixture(t)
			f.service.engine.lease = callbackLease{
				testLease: f.lease,
				mode:      mode,
			}
			out, err := execute(context.Background(), f.service, f.request)
			if out != nil || err == nil || f.store.admissions != 0 || f.native.calls != 0 {
				t.Fatalf("invalid owner callback admitted %#v %v", out, err)
			}
		})
	}
}

func TestMutationExecutionCrossServiceDifferentPayloadConflicts(t *testing.T) {
	f := newExecutionFixture(t)
	_, err := execute(context.Background(), f.service, f.request)
	if err != nil {
		t.Fatal(err)
	}
	other := f.restart(t)
	f.request.Operation = mutation.Write{
		RelativePath: "note.md",
		Content:      "different",
	}
	_, err = execute(context.Background(), other, f.request)
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	if f.native.calls != 1 || f.store.saves != 1 {
		t.Fatal("different payload redispatched")
	}
}

func TestFilePolicyMutationModeTransitionRefusesOldPublication(t *testing.T) {
	for _, both := range []bool{false, true} {
		f := newExecutionFixture(t)
		f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
			f.lease.a.FilePolicy = authority.RootScopedFiles
			if both {
				f.lease.p.Grant.FilePolicy = authority.RootScopedFiles
			}
			err := r.BeforePublish(ctx)
			requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
			return nil, err
		}
		_, err := execute(context.Background(), f.service, f.request)
		if both {
			// The port double changes both current values. The descriptor seal still
			// refuses publication; a real selected lease also seals the policy ceiling.
			if err != nil {
				t.Fatal(err)
			}
		} else {
			requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
		}
		if f.native.calls != 1 || f.store.record.Phase() != mutation.Failed {
			t.Fatal("old mutation published or repeated")
		}
	}
}
