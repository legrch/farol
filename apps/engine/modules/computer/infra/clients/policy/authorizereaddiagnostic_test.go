package policy

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestDiagnosticPolicyUsesOnlySelectedFileOwner(t *testing.T) {
	legacy, root := &diagnosticPolicyDouble{}, &diagnosticPolicyDouble{}
	owners := &Client{
		LegacyRead: legacy,
		RootRead:   root,
	}
	request := clientport.ReadRequest{
		Workspace:    clientport.Descriptor{FilePolicy: authority.RootScopedFiles},
		RelativePath: "note.md",
	}
	root.err = errors.New("refused")
	if err := owners.AuthorizeReadDiagnostic(context.Background(), request); err != root.err || root.calls != 1 || legacy.calls != 0 || root.reads != 0 {
		t.Fatal("wrong owner, fallback or file read")
	}
}

func TestAuthorizeRoutesByFilePolicy(t *testing.T) {
	ctx := context.Background()
	read := func(p authority.FilePolicy) clientport.ReadRequest {
		return clientport.ReadRequest{Workspace: clientport.Descriptor{FilePolicy: p}}
	}

	checkPolicy(t, "authorize", func(o *Client, p authority.FilePolicy) error {
		return o.AuthorizeReadDiagnostic(ctx, read(p))
	})
}
