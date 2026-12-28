package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// Changes are the changes of the document as the owner of the authority has them
// made.
type Changes struct{ Settings *Service }

var _ capability.AuthorityChanges = Changes{}

var recorded = map[Status]capability.RecordStatus{
	Done: capability.RecordDone, Refused: capability.RecordRefused, Unknown: capability.RecordUnknown,
}

// Applied reads one change, with what it says of the host.
func (c Changes) Applied(change capability.AuthorityChange) (func(context.Context) (capability.Recorded, error), error) {
	asked := Asked(change)
	command, err := asked.Command(c.Settings.deps.BuildID)
	if err != nil || !admission.Applied(asked.Kind) {
		return nil, errInput
	}
	command.Beside = c.Settings.stated(asked)
	return func(ctx context.Context) (capability.Recorded, error) {
		result, err := c.Settings.Change(ctx, command)
		if err != nil {
			return capability.Recorded{}, err
		}
		return capability.Recorded{Status: recorded[result.Status], Code: result.Code, Document: result.Document,
			SourceChanged: result.SourceChanged}, nil
	}, nil
}

// Announced announces one change and takes it back.
func (c Changes) Announced(change capability.AuthorityChange) func(context.Context) (unmade func(refused bool) (code string)) {
	return func(ctx context.Context) func(bool) string {
		decided, err := Asked(change).Decided()
		if err != nil {
			return func(bool) string { return "" }
		}
		// What cannot be marked is said by the change, or by what takes it back.
		_, _ = c.Settings.Announce(ctx, AnnounceCommand{Change: decided})
		return func(refused bool) string {
			result, err := c.Settings.Retract(ctx, RetractCommand{Unknown: !refused})
			if err != nil {
				return ""
			}
			return result.Code
		}
	}
}

// Unchanged compares over the shown document. Where the file may hold another one,
// or the change was decided over a revision, nobody can say so.
func (c Changes) Unchanged(ctx context.Context, change capability.AuthorityChange) bool {
	decided, err := Asked(change).Decided()
	if err != nil || change.Revision != nil {
		return false
	}
	shown, err := c.Settings.Snapshot(ctx, SnapshotQuery{})
	if err != nil || shown.Document == nil || shown.Unread {
		return false
	}
	next, err := decided(shown.Document)
	return err == nil && next == shown.Document
}
