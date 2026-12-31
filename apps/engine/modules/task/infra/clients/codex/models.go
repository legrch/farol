//go:build darwin || linux

package codex

import (
	"context"
	"encoding/json"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Models are all models, hidden ones included. A list that is not one, does not
// end or is asked for twice is refused.
func (c *connection) Models(ctx context.Context) ([]domain.RuntimeModel, error) {
	var models []domain.RuntimeModel
	cursor := ""
	asked, ids, names := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for range maxModelPages {
		var page map[string]json.RawMessage
		if err := c.within(ctx, func() (err error) {
			page, err = c.ask("model/list", modelParams(cursor))
			return err
		}); err != nil {
			return nil, err
		}
		found, following, done, err := modelPage(page, ids, names)
		if err != nil {
			break
		}
		models = append(models, found...)
		if done {
			return models, nil
		}
		if asked[following] {
			break
		}
		asked[following], cursor = true, following
	}
	return nil, failure(domain.ProxyProtocolError)
}
