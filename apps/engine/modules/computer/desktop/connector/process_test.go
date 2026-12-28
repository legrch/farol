package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestDrainAndShellWithoutAProducer(t *testing.T) {
	var missing *Connector
	if err := missing.DrainProcesses(context.Background()); err != nil || SelectShell(nil) != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
	if d := (&Connector{}).processDependencies(); d.Ledger != nil || d.Claim != nil || d.Valid == nil {
		t.Fatal(d)
	}
	refusal := SelectShell(func(context.Context, capability.Execution, client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, &processct.Failure{Code: "SHELL_LAUNCH_METADATA_INVALID", Outcome: "refused", Retry: "never"}
	})
	_, _, err := refusal(context.Background(), nil, client.ShellInput{})
	var failure *processsvc.Failure
	if !errors.As(err, &failure) || failure.Code != "SHELL_LAUNCH_METADATA_INVALID" {
		t.Fatal("producer refusal", err)
	}
	var retired *mutationct.Failure
	if !errors.As(processRetirement(), &retired) || retired.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || retired.Source != "operation-store" || retired.Retry != "never" {
		t.Fatal("retirement refusal", processRetirement())
	}
}

func TestDrainRefusesAnUnreadableLedger(t *testing.T) {
	d := connectorDependencies(t)
	writer := Writer{}
	d.Writer = func() Writer { return writer }
	c, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DrainProcesses(context.Background()); err != nil {
		t.Fatal("nothing to drain", err)
	}
	writer.Records = connectorRecords{}
	var failure *mutationct.Failure
	if err := c.DrainProcesses(context.Background()); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("an unreadable ledger was reported drained", err)
	}
}

type observedFake struct {
	processsvc.ObservationWorkspace
	original processsvc.ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := Observer(func(original processsvc.ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(processsvc.Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}
