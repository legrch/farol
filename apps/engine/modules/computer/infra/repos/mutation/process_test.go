package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// All storage, clocks and child producers here are private memory doubles.
// No native filesystem, native process, provider or production constructor runs.
func processFixture() (*Repo, *memory, process.ConnectorScope, process.Intent) {
	r, m, _ := fixture()
	s := process.ConnectorScope{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("b", 64),
			ConnectorGeneration: 2,
		},
		OwnerID:            "owner",
		ComputerID:         "computer",
		CallID:             "call",
		ComputerGeneration: 7,
		Generation:         4,
	}
	i := process.Intent{
		OperationID: "op",
		Binding: authority.Binding{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "session",
				TaskID:    "task",
				TaskEpoch: 3,
			},
			ParticipantID: "participant",
			TurnID:        "turn",
		},
		Seal: process.Seal{
			Digest:      strings.Repeat("a", 64),
			WorkspaceID: "work",
			Root:        "/workspace/code",
			Cwd:         "/workspace/code/sub",
			RootIdentity: authority.RootIdentity{
				Device: "12",
				Inode:  "34",
			},
		},
		Deadline: time.Unix(1900000000, 123456789),
	}
	return r, m, s, i
}

func processAdapter(t *testing.T, r *Repo, s process.ConnectorScope) repoport.ProcessReservation {
	t.Helper()
	a, err := r.ConnectorProcessReservation(s)
	if err != nil || a == nil {
		t.Fatal("adapter", err)
	}
	return a
}

func processReceipt(t *testing.T, a repoport.ProcessReservation, i process.Intent, status repoport.ReservationStatus) {
	t.Helper()
	out, err := a.ReserveProcess(context.Background(), i)
	if err != nil || out == nil || out.Status != status || out.Intent.OperationID != i.OperationID || out.Intent.Binding != i.Binding || out.Intent.Seal != i.Seal || !out.Intent.Deadline.Equal(i.Deadline) {
		t.Fatalf("receipt: %#v %v", out, err)
	}
}

func TestConnectorProcessFreshDuplicateAndRetainedLifetime(t *testing.T) {
	r, m, s, i := processFixture()
	a := processAdapter(t, r, s)
	if m.checks+m.reads+m.creates+m.replaces != 0 {
		t.Fatal("constructor IO")
	}
	// Caller replacement of the scalar DTO cannot replace the selected scope.
	original := s
	s.Host.LaunchDigest = strings.Repeat("c", 64)
	s.CallID = "changed"
	out, err := a.ReserveProcess(context.Background(), i)
	if err != nil || out.Status != repoport.Reserved || out.Intent != i {
		t.Fatal("fresh receipt did not retain exact original intent", out, err)
	}
	out.Intent.Seal.Root = "/changed"
	processReceipt(t, a, i, repoport.Existing)
	processReceipt(t, processAdapter(t, r, original), i, repoport.Existing)
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	// Retained bytes with an independent injected lifetime: no native reopen proof.
	processReceipt(t, processAdapter(t, newRepository(m), original), i, repoport.Existing)
	if m.creates != 1 || m.replaces != 0 || len(m.files) != 1 {
		t.Fatal("retained operation repeated")
	}
}

func TestConnectorProcessConcurrentAdaptersOnePermit(t *testing.T) {
	r, m, s, i := processFixture()
	out := make(chan repoport.ReservationStatus, 32)
	errs := make(chan error, 32)
	var wg sync.WaitGroup
	for range 32 {
		a := processAdapter(t, r, s)
		wg.Go(func() {
			receipt, err := a.ReserveProcess(context.Background(), i)
			errs <- err
			if receipt != nil {
				out <- receipt.Status
			}
		})
	}
	wg.Wait()
	close(out)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	fresh, existing := 0, 0
	for status := range out {
		if status == repoport.Reserved {
			fresh++
		} else if status == repoport.Existing {
			existing++
		}
	}
	if fresh != 1 || existing != 31 || m.creates != 1 || m.replaces != 0 {
		t.Fatal("concurrency minted permits", fresh, existing)
	}
}

