package mutation

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Pure injected approval, clock, repository and native observations. No host
// IO, normal startup, transport, disk durability or packaged claim is made.
type ownerSource struct {
	approval authority.Approval
	calls    int
	marker   *testLease
	hook     func(int)
	callback func(func(*authority.Approval) error) error
}

func (p *ownerSource) WithCurrent(_ context.Context, inspect func(*authority.Approval) error) error {
	p.calls++
	if p.hook != nil {
		p.hook(p.calls)
	}
	p.marker.inside = true
	defer func() { p.marker.inside = false }()
	if p.callback != nil {
		return p.callback(inspect)
	}
	copy := p.approval.Clone()
	return inspect(&copy)
}

type ownerDigest struct{}

func (ownerDigest) RequestSize(clientport.MutationDigestInput) (int, error) {
	return 0, nil
}

func (ownerDigest) Digest(in clientport.MutationDigestInput) (string, error) {
	if v, ok := in.Operation.(mutation.Write); ok && v.Content == "different" {
		return strings.Repeat("b", 64), nil
	}
	return strings.Repeat("a", 64), nil
}

type ownerFixture struct {
	service  *ownerService
	selected mutation.SettingsSelection
	source   *ownerSource
	clock    *testClock
	store    *testStore
	native   *testNative
	request  command
}

func newOwnerFixture(t *testing.T) ownerFixture {
	t.Helper()
	now := time.UnixMilli(1800000000000)
	watch := &testClock{now}
	marker := &testLease{}
	source := &ownerSource{
		marker: marker,
		approval: authority.Approval{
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
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
		},
	}
	store, native := &testStore{lease: marker}, &testNative{lease: marker}
	selected := mutation.SettingsSelection{
		OperationID:        "operation",
		OwnerID:            "owner",
		ProfileID:          "profile",
		ComputerID:         "computer",
		ComputerGeneration: 7,
	}
	svc, err := newOwnerExecution(context.Background(), selected, source, store, native, ownerDigest{}, &sync.Mutex{}, watch)
	if err != nil {
		t.Fatal(err)
	}
	return ownerFixture{svc, selected, source, watch, store, native, command{
		WorkspaceID: "work",
		Operation: mutation.Write{
			RelativePath: "note.md",
			Content:      "new",
		},
	}}
}

