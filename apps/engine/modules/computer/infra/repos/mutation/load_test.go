package mutation

import (
	"bytes"
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
)

func TestPreparedRestartIsObservationOnly(t *testing.T) {
	r, m, s := fixture()
	admitted(t, r, s)
	// Independent injected successor observation, NOT native reopen qualification.
	successor := newRepository(m)
	a, err := successor.AdmitMutation(context.Background(), s)
	if err != nil || a.Status != repoport.MutationExisting || a.Record.Phase() != mutation.Prepared || m.creates != 1 {
		t.Fatal("restart minted permit")
	}
	got, err := successor.LoadMutation(context.Background(), s.Binding().Identity)
	if err != nil || got.Phase() != mutation.Prepared || m.replaces != 0 {
		t.Fatal("prepared observer tombstoned active peer")
	}
	if err = r.SaveMutation(context.Background(), completed(t, s)); err != nil {
		t.Fatal(err)
	}
	got, err = successor.LoadMutation(context.Background(), s.Binding().Identity)
	if err != nil || got.Phase() != mutation.Completed {
		t.Fatal("same-key terminal could not be observed")
	}
}

func TestExactIdentityComponentsAndStoredCrossing(t *testing.T) {
	r, m, s := fixture()
	admitted(t, r, s)
	original, _ := document.RecordKey(s.Binding().Identity)
	variants := []mutation.Identity{s.Binding().Identity, s.Binding().Identity, s.Binding().Identity, s.Binding().Identity, s.Binding().Identity, s.Binding().Identity}
	variants[0].OperationID = "other"
	variants[1].OwnerID = "other"
	variants[2].SessionID = "other"
	variants[3].TaskID = "other"
	variants[4].TaskEpoch++
	variants[5].ParticipantID = "other"
	for _, id := range variants {
		key, err := document.RecordKey(id)
		if err != nil || key == original {
			t.Fatal("identity component absent from key")
		}
		// Deliberately put another identity's valid record at the requested filename.
		m.files[key] = bytes.Clone(m.files[original])
		_, err = r.LoadMutation(context.Background(), id)
		code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
}

func TestColdLookupsRecognizeTheClientAcrossKinds(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		r, m, scope, intent := processFixture()
		scope.Host.Client = owner
		_, _, edit := connectorV3Fixture(t)
		binding := edit.Binding()
		binding.Connector.Client = owner
		edit, err := mutation.NewPrepared(binding)
		if err != nil {
			t.Fatal(err)
		}
		id := binding.Identity
		key, _ := document.RecordKey(id)
		ctx := t.Context()
		requireOwner := func(err error) {
			t.Helper()
			var other repoport.OtherKind
			foreign := identity.ChatGPT
			if owner == identity.ChatGPT {
				foreign = identity.ClaudeLocal
			}
			if !errors.As(err, &other) || other.ForeignTo(owner) || !other.ForeignTo(foreign) {
				t.Fatal("lost the original client", err)
			}
		}
		m.files[key], err = document.Encode(edit)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.LoadProcessTerminal(ctx, repoport.LoadProcessTerminalParams{
			Identity: id,
			Client:   owner,
		})
		requireOwner(err)
		m.files[key], err = document.EncodeProcess(scope, intent)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.LoadMutation(ctx, id)
		requireOwner(err)
		completed := terminalValue(nil, nil)
		completed.Scope.Host.Client = owner
		m.files[key], _, err = document.EncodeProcessTerminal(completed)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.LoadMutation(ctx, id)
		requireOwner(err)
		out, err := r.AdmitMutation(ctx, edit)
		if err != nil || out.Status != repoport.MutationHeld || out.Record != nil {
			t.Fatal("lost the command manifest", owner, out, err)
		}
	}
}
