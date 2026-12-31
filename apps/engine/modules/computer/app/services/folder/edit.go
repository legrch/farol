package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// busy reports an edit under way. It is called with mu held.
func (s *Service) busy(facts rules.Facts) bool { return s.editing || facts.Editing }

// pending is the undelivered edit of the document, false without one.
func (s *Service) pending(ctx context.Context) (rules.Pending, bool) {
	return rules.PendingOf(s.deps.Records.Current(ctx))
}
