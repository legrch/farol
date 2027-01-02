package publication

import (
	"cmp"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Selection is the Task selection one Computer publication carries: the Codex
// authority. The publication keeps it opaque and it is never changed after
// Publish. The Computer active bit and the journal and
// publication revisions are not its identity.
type Selection struct {
	Codex   *selectionclient.AuthoritySnapshot
	Journal *selectionclient.AuthoritySnapshot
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
