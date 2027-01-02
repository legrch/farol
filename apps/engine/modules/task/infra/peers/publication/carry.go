package publication

import (
	"context"
	"slices"

	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
)

// Carrier builds what a publication of Computer carries for Task.
type Carrier struct {
	Join capabilityport.TaskPublicationJoin
}

// Carry joins the publication's facts under the grant of the approval published
// with them. A refusal carries nothing; nil facts carry an empty selection.
func (c Carrier) Carry(ctx context.Context, facts *sourcepeer.Facts, granted computerapprovalpeer.Response) (any, error) {
	joined, err := c.Join.FindPublication(ctx, capabilityport.FindPublicationParams{
		Facts: said(facts),
		Grant: taskapprovalpeer.Grant(granted),
	})
	if err != nil {
		return nil, err
	}
	var agent *agentSaved
	if facts != nil {
		agent = &agentSaved{
			settings: slices.Clone(facts.Settings),
			grant:    taskapprovalpeer.Grant(granted),
		}
	}
	if joined != nil && joined.JournalOnly {
		return &Selection{
			Journal: selectionclient.Published(joined),
			Agent:   agent,
		}, nil
	}
	return &Selection{
		Codex: selectionclient.Published(joined),
		Agent: agent,
	}, nil
}

func said(facts *sourcepeer.Facts) *publication.Facts {
	if facts == nil {
		return nil
	}
	return &publication.Facts{
		Snapshot:  facts.Settings,
		NowMillis: facts.NowMillis,
		Controls:  controls(facts.Controls),
	}
}

func controls(in *sourcepeer.Controls) *publication.Controls {
	if in == nil {
		return nil
	}
	return &publication.Controls{
		ExecutableSHA256: in.ExecutableSHA256,
		Message:          control(in.Message),
		Interrupt:        control(in.Interrupt),
		MessageLacking:   in.MessageLacking,
	}
}

func control(in *sourcepeer.Control) *publication.Control {
	if in == nil {
		return nil
	}
	out := publication.Control(*in)
	return &out
}
