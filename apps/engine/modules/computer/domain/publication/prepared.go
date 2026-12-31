package publication

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Prepared is one validated publication request: the parsed approval, the
// opaque Task selection derived for it, the exact decimal fence and expected
// Store revision as requested, the Settings revision and the standing
// renewal consent.
type Prepared struct {
	Approval                authority.Approval
	Task                    any
	Fence, ExpectedRevision string
	SettingsRevision        string
	Renewable               bool
}
