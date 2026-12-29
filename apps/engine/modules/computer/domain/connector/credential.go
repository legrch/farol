package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
)

// Secret is the control plane key while it is held in memory. It prints, logs
// and encodes as a placeholder; only Reveal gives the value, and only the key
// file asks for it. The value sits behind a pointer, so that a value holding a
// Secret in an unexported field prints an address.
type Secret struct{ value *string }

const redacted = "[redacted]"

// NewSecret holds one key.
func NewSecret(value string) Secret { return Secret{value: &value} }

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
	sum := sha256.Sum256([]byte(s.Reveal()))
	return hex.EncodeToString(sum[:])
}

// String is the placeholder.
func (Secret) String() string { return redacted }

// Format answers every verb with the placeholder.
func (Secret) Format(state fmt.State, _ rune) { _, _ = state.Write([]byte(redacted)) }

// MarshalText keeps the value out of every encoding and structured log.
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

var tunnelID = regexp.MustCompile(`^[0-9A-Za-z._:-]{1,160}$`)

// ValidTunnelID reports a tunnel ID the desktop accepts.
func ValidTunnelID(value string) bool { return tunnelID.MatchString(value) }

// The key file is a separate durable writer. Connector use is fenced as
// outcome-unknown before it is replaced, and only the step that proves what
// happened to the file releases the fence.

// RecordCredential saves what the key store holds.
func RecordCredential(settings Settings, credential Credential) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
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
// starts over an unknown outcome, nor over a pending app check: beside one the
// flag reads as that check alone, and the key change would not read as uncertain.
// The desktop admits a check marked without the flag; this rule does not.
func BeginCredential(settings Settings) (Delta, error) {
	connector := settings.Connector
	if settings.Connect.OutcomeUnknown || connector.runtimeUnknown() || connector.AppPending() {
		return Delta{}, RefusedUnknown
	}
	next := settings
	next.Revision++
	next.Connector = withdrawn(settings.Connector)
	next.Connector.Generation++
	action := "Inspect the credential change before reconnecting."
	next.Connect.Reachable = ReachabilityUnknown
	next.Connect.Verified = nil
	next.Connect.NeedsAction = &action
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = true
	return Apply(settings, next, false)
}

// CredentialFenced reports the fence of a key change and nothing else that is
// unknown: BeginCredential withdrew the live records, while a pending app check
// has its own mark and an unknown runtime its record.
func (s Settings) CredentialFenced() bool {
	c := s.Connector
	return s.Connect.OutcomeUnknown && !c.AppPending() && c.Runtime == nil && c.Challenge == nil && c.Attachment == nil
}

// CompleteCredential settles the exact pending key write: the fence is set, the
// generation is the one BeginCredential published, and the runtime is not
// itself unknown. A nil revision does not bind the document revision.
func CompleteCredential(settings Settings, tunnelID string, generation uint64, revision *uint64) (Delta, error) {
	if !settings.Connect.OutcomeUnknown || settings.Connector.Generation != generation ||
		revision != nil && settings.Revision != *revision || settings.Connector.runtimeUnknown() {
		return Delta{}, RefusedUnknown
	}
	connector := withdrawn(settings.Connector)
	connector.TunnelID = &tunnelID
	connector.Credential = CredentialStored
	return release(settings, connector)
}

// ReleaseCredential takes the fence back when the owner of the key knows the
// write never replaced it. It is bound to the exact document BeginCredential
// published and never releases a pending app check.
func ReleaseCredential(settings Settings, generation, revision uint64) (Delta, error) {
	if !settings.Connect.OutcomeUnknown || settings.Connector.AppPending() ||
		settings.Connector.Generation != generation || settings.Revision != revision ||
		settings.Connector.runtimeUnknown() {
		return Delta{}, RefusedUnknown
	}
	return release(settings, settings.Connector)
}

// release is the settlement that owns the credential fence. A pending app check
// still holds the flag.
func release(settings Settings, connector Connector) (Delta, error) {
	next := settings
	next.Revision++
	next.Connector = connector
	next.Connect = pendingReadiness(settings.Connect, connector, "")
	next.Connect.OutcomeUnknown = connector.AppPending()
	return Apply(settings, next, true)
}

// AdmitClient decides whether another tunnel client may take the place of the
// saved one, before SelectClient saves it: not over an unknown outcome of the
// key or the process, and not under a client that runs. A pending app check
// alone refuses nothing: it says nothing about either, and SelectClient keeps it.
func AdmitClient(settings Settings, running bool) error {
	switch {
	case settings.Uncertain():
		return RefusedUnknown
	case running:
		return RefusedStop
	}
	return nil
}

// SelectClient saves the tunnel client the owner chose. Choosing the saved one
// again changes nothing.
func SelectClient(settings Settings, client ClientSelection, now string) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
	}
	connector := settings.Connector
	if connector.TunnelClient != nil && connector.TunnelClient.ClientSelection == client {
		return Delta{}, nil
	}
	connector.TunnelClient = &TunnelClient{ClientSelection: client, VerifiedAt: now}
	return reconfigure(settings, connector)
}

// SelectTunnel saves the tunnel ID. The saved ID again changes nothing.
func SelectTunnel(settings Settings, tunnelID string) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
	}
	connector := settings.Connector
	if connector.TunnelID != nil && *connector.TunnelID == tunnelID {
		return Delta{}, nil
	}
	connector.TunnelID = &tunnelID
	return reconfigure(settings, connector)
}

// reconfigure publishes a changed connector: a new generation with no live
// record.
func reconfigure(settings Settings, connector Connector) (Delta, error) {
	next := settings
	next.Revision++
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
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