func (f ownerFixture) restart(t *testing.T) *ownerService {
	t.Helper()
	svc, err := newOwnerExecution(context.Background(), f.selected, f.source, f.store, f.native, ownerDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestOwnerMutationUsesOneEngineAndExactOwnerIdentity(t *testing.T) {
	f := newOwnerFixture(t)
	for i := 0; i < 2; i++ {
		out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
		if err != nil || out.Phase != "completed" || out.Publication != "durable" || out.ComputerGeneration != 7 || out.OperationID != f.selected.OperationID {
			t.Fatalf("%#v %v", out, err)
		}
		out.Receipt.AfterSHA256 = "corrupt caller copy"
	}
	b := f.store.record.Binding()
	if b.Identity != f.selected.Identity() || b.Identity.Scope != mutation.ScopeOwnerSettings || b.Identity.TaskID != "" || b.Identity.SessionID != "" || b.Identity.ParticipantID != "" || b.ComputerGeneration != 7 || f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatalf("not one exact owner attempt: %#v", b)
	}
	out, err := f.restart(t).execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
	if err != nil || out.Receipt.AfterSHA256 != writtenHash || f.native.calls != 1 || f.store.saves != 1 {
		t.Fatalf("replayed or aliased %#v %v", out, err)
	}
}

func TestOwnerMutationConstructorAndRequestsCannotMintAuthority(t *testing.T) {
	for _, change := range []func(*mutation.SettingsSelection){
		func(s *mutation.SettingsSelection) { s.OwnerID = "other" }, func(s *mutation.SettingsSelection) { s.ComputerID = "other" }, func(s *mutation.SettingsSelection) { s.ComputerGeneration++ },
		func(s *mutation.SettingsSelection) { s.ProfileID = "" }, func(s *mutation.SettingsSelection) { s.OperationID = "" }, func(s *mutation.SettingsSelection) { s.ComputerGeneration = mutation.MaxSafeInteger + 1 },
	} {
		f := newOwnerFixture(t)
		change(&f.selected)
		out, err := newOwnerExecution(context.Background(), f.selected, f.source, f.store, f.native, ownerDigest{}, &sync.Mutex{}, f.clock)
		if out != nil || err == nil || f.store.admissions != 0 || f.native.calls != 0 {
			t.Fatal("unbound constructor admitted")
		}
	}
	for _, r := range []command{{}, {
		WorkspaceID: "work",
		Operation: mutation.Write{
			RelativePath: "../escape",
			Content:      "new",
		},
	}, {
		WorkspaceID: "other",
		Operation: mutation.Write{
			RelativePath: "note.md",
			Content:      "new",
		},
	}} {
		f := newOwnerFixture(t)
		out, err := f.service.execute(context.Background(), r.WorkspaceID, r.Operation)
		if out != nil || err == nil || f.store.admissions != 0 || f.native.calls != 0 {
			t.Fatal("invalid request admitted")
		}
	}
}

func TestOwnerMutationLostAdmissionAndTerminalACKNeverRepeat(t *testing.T) {
	f := newOwnerFixture(t)
	f.store.admitErr = errors.New("lost admission ACK")
	for i := 0; i < 2; i++ {
		_, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
		requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	}
	if f.store.admissions != 1 || f.native.calls != 0 {
		t.Fatal("retried uncertain admission")
	}
	_, observeErr := observe(context.Background(), f.service, "work", "note.md")
	requireCode(t, observeErr, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.store.loads != 0 {
		t.Fatal("lost admission downgraded by an apparently empty record")
	}
	f = newOwnerFixture(t)
	f.store.saveErr = errors.New("lost terminal ACK")
	for i := 0; i < 2; i++ {
		out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
		if err != nil || out.Publication != "memory_only" || out.Phase != "completed" {
			t.Fatalf("%#v %v", out, err)
		}
	}
	f.clock.now = f.clock.now.Add(time.Hour)
	out, err := observe(context.Background(), f.service, "work", "note.md")
	if err != nil || out.Publication != "memory_only" || out.Phase != "completed" {
		t.Fatalf("lost memory result %#v %v", out, err)
	}
	observer, err := newOwnerObserver(f.selected, f.store)
	if err != nil {
		t.Fatal(err)
	}
	out, err = observer.observe(context.Background(), asked("work", "note.md"))
	if err != nil || out.Phase != "outcome_unknown" || out.Publication != "durable" || f.native.calls != 1 || f.store.saves != 1 || f.store.admissions != 1 {
		t.Fatalf("restarted prepared %#v %v", out, err)
	}
}

func TestOwnerMutationChangedGenerationOrPayloadConflictsWithoutNewEffect(t *testing.T) {
	for _, name := range []string{"generation", "payload", "workspace"} {
		t.Run(name, func(t *testing.T) {
			f := newOwnerFixture(t)
			if _, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "generation":
				f.selected.ComputerGeneration++
				f.source.approval.Generation++
			case "payload":
				f.request.Operation = mutation.Write{
					RelativePath: "note.md",
					Content:      "different",
				}
			case "workspace":
				f.request.WorkspaceID = "other"
				f.source.approval.Workspaces[0].WorkspaceID = "other"
			}
			_, err := f.restart(t).execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
			requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			if f.native.calls != 1 || f.store.saves != 1 {
				t.Fatal("changed binding executed")
			}
		})
	}
}

func TestOwnerObservationAfterRevocationIsReadOnlyAndExact(t *testing.T) {
	f := newOwnerFixture(t)
	if _, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation); err != nil {
		t.Fatal(err)
	}
	f.clock.now = f.clock.now.Add(time.Hour)
	f.source.approval.Generation++
	f.source.approval.Capabilities = nil
	observer, _ := newOwnerObserver(f.selected, f.store)
	for i := 0; i < 2; i++ {
		out, err := observer.observe(context.Background(), asked("work", "note.md"))
		if err != nil || out.Phase != "completed" {
			t.Fatalf("%#v %v", out, err)
		}
		out.Receipt.RelativePath = "other"
	}
	for _, change := range []func(*mutation.SettingsSelection){func(s *mutation.SettingsSelection) { s.ProfileID = "other" }, func(s *mutation.SettingsSelection) { s.ComputerID = "other" }, func(s *mutation.SettingsSelection) { s.OwnerID = "other" }, func(s *mutation.SettingsSelection) { s.OperationID = "other" }, func(s *mutation.SettingsSelection) { s.ComputerGeneration++ }} {
		x := f.selected
		change(&x)
		o, _ := newOwnerObserver(x, f.store)
		_, err := o.observe(context.Background(), asked("work", "note.md"))
		requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	}
	for _, request := range []repoport.SettingsObservation{asked("other", "note.md"), asked("work", "other.md")} {
		_, err := observer.observe(context.Background(), request)
		requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	}
	if f.native.calls != 1 || f.store.saves != 1 || f.store.admissions != 1 {
		t.Fatal("observation had effects")
	}
}

