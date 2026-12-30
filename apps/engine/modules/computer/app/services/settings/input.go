package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/request"

// Asked is one settings change before validation.
type Asked = request.Asked

// ParseChange maps the parsed change to the service's write command.
func ParseChange(asked request.Asked, buildID string) (ChangeCommand, error) {
	change, err := asked.Command(buildID)
	if err != nil {
		return ChangeCommand{}, err
	}
	return ChangeCommand{
		Revision: change.Revision, Rule: change.Rule, Edit: change.Edit, Require: change.Require,
		SkipUnchanged: change.SkipUnchanged, Supersedes: change.Supersedes, Holds: change.Holds,
		Proven: change.Proven, Settle: change.Settle, Host: change.Host, Finishing: change.Finishing,
		Proof: change.Proof, Keep: change.Keep,
	}, nil
}
