package settings

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// RecordStop is the owner's stop turn under the publication of an owner's stop over
// the selected revision.
func (s *Capability) RecordStop(ctx context.Context, stopped capabilityport.AuthorityRecordsStopParams) *capabilityport.AuthorityRecordsStopResult {
	revision := stopped.Selection.ExpectedRevision
	at := stamp(stopped.At)
	rule := settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, connector.Stop{
			Purpose:  connector.StopRequested,
			Revision: &revision,
		}, at)
	})
	result := s.Stop(ctx, StopParams{
		Selection: stopped.Selection,
		Rule:      rule,
		Admit:     stopped.Admit,
		Current:   stopped.Current,
	})
	return &capabilityport.AuthorityRecordsStopResult{
		Recorded: result.recorded(),
		Receipt:  result.Receipt,
	}
}