type cancellingGate struct {
	sync.Mutex
	once    sync.Once
	waiting chan struct{}
}

func (g *cancellingGate) Lock() {
	g.once.Do(func() { close(g.waiting) })
	g.Mutex.Lock()
}

func TestOwnerCancellationAtGateSkipsLoad(t *testing.T) {
	f := newOwnerFixture(t)
	g := &cancellingGate{waiting: make(chan struct{})}
	f.service.engine.gate = g
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g.Mutex.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := observe(ctx, f.service, "work", "note.md")
		done <- err
	}()
	<-g.waiting
	cancel()
	g.Unlock()
	err := <-done
	if f.store.loads != 0 {
		t.Errorf("read journal after cancellation: %d", f.store.loads)
	}
	requireCode(t, err, "WORKSPACE_MUTATION_CANCELLED")
}

type cancellingRecords struct {
	cancel context.CancelFunc
}

func (r cancellingRecords) LoadMutation(context.Context, mutation.Identity) (*mutation.State, error) {
	r.cancel()
	return nil, context.Canceled
}

func TestOwnerCancellationDuringFailedLoad(t *testing.T) {
	f := newOwnerFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observer, err := newOwnerObserver(f.selected, cancellingRecords{cancel})
	if err != nil {
		t.Fatal(err)
	}
	_, err = observer.observe(ctx, asked("work", "note.md"))
	requireCode(t, err, "WORKSPACE_MUTATION_CANCELLED")
}

func TestOwnerObservationMissingPreparedCorruptAndLaterPeerCompletion(t *testing.T) {
	f := newOwnerFixture(t)
	observer, _ := newOwnerObserver(f.selected, f.store)
	_, err := observer.observe(context.Background(), asked("work", "note.md"))
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_NOT_FOUND")
	b := mutation.Binding{
		Identity:           f.selected.Identity(),
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		RequestDigest:      strings.Repeat("a", 64),
	}
	prepared, _ := mutation.NewPrepared(b)
	f.store.record = prepared
	out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
	if err != nil || out.Phase != "outcome_unknown" {
		t.Fatalf("%#v %v", out, err)
	}
	f.store.record = nil
	out, err = observe(t.Context(), f.service, "work", "note.md")
	if err != nil || out == nil || out.Phase != "outcome_unknown" || out.Publication != "durable" {
		t.Fatalf("lost prepared observation: %#v %v", out, err)
	}
	terminal, _ := prepared.Complete(mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: "note.md",
		Bytes:        3,
		AfterSHA256:  writtenHash,
	})
	f.store.record = terminal
	out, err = observe(context.Background(), f.service, "work", "note.md")
	if err != nil || out.Phase != "completed" {
		t.Fatalf("%#v %v", out, err)
	}
	f.store.record = &mutation.State{}
	_, err = observer.observe(context.Background(), asked("work", "note.md"))
	requireCode(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if f.native.calls != 0 || f.store.saves != 0 || f.store.admissions != 1 {
		t.Fatal("observation admitted/executed/tombstoned")
	}
}

