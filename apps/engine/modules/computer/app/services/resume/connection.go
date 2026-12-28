package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Connection is the owner of what Farol does by itself as the connection asks
// it.
type Connection struct{ Owner *Service }

var _ capability.ConnectionResume = Connection{}

// Launch runs the launch's own resume.
func (r Connection) Launch(ctx context.Context, launch capability.ConnectionLaunch) (string, error) {
	result, err := r.Owner.Launch(ctx, LaunchCommand(launch))
	if err != nil {
		return "", err
	}
	return string(result.Outcome), nil
}

// CalledOff gives a drained connection back.
func (r Connection) CalledOff(ctx context.Context, drain capability.ConnectionDrain) (string, error) {
	result, err := r.Owner.CalledOff(ctx, CalledOffCommand(drain))
	if err != nil {
		return "", err
	}
	return string(result.Outcome), nil
}

// The calls below change the owner's memory alone and answer no error.

// Answered looks again after a command.
func (r Connection) Answered() {
	_, _ = r.Owner.Answered(context.Background(), AnsweredCommand{})
}

// Supersede leaves the connector of this launch to the owner.
func (r Connection) Supersede() {
	_, _ = r.Owner.Supersede(context.Background(), SupersedeCommand{})
}

// Started says that the owner's own start was not refused.
func (r Connection) Started(ctx context.Context) {
	_, _ = r.Owner.Started(ctx, StartedCommand{})
}

// Ended says that a stop for a change was confirmed.
func (r Connection) Ended(live bool) {
	_, _ = r.Owner.Ended(context.Background(), EndedCommand{Live: live})
}

// GivesBack takes that up for one start. An owner that does not answer gives
// nothing back.
func (r Connection) GivesBack() connector.Refusal {
	result, err := r.Owner.GivesBack(context.Background(), GivesBackCommand{})
	if err != nil {
		return connector.RefusedStart
	}
	return result.Refusal
}

// Stopped ends one Stop.
func (r Connection) Stopped(record capability.StopRecord) {
	_, _ = r.Owner.Stopped(context.Background(), StoppedCommand{Record: record})
}

// Suspend holds every run until Wake.
func (r Connection) Suspend() { _, _ = r.Owner.Suspend(context.Background(), SuspendCommand{}) }

// Wake lets them go on.
func (r Connection) Wake() { _, _ = r.Owner.Wake(context.Background(), WakeCommand{}) }

// Stop takes a Stop at once.
func (r Connection) Stop(ctx context.Context) error {
	_, err := r.Owner.Stop(ctx, StopCommand{})
	return err
}

// View is what the window says about a file mark and the saved connection. A
// mark that cannot be told is shown as failed, with its ordinary action, and
// nothing is then said to be restored.
func (r Connection) View(ctx context.Context) (connector.FolderCheck, bool) {
	seen, err := r.Owner.View(ctx, ViewQuery{})
	if err != nil {
		return connector.FailedFolder, false
	}
	return seen.Check, seen.Restoring
}

// Close ends every run.
func (r Connection) Close(ctx context.Context) error {
	_, err := r.Owner.Close(ctx, CloseCommand{})
	return err
}
