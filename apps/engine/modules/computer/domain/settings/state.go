// Package settings holds the rules that change the owner's saved Computer
// settings. A rule takes the saved values and one choice or observation and
// answers with the fields that change, or a refusal. It writes nothing: the
// owner of the settings file applies the answer.
package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"

// State is the part of the saved settings these rules read and change.
type State struct {
	Revision uint64
	Computer snapshot.Computer
	Step     snapshot.Readiness
}