func TestOwnerMutationPendingCannotDuplicateOrObservePrematurely(t *testing.T) {
	f := newOwnerFixture(t)
	f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		_, err := f.service.execute(ctx, f.request.WorkspaceID, f.request.Operation)
		requireCode(t, err, "COMPUTER_MUTATION_IN_PROGRESS")
		_, err = observe(ctx, f.service, "work", "note.md")
		requireCode(t, err, "COMPUTER_MUTATION_IN_PROGRESS")
		if err = r.BeforePublish(ctx); err != nil {
			return nil, err
		}
		return &mutation.Receipt{
			Operation:    "write",
			RelativePath: "note.md",
			Bytes:        3,
			AfterSHA256:  writtenHash,
		}, nil
	}
	out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
	if err != nil || out.Phase != "completed" || f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatalf("%#v %v", out, err)
	}
}

func TestOwnerMutationEditPreimageAndUncertaintyStayBound(t *testing.T) {
	for _, mode := range []string{"exact", "wrong preimage", "wrong path", "unknown", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			f := newOwnerFixture(t)
			hash := strings.Repeat("b", 64)
			f.request.Operation = mutation.Edit{
				RelativePath: "note.md",
				Edits: []mutation.TextEdit{{
					OldText: "old",
					NewText: "new",
				}},
				ExpectedSHA256: hash,
			}
			f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
				if err := r.BeforePublish(ctx); err != nil {
					return nil, err
				}
				op, ok := r.Operation.(mutation.Edit)
				if !ok || op.ExpectedSHA256 != hash || len(op.Edits) != 1 || op.Edits[0].OldText != "old" {
					t.Fatal("edit correlation lost")
				}
				switch mode {
				case "unknown":
					return nil, errors.New("lost receipt")
				case "conflict":
					return nil, authority.Fail("WORKSPACE_MUTATION_CONFLICT", "native-workspace")
				}
				before := hash
				path := "note.md"
				if mode == "wrong preimage" {
					before = strings.Repeat("d", 64)
				}
				if mode == "wrong path" {
					path = "other.md"
				}
				return &mutation.Receipt{
					Operation:    "edit",
					RelativePath: path,
					Bytes:        3,
					Replacements: 1,
					BeforeSHA256: &before,
					AfterSHA256:  writtenHash,
				}, nil
			}
			for i := 0; i < 2; i++ {
				out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
				want := "outcome_unknown"
				if mode == "exact" {
					want = "completed"
				}
				if mode == "conflict" {
					want = "failed"
				}
				if err != nil || out.Phase != want {
					t.Fatalf("%#v %v", out, err)
				}
			}
			if f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
				t.Fatal("edit repeated")
			}
		})
	}
}

func TestOwnerObservationPathMustMatchEveryPhaseAndPublication(t *testing.T) {
	for _, phase := range []mutation.Phase{mutation.Prepared, mutation.Failed, mutation.OutcomeUnknown, mutation.Completed} {
		for _, publication := range []string{"durable", "memory_only"} {
			t.Run(string(phase)+"/"+publication, func(t *testing.T) {
				f := newOwnerFixture(t)
				b := mutation.Binding{
					Identity:           f.selected.Identity(),
					WorkspaceID:        "work",
					ComputerGeneration: 7,
					RelativePath:       "note.md",
					RequestDigest:      strings.Repeat("a", 64),
				}
				prepared, err := mutation.NewPrepared(b)
				if err != nil {
					t.Fatal(err)
				}
				record := prepared
				switch phase {
				case mutation.Failed:
					record, err = prepared.Refuse(mutation.Failure{
						Code:   "WORKSPACE_MUTATION_CONFLICT",
						Source: "native-workspace",
					})
				case mutation.OutcomeUnknown:
					record, err = prepared.Refuse(mutation.Failure{
						Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
						Source: "native-workspace",
					})
				case mutation.Completed:
					record, err = prepared.Complete(mutation.Receipt{
						Operation:    mutation.WriteKind,
						RelativePath: "note.md",
						AfterSHA256:  strings.Repeat("b", 64),
					})
				}
				if err != nil {
					t.Fatal(err)
				}
				f.store.record = record
				f.service.engine.attempt.Begin(b)
				f.service.engine.attempt.Finish(record, publication, nil)
				_, err = observe(context.Background(), f.service, "work", "other.md")
				requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
				observer, _ := newOwnerObserver(f.selected, f.store)
				_, err = observer.observe(context.Background(), asked("work", "other.md"))
				requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
				out, err := observer.observe(context.Background(), asked("work", "note.md"))
				if err != nil || out == nil {
					t.Fatal("exact target observation refused", err)
				}
				if f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
					t.Fatal("path correlation observation had effects")
				}
			})
		}
	}
}