func processChanges() map[string]func(*process.ConnectorScope, *process.Intent) {
	return map[string]func(*process.ConnectorScope, *process.Intent){
		"backend": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.BackendGeneration += "2" },
		"build":   func(s *process.ConnectorScope, _ *process.Intent) { s.Host.BuildID += "2" },
		"runtime": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.RuntimeID += "2" },
		"host-seal": func(s *process.ConnectorScope, _ *process.Intent) {
			s.Host.LaunchDigest = strings.Repeat("d", 64)
		},
		"connector-generation": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.ConnectorGeneration++ },
		"computer-generation":  func(s *process.ConnectorScope, _ *process.Intent) { s.ComputerGeneration++ },
		"generation":           func(s *process.ConnectorScope, _ *process.Intent) { s.Generation++ },
		"call":                 func(s *process.ConnectorScope, _ *process.Intent) { s.CallID += "2" },
		"session":              func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.SessionID += "2" },
		"task":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TaskID += "2" },
		"epoch":                func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TaskEpoch++ },
		"participant":          func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.ParticipantID += "2" },
		"turn":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TurnID += "2" },
		"seal": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Digest = strings.Repeat("e", 64)
		},
		"workspace": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.WorkspaceID += "2" },
		"root": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Root += "2"
			i.Seal.Cwd = i.Seal.Root
		},
		"cwd":    func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd += "2" },
		"device": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.RootIdentity.Device = "13" },
		"inode":  func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.RootIdentity.Inode = "35" },
		"write":  func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Write = true },
		"deadline": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Deadline = i.Deadline.Add(time.Nanosecond)
		},
	}
}

func TestConnectorProcessChangedScopeIntentCannotRepeat(t *testing.T) {
	for name, change := range processChanges() {
		t.Run(name, func(t *testing.T) {
			r, m, s, i := processFixture()
			original := i
			a := processAdapter(t, r, s)
			processReceipt(t, a, i, repoport.Reserved)
			key, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
			before := bytes.Clone(m.files[key])
			change(&s, &i)
			out, err := processAdapter(t, r, s).ReserveProcess(context.Background(), i)
			code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
			if out != nil || !errors.Is(err, repoport.ErrOperationRecorded) || m.creates != 1 || m.replaces != 0 || !bytes.Equal(before, m.files[key]) || r.fenced {
				t.Fatal("conflict wrote or changed lifetime")
			}
			processReceipt(t, a, original, repoport.Existing)
		})
	}
}

func TestConnectorProcessCrossKindStableKey(t *testing.T) {
	for _, kind := range []mutation.Kind{mutation.WriteKind, mutation.EditKind} {
		for _, processFirst := range []bool{true, false} {
			t.Run(string(kind)+map[bool]string{
				true:  "-process-first",
				false: "-mutation-first",
			}[processFirst], func(t *testing.T) {
				r, m, s, i := processFixture()
				_, _, state := connectorV3Fixture(t)
				b := state.Binding()
				b.Connector.Operation = kind
				state, err := mutation.NewPrepared(b)
				if err != nil {
					t.Fatal(err)
				}
				key, _ := document.RecordKey(b.Identity)
				processKey, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
				if key != processKey {
					t.Fatal("separate kind namespace")
				}
				a := processAdapter(t, r, s)
				if processFirst {
					processReceipt(t, a, i, repoport.Reserved)
					out, err := r.AdmitMutation(context.Background(), state)
					if err != nil || out.Status != repoport.MutationHeld || out.Record != nil {
						t.Fatal("the edit did not recognize the command", out, err)
					}
				} else {
					admitted(t, r, state)
					out, err := a.ReserveProcess(context.Background(), i)
					code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
					if out != nil || !errors.Is(err, repoport.ErrOperationRecorded) {
						t.Fatal("process admitted v3")
					}
				}
				if m.creates != 1 || m.replaces != 0 || len(m.files) != 1 {
					t.Fatal("cross-kind effect")
				}
			})
		}
	}
}

func TestConnectorProcessPublicationFaultFencesSameRepository(t *testing.T) {
	for _, mode := range []string{"lost-ack-invisible", "lost-ack-visible", "substitution", "valid-substitution", "missing", "cancel-create", "check-create", "readback-error", "cancel-readback", "check-readback"} {
		t.Run(mode, func(t *testing.T) {
			r, m, s, i := processFixture()
			a := processAdapter(t, r, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "lost-ack-invisible", "lost-ack-visible":
				m.createErr = errors.New("private lost ack")
				m.visibleBeforeError = mode == "lost-ack-visible"
			case "substitution":
				m.crossed = true
			case "valid-substitution":
				m.afterCreate = func() {
					changed := i
					changed.Seal.Digest = strings.Repeat("f", 64)
					raw, _ := document.EncodeProcess(s, changed)
					key, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
					m.files[key] = raw
				}
			case "missing":
				m.afterCreate = func() { key, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID)); delete(m.files, key) }
			case "cancel-create":
				m.afterCreate = cancel
			case "check-create":
				m.afterCreate = func() { m.checkErr = errors.New("private root changed") }
			case "readback-error":
				m.afterCreate = func() { m.readErr = errors.New("private readback failed") }
			case "cancel-readback":
				m.afterRead = func() {
					if m.reads == 2 {
						cancel()
					}
				}
			case "check-readback":
				m.afterRead = func() {
					if m.reads == 2 {
						m.checkErr = errors.New("private changed")
					}
				}
			}
			out, err := a.ReserveProcess(ctx, i)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if out != nil || !r.fenced {
				t.Fatal("unknown returned permit")
			}
			checks, reads := m.checks, m.reads
			_, err = processAdapter(t, r, s).ReserveProcess(context.Background(), i)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, _, ordinary := fixture()
			_, err = r.AdmitMutation(context.Background(), ordinary)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = r.LoadMutation(context.Background(), ordinary.Binding().Identity)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			code(t, r.SaveMutation(context.Background(), completed(t, ordinary)), "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if m.creates != 1 || m.replaces != 0 || m.checks != checks || m.reads != reads {
				t.Fatal("fenced repository retried IO")
			}
		})
	}
}

