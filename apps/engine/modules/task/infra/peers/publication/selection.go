package publication

import (
	"cmp"
	"context"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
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

// Carrier builds what a publication of Computer carries for Task.
type Carrier struct {
	Join capability.TaskPublicationJoin
}

// Carry joins the publication's facts under the grant of the approval published
// with them. A refusal carries nothing; nil facts carry an empty selection.
func (c Carrier) Carry(ctx context.Context, facts *sourcect.Facts, approval approvalct.Response) (any, error) {
	joined, read, err := c.Join.Joined(ctx, said(facts), approvalpeer.Grant(approval))
	if err != nil {
		return nil, err
	}
	return &Selection{Codex: codexclient.Published(joined), Read: read}, nil
}

func said(facts *sourcect.Facts) *peer.TaskPublicationFacts {
	if facts == nil {
		return nil
	}
	return &peer.TaskPublicationFacts{Snapshot: facts.Settings, NowMillis: facts.NowMillis, Controls: controls(facts.Controls)}
}

func controls(in *sourcect.Controls) *peer.TaskPublicationControls {
	if in == nil {
		return nil
	}
	return &peer.TaskPublicationControls{ExecutableSHA256: in.ExecutableSHA256, Message: control(in.Message), Interrupt: control(in.Interrupt), MessageLacking: in.MessageLacking}
}

func control(in *sourcect.Control) *peer.TaskPublicationControl {
	if in == nil {
		return nil
	}
	out := peer.TaskPublicationControl(*in)
	return &out
}

// Named is what a publication names for the selected read of a connector slot,
// for a caller that already holds the publication's gates. A publication
// without an exact read names none.
func Named(carried any) (*codexclient.AuthoritySnapshot, controlct.Reference, error) {
	selection := Selected(carried)
	ref, err := reference(selection.Read)
	return selection.Codex, ref, err
}
