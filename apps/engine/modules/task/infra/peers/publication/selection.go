package publication

import (
	"cmp"
	"context"
	"slices"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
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
	Codex   *codexclient.AuthoritySnapshot
	Journal *codexclient.AuthoritySnapshot
	Read    *publication.Read
	// Agent is what the publication says to agents, nil where its facts say
	// nothing of Task.
	Agent *agentSaved
}

// agentSaved is the saved settings and the grant one publication was made of.
type agentSaved struct {
	settings []byte
	grant    publication.Grant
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
	var agent *agentSaved
	if facts != nil {
		agent = &agentSaved{settings: slices.Clone(facts.Settings), grant: approvalpeer.Grant(approval)}
	}
	if joined != nil && joined.JournalOnly {
		return &Selection{Journal: codexclient.Published(joined), Agent: agent}, nil
	}
	return &Selection{Codex: codexclient.Published(joined), Read: read, Agent: agent}, nil
}

func said(facts *sourcect.Facts) *publication.Facts {
	if facts == nil {
		return nil
	}
	return &publication.Facts{Snapshot: facts.Settings, NowMillis: facts.NowMillis, Controls: controls(facts.Controls)}
}

func controls(in *sourcect.Controls) *publication.Controls {
	if in == nil {
		return nil
	}
	return &publication.Controls{ExecutableSHA256: in.ExecutableSHA256, Message: control(in.Message), Interrupt: control(in.Interrupt), MessageLacking: in.MessageLacking}
}

func control(in *sourcect.Control) *publication.Control {
	if in == nil {
		return nil
	}
	out := publication.Control(*in)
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
