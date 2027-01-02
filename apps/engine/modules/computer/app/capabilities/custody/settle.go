package custody

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Settle first removes the copies of a key that an engine which died left, which
// nobody was promised, so one that stays changes no answer. It then records
// whether a key is saved. A key file that cannot be read, and
// settings that are not shown, record nothing. It holds the gate so that no key
// change falls between the look and the record. stored says whether a key is
// saved, whatever came of recording it, and is nil where the key file cannot be
// read.
func (c *Capability) Settle(ctx context.Context) (answer capabilityport.KeyAnswer, stored *bool) {
	c.turn.Lock()
	defer c.turn.Unlock()
	_ = c.deps.Keys.SweepCredentials()
	saved, err := c.deps.Keys.HasCredential()
	if err != nil {
		return c.refused(ctx, codeStore), nil
	}
	held := c.deps.Records.Current(ctx)
	if held == nil {
		return c.refused(ctx, codeUnavailable), &saved
	}
	credential := connector.CredentialMissing
	if saved {
		credential = connector.CredentialStored
	}
	if held.Text("connectors.secureMcp.credential") == string(credential) {
		return c.done(ctx), &saved
	}
	return c.passed(ctx, c.deps.Records.Record(ctx, request.Credential(credential))), &saved
}