func TestConnectorProcessRaceNeverMintsFreshPermit(t *testing.T) {
	for _, mode := range []string{"visible", "missing", "corrupt", "changed", "cancel", "check", "late-visible", "read-error"} {
		t.Run(mode, func(t *testing.T) {
			r, m, s, i := processFixture()
			a := processAdapter(t, r, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m.createErr = fault.ErrExists
			m.visibleBeforeError = mode != "missing" && mode != "late-visible"
			switch mode {
			case "corrupt":
				m.crossed = true
			case "changed":
				m.afterCreate = func() {
					changed := i
					changed.Binding.TurnID += "2"
					raw, _ := document.EncodeProcess(s, changed)
					key, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
					m.files[key] = raw
				}
			case "cancel":
				m.afterCreate = cancel
			case "check":
				m.afterCreate = func() { m.checkErr = errors.New("changed") }
			case "late-visible":
				m.afterRead = func() {
					if m.reads == 2 {
						raw, _ := document.EncodeProcess(s, i)
						key, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
						m.files[key] = raw
					}
				}
			case "read-error":
				m.afterCreate = func() { m.readErr = errors.New("failed") }
			}
			out, err := a.ReserveProcess(ctx, i)
			switch mode {
			case "visible":
				if err != nil || out == nil || out.Status != repoport.Existing || r.fenced {
					t.Fatal("race became fresh", out, err)
				}
			case "changed":
				code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
				if out != nil || r.fenced {
					t.Fatal("conflict became permit")
				}
			default:
				code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
				if out != nil || !r.fenced {
					t.Fatal("race not fenced")
				}
			}
			if m.creates != 1 || m.replaces != 0 {
				t.Fatal("race repeated")
			}
		})
	}
}

func TestConnectorProcessBeforeCreateAndClose(t *testing.T) {
	for _, mode := range []string{"nil-context", "cancelled", "check", "read", "cancel-read", "check-after-read", "close", "close-error", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			r, m, s, i := processFixture()
			a := processAdapter(t, r, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := "COMPUTER_MUTATION_STORE_UNAVAILABLE"
			switch mode {
			case "nil-context":
				ctx = nil
				want = "WORKSPACE_MUTATION_CANCELLED"
			case "cancelled":
				cancel()
				want = "WORKSPACE_MUTATION_CANCELLED"
			case "check":
				m.checkErr = errors.New("private check failed")
			case "read":
				m.readErr = errors.New("private read failed")
			case "cancel-read":
				m.afterRead = cancel
				want = "WORKSPACE_MUTATION_CANCELLED"
			case "check-after-read":
				m.afterRead = func() { m.checkErr = errors.New("failed") }
			case "close", "close-error":
				if mode == "close-error" {
					m.closeErr = errors.New("private close failed")
				}
				first := r.Close()
				second := r.Close()
				if first != second || m.closes != 1 {
					t.Fatal("close did not retain result")
				}
			case "malformed":
				key, _ := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
				m.files[key] = []byte("bad")
				want = "WORKSPACE_MUTATION_STATE_CORRUPT"
			}
			out, err := a.ReserveProcess(ctx, i)
			code(t, err, want)
			if out != nil || m.creates != 0 || m.replaces != 0 || r.fenced {
				t.Fatal("pre-create refusal changed store")
			}
		})
	}
	var nilRepo *Repo
	_, _, s, _ := processFixture()
	_, err := nilRepo.ConnectorProcessReservation(s)
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
}

type processTestLease struct {
	intent process.Intent
	p      authority.Participant
	a      authority.Approval
}

func (e *processTestLease) Binding() authority.Binding {
	return e.intent.Binding
}

func (e *processTestLease) Deadline() time.Time {
	return e.intent.Deadline
}

func (e *processTestLease) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	p, a := e.p.Clone(), e.a.Clone()
	return inspect(authority.Snapshot{
		Participant: &p,
		Approval:    &a,
	})
}

