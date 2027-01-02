package filesystem

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestDiagnosticPolicyChecksScopeWithoutOpeningTarget(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	request := clientport.ReadParams{
		Workspace:    d,
		RelativePath: "missing.md",
	}
	if err := w.AuthorizeReadDiagnostic(context.Background(), request); err != nil {
		t.Fatalf("policy tried to open missing target: %v", err)
	}
	request.Workspace.DeniedPaths = []string{"missing.md"}
	rootfixture.Code(t, w.AuthorizeReadDiagnostic(context.Background(), request), "WORKSPACE_PATH_REFUSED")
	request.Workspace.DeniedPaths = nil
	request.Workspace.ExactFilePaths = []string{}
	rootfixture.Code(t, w.AuthorizeReadDiagnostic(context.Background(), request), "WORKSPACE_PATH_REFUSED")
	request.Workspace.ExactFilePaths = nil
	request.RelativePath = ".env"
	rootfixture.Code(t, w.AuthorizeReadDiagnostic(context.Background(), request), "WORKSPACE_PATH_REFUSED")
}
