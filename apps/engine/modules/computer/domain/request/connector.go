package request

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The changes of the connector record, each under the connector rule that
// decides it.

func recorded(kind string, rule func(connector.Settings) (connector.Delta, error)) Change {
	return Change{
		Kind: kind,
		Rule: settings.Recorded(rule),
	}
}

// Stopped withdraws the live records of a stopped connector.
func Stopped(stop connector.Stop, at time.Time) Change {
	now := settings.Moment(at)
	return recorded("publishStop", func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, stop, now)
	})
}

// Runtime saves what a start saw.
func Runtime(seen connector.RuntimeObservation, at time.Time) Change {
	now := settings.Moment(at)
	return recorded("observeRuntime", func(s connector.Settings) (connector.Delta, error) {
		return connector.ObserveRuntime(s, seen, now)
	})
}

// Credential notes what the key file holds.
func Credential(found connector.Credential) Change {
	return recorded("recordCredential", func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, found)
	})
}

// App saves the owner's ChatGPT app choice.
func App(selection connector.AppSelection) Change {
	return recorded("selectApp", func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectApp(s, selection)
	})
}

// Client saves the chosen tunnel client.
func Client(selection connector.ClientSelection, at time.Time) Change {
	now := settings.Moment(at)
	return recorded("selectClient", func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectClient(s, selection, now)
	})
}

// Tunnel saves the tunnel ID.
func Tunnel(id string) Change {
	return recorded("selectTunnel", func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectTunnel(s, id)
	})
}

// KeyBegun raises the fence before the key file is replaced, over the computer
// and revision of the binding where there is one. It is done only where the
// answer did raise it.
func KeyBegun(binding *connector.KeyBinding) Change {
	change := recorded("beginCredential", connector.BeginCredential)
	if binding != nil {
		change.Revision = &binding.Revision
		change.Require = func(current *document.Object) bool {
			return current.Text("computer.computerId") == binding.ComputerID
		}
	}
	fenced(&change)
	return change
}

// KeyCompleted settles the fence over the key that was stored.
func KeyCompleted(tunnelID string, generation, revision uint64) Change {
	change := recorded("completeCredential", func(s connector.Settings) (connector.Delta, error) {
		return connector.CompleteCredential(s, tunnelID, generation, &revision)
	})
	settlement(&change)
	return change
}

// KeyReleased takes the fence back over a key that was never replaced.
func KeyReleased(generation, revision uint64) Change {
	change := recorded("releaseCredential", func(s connector.Settings) (connector.Delta, error) {
		return connector.ReleaseCredential(s, generation, revision)
	})
	settlement(&change)
	return change
}

// Confirmed records that ChatGPT called Farol under the choice the call was
// captured with. One that changes nothing is not written.
func Confirmed(call connection.Call, at time.Time) Change {
	now := settings.Moment(at)
	change := recorded("confirm", func(s connector.Settings) (connector.Delta, error) {
		return call.Confirm(s, now)
	})
	unchanged(&change)
	return change
}
