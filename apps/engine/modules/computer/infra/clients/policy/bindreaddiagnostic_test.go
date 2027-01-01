package policy

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestBindingUsesOnlySelectedFileOwner(t *testing.T) {
	legacy, root := &diagnosticPolicyDouble{}, &diagnosticPolicyDouble{}
	owners := &Client{LegacyRead: legacy, RootRead: root}
	request := client.ReadRequest{Workspace: client.Descriptor{FilePolicy: authority.RootScopedFiles}, RelativePath: "note.md"}
	root.err = errors.New("refused")
	if _, err := owners.BindReadDiagnostic(request, client.ReadDiagnosticSnapshot{AuthorityID: "grant"}); err != root.err || root.binds != 1 || legacy.binds != 0 || root.reads != 0 {
		t.Fatal("binding used the wrong owner, fallback or file read")
	}
}

func TestBindRoutesByFilePolicy(t *testing.T) {

	read := func(p authority.FilePolicy) client.ReadRequest {
		return client.ReadRequest{Workspace: client.Descriptor{FilePolicy: p}}
	}

	checkPolicy(t, "bind", func(o *Client, p authority.FilePolicy) error {
		_, err := o.BindReadDiagnostic(read(p), client.ReadDiagnosticSnapshot{})
		return err
	})
}
