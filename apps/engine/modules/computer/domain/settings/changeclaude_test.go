package settings

import (
	"bytes"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestChangeClaudeLeavesTheOriginalBytes(t *testing.T) {
	before := documentfixture.Rich(t)
	raw := document.File(before)
	same, err := ChangeClaude(claude.Default())(before)
	if err != nil || same != before || !bytes.Equal(document.File(same), raw) {
		t.Fatal("default changed the document", err)
	}
	folders := []claude.Folder{{WorkspaceID: documentfixture.Folder, Access: authority.WriteAccess}}
	save := ChangeClaude(claude.Grant{
		Enabled:  true,
		Folders:  folders,
		Commands: authority.WorkspaceCommands,
	})
	folders[0].Access = authority.ReadAccess
	next, err := save(before)
	if err != nil {
		t.Fatal(err)
	}
	grant := Claude(next)
	if len(grant.Folders) != 1 || grant.Folders[0].Access != authority.WriteAccess || !grant.Enabled || grant.Commands != authority.WorkspaceCommands {
		t.Fatal(grant)
	}
	if !bytes.Equal(document.File(before), raw) {
		t.Fatal("changed the original")
	}
	restored := next.Without("connectors.claude").With("revision", before.Count("revision"))
	if !bytes.Equal(document.File(restored), raw) {
		t.Fatal("changed another choice")
	}
	if _, err := save(before.With("revision", uint64(lastRevision))); err == nil {
		t.Fatal("revision wrapped")
	}
}