func TestFilePolicyOwnerMutationDescriptorAndSeal(t *testing.T) {
	f := newOwnerFixture(t)
	f.source.approval.FilePolicy = authority.RootScopedFiles
	f.source.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
	f.service = f.restart(t)
	f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		if r.Workspace.FilePolicy != authority.RootScopedFiles || !slices.Equal(r.Workspace.DeniedPaths, []string{"private"}) {
			t.Fatalf("lost owner policy: %+v", r.Workspace)
		}
		f.source.approval.FilePolicy = authority.LegacyProtectedFiles
		err := r.BeforePublish(ctx)
		requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
		return nil, err
	}
	_, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
	requireCode(t, err, "AUTHORITY_COMPUTER_MISMATCH")
	if f.native.calls != 1 || f.store.record.Phase() != mutation.Failed {
		t.Fatal("owner policy change admitted old effect")
	}
}

func TestOwnerInspectionRejectsChangedRequestDigest(t *testing.T) {
	f := newOwnerFixture(t)
	b := mutation.Binding{
		Identity:           f.selected.Identity(),
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		RequestDigest:      strings.Repeat("a", 64),
	}
	prepared, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
	if err != nil || out.Phase != "outcome_unknown" {
		t.Fatal(out, err)
	}
	b.RequestDigest = strings.Repeat("b", 64)
	other, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	f.store.record, err = other.Complete(mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: "note.md",
		Bytes:        3,
		AfterSHA256:  writtenHash,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = observe(context.Background(), f.service, "work", "note.md")
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	if f.store.admissions != 1 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatal("inspection had effects")
	}
}

func TestAnOwnerExecutionNeedsItsJournal(t *testing.T) {
	f := newOwnerFixture(t)
	if out, err := newOwnerExecution(context.Background(), f.selected, f.source, nil, f.native, ownerDigest{}, &sync.Mutex{}, f.clock); out != nil || err == nil {
		t.Fatal("constructed without a journal", err)
	}
}

// asked is one retained result by its workspace and path.
func asked(workspace, path string) repoport.SettingsObservation {
	return repoport.SettingsObservation{
		Workspace: workspace,
		Path:      path,
	}
}

// observe reads what the engine of a settings edit retained.
func observe(ctx context.Context, s *ownerService, workspace, path string) (*mutation.Outcome, error) {
	return s.Observer().(*ownerObserver).observe(ctx, asked(workspace, path))
}

// settingsEngine is a capability of a root without a journal or a clock.
func settingsEngine() *Capability {
	return New(Deps{
		Gate:     newGateStub(func() gate.Gate { return &sync.Mutex{} }),
		Fallback: &testClock{time.Unix(1, 0)},
		Clock:    currentClockStub(func() clock.Clock { return nil }),
		Identity: publicationIdentityStub(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:  "profile",
				OwnerID:    "owner",
				ComputerID: "computer",
			}
		}),
	})
}

