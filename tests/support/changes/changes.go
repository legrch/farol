// Package changes is what a double of the settings record does with a change.
package changes

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Over is the change over one document, judged as the writer judges it, without
// the file, the turn and the marks. settings.RuleCode names a refusal.
func Over(c request.Change, before *document.Object) (*document.Object, error) {
	switch {
	case !c.Formed():
		return nil, domain.ErrSettingsInput
	case !c.Current(before):
		return nil, domain.ErrAuthorityMoved
	case !c.Required(before):
		return nil, domain.ErrSettingsInput
	case before == nil:
		return nil, domain.ErrSettingsUnheld
	}
	write := c.Edit
	if c.Rule != nil {
		next, err := c.Ruled(before)
		if err != nil {
			return nil, err
		}
		write = func(*document.Object) (*document.Object, error) { return next, nil }
	}
	return c.Superseded(write)(before)
}
