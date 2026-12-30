package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/request"

// Asked is one settings change before validation.
type Asked = request.Asked

// ParseChange binds the domain rule and returns its expected revision.
func ParseChange(asked request.Asked, buildID string) (Writer, ChangeCommand, error) {
	change, err := asked.Command(buildID)
	if err != nil {
		return Writer{}, ChangeCommand{}, err
	}
	return Writer{
		Rule: change.Rule, Edit: change.Edit, Require: change.Require,
		SkipUnchanged: change.SkipUnchanged, Supersedes: change.Supersedes, Holds: change.Holds,
		Proven: change.Proven, Settle: change.Settle, Host: change.Host, Finishing: change.Finishing,
		Proof: change.Proof, Keep: change.Keep,
	}, ChangeCommand{Revision: change.Revision}, nil
}