// The retained observer answers only the exact original identity: an engine
// that cannot observe is classified, and no response is disclosed.
func TestSettingsObserverDisclosesNothingWithoutAResult(t *testing.T) {
	observer := (*ownerObserver)(nil)
	answer, err := observer.ObserveEdit(context.Background(), repoport.SettingsObservation{
		OperationID: "op",
		Workspace:   "work",
		Path:        "note.md",
		Generation:  3,
	})
	if answer != nil || err == nil {
		t.Fatal("answer without a reader", answer, err)
	}
}

// The record keeps the observer for the backend lifetime, so it must be the
// owner engine alone. The execution itself never holds the file text.
func TestSettingsObserverHoldsNoEditText(t *testing.T) {
	f := newOwnerFixture(t)
	got, ok := f.service.Observer().(*ownerObserver)
	if !ok || got.retained != f.service.engine || got.selected != f.selected {
		t.Fatalf("%#v", got)
	}
	service := &ownerService{}
	if out, err := service.Execute(context.Background(), capabilityport.SettingsExecutionExecuteParams{
		Workspace: "work",
		Edit: mutation.Edit{
			RelativePath: "note.md",
			Edits: []mutation.TextEdit{{
				OldText: "old",
				NewText: "new",
			}},
		},
	}); out != nil || err == nil {
		t.Fatal("an engine without a selection executed", out, err)
	}
}

func TestSettingsMakesTheExactEditAndObservesWithoutAWriteLease(t *testing.T) {
	f := newOwnerFixture(t)
	hash := strings.Repeat("b", 64)
	receipt := &mutation.Receipt{
		Operation:    "edit",
		RelativePath: "note.md",
		Bytes:        3,
		Replacements: 1,
		BeforeSHA256: &hash,
		AfterSHA256:  strings.Repeat("c", 64),
	}
	f.native.run = func(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		want := mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("b", 64),
			Edits: []mutation.TextEdit{{
				OldText: "old",
				NewText: "new",
			}},
		}
		if !reflect.DeepEqual(r.Operation, want) {
			t.Error("another edit", r.Operation)
		}
		return receipt, r.BeforePublish(ctx)
	}
	m := settingsEngine()
	m.d.Writes = capabilityport.MutationOwners{
		Repository: records{MutationRepository: f.store},
		Native:     f.native,
		Digester:   ownerDigest{},
	}
	m.d.Clock = currentClockStub(func() clock.Clock { return f.clock })
	m.d.Authority = approvalStub(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
		return f.source, nil
	})
	execution, err := m.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "owner-operation",
		Generation:  7,
		Publication: identity.Publication{},
	})
	if err != nil {
		t.Fatal(err)
	}
	edit := mutation.Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: hash,
		Edits: []mutation.TextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	}
	out, err := execution.Execute(context.Background(), capabilityport.SettingsExecutionExecuteParams{
		Workspace: "work",
		Edit:      edit,
	})
	if err != nil || out.OperationID != "owner-operation" || out.ComputerGeneration != 7 || out.Phase != "completed" || out.Receipt.Replacements != 1 || f.store.record.Binding().Identity.TaskID != "" {
		t.Fatalf("%#v %v", out, err)
	}
	*out.Receipt.BeforeSHA256 = "caller changed"
	receipt.AfterSHA256 = "native changed"
	f.source.callback = func(func(*authority.Approval) error) error { return errors.New("withdrawn approval") }
	reader, err := m.Reader(capabilityport.ReaderParams{
		Operation:  "owner-operation",
		Generation: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, observer := range []repoport.SettingsObserver{execution.Observer(), reader} {
		out, err = observer.ObserveEdit(context.Background(), repoport.SettingsObservation{
			Workspace: "work",
			Path:      "note.md",
		})
		if err != nil || out.Phase != "completed" || *out.Receipt.BeforeSHA256 != strings.Repeat("b", 64) || out.Receipt.AfterSHA256 != strings.Repeat("c", 64) {
			t.Fatalf("retained copy %#v %v", out, err)
		}
	}
	if f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatal("the engine repeated the effect")
	}
}

