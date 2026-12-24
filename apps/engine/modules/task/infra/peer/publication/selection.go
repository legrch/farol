package publication

import (
	"cmp"
	"context"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/contracts/approval"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/approval"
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

// Carry builds what one publication carries for Task: the request's saved facts
// joined under the grant of the approval published with them. A refusal carries
// nothing.
func Carry[F any](ctx context.Context, join func(context.Context, F, peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error), facts F, approval approvalct.Response) (any, error) {
	joined, read, err := join(ctx, facts, approvalpeer.Grant(approval))
	if err != nil {
		return nil, err
	}
	return &Selection{Codex: codexclient.Published(joined), Read: read}, nil
}

// Named is what a publication names for the selected read of a connector slot,
// for a caller that already holds the publication's gates. A publication
// without an exact read names none.
func Named(carried any) (*codexclient.AuthoritySnapshot, controlct.Reference, error) {
	selection := Selected(carried)
	ref, err := reference(selection.Read)
	return selection.Codex, ref, err
}
