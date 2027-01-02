package selection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestWithServerNamesOnlyTheCopy(t *testing.T) {
	original := AuthoritySnapshot{Selection: testSelection()}
	server := original.Selection.Server
	wanted := codex.ServerIdentity{
		Device: 3,
		Inode:  4,
		Made:   5,
	}
	changed := original.WithServer(wanted)
	if changed.Selection.Server != wanted || original.Selection.Server != server {
		t.Fatal(original, changed)
	}
}
