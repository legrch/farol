package settings

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

const (
	routeOperation = "00000000-0000-4000-8000-000000000003"
	routeWorkspace = "00000000-0000-4000-8000-000000000004"
)

func routeEdit() wire.ComputerSettingsEditRequest {
	return wire.ComputerSettingsEditRequest{
		Publication: wire.ComputerAuthorityPublication{Fence: "2", StoreRevision: "3", SettingsRevision: "4", Generation: "3", ApprovalDigest: strings.Repeat("c", 64), PublishOperationId: "publish"},
		WorkspaceId: routeWorkspace, RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
}

func TestOutcomesReachTheOriginalEdit(t *testing.T) {
	in := routeEdit()
	ctx := context.Background()
	cause := errors.New("cause")
	var edited, read []string
	o := Outcomes{
		Edit: func(_ context.Context, operation string, got wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
			edited = append(edited, operation)
			if !reflect.DeepEqual(got, in) {
				t.Fatalf("dispatched %+v", got)
			}
			return nil, cause
		},
		Read: func(_ context.Context, got wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
			read = append(read, got.OperationId+" "+got.WorkspaceId+" "+got.RelativePath+" "+got.ComputerGeneration)
			return &wire.ComputerSettingsMutationResponse{OperationId: got.OperationId, WorkspaceId: got.WorkspaceId, ComputerGeneration: got.ComputerGeneration, Phase: "completed", Publication: "durable"}, nil
		},
	}
	selected := delivery.Selection{OperationID: routeOperation, ComputerGeneration: 3}
	request := delivery.EditInput{WorkspaceID: routeWorkspace, Authority: publicationFromWire(in.Publication),
		Operation: delivery.Edit{RelativePath: "note.md", ExpectedSHA256: in.ExpectedSHA256, Edits: []delivery.TextEdit{{OldText: "old", NewText: "new"}}}}
	if out, err := o.Execute(ctx, selected, request); out != nil || err != cause || !reflect.DeepEqual(edited, []string{routeOperation}) {
		t.Fatal(out, err, edited)
	}
	out, err := o.Observe(ctx, selected, delivery.Observation{WorkspaceID: routeWorkspace, RelativePath: "note.md"})
	if err != nil || out.OperationID != routeOperation || out.ComputerGeneration != 3 || out.Phase != "completed" || !reflect.DeepEqual(read, []string{routeOperation + " " + routeWorkspace + " note.md 3"}) {
		t.Fatal(out, err, read)
	}
}
