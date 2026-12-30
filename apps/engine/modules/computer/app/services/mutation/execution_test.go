package mutation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestConnectorMutationAtMostOnceAndOriginalOrigin(t *testing.T) {
	f := newConnectorFixture(t)
	for i := 0; i < 2; i++ {
		out, err := f.connector.Execute(context.Background(), f.request)
		if err != nil || out == nil || out.Phase != "completed" || out.Publication != "durable" || out.Origin != f.selection.Origin || out.ComputerGeneration != 7 || out.RelativePath != "note.md" || out.WorkspaceID != "work" || out.OperationID != "op" || out.Receipt == nil || out.Receipt.AfterSHA256 != writtenHash {
			t.Fatalf("original result lost: %#v %v", out, err)
		}
		out.Origin.CallID = "changed"
		out.Receipt.AfterSHA256 = "changed"
	}
	b := f.store.record.Binding()
	retained, _, err := f.connector.engine.inspect(nil)
	if err != nil || retained == nil || b.Identity != f.selection.identity() || b.Connector != f.selection.Origin || retained.Binding() != b || f.store.admissions != 1 || f.store.saves != 1 || f.native.calls != 1 {
		t.Fatal("replayed effect or changed stored origin")
	}
	f.request.Operation = Write{RelativePath: "note.md", Content: "different"}
	out, err := f.connector.Execute(context.Background(), f.request)
	if out != nil {
		t.Fatal("changed payload disclosed")
	}
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	if f.store.admissions != 1 || f.store.saves != 1 || f.native.calls != 1 {
		t.Fatal("changed payload repeated an effect")
	}
}

type removeTestDigest struct{}

func TestConnectorRemoveOriginalOperationIsNotReplayed(t *testing.T) {
	f := newConnectorFixture(t)
	selection := f.selection
	selection.Origin.Operation = state.RemoveKind
	service, err := NewForConnectorExecution(selection, f.lease, f.store, f.native, removeTestDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 64)
	f.native.run = func(ctx context.Context, r store.MutationRequest) (*store.MutationReceipt, error) {
		if err := r.BeforePublish(ctx); err != nil {
			return nil, err
		}
		return &store.MutationReceipt{Operation: "remove", RelativePath: r.Operation.Path(), BeforeSHA256: &hash}, nil
	}
	request := ConnectorCommand{WorkspaceID: "work", Operation: Remove{RelativePath: "note.md", ExpectedSHA256: hash}}
	for i := 0; i < 2; i++ {
		out, err := service.Execute(context.Background(), request)
		if err != nil || out == nil || out.Phase != "completed" || out.Publication != "durable" || out.Receipt == nil || out.Receipt.Operation != "remove" || out.Receipt.BeforeSHA256 == nil || *out.Receipt.BeforeSHA256 != hash || out.Receipt.AfterSHA256 != "" {
			t.Fatalf("bad retained result: %+v %v", out, err)
		}
	}
	if f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatal("remove was replayed")
	}
}

func TestConnectorRemoveUnknownNeverRepeats(t *testing.T) {
	f := newConnectorFixture(t)
	selection := f.selection
	selection.Origin.Operation = state.RemoveKind
	service, err := NewForConnectorExecution(selection, f.lease, f.store, f.native, removeTestDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	f.native.run = func(context.Context, store.MutationRequest) (*store.MutationReceipt, error) {
		return nil, authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
	}
	request := ConnectorCommand{WorkspaceID: "work", Operation: Remove{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64)}}
	for i := 0; i < 2; i++ {
		out, err := service.Execute(context.Background(), request)
		if err != nil || out == nil || out.Phase != "outcome_unknown" || out.Failure == nil || out.Failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
			t.Fatalf("unknown outcome lost: %+v %v", out, err)
		}
	}
	if f.native.calls != 1 || f.store.admissions != 1 {
		t.Fatal("unknown remove was replayed")
	}
}

