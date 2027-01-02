package connector

import (
	"fmt"
	"regexp"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Secret is the control plane key while it is held in memory. It prints, logs
// and encodes as a placeholder; only Reveal gives the value, and only the key
// file asks for it. The value sits behind a pointer, so that a value holding a
// Secret in an unexported field prints an address.
type Secret struct {
	value *string
}

const redacted = "[redacted]"

// NewSecret holds one key.
func NewSecret(value string) Secret {
	return Secret{value: &value}
}

// Reveal is the value.
func (s Secret) Reveal() string {
	if s.value == nil {
		return ""
	}
	return *s.value
}

// MaxSecretBytes is the longest a key may be.
const MaxSecretBytes = 512

// Valid reports a key of 20 to MaxSecretBytes printable ASCII characters
// without a space.
func (s Secret) Valid() bool {
	value := s.Reveal()
	if len(value) < 20 || len(value) > MaxSecretBytes {
		return false
	}
	for i := range len(value) {
		if value[i] < 33 || value[i] > 126 {
			return false
		}
	}
	return true
}

// Digest identifies a key without keeping it: it proves that the key file still
// holds the value a completed write put there.
func (s Secret) Digest() string {
	return digest.Of([]byte(s.Reveal()))
}

// String is the placeholder.
func (Secret) String() string { return redacted }

// Format answers every verb with the placeholder.
func (Secret) Format(state fmt.State, _ rune) {
	_, _ = state.Write([]byte(redacted))
}

// MarshalText keeps the value out of every encoding and structured log.
func (Secret) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}

var tunnelID = regexp.MustCompile(`^[0-9A-Za-z._:-]{1,160}$`)

// ValidTunnelID reports a tunnel ID the desktop accepts.
func ValidTunnelID(value string) bool {
	return tunnelID.MatchString(value)
}

// The key file is a separate durable writer. Connector use is fenced as
// outcome-unknown before it is replaced, and only the step that proves what
// happened to the file releases the fence.

// RecordCredential saves what the key store holds.
func RecordCredential(settings Settings, credential Credential) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, domain.ErrConnectorUnknown
	}
	connector := settings.Connector
	if connector.Credential == credential {
		return Delta{}, nil
	}
	connector.Credential = credential
	return reconfigure(settings, connector)
}

// BeginCredential fences the connector before the key file is replaced, so a
// crash cannot leave an old admission pointing at new secret bytes. It never
// starts over an unknown outcome. The confirmation ends here: it was of the old
// key.
func BeginCredential(settings Settings) (Delta, error) {
	connector := settings.Connector
	if settings.Connect.OutcomeUnknown || connector.runtimeUnknown() {
		return Delta{}, domain.ErrConnectorUnknown
	}
	next := settings
	next.Revision++
	next.Connector = withdrawn(settings.Connector)
	next.Connector.Generation++
	next.Connector.Confirmation = nil
	action := "Inspect the credential change before reconnecting."
	next.Connect.Reachable = snapshot.ReachUnknown
	next.Connect.NeedsAction = &action
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = true
	return Apply(settings, next, false)
}

// CredentialFenced reports the fence of a key change: BeginCredential withdrew
// the live record, while an unknown runtime keeps its own.
func (s Settings) CredentialFenced() bool {
	return s.Connect.OutcomeUnknown && s.Connector.Runtime == nil
}

// CompleteCredential settles the exact pending key write: the fence is set, the
// generation is the one BeginCredential published, and the runtime is not
// itself unknown. A nil revision does not bind the document revision.
func CompleteCredential(settings Settings, tunnelID string, generation uint64, revision *uint64) (Delta, error) {
	if !settings.Connect.OutcomeUnknown || settings.Connector.Generation != generation ||
		revision != nil && settings.Revision != *revision || settings.Connector.runtimeUnknown() {
		return Delta{}, domain.ErrConnectorUnknown
	}
	connector := withdrawn(settings.Connector)
	connector.TunnelID = &tunnelID
	connector.Credential = CredentialStored
	return release(settings, connector)
}

// ReleaseCredential takes the fence back when the owner of the key knows the
// write never replaced it. It is bound to the exact document BeginCredential
// published.
func ReleaseCredential(settings Settings, generation, revision uint64) (Delta, error) {
	if !settings.Connect.OutcomeUnknown ||
		settings.Connector.Generation != generation || settings.Revision != revision ||
		settings.Connector.runtimeUnknown() {
		return Delta{}, domain.ErrConnectorUnknown
	}
	return release(settings, settings.Connector)
}

// release is the settlement that owns the credential fence.
func release(settings Settings, connector Connector) (Delta, error) {
	next := settings
	next.Revision++
	next.Connector = connector
	next.Connect = pendingReadiness(settings.Connect, connector, "")
	next.Connect.OutcomeUnknown = false
	return Apply(settings, next, true)
}

// AdmitClient decides whether another tunnel client may take the place of the
// saved one, before SelectClient saves it: not over an unknown outcome of the
// key or the process, and not under a client that runs.
func AdmitClient(settings Settings, running bool) error {
	switch {
	case settings.Uncertain():
		return domain.ErrConnectorUnknown
	case running:
		return domain.ErrConnectorStop
	}
	return nil
}

// SelectClient saves the tunnel client the owner chose. Choosing the saved one
// again changes nothing.
func SelectClient(settings Settings, client ClientSelection, now string) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, domain.ErrConnectorUnknown
	}
	connector := settings.Connector
	if connector.TunnelClient != nil && connector.TunnelClient.ClientSelection == client {
		return Delta{}, nil
	}
	connector.TunnelClient = &TunnelClient{
		ClientSelection: client,
		VerifiedAt:      now,
	}
	// The tunnel and the key stay, so what ChatGPT confirmed stays too.
	next := settings
	next.Revision++
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
	next.Connector = carried(settings.Connector, next.Connector)
	next.Connect = pendingReadiness(settings.Connect, next.Connector, "")
	return Apply(settings, next, false)
}

// SelectTunnel saves the tunnel ID. The saved ID again changes nothing.
func SelectTunnel(settings Settings, tunnelID string) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, domain.ErrConnectorUnknown
	}
	connector := settings.Connector
	if connector.TunnelID != nil && *connector.TunnelID == tunnelID {
		return Delta{}, nil
	}
	connector.TunnelID = &tunnelID
	return reconfigure(settings, connector)
}

// reconfigure publishes a changed tunnel or key: a new generation with no live
// record and no confirmation.
func reconfigure(settings Settings, connector Connector) (Delta, error) {
	next := settings
	next.Revision++
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
	next.Connector.Confirmation = nil
	next.Connect = pendingReadiness(settings.Connect, next.Connector, "")
	return Apply(settings, next, false)
}

// EarlierClient is what the window says about an earlier client that an answer
// waited for.
type EarlierClient string

const (
	// EarlierClosing: Farol asks by itself whether it closed.
	EarlierClosing EarlierClient = "closing"
	// EarlierOpen: Farol asked for the last time and it had not.
	EarlierOpen EarlierClient = "open"
	// EarlierClosed: it closed, and the Stop that was owed is done.
	EarlierClosed EarlierClient = "closed"
)
