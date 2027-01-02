package policy

import (
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestBindingUsesOnlySelectedFileOwner(t *testing.T) {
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
	if _, err := owners.BindReadDiagnostic(request, clientport.ReadDiagnosticSnapshot{AuthorityID: "grant"}); err != root.err || root.binds != 1 || legacy.binds != 0 || root.reads != 0 {
		t.Fatal("binding used the wrong owner, fallback or file read")
	}
}

func TestBindRoutesByFilePolicy(t *testing.T) {

	read := func(p authority.FilePolicy) clientport.ReadRequest {
		return clientport.ReadRequest{Workspace: clientport.Descriptor{FilePolicy: p}}
	}

	checkPolicy(t, "bind", func(o *Client, p authority.FilePolicy) error {
		_, err := o.BindReadDiagnostic(read(p), clientport.ReadDiagnosticSnapshot{})
		return err
	})
}
