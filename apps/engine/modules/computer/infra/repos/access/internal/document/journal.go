package document

import (
	"bytes"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// TransitionMaxBytes bounds the stored transition journal.
const TransitionMaxBytes = 256 * 1024

type journalRow struct {
	Schema     int        `json:"schema"`
	ProfileID  string     `json:"profileId"`
	OwnerID    string     `json:"ownerId"`
	ComputerID string     `json:"computerId"`
	Entries    []entryRow `json:"entries"`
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

type admissionLinkRow struct {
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
	Request        requestRow        `json:"request"`
	Parent         *admissionLinkRow `json:"parent,omitempty"`
	Phase          journal.Phase     `json:"phase"`
	Native         receiptRow        `json:"native,omitempty"`
	Withdraw       receiptRow        `json:"withdrawIntent,omitempty"`
	WithdrawAck    receiptRow        `json:"withdrawAck,omitempty"`
	Settings       receiptRow        `json:"settingsIntent,omitempty"`
	SettingsAck    receiptRow        `json:"settingsAck,omitempty"`
	Publication    receiptRow        `json:"publishIntent,omitempty"`
	PublicationAck receiptRow        `json:"publishAck,omitempty"`
	Cleanup        receiptRow        `json:"closeIntent,omitempty"`
	CleanupAck     receiptRow        `json:"closeAck,omitempty"`
	Certificate    *certificateRow   `json:"certificate,omitempty"`
	DischargedBy   string            `json:"dischargedBy,omitempty"`
}

func storedCertificate(c *journal.Certificate) *certificateRow {
	if c == nil {
		return nil
	}
	return &certificateRow{
		Kind:          c.Kind,
		RequestDigest: c.RequestDigest,
		ConsentDigest: c.ConsentDigest,
		Settings:      receiptRow(c.Settings),
		Publication:   receiptRow(c.Publication),
		Cleanup:       receiptRow(c.Cleanup),
	}
}

func (r *certificateRow) domain() *journal.Certificate {
	if r == nil {
		return nil
	}
	return &journal.Certificate{
		Kind:          r.Kind,
		RequestDigest: r.RequestDigest,
		ConsentDigest: r.ConsentDigest,
		Settings:      journal.Receipt(r.Settings),
		Publication:   journal.Receipt(r.Publication),
		Cleanup:       journal.Receipt(r.Cleanup),
	}
}

func storedEntry(e journal.Entry) entryRow {
	return entryRow{
		Request:        requestRow(e.Request),
		Parent:         (*admissionLinkRow)(e.Parent),
		Phase:          e.Phase,
		Native:         receiptRow(e.Native),
		Withdraw:       receiptRow(e.Withdraw),
		WithdrawAck:    receiptRow(e.WithdrawAck),
		Settings:       receiptRow(e.Settings),
		SettingsAck:    receiptRow(e.SettingsAck),
		Publication:    receiptRow(e.Publication),
		PublicationAck: receiptRow(e.PublicationAck),
		Cleanup:        receiptRow(e.Cleanup),
		CleanupAck:     receiptRow(e.CleanupAck),
		Certificate:    storedCertificate(e.Certificate),
		DischargedBy:   e.DischargedBy,
	}
}

func (r entryRow) domain() journal.Entry {
	return journal.Entry{
		Request:        journal.Request(r.Request),
		Parent:         (*journal.AdmissionLink)(r.Parent),
		Phase:          r.Phase,
		Native:         journal.Receipt(r.Native),
		Withdraw:       journal.Receipt(r.Withdraw),
		WithdrawAck:    journal.Receipt(r.WithdrawAck),
		Settings:       journal.Receipt(r.Settings),
		SettingsAck:    journal.Receipt(r.SettingsAck),
		Publication:    journal.Receipt(r.Publication),
		PublicationAck: journal.Receipt(r.PublicationAck),
		Cleanup:        journal.Receipt(r.Cleanup),
		CleanupAck:     journal.Receipt(r.CleanupAck),
		Certificate:    r.Certificate.domain(),
		DischargedBy:   r.DischargedBy,
	}
}

func entryRows(entries []journal.Entry) []entryRow {
	if entries == nil {
		return nil
	}
	out := make([]entryRow, len(entries))
	for i, e := range entries {
		out[i] = storedEntry(e)
	}
	return out
}

func journalEntries(entries []entryRow) []journal.Entry {
	if entries == nil {
		return nil
	}
	out := make([]journal.Entry, len(entries))
	for i, e := range entries {
		out[i] = e.domain()
	}
	return out
}

// Schema-1 remains byte-for-byte canonical for historical entries. A linked
// child upgraded the entire document to schema-2 in its SINGLE C4 WAL append;
// earlier entries retain their original absent link fields.
func journalSchema(value journal.Journal) int {
	for _, entry := range value.Entries {
		if entry.Parent != nil {
			return 2
		}
	}
	return 1
}

func encodeJournal(binding Binding, value journal.Journal) ([]byte, error) {
	if !value.Valid() {
		return nil, fault.Unavailable()
	}
	raw, err := json.Marshal(journalRow{
		Schema:     journalSchema(value),
		ProfileID:  binding.ProfileID,
		OwnerID:    binding.OwnerID,
		ComputerID: binding.ComputerID,
		Entries:    entryRows(value.Entries),
	})
	if err != nil || len(raw)+1 > TransitionMaxBytes {
		return nil, fault.Refuse(err)
	}
	return append(raw, '\n'), nil
}

// DecodeJournal reads the canonical bytes of a transition journal.
func DecodeJournal(binding Binding, raw []byte) (journal.Journal, error) {
	out := journal.Journal{}
	if len(raw) == 0 || len(raw) > TransitionMaxBytes {
		return out, fault.Unavailable()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var doc journalRow
	if decoder.Decode(&doc) != nil || (doc.Schema != 1 && doc.Schema != 2) || doc.ProfileID != binding.ProfileID || doc.OwnerID != binding.OwnerID || doc.ComputerID != binding.ComputerID {
		return out, fault.Unavailable()
	}
	// Own publication always uses a unique canonical JSON encoding. This also
	// rejects duplicate fields, alternative numeric spellings and trailing data.
	out = journal.Journal{Entries: journalEntries(doc.Entries)}
	// A prior schema-1 reader may never invent a parent certificate, while a
	// schema-2 reader must not accept a silently downgraded/unlinked document.
	if doc.Schema != journalSchema(out) {
		return journal.Journal{}, fault.Unavailable()
	}
	expected, err := encodeJournal(binding, out)
	if err != nil || !bytes.Equal(expected, raw) {
		return journal.Journal{}, fault.Unavailable()
	}
	return out, nil
}
