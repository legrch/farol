package publication

import (
	"cmp"

	"github.com/legrch/farol/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// Selection is the Task selection one Computer publication carries: the Codex
// authority and the optional exact read. The publication keeps it opaque and it
// is never changed after Publish. The Computer active bit and the journal and
// publication revisions are not its identity.
type Selection struct {
	Codex *codexclient.AuthoritySnapshot
	Read  *peer.TaskPublicationRead
}

// Selected is the selection held in what a publication carries, empty without
// one.
func Selected(carried any) Selection {
	selection, _ := carried.(*Selection)
	return *cmp.Or(selection, &Selection{})
}

// Named is what a publication names for the selected read of a connector slot,
// for a caller that already holds the publication's gates. A publication
// without an exact read names none.
func Named(carried any) (*codexclient.AuthoritySnapshot, controlct.Reference, error) {
	selection := Selected(carried)
	ref, err := reference(selection.Read)
	return selection.Codex, ref, err
}
