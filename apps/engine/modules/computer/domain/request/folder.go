package request

import "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

// The changes of the approved folders, each under the Computer rule that decides
// it.

func judged(kind string, rule func(settings.State) (settings.Delta, error)) Change {
	return Change{
		Kind: kind,
		Rule: settings.Ruled(rule),
	}
}

// Added approves a folder.
func Added(command settings.AddCommand) Change {
	return judged("add", func(s settings.State) (settings.Delta, error) { return settings.Add(s, command) })
}

// Checked records an access check of an approved folder.
func Checked(command settings.CheckCommand) Change {
	return judged("check", func(s settings.State) (settings.Delta, error) { return settings.Check(s, command) })
}

// Bound binds a folder saved without identity.
func Bound(command settings.BindCommand) Change {
	return judged("bind", func(s settings.State) (settings.Delta, error) { return settings.Bind(s, command) })
}

// Verified records a verification, over the asked revision where one is asked.
func Verified(command settings.VerifyCommand, revision *uint64) Change {
	change := judged("verify", func(s settings.State) (settings.Delta, error) { return settings.Verify(s, command) })
	change.Revision = revision
	return change
}

// Withdrawn withdraws folders found gone or changed. It writes nothing where the
// observed evidence is already gone, or closed says that the desktop's admission
// is closed.
func Withdrawn(observations []settings.Observation, closed bool) Change {
	change := Change{
		Kind:   "drift",
		Rule:   settings.Withdrawal(observations),
		Closed: closed,
	}
	unchanged(&change)
	return change
}

// Uncertain records that an edit of the workspace may have taken effect.
func Uncertain(workspaceID string) Change {
	return judged("uncertain", func(s settings.State) (settings.Delta, error) { return settings.MarkUnknown(s, workspaceID) })
}