type processTestSelected struct {
	seal     process.Seal
	calls    int
	err      error
	child    *processTestChild
	deadline time.Time
}

var _ clientport.Prepared = (*processTestSelected)(nil)

func (p *processTestSelected) Seal() process.Seal { return p.seal }

func (p *processTestSelected) Invocation() process.Invocation {
	return process.Invocation{
		RuntimeID:   "runtime",
		SessionID:   "selected-session",
		ModelID:     "selected-model",
		AdmissionID: "authority",
	}
}

func (p *processTestSelected) Spawn(ctx context.Context, req clientport.Spawn) (clientport.Child, error) {
	p.calls++
	p.deadline = req.Deadline
	if err := req.Check(ctx); err != nil {
		return nil, &domain.NativeFailure{}
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.child, nil
}

type processTestChild struct {
	reads int
}

func (c *processTestChild) Handle() string { return "selected-child" }

func (c *processTestChild) Read(context.Context, process.Window) (*process.Observation, error) {
	c.reads++
	// Root wait without cohort proof is deliberately insufficient for terminal.
	exitCode := 0
	return &process.Observation{
		Handle:            c.Handle(),
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &exitCode,
		OutputDrained:     true,
		GroupCleanup:      process.CleanupUnverified,
		DescendantCleanup: process.CleanupUnverified,
	}, nil
}

func (c *processTestChild) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	return &clientport.CancelReceipt{
		Handle: c.Handle(),
		Status: process.CancelStatusRequested,
	}, nil
}

func processServiceFixture(i process.Intent, s process.ConnectorScope) (*processTestLease, *processTestSelected, fake.Clock) {
	policy := authority.Policy{
		Workspaces: []authority.Scope{{
			WorkspaceID: i.Seal.WorkspaceID,
			Root:        i.Seal.Root,
			Mode:        authority.Subtree,
			Access:      authority.ReadAccess,
		}},
		Capabilities: []authority.Capability{authority.Shell},
		Commands:     authority.WorkspaceCommands,
		Network:      authority.NoNetwork,
		ExpiresAt:    i.Deadline.Add(time.Hour),
	}
	e := &processTestLease{
		intent: i,
		p: authority.Participant{
			ParticipantID:     i.Binding.ParticipantID,
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
			Grant: authority.Grant{
				Identity:           i.Binding.Identity,
				AuthorityID:        "authority",
				ComputerID:         s.ComputerID,
				ComputerGeneration: s.ComputerGeneration,
				Policy:             policy,
			},
		},
		a: authority.Approval{
			OwnerID:    s.OwnerID,
			ComputerID: s.ComputerID,
			Generation: s.ComputerGeneration,
			Workspaces: []authority.ApprovedWorkspace{{
				WorkspaceID:   i.Seal.WorkspaceID,
				Root:          i.Seal.Root,
				Access:        authority.ReadAccess,
				RootIdentity:  i.Seal.RootIdentity,
				ShellVerified: true,
			}},
			Capabilities: []authority.Capability{authority.Shell},
			Commands:     authority.WorkspaceCommands,
			Network:      authority.NoNetwork,
			ExpiresAt:    policy.ExpiresAt,
		},
	}
	return e, &processTestSelected{
		seal:  i.Seal,
		child: &processTestChild{},
	}, fake.Clock{At: i.Deadline.Add(-time.Second)}
}

// processCommand is the command of one selected operation over its own engine.
func processCommand(operation string, scope process.ConnectorScope, lease capabilityport.Execution, prepared clientport.Prepared, reservations repoport.ProcessReservation, now clock.Clock) (capabilityport.Process, error) {
	engine := processcap.New(processcap.Deps{
		Gate:  computerfixture.Gate(func() gate.Gate { return &sync.Mutex{} }),
		Clock: computerfixture.Clock(func() clock.Clock { return now }),
	})
	return engine.Open(capabilityport.ProcessStart{
		OperationID:  operation,
		Scope:        scope,
		Lease:        lease,
		Prepared:     prepared,
		Reservations: reservations,
	})
}

// processReader is the command's own lease with READ added to what it allows.
// Its workspace observation is the sealed root: no physical root is looked at.
type processReader struct {
	*processTestLease
	scope process.ConnectorScope
	seal  process.Seal
}

func processRead(command capabilityport.Process, scope process.ConnectorScope, lease *processTestLease, seal process.Seal, handle string) (*process.Reading, error) {
	reader := processReader{lease, scope, seal}
	return command.Read(context.Background(), capabilityport.ProcessReadParams{
		Reader:    reader,
		Workspace: reader,
		Handle:    handle,
		Window:    process.Window{},
	})
}