func TestConnectorMutationFullUint64ConnectorGenerationPreserved(t *testing.T) {
	for name, generation := range map[string]uint64{"above-js-safe-integer": 9007199254740993, "max-uint64": ^uint64(0)} {
		t.Run(name, func(t *testing.T) {
			f := newConnectorFixture(t)
			s := f.selection
			s.Origin.ConnectorGeneration = generation
			service, err := NewForConnectorExecution(s, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
			if err != nil {
				t.Fatal("valid uint64 connector generation rejected", err)
			}
			for i := 0; i < 2; i++ {
				out, err := service.Execute(context.Background(), f.request)
				if err != nil || out == nil || out.Phase != "completed" || out.Origin != s.Origin || out.Origin.ConnectorGeneration != generation {
					t.Fatalf("connector generation narrowed: %#v %v", out, err)
				}
			}
			f.clock.now = f.lease.deadline
			observer, err := service.Observer(f.current(t))
			if err != nil {
				t.Fatal(err)
			}
			out, err := observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
			if err != nil || out == nil || out.Origin != s.Origin || out.Origin.ConnectorGeneration != generation || f.store.record.Binding().Connector != s.Origin {
				t.Fatalf("observer narrowed original connector generation: %#v %v", out, err)
			}
			if f.store.admissions != 1 || f.store.saves != 1 || f.store.loads != 0 || f.native.calls != 1 {
				t.Fatal("large generation replayed or observed with effects")
			}
		})
	}
}

func TestConnectorMutationComputerGuardsBeforeAdmissionPublicationDisclosure(t *testing.T) {
	for name, change := range map[string]func(*testLease){
		"grant-generation":    func(l *testLease) { l.p.Grant.ComputerGeneration++ },
		"approval-generation": func(l *testLease) { l.a.Generation++ },
		"both-generations":    func(l *testLease) { l.p.Grant.ComputerGeneration++; l.a.Generation++ },
		"both-computers":      func(l *testLease) { l.p.Grant.ComputerID = "other"; l.a.ComputerID = "other" },
	} {
		for _, stage := range []string{"before-admission", "after-admission", "publication", "disclosure"} {
			t.Run(name+"/"+stage, func(t *testing.T) {
				f := newConnectorFixture(t)
				switch stage {
				case "before-admission":
					change(f.lease)
				case "after-admission":
					f.store.admitHook = func() { change(f.lease) }
				default:
					f.native.run = func(ctx context.Context, r store.MutationRequest) (*store.MutationReceipt, error) {
						if stage == "publication" {
							change(f.lease)
						}
						if err := r.BeforePublish(ctx); err != nil {
							return nil, err
						}
						if stage == "disclosure" {
							change(f.lease)
						}
						return &store.MutationReceipt{Operation: "write", RelativePath: "note.md", Bytes: 3, AfterSHA256: writtenHash}, nil
					}
				}
				out, err := f.connector.Execute(context.Background(), f.request)
				if out != nil {
					t.Fatal("revoked computer result disclosed")
				}
				requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
				if stage == "before-admission" {
					if f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
						t.Fatal("revoked computer admitted")
					}
				} else {
					want := state.Failed
					if stage == "disclosure" {
						want = state.Completed
					}
					if f.store.admissions != 1 || f.store.saves != 1 || f.store.record.Phase() != want {
						t.Fatal("guard lost settled outcome")
					}
					if stage == "after-admission" && f.native.calls != 0 {
						t.Fatal("revocation missed before dispatch")
					}
					if stage != "after-admission" && f.native.calls != 1 {
						t.Fatal("wrong dispatch count")
					}
				}
				calls := f.native.calls
				_, _ = f.connector.Execute(context.Background(), f.request)
				if f.native.calls != calls {
					t.Fatal("replayed after revocation")
				}
			})
		}
	}
}

func TestConnectorMutationChangedOriginStableIdentityRefuses(t *testing.T) {
	for name, change := range map[string]func(*ConnectorSelection, *testLease){
		"runtime":              func(s *ConnectorSelection, _ *testLease) { s.Origin.RuntimeID = "reconnected" },
		"connector-generation": func(s *ConnectorSelection, _ *testLease) { s.Origin.ConnectorGeneration++ },
		"call":                 func(s *ConnectorSelection, _ *testLease) { s.Origin.CallID = "later-call" },
		"turn": func(s *ConnectorSelection, l *testLease) {
			s.Origin.TurnID = "later-turn"
			l.binding.TurnID = "later-turn"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newConnectorFixture(t)
			if _, err := f.connector.Execute(context.Background(), f.request); err != nil {
				t.Fatal(err)
			}
			s := f.selection
			change(&s, f.lease)
			if s.identity() != f.selection.identity() {
				t.Fatal("origin changed stable identity")
			}
			other, err := NewForConnectorExecution(s, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
			if err != nil {
				t.Fatal(err)
			}
			out, err := other.Execute(context.Background(), f.request)
			if out != nil {
				t.Fatal("changed origin accepted")
			}
			requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			if f.native.calls != 1 || f.store.saves != 1 || f.store.admissions != 2 || f.store.record.Binding().Connector != f.selection.Origin {
				t.Fatal("changed origin dispatched or replaced result")
			}
		})
	}
}

