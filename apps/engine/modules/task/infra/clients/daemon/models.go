//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
)

// Models are all models, hidden ones included. A list that is not one, does not
// end or is asked for twice is refused.
func (c *connection) Models(ctx context.Context) ([]codex.RuntimeModel, error) {
	var models []codex.RuntimeModel
	cursor := ""
	asked, ids, names := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for range catalogueclient.MaxModelPages {
		var page map[string]json.RawMessage
		if err := c.within(ctx, func() (err error) {
			page, err = c.ask("model/list", catalogueclient.ModelParams(cursor))
			return err
		}); err != nil {
			return nil, err
		}
		found, following, done, err := catalogueclient.ModelPage(page, ids, names)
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
	return nil, failure(codex.ProxyProtocolError)
}