func (r processReader) ConnectorScope() process.ReadScope {
	s := r.scope
	connection := s.ConnectionID
	if connection == "" {
		connection = s.Host.ConnectionID()
	}
	return process.ReadScope{
		ConnectionID:       connection,
		Host:               s.Host,
		OwnerID:            s.OwnerID,
		ComputerID:         s.ComputerID,
		ComputerGeneration: s.ComputerGeneration,
	}
}

func (r processReader) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	return r.processTestLease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect: func(snapshot authority.Snapshot) error {
			p, a := snapshot.Participant.Clone(), snapshot.Approval.Clone()
			p.Grant.Capabilities = append(p.Grant.Capabilities, authority.Read)
			a.Capabilities = append(a.Capabilities, authority.Read)
			return inspect(authority.Snapshot{
				Participant: &p,
				Approval:    &a,
			})
		},
	})
}

func (r processReader) ObserveWorkspace(context.Context) (*clientport.ObservedWorkspace, error) {
	return &clientport.ObservedWorkspace{
		WorkspaceID:  r.seal.WorkspaceID,
		Root:         r.seal.Root,
		RootIdentity: r.seal.RootIdentity,
	}, nil
}

func TestConnectorProcessServiceRetainedReservationCannotSpawnAgain(t *testing.T) {
	for _, mode := range []string{"started", "lost-spawn-ack", "lost-reserve-ack", "incomplete-cohort"} {
		t.Run(mode, func(t *testing.T) {
			r, m, s, i := processFixture()
			e, p, now := processServiceFixture(i, s)
			if mode == "lost-spawn-ack" {
				p.err = &domain.NativeFailure{Unknown: true}
			}
			if mode == "lost-reserve-ack" {
				m.createErr = errors.New("lost ack")
				m.visibleBeforeError = true
			}
			service, err := processCommand(i.OperationID, s, e, p, processAdapter(t, r, s), now)
			if err != nil {
				t.Fatal(err)
			}
			out, first := service.Dispatch(context.Background())
			if mode == "started" || mode == "incomplete-cohort" {
				if first != nil || out != "selected-child" || p.calls != 1 || p.deadline != i.Deadline {
					t.Fatal("first start", out, first)
				}
				if mode == "incomplete-cohort" {
					read, err := processRead(service, s, e, i.Seal, "selected-child")
					if err != nil || read == nil || read.State != process.Unknown {
						t.Fatal("reservation implied terminal", read, err)
					}
				}
			} else {
				var f *domain.ProcessFailure
				if out != "" || !errors.As(first, &f) || !f.Unknown {
					t.Fatal("original uncertainty lost", first)
				}
				_, second := service.Dispatch(context.Background())
				if second != first {
					t.Fatal("original unknown forgotten")
				}
			}
			// Only known retained injected bytes are supplied to this observation.
			// This does not authorize recovering a real lost-ACK repository lifetime.
			successor := newRepository(m)
			fresh := processAdapter(t, successor, s)
			processReceipt(t, fresh, i, repoport.Existing)
			restarted, err := processCommand(i.OperationID, s, e, p, fresh, now)
			if err != nil {
				t.Fatal(err)
			}
			out, err = restarted.Dispatch(context.Background())
			var f *domain.ProcessFailure
			if out != "" || !errors.As(err, &f) || !f.Unknown || f.Code != "PROCESS_RESERVATION_UNKNOWN" {
				t.Fatal("restart minted permission", out, err)
			}
			wantCalls := 1
			if mode == "lost-reserve-ack" {
				wantCalls = 0
			}
			if p.calls != wantCalls || m.creates != 1 || m.replaces != 0 {
				t.Fatal("retained operation spawned again")
			}
		})
	}
}

func TestConnectorProcessOrdinaryFenceAlsoBlocksReservation(t *testing.T) {
	r, m, s, i := processFixture()
	_, _, state := fixture()
	m.createErr = errors.New("lost ordinary ACK")
	_, err := r.AdmitMutation(context.Background(), state)
	code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	beforeChecks, beforeReads := m.checks, m.reads
	out, err := processAdapter(t, r, s).ReserveProcess(context.Background(), i)
	code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if out != nil || m.creates != 1 || m.replaces != 0 || m.checks != beforeChecks || m.reads != beforeReads {
		t.Fatal("process escaped shared ordinary fence")
	}
}