func TestConnectorMutationExecutionCallbackMustSettleOnce(t *testing.T) {
	for _, mode := range []string{"zero", "twice", "ignored rejection", "late error"} {
		t.Run(mode, func(t *testing.T) {
			f := newConnectorFixture(t)
			service, err := NewForConnectorExecution(f.selection, callbackLease{testLease: f.lease, mode: mode}, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
			if err != nil {
				t.Fatal(err)
			}
			out, err := service.Execute(context.Background(), f.request)
			if out != nil || err == nil || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatalf("unsettled callback admitted: %#v %v", out, err)
			}
		})
	}
}

type connectorRejectedSnapshotLease struct {
	*testLease
	validSecond bool
}

func TestConnectorMutationRejectedSnapshotCannotHideBehindValidSecond(t *testing.T) {
	for _, validSecond := range []bool{false, true} {
		t.Run(map[bool]string{false: "swallowed-invalid-single", true: "rejected-first-valid-second"}[validSecond], func(t *testing.T) {
			f := newConnectorFixture(t)
			lease := connectorRejectedSnapshotLease{testLease: f.lease, validSecond: validSecond}
			service, err := NewForConnectorExecution(f.selection, lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
			if err != nil {
				t.Fatal(err)
			}
			out, err := service.Execute(context.Background(), f.request)
			if out != nil {
				t.Fatal("rejected snapshot disclosed result")
			}
			want := "AUTHORITY_COMPUTER_MISMATCH"
			if validSecond {
				want = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
			}
			requireCode(t, err, want)
			if f.lease.calls != 1 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("rejected wrapper callback admitted an effect")
			}
		})
	}
}

func TestConnectorObservationAfterLeaseExpiryPreservesOriginalOrigin(t *testing.T) {
	for _, retained := range []bool{false, true} {
		t.Run(map[bool]string{false: "cold", true: "retained"}[retained], func(t *testing.T) {
			f := newConnectorFixture(t)
			if _, err := f.connector.Execute(context.Background(), f.request); err != nil {
				t.Fatal(err)
			}
			f.clock.now = f.lease.deadline
			out, err := f.connector.Execute(context.Background(), f.request)
			if out != nil {
				t.Fatal("expired write lease disclosed")
			}
			requireCode(t, err, "AUTHORITY_EXPIRED")
			guard := f.current(t)
			var observer *ConnectorObserver
			if retained {
				observer, err = f.connector.Observer(guard)
			} else {
				observer, err = NewConnectorObserver(f.selection.ConnectorOwner, f.store, guard)
			}
			if err != nil {
				t.Fatal(err)
			}
			leaseCalls := f.lease.calls
			for i := 0; i < 2; i++ {
				out, err = observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
				if err != nil || out == nil || out.Origin != f.selection.Origin || out.Phase != "completed" || out.Publication != "durable" || out.Receipt == nil || out.Receipt.AfterSHA256 != writtenHash {
					t.Fatalf("metadata lost original origin/result: %#v %v", out, err)
				}
				out.Origin.CallID = "observer-call"
				out.Receipt.AfterSHA256 = "changed"
			}
			wantLoads := 2
			if retained {
				wantLoads = 0
			}
			if guard.calls != 4 || f.lease.calls != leaseCalls || f.store.loads != wantLoads || f.store.admissions != 1 || f.store.saves != 1 || f.native.calls != 1 {
				t.Fatal("metadata observer renewed lease or caused effects")
			}
		})
	}
}

