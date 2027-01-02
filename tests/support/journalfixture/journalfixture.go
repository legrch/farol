// Package journalfixture names the transition journals that earlier versions of
// the Computer access store wrote, which its tests keep as testdata files.
package journalfixture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Read is one testdata file below directory: the bytes an earlier version's
// writer stored.
func Read(t *testing.T, directory, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(directory, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type requestRow struct {
	OperationID        string `json:"operationId"`
	RequestDigest      string `json:"requestDigest"`
	ConsentDigest      string `json:"consentDigest"`
	ProfileID          string `json:"profileId"`
	OwnerID            string `json:"ownerId"`
	ComputerID         string `json:"computerId"`
	WorkspaceID        string `json:"workspaceId"`
	Root               string `json:"root"`
	ExpectedRevision   string `json:"expectedRevision"`
	ExpectedGeneration string `json:"expectedGeneration"`
	BootUUID           string `json:"bootUuid"`
	HostLifetimeID     string `json:"hostLifetimeId"`
	RecoveryParent     string `json:"recoveryParent,omitempty"`
}

type receiptRow struct {
	EffectID string `json:"effectId"`
	Digest   string `json:"digest"`
}

type certificateRow struct {
	Kind          journal.Phase `json:"kind"`
	RequestDigest string        `json:"requestDigest"`
	ConsentDigest string        `json:"consentDigest"`
	Settings      receiptRow    `json:"settings"`
	Publication   receiptRow    `json:"publication"`
	Cleanup       receiptRow    `json:"cleanup"`
}

type linkRow struct {
	ParentOperationID  string `json:"parentOperationId"`
	CertificateDigest  string `json:"certificateDigest"`
	Mode               string `json:"mode"`
	ChildIntentDigest  string `json:"childIntentDigest"`
	FullRequestDigest  string `json:"fullRequestDigest"`
	SettingsRevision   string `json:"settingsRevision"`
	SettingsGeneration string `json:"settingsGeneration"`
	SettingsDigest     string `json:"settingsDigest"`
}

type entryRow struct {
	Request        requestRow      `json:"request"`
	Parent         *linkRow        `json:"parent"`
	Phase          journal.Phase   `json:"phase"`
	Native         receiptRow      `json:"native"`
	Withdraw       receiptRow      `json:"withdrawIntent"`
	WithdrawAck    receiptRow      `json:"withdrawAck"`
	Settings       receiptRow      `json:"settingsIntent"`
	SettingsAck    receiptRow      `json:"settingsAck"`
	Publication    receiptRow      `json:"publishIntent"`
	PublicationAck receiptRow      `json:"publishAck"`
	Cleanup        receiptRow      `json:"closeIntent"`
	CleanupAck     receiptRow      `json:"closeAck"`
	Certificate    *certificateRow `json:"certificate,omitempty"`
}

// Child is the stored schema-2 journal of one linked child that is waiting or
// was refused before any effect, as an earlier version wrote it. The store
// reads only its canonical bytes, so a difference from its codec fails.
func Child(t *testing.T, profile, owner, computer string, entry journal.Entry) []byte {
	t.Helper()
	link := linkRow(*entry.Parent)
	row := entryRow{
		Request:    requestRow(entry.Request),
		Parent:     &link,
		Phase:      entry.Phase,
		CleanupAck: receiptRow(entry.CleanupAck),
	}
	if c := entry.Certificate; c != nil {
		row.Certificate = &certificateRow{
			Kind:          c.Kind,
			RequestDigest: c.RequestDigest,
			ConsentDigest: c.ConsentDigest,
			Cleanup:       receiptRow(c.Cleanup),
		}
	}
	raw, err := json.Marshal(struct {
		Schema     int        `json:"schema"`
		ProfileID  string     `json:"profileId"`
		OwnerID    string     `json:"ownerId"`
		ComputerID string     `json:"computerId"`
		Entries    []entryRow `json:"entries"`
	}{2, profile, owner, computer, []entryRow{row}})
	if err != nil {
		t.Fatal(err)
	}
	return append(raw, '\n')
}

// Rows are the stored journals, each with what a start reads from it.
var Rows = []struct {
	Name       string
	Restricted bool
	Phases     []journal.Phase
}{
	{"intent", true, []journal.Phase{journal.Intent}},
	{"prepared", true, []journal.Phase{journal.Prepared}},
	{"withdraw-intent", true, []journal.Phase{journal.WithdrawIntent}},
	{"withdraw-ack", true, []journal.Phase{journal.WithdrawAcknowledged}},
	{"settings-intent", true, []journal.Phase{journal.SettingsIntent}},
	{"settings-ack", true, []journal.Phase{journal.SettingsAcknowledged}},
	{"publish-intent", true, []journal.Phase{journal.PublishIntent}},
	{"publish-ack", true, []journal.Phase{journal.PublishAcknowledged}},
	{"close-intent", true, []journal.Phase{journal.CloseIntent}},
	{"close-ack", true, []journal.Phase{journal.CloseAcknowledged}},
	{"committed", true, []journal.Phase{journal.Committed}},
	{"refused-intent", false, []journal.Phase{journal.Refused}},
	{"refused-prepared", false, []journal.Phase{journal.Refused}},
	{"recovery-pending", true, []journal.Phase{journal.Intent, journal.Intent}},
	{"discharged", true, []journal.Phase{journal.Intent, journal.Committed}},
	{"linked", true, []journal.Phase{journal.Intent}},
	{"linked-refused", false, []journal.Phase{journal.Refused}},
	{"linked-committed", true, []journal.Phase{journal.Committed, journal.Committed}},
}