func TestConnectorProcessConcurrentCrossKindHasOnePublication(t *testing.T) {
	r, m, s, i := processFixture()
	_, _, state := connectorV3Fixture(t)
	a := processAdapter(t, r, s)
	var wg sync.WaitGroup
	var receipt *repoport.ProcessReceipt
	var admission repoport.MutationAdmission
	var reserveErr, admitErr error
	wg.Go(func() {
		receipt, reserveErr = a.ReserveProcess(t.Context(), i)
	})
	wg.Go(func() {
		admission, admitErr = r.AdmitMutation(t.Context(), state)
	})
	wg.Wait()
	if admitErr != nil || m.creates != 1 || m.replaces != 0 || len(m.files) != 1 {
		t.Fatal("cross-kind race changed the journal twice", admitErr, m.creates, m.replaces)
	}
	switch admission.Status {
	case repoport.MutationHeld:
		if reserveErr != nil || receipt == nil || receipt.Status != repoport.Reserved {
			t.Fatal("command won without a reservation", receipt, reserveErr)
		}
	case repoport.MutationAdmitted:
		if receipt != nil || !errors.Is(reserveErr, repoport.ErrOperationRecorded) {
			t.Fatal("the edit did not hold the key", receipt, reserveErr)
		}
	default:
		t.Fatal("neither writer held the key", admission.Status, reserveErr)
	}
}

func TestConnectorProcessInvalidInputZeroStoreIO(t *testing.T) {
	changes := map[string]func(*process.ConnectorScope, *process.Intent){
		"owner":    func(s *process.ConnectorScope, _ *process.Intent) { s.OwnerID = "" },
		"computer": func(s *process.ConnectorScope, _ *process.Intent) { s.ComputerID = "bad id" },
		"profile":  func(s *process.ConnectorScope, _ *process.Intent) { s.Host.ProfileID = "\x00" },
		"backend": func(s *process.ConnectorScope, _ *process.Intent) {
			s.Host.BackendGeneration = strings.Repeat("a", 121)
		},
		"build":   func(s *process.ConnectorScope, _ *process.Intent) { s.Host.BuildID = "\xff" },
		"runtime": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.RuntimeID = "" },
		"launch": func(s *process.ConnectorScope, _ *process.Intent) {
			s.Host.LaunchDigest = strings.Repeat("A", 64)
		},
		"connector-generation": func(s *process.ConnectorScope, _ *process.Intent) { s.Host.ConnectorGeneration = 0 },
		"call":                 func(s *process.ConnectorScope, _ *process.Intent) { s.CallID = "" },
		"operation":            func(_ *process.ConnectorScope, i *process.Intent) { i.OperationID = "" },
		"binding-owner":        func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.OwnerID = "other" },
		"session":              func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.SessionID = "" },
		"task":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TaskID = "bad id" },
		"participant":          func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.ParticipantID = "" },
		"turn":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Binding.TurnID = "" },
		"seal":                 func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Digest = "bad" },
		"workspace":            func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.WorkspaceID = "" },
		"root-relative":        func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Root = "relative" },
		"root-dot": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Root = "/workspace/../code"
		},
		"cwd-escape":   func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd = "/workspace/code2" },
		"cwd-relative": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd = "relative" },
		"cwd-slashes": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Cwd = "/workspace/code//sub"
		},
		"cwd-trailing":  func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd += "/" },
		"cwd-control":   func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd += "\n" },
		"cwd-backslash": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.Cwd += "\\bad" },
		"cwd-long-component": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Cwd += "/" + strings.Repeat("a", 256)
		},
		"cwd-long-path": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.Cwd += strings.Repeat("/a", 2100)
		},
		"device": func(_ *process.ConnectorScope, i *process.Intent) { i.Seal.RootIdentity.Device = "01" },
		"inode-overflow": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Seal.RootIdentity.Inode = "18446744073709551616"
		},
		"deadline-zero":     func(_ *process.ConnectorScope, i *process.Intent) { i.Deadline = time.Time{} },
		"deadline-negative": func(_ *process.ConnectorScope, i *process.Intent) { i.Deadline = time.Unix(0, -1) },
		"deadline-overflow": func(_ *process.ConnectorScope, i *process.Intent) {
			i.Deadline = time.Unix(0, 1<<63-1).Add(time.Nanosecond)
		},
		"deadline-overflow-positive-wrap": func(_ *process.ConnectorScope, i *process.Intent) { i.Deadline = time.Unix(1<<36, 1) },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			r, m, s, i := processFixture()
			change(&s, &i)
			a, err := r.ConnectorProcessReservation(s)
			if err == nil {
				_, err = a.ReserveProcess(t.Context(), i)
			}
			code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
			if m.checks+m.reads+m.creates+m.replaces+m.closes != 0 {
				t.Fatal("invalid input touched storage")
			}
		})
	}
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*processTestSelected) MatchesPolicy(authority.Snapshot) bool { return true }

