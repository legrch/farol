package publication

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Prepared is one validated publication request: the parsed approval, the
// opaque Task selection derived for it, the withdrawal fence,
// the Settings revision and the standing renewal consent.
type Prepared struct {
	Approval         authority.Approval
	Task             any
	Fence            string
	SettingsRevision string
	Renewable        bool
}