// What the engine says of a failure is what the edits are told.
func TestSettingsDisclosesARecordedFailure(t *testing.T) {
	f := newOwnerFixture(t)
	f.native.run = func(context.Context, clientport.MutateParams) (*mutation.Receipt, error) {
		return nil, authority.Fail("WORKSPACE_MUTATION_CONFLICT", "native-workspace")
	}
	edit := mutation.Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("b", 64),
		Edits: []mutation.TextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	}
	out, err := f.service.Execute(context.Background(), capabilityport.SettingsExecutionExecuteParams{
		Workspace: "work",
		Edit:      edit,
	})
	if err != nil || out == nil || out.Phase != "failed" || *out.Failure != (mutation.Failure{
		Code:   "WORKSPACE_MUTATION_CONFLICT",
		Source: "native-workspace",
	}) {
		t.Fatalf("%+v %v", out, err)
	}
	// A record that is only prepared has an unknown outcome.
	prepared, err := mutation.NewPrepared(f.store.record.Binding())
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	observer, err := newOwnerObserver(f.selected, f.store)
	if err != nil {
		t.Fatal(err)
	}
	out, err = observer.ObserveEdit(context.Background(), repoport.SettingsObservation{
		Workspace: "work",
		Path:      "note.md",
	})
	if err != nil || out == nil || out.Phase != "outcome_unknown" || *out.Failure != (mutation.Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	}) {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestSettingsOutcomeKeepsEveryFactOfTheEngine(t *testing.T) {
	var failure *domain.AuthorityFailure
	for name, err := range map[string]error{
		"lost":   errors.New("lost"),
		"absent": nil,
	} {
		if out, err := settingsOutcome(nil, err); out != nil || !errors.As(err, &failure) || *failure != (domain.AuthorityFailure{
			Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
			Source: "operation-store",
			Retry:  "never",
		}) {
			t.Fatal(name, out, err)
		}
	}
	if out, err := settingsOutcome(&mutation.Outcome{}, authority.Fail("AUTHORITY_EXPIRED", "computer-approval")); out != nil || !errors.As(err, &failure) || *failure != (domain.AuthorityFailure{
		Code:   "AUTHORITY_EXPIRED",
		Source: "computer-approval",
		Retry:  "never",
	}) {
		t.Fatal("classified", out, err)
	}
	// An answer is told to the edits as the engine gave it.
	before := strings.Repeat("a", 64)
	receipt := mutation.Receipt{
		Operation:    "edit",
		RelativePath: "note.md",
		Bytes:        7,
		Replacements: 2,
		BeforeSHA256: &before,
		AfterSHA256:  strings.Repeat("b", 64),
	}
	completed := &mutation.Outcome{
		OperationID:        "op",
		WorkspaceID:        "work",
		ComputerGeneration: 3,
		Phase:              "completed",
		Publication:        "durable",
		Receipt:            &receipt,
	}
	got, err := settingsOutcome(completed, nil)
	if err != nil || got != completed {
		t.Fatalf("completed %+v %v", got, err)
	}
	asked := mutation.Asked{
		OperationID:        "op",
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		ComputerGeneration: 3,
	}
	got, err = settingsOutcome(&mutation.Outcome{
		OperationID:        "op",
		WorkspaceID:        "work",
		ComputerGeneration: 3,
		Phase:              "failed",
		Publication:        "memory_only",
		Failure: &mutation.Failure{
			Code:   "AUTHORITY_PATH_DENIED",
			Source: "task-grant",
		},
	}, nil)
	if err != nil || !got.Answers(asked) || *got.Failure != (mutation.Failure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
	}) {
		t.Fatalf("failed %+v %v", got, err)
	}
	// A receipt beside a failure is no completion.
	got, err = settingsOutcome(&mutation.Outcome{
		OperationID:        "op",
		WorkspaceID:        "work",
		ComputerGeneration: 3,
		Phase:              "completed",
		Publication:        "durable",
		Receipt:            &receipt,
		Failure: &mutation.Failure{
			Code:   "AUTHORITY_PATH_DENIED",
			Source: "task-grant",
		},
	}, nil)
	if err != nil || got.Answers(asked) {
		t.Fatalf("a receipt beside a failure: %+v %v", got, err)
	}
}
