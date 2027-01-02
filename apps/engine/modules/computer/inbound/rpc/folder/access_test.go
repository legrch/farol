package folder

import (
	"context"
	"reflect"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

type stoppedConnection struct {
	capabilityport.GuideConnection
}

func (stoppedConnection) OwnerStops() uint64 { return 0 }

func TestGuideSpendsOnlyTheEnclosingOperationAndObservesWithoutAnEffect(t *testing.T) {
	const start = "computer.folder.guide"
	const observe = "computer.folder.guide.observe"
	const body = `{"operationId":"one","workspaceId":"w","generation":"4","connectorGeneration":"2","folderIds":["w"],"buildId":"build","credential":"missing"}`
	const query = `{"operationId":"one"}`
	// A closed service gives a deterministic admission answer without any host effects.
	owner := guidesvc.New(guidesvc.Deps{Connection: stoppedConnection{}})
	if err := owner.CloseGuide(context.Background(), guidesvc.CloseGuideCommand{}); err != nil {
		t.Fatal(err)
	}
	server := connect.NewServer()
	New(nil, nil, nil, owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name,
		computerv1connect.FolderServiceGuideProcedure, computerv1connect.FolderServiceObserveGuideProcedure)
	if err != nil {
		t.Fatal(err)
	}
	methods := GuideMethods(opened, fence.New().Claim)
	if len(methods) != 2 || !methods[start].Concurrent || !methods[observe].Concurrent ||
		!wire.RequiresOperationID(start) || wire.RequiresOperationID(observe) {
		t.Fatal(methods)
	}
	for _, invalid := range [][3]string{
		{start, "wrong", body}, {start, "", body}, {observe, "one", query},
		{start, "one", query}, {observe, "", body},
	} {
		if out := call(t, methods, invalid[0], invalid[1], invalid[2]); out.Status != "refused" {
			t.Fatal(invalid, out)
		}
	}
	answers(t, call(t, methods, start, "one", body),
		`{"status":"done","operationId":"one","state":"refused","code":"SETTINGS_UNAVAILABLE","workspaceId":"w","reconnected":false,"leftStopped":false,"saved":false}`)
	if out := call(t, methods, start, "one", body); out.Status != "unknown" || out.Code != codeRepeated {
		t.Fatal(out)
	}
	const off = `{"operationId":"off","commands":"none","workspaceId":"w","generation":"4","connectorGeneration":"2","folderIds":["w"],"buildId":"build","credential":"missing"}`
	for range 2 {
		answers(t, call(t, methods, start, "off", off),
			`{"status":"done","operationId":"off","state":"refused","code":"SETTINGS_UNAVAILABLE","workspaceId":"w","reconnected":false,"leftStopped":false,"saved":false}`)
		answers(t, call(t, methods, observe, "", query),
			`{"status":"done","operationId":"one","state":"unknown","reconnected":false,"leftStopped":false,"saved":false}`)
	}
}

func TestGuideContinuationRequiresAKnownChange(t *testing.T) {
	for _, invalid := range []*computerv1.FolderGuideRequest{
		{Continues: new("")}, {Continues: new("change")},
		{PreviousRuntime: new("runtime")}, {Continues: new("addition"), PreviousRuntime: new("")},
	} {
		if validContinuation(invalid) {
			t.Fatal(invalid)
		}
	}
	for _, valid := range []*computerv1.FolderGuideRequest{
		{}, {Continues: new("addition")}, {Continues: new("removal"), PreviousRuntime: new("runtime")},
	} {
		if !validContinuation(valid) {
			t.Fatal(valid)
		}
	}
}

func TestGuideMapsConsentAndProgress(t *testing.T) {
	in := &computerv1.FolderGuideRequest{
		OperationId:         "one",
		WorkspaceId:         "w",
		Access:              new("write"),
		Commands:            new("workspace"),
		PreviousCommands:    new("full"),
		CommandGeneration:   new(uint64(8)),
		FilePolicy:          new("approved-roots-v1"),
		GitHistoryApproved:  new(false),
		Generation:          7,
		ConnectorGeneration: 3,
		FolderIds:           []string{"w", "other"},
		BuildId:             "build",
		TunnelId:            new("tunnel"),
		Credential:          "stored",
		ExecutableSha256:    new("digest"),
		SelectedApp:         new("app"),
		Continues:           new("addition"),
		PreviousRuntime:     new("runtime"),
	}
	want := access.Request{
		OperationID:         "one",
		WorkspaceID:         "w",
		Access:              "write",
		Commands:            "workspace",
		PreviousCommands:    "full",
		CommandGeneration:   new(uint64(8)),
		FilePolicy:          "approved-roots-v1",
		GitHistoryApproved:  new(false),
		Generation:          7,
		ConnectorGeneration: 3,
		FolderIDs:           []string{"w", "other"},
		BuildID:             "build",
		TunnelID:            "tunnel",
		Credential:          "stored",
		ExecutableSHA256:    "digest",
		SelectedApp:         "app",
		Continues:           "addition",
		PreviousRuntime:     "runtime",
	}
	got := choices(in)
	in.FolderIds[0] = "changed"
	if !reflect.DeepEqual(got, want) || choices(&computerv1.FolderGuideRequest{}).GitHistoryApproved != nil {
		t.Fatal(got)
	}
	answer := progress(access.Answer{
		OperationID: "one",
		WorkspaceID: "w",
		State:       "failed",
		Step:        "check",
		Code:        "failed",
		LeftStopped: true,
		Saved:       true,
	})
	if answer.GetOperationId() != "one" || answer.GetWorkspaceId() != "w" || answer.GetState() != "failed" ||
		answer.GetStep() != "check" || answer.GetCode() != "failed" || !answer.GetSaved() || !answer.GetLeftStopped() || answer.GetReconnected() {
		t.Fatal(answer)
	}
}