func TestFullReservationSurvivesRestart(t *testing.T) {
	r, m, s, i := processFixture()
	i.Seal = process.Seal{
		Digest: i.Seal.Digest,
		Full:   true,
		Write:  true,
		Cwd:    "/",
	}
	processReceipt(t, processAdapter(t, r, s), i, repoport.Reserved)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	key, err := document.RecordKey(document.ProcessIdentity(s, i.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := qualifyFreshProcessHistory([]settledBytes{{key, m.files[key]}}, SettledSelection{
		OwnerID:    s.OwnerID,
		ProfileID:  s.Host.ProfileID,
		ComputerID: s.ComputerID,
	})
	if err != nil || !unknown {
		t.Fatal("restart lost unresolved write", err)
	}
	processReceipt(t, processAdapter(t, newRepository(m), s), i, repoport.Existing)
	if m.creates != 1 {
		t.Fatal("replayed running command")
	}
	i.Seal.Write = false
	if _, err := document.EncodeProcess(s, i); err == nil {
		t.Fatal("read-only full reservation")
	}
	i.Seal.Write, i.Seal.Full = true, false
	if _, err := document.EncodeProcess(s, i); err == nil {
		t.Fatal("unbound restricted reservation")
	}
}

func TestAChangeOfClientCannotReserveTheOperationAgain(t *testing.T) {
	r, m, scope, intent := processFixture()
	processReceipt(t, processAdapter(t, r, scope), intent, repoport.Reserved)
	scope.Host.Client = identity.ClaudeLocal
	got, err := processAdapter(t, r, scope).ReserveProcess(t.Context(), intent)
	code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
	if got != nil || !errors.Is(err, repoport.ErrOperationRecorded) || m.creates != 1 || m.replaces != 0 {
		t.Fatal("a client change minted a permit", got, err)
	}
}

func TestEditLosesToACommandPublishedDuringCreate(t *testing.T) {
	r, m, scope, intent := processFixture()
	_, _, edit := connectorV3Fixture(t)
	key, _ := document.RecordKey(edit.Binding().Identity)
	raw, err := document.EncodeProcess(scope, intent)
	if err != nil {
		t.Fatal(err)
	}
	m.afterRead = func() {
		m.afterRead = nil
		m.files[key] = raw
	}
	out, err := r.AdmitMutation(t.Context(), edit)
	if err != nil || out.Status != repoport.MutationHeld || out.Record != nil || r.fenced || m.creates != 1 {
		t.Fatal("racing command did not retain the operation", out, err, r.fenced)
	}
}

// Real disposable storage only. Host/consent/execution identities are
// fixtures; no child process, shell, app, provider or execution permission exists.
// A second Repository lifetime follows a known Close, not recovery from a crash.
func nativeProcessFixture(t *testing.T) (Root, process.ConnectorScope, process.Intent) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"mutations", "workspace"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	physical := func(path string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("invalid disposable directory")
		}
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(stat.Dev), 10),
			Inode:  strconv.FormatUint(stat.Ino, 10),
		}
	}
	id := physical(root)
	device, _ := strconv.ParseUint(id.Device, 10, 64)
	inode, _ := strconv.ParseUint(id.Inode, 10, 64)
	binding := Root{
		Path:     root,
		Device:   device,
		Inode:    inode,
		OwnerUID: uint32(os.Geteuid()),
	}
	scope := process.ConnectorScope{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("a", 64),
			ConnectorGeneration: 18446744073709551615,
		},
		OwnerID:            "owner",
		ComputerID:         "computer",
		ComputerGeneration: 3,
		Generation:         1,
		CallID:             "call",
	}
	workspace := filepath.Join(root, "workspace")
	intent := process.Intent{OperationID: "operation",
		Binding: authority.Binding{
			Identity: authority.Identity{
				OwnerID:   scope.OwnerID,
				SessionID: "session",
				TaskID:    "execution-scope",
				TaskEpoch: 1,
			},
			ParticipantID: "participant",
			TurnID:        "turn",
		},
		Seal: process.Seal{
			Digest:       strings.Repeat("b", 64),
			WorkspaceID:  "workspace",
			Root:         workspace,
			Cwd:          workspace,
			RootIdentity: physical(workspace),
		},
		Deadline: time.Unix(1700000000, 123456789),
	}
	return binding, scope, intent
}

func openProcessRepository(t *testing.T, root Root) *Repo {
	t.Helper()
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func reserveProcess(t *testing.T, r *Repo, scope process.ConnectorScope, intent process.Intent, want repoport.ReservationStatus) {
	t.Helper()
	selected, err := r.ConnectorProcessReservation(scope)
	if err != nil {
		t.Fatal(err)
	}
	got, err := selected.ReserveProcess(context.Background(), intent)
	if err != nil || got == nil || got.Status != want || got.Intent.OperationID != intent.OperationID || got.Intent.Binding != intent.Binding || got.Intent.Seal != intent.Seal || !got.Intent.Deadline.Equal(intent.Deadline) {
		t.Fatalf("reservation: %+v, %v", got, err)
	}
}

func processRecord(t *testing.T, root Root) ([]byte, string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root.Path, "mutations"))
	if err != nil || len(entries) != 1 || !entries[0].Type().IsRegular() {
		t.Fatalf("expected one original durable record: %v, %v", entries, err)
	}
	file := filepath.Join(root.Path, "mutations", entries[0].Name())
	info, err := os.Lstat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("record permissions", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data, entries[0].Name()
}