func TestConnectorObservationRetainedFencesBeatDisk(t *testing.T) {
	for _, mode := range []string{"pending", "lost-admit", "memory-only"} {
		t.Run(mode, func(t *testing.T) {
			f := newConnectorFixture(t)
			guard := f.current(t)
			observer, err := f.connector.Observer(guard)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "pending":
				f.native.run = func(ctx context.Context, r store.MutationRequest) (*store.MutationReceipt, error) {
					f.store.record = connectorCompletedRecord(t, f)
					out, err := observer.Observe(ctx, ConnectorObservation{"work", "note.md"})
					if out != nil {
						t.Fatal("pending result disclosed disk completion")
					}
					requireCode(t, err, "COMPUTER_MUTATION_IN_PROGRESS")
					if f.store.loads != 0 || f.store.saves != 0 {
						t.Fatal("pending observer loaded/saved disk")
					}
					if err := r.BeforePublish(ctx); err != nil {
						return nil, err
					}
					return &store.MutationReceipt{Operation: "write", RelativePath: "note.md", Bytes: 3, AfterSHA256: writtenHash}, nil
				}
			case "lost-admit":
				f.store.admitErr = errors.New("lost admission ACK")
			case "memory-only":
				f.store.saveErr = errors.New("lost terminal ACK")
			}
			out, err := f.connector.Execute(context.Background(), f.request)
			if mode == "lost-admit" {
				requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			} else if err != nil || out == nil {
				t.Fatal("fixture execution failed", err)
			}
			if mode == "pending" {
				return
			}
			f.store.record = connectorCompletedRecord(t, f)
			f.clock.now = f.lease.deadline
			for i := 0; i < 2; i++ {
				out, err = observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
				if mode == "lost-admit" {
					if out != nil {
						t.Fatal("lost-admit fence upgraded from disk")
					}
					requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
				} else if err != nil || out == nil || out.Publication != "memory_only" || out.Phase != "completed" || out.Origin != f.selection.Origin {
					t.Fatalf("memory-only upgraded from disk: %#v %v", out, err)
				}
			}
			wantEffects := 1
			if mode == "lost-admit" {
				wantEffects = 0
			}
			if f.store.loads != 0 || f.store.admissions != 1 || f.store.saves != wantEffects || f.native.calls != wantEffects {
				t.Fatal("retained fence observation caused effects")
			}
		})
	}
}

func TestConnectorObservationPreparedPeerLaterCompletionRequiresOriginalBinding(t *testing.T) {
	for _, mode := range []string{"exact", "origin-runtime", "origin-call", "digest", "computer-generation"} {
		t.Run(mode, func(t *testing.T) {
			f := newConnectorFixture(t)
			prepared := connectorPreparedRecord(t, f)
			f.store.record = prepared
			out, err := f.connector.Execute(context.Background(), f.request)
			peer, _, peerErr := f.connector.engine.attempt.Begin(prepared.Binding())
			if err != nil || out == nil || out.Phase != "outcome_unknown" || peerErr != nil || peer == nil || peer.Phase() != state.Prepared {
				t.Fatalf("prepared peer not retained read-only: %#v %v", out, err)
			}
			f.clock.now = f.lease.deadline
			guard := f.current(t)
			observer, err := f.connector.Observer(guard)
			if err != nil {
				t.Fatal(err)
			}
			out, err = observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
			if err != nil || out == nil || out.Phase != "outcome_unknown" || f.store.record.Phase() != state.Prepared {
				t.Fatal("prepared observer changed peer", err)
			}
			f.store.record = nil
			out, err = observer.Observe(t.Context(), ConnectorObservation{"work", "note.md"})
			if err != nil || out == nil || out.Phase != "outcome_unknown" || out.Publication != "durable" {
				t.Fatalf("lost prepared observation: %#v %v", out, err)
			}
			b := prepared.Binding()
			switch mode {
			case "origin-runtime":
				b.Connector.RuntimeID = "other-runtime"
			case "origin-call":
				b.Connector.CallID = "other-call"
			case "digest":
				b.RequestDigest = strings.Repeat("b", 64)
			case "computer-generation":
				b.ComputerGeneration++
			}
			changed, err := state.NewPrepared(b)
			if err != nil {
				t.Fatal(err)
			}
			terminal, err := changed.Complete(state.Receipt{Operation: state.WriteKind, RelativePath: "note.md", Bytes: 3, AfterSHA256: writtenHash})
			if err != nil {
				t.Fatal(err)
			}
			// Simulate a peer's later disk completion, never this observer's Save.
			f.store.record = terminal
			out, err = observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
			if mode == "exact" {
				if err != nil || out == nil || out.Phase != "completed" || out.Publication != "durable" || out.Origin != f.selection.Origin {
					t.Fatalf("exact peer completion lost: %#v %v", out, err)
				}
			} else {
				if out != nil {
					t.Fatal("crossed binding upgraded unknown to completion")
				}
				requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			}
			original, _, inspectErr := f.connector.engine.inspect(prepared)
			if inspectErr != nil || original == nil || original.Binding() != prepared.Binding() || guard.calls != 6 || f.store.loads != 3 || f.store.admissions != 1 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("prepared observation rebound, published or executed")
			}
		})
	}
}
