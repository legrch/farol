package filesystem

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestDiagnosticPolicyChecksScopeWithoutOpeningTarget(t *testing.T) {
	d := fixture(t)
	w := New(d.Root + "-home")
	request := clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "missing.md",
	}
	if err := w.AuthorizeReadDiagnostic(context.Background(), request); err != nil {
		t.Fatalf("policy tried to open missing target: %v", err)
	}
	request.Workspace.DeniedPaths = []string{"missing.md"}
	expectCode(t, w.AuthorizeReadDiagnostic(context.Background(), request), "WORKSPACE_PATH_REFUSED")
	request.Workspace.DeniedPaths = nil
	request.Workspace.ExactFilePaths = []string{}
	expectCode(t, w.AuthorizeReadDiagnostic(context.Background(), request), "WORKSPACE_PATH_REFUSED")
	request.Workspace.ExactFilePaths = nil
	request.RelativePath = ".env"
	expectCode(t, w.AuthorizeReadDiagnostic(context.Background(), request), "WORKSPACE_PATH_REFUSED")
}
