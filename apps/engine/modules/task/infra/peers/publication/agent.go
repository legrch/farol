package publication

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	publicationapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Agents reads what a publication says to agents. It asks for no route, host
// name or scratch directory.
type Agents struct {
	Publication Client
	Settings    client.TaskCurrentSettingsDecoder
	// Now judges whether the approval still lives.
	Now func() time.Time
}

var _ capability.AgentPublication = Agents{}

// Facts copies what the current publication says to agents in one visit and
// decodes its settings after the gates are released. The grant's expiry is that
// of the live approval: once it is over there are no facts, so nothing stands on
// them.
func (a Agents) Facts(ctx context.Context) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	p := a.Publication
	origin := p.Origin()
	if origin == (codex.ProfileOrigin{}) || a.Settings == nil || a.Now == nil || ctx == nil || ctx.Err() != nil {
		return none, domain.ErrUnavailable
	}
	var saved agentSaved
	err := p.published.WithCurrent(ctx, func(held publicationapi.Current) error {
		agent := Selected(held.Carried).Agent
		if err := readable(held, agent != nil); err != nil {
			return err
		}
		saved = agent.copied()
		saved.grant.ExpiresAt = held.ExpiresAt
		return nil
	})
	if errors.Is(err, publicationapi.ErrUnavailable) {
		err = domain.ErrUnavailable
	}
	if err != nil {
		return none, err
	}
	if p.Origin() != origin {
		return none, domain.ErrIdentity
	}
	if !a.Now().Before(saved.grant.ExpiresAt) {
		return none, domain.ErrUnavailable
	}
	return a.decoded(saved)
}

func (in *agentSaved) copied() agentSaved {
	grant := in.grant
	grant.Workspaces, grant.Excluded = slices.Clone(grant.Workspaces), slices.Clone(grant.Excluded)
	return agentSaved{settings: slices.Clone(in.settings), grant: grant}
}

// decoded takes the host and the model policy out of the published settings.
func (a Agents) decoded(saved agentSaved) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	facts, err := a.Settings.Decode(saved.settings)
	if err != nil || facts.Status != "parsed" {
		return none, domain.ErrUnavailable
	}
	generation, err := strconv.ParseUint(facts.NativeHosts.Generation, 10, 64)
	if err != nil {
		return none, domain.ErrUnavailable
	}
	out := publication.AgentFacts{Grant: saved.grant, HostGeneration: generation}
	out.Host.Path, _ = facts.NativeHosts.Host["executablePath"].(string)
	out.Host.SHA256, _ = facts.NativeHosts.Host["executableSha256"].(string)
	if string(facts.Tasks) != "null" {
		out.Policy = facts.Tasks
	}
	return out, nil
}