func TestNativeConnectorProcessReservationPersistsAcrossKnownClose(t *testing.T) {
	root, scope, intent := nativeProcessFixture(t)
	r := openProcessRepository(t, root)
	reserveProcess(t, r, scope, intent, repoport.Reserved)
	original, name := processRecord(t, root)
	// Independent published operation-key formula: changing the action must not
	// provide another namespace for the same external connector operation.
	key := sha256.Sum256([]byte(`["external-connector-v3","operation","owner","profile","computer"]`))
	if name != hex.EncodeToString(key[:])+".json" {
		t.Fatal("process escaped the existing connector operation namespace")
	}
	var envelope struct {
		Version int    `json:"schemaVersion"`
		Kind    string `json:"kind"`
	}
	if json.Unmarshal(original, &envelope) != nil || envelope.Version != 4 || envelope.Kind != "workspace_connector_process" {
		t.Fatal("record is not the explicit process reservation format")
	}
	reserveProcess(t, r, scope, intent, repoport.Existing)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	next := openProcessRepository(t, root)
	reserveProcess(t, next, scope, intent, repoport.Existing)
	changed := scope
	changed.Host.BackendGeneration = "successor-backend"
	selected, err := next.ConnectorProcessReservation(changed)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := selected.ReserveProcess(context.Background(), intent); err == nil || got != nil {
		t.Fatal("new host identity made retained work executable")
	}
	retained, retainedName := processRecord(t, root)
	if name != retainedName || !bytes.Equal(original, retained) {
		t.Fatal("duplicate or new host changed original durable reservation")
	}
}

func TestNativeConnectorProcessSharesWriteEditOperationFence(t *testing.T) {
	for _, first := range []string{"process", "mutation"} {
		t.Run(first, func(t *testing.T) {
			root, scope, intent := nativeProcessFixture(t)
			r := openProcessRepository(t, root)
			state, err := mutation.NewPrepared(mutation.Binding{
				Identity: mutation.Identity{
					Scope:       mutation.ScopeConnector,
					OperationID: intent.OperationID,
					OwnerID:     scope.OwnerID,
					ProfileID:   scope.Host.ProfileID,
					ComputerID:  scope.ComputerID,
				},
				ComputerGeneration: scope.ComputerGeneration,
				WorkspaceID:        intent.Seal.WorkspaceID,
				RelativePath:       "note.md",
				RequestDigest:      strings.Repeat("c", 64),
				Connector: mutation.ConnectorOrigin{
					Client:              identity.ChatGPT,
					BuildID:             scope.Host.BuildID,
					BackendGeneration:   scope.Host.BackendGeneration,
					RuntimeID:           scope.Host.RuntimeID,
					ConnectorGeneration: scope.Host.ConnectorGeneration,
					SessionID:           intent.Binding.SessionID,
					TaskID:              intent.Binding.TaskID,
					TaskEpoch:           intent.Binding.TaskEpoch,
					ParticipantID:       intent.Binding.ParticipantID,
					TurnID:              intent.Binding.TurnID,
					CallID:              scope.CallID,
					Generation:          scope.Generation,
					Operation:           mutation.WriteKind,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if first == "process" {
				reserveProcess(t, r, scope, intent, repoport.Reserved)
			} else {
				admitted, err := r.AdmitMutation(context.Background(), state)
				if err != nil || admitted.Status != repoport.MutationAdmitted {
					t.Fatal("original mutation reservation", err)
				}
			}
			original, name := processRecord(t, root)
			if first == "process" {
				if got, err := r.AdmitMutation(context.Background(), state); err != nil || got.Status != repoport.MutationHeld || got.Record != nil {
					t.Fatal("process operation ID admitted a write", got, err)
				}
			} else {
				selected, err := r.ConnectorProcessReservation(scope)
				if err != nil {
					t.Fatal(err)
				}
				if got, err := selected.ReserveProcess(context.Background(), intent); err == nil || got != nil {
					t.Fatal("write operation ID admitted a process")
				}
			}
			retained, retainedName := processRecord(t, root)
			if name != retainedName || !bytes.Equal(original, retained) {
				t.Fatal("cross-kind refusal changed original durable record")
			}
		})
	}
}
