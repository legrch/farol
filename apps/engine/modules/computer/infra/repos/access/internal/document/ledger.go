package document

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// StopLedgerMaxBytes bounds the stored Stop ledger.
const StopLedgerMaxBytes = 128 * 1024

type stopLedgerRow struct {
	Schema     int            `json:"schema"`
	ProfileID  string         `json:"profileId"`
	OwnerID    string         `json:"ownerId"`
	ComputerID string         `json:"computerId"`
	Entries    []stopEntryRow `json:"entries"`
}

type stopRequestRow struct {
	OperationID         string `json:"operationId"`
	RequestDigest       string `json:"requestDigest"`
	CommandKind         string `json:"commandKind"`
	CommandDigest       string `json:"commandDigest"`
	Purpose             string `json:"purpose"`
	ProfileID           string `json:"profileId"`
	OwnerID             string `json:"ownerId"`
	ComputerID          string `json:"computerId"`
	WorkspaceID         string `json:"workspaceId"`
	Root                string `json:"root"`
	ConsentDigest       string `json:"consentDigest"`
	ExpectedRevision    string `json:"expectedRevision"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	SettingsDigest      string `json:"settingsDigest"`
	BootUUID            string `json:"bootUuid"`
	HostLifetimeID      string `json:"hostLifetimeId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	BuildID             string `json:"buildId"`
	StopEffectID        string `json:"stopEffectId"`
	SettingsEffectID    string `json:"settingsEffectId"`
	CleanupEffectID     string `json:"cleanupEffectId"`
	ChildOperationID    string `json:"childOperationId,omitempty"`
	ChildMode           string `json:"childMode,omitempty"`
	ChildIntentDigest   string `json:"childIntentDigest,omitempty"`
}

type stopClosureRow struct {
	EffectID            string `json:"effectId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	LifecycleID         string `json:"lifecycleId"`
	StopRevision        string `json:"stopRevision"`
	PreparationRevision string `json:"preparationRevision"`
	ClosureOperationID  string `json:"closureOperationId"`
	ClosureDigest       string `json:"closureDigest"`
}

type stopSettingsPlanRow struct {
	EffectID            string `json:"effectId"`
	ExpectedRevision    string `json:"expectedRevision"`
	ExpectedDigest      string `json:"expectedDigest"`
	NextRevision        string `json:"nextRevision"`
	NextDigest          string `json:"nextDigest"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ConsentDigest       string `json:"consentDigest"`
}

type stopSettingsReceiptRow struct {
	EffectID            string `json:"effectId"`
	Revision            string `json:"revision"`
	DocumentDigest      string `json:"documentDigest"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ConsentDigest       string `json:"consentDigest"`
}

type stopCleanupReceiptRow struct {
	EffectID          string `json:"effectId"`
	BackendGeneration string `json:"backendGeneration"`
	RuntimeID         string `json:"runtimeId"`
	Digest            string `json:"digest"`
}

type stopEntryRow struct {
	Request        stopRequestRow          `json:"request"`
	Phase          journal.StopPhase       `json:"phase"`
	Closure        *stopClosureRow         `json:"closure,omitempty"`
	SettingsIntent *stopSettingsPlanRow    `json:"settingsIntent,omitempty"`
	SettingsAck    *stopSettingsReceiptRow `json:"settingsAck,omitempty"`
	CleanupAck     *stopCleanupReceiptRow  `json:"cleanupAck,omitempty"`
	Refusal        string                  `json:"refusal,omitempty"`
	UnresolvedAt   journal.StopPhase       `json:"unresolvedAt,omitempty"`
	Uncertainty    string                  `json:"uncertainty,omitempty"`
}

func storedStopEntry(e journal.StopEntry) stopEntryRow {
	return stopEntryRow{
		Request:        stopRequestRow(e.Request),
		Phase:          e.Phase,
		Closure:        (*stopClosureRow)(e.Closure),
		SettingsIntent: (*stopSettingsPlanRow)(e.SettingsIntent),
		SettingsAck:    (*stopSettingsReceiptRow)(e.SettingsAck),
		CleanupAck:     (*stopCleanupReceiptRow)(e.CleanupAck),
		Refusal:        e.Refusal,
		UnresolvedAt:   e.UnresolvedAt,
		Uncertainty:    e.Uncertainty,
	}
}

func (r stopEntryRow) domain() journal.StopEntry {
	return journal.StopEntry{
		Request:        journal.StopRequest(r.Request),
		Phase:          r.Phase,
		Closure:        (*journal.StopClosure)(r.Closure),
		SettingsIntent: (*journal.StopSettingsPlan)(r.SettingsIntent),
		SettingsAck:    (*journal.StopSettingsReceipt)(r.SettingsAck),
		CleanupAck:     (*journal.StopCleanupReceipt)(r.CleanupAck),
		Refusal:        r.Refusal,
		UnresolvedAt:   r.UnresolvedAt,
		Uncertainty:    r.Uncertainty,
	}
}

func stopEntryRows(entries []journal.StopEntry) []stopEntryRow {
	if entries == nil {
		return nil
	}
	out := make([]stopEntryRow, len(entries))
	for i, e := range entries {
		out[i] = storedStopEntry(e)
	}
	return out
}

func stopEntries(entries []stopEntryRow) []journal.StopEntry {
	if entries == nil {
		return nil
	}
	out := make([]journal.StopEntry, len(entries))
	for i, e := range entries {
		out[i] = e.domain()
	}
	return out
}

// EncodeStopLedger is the bytes of a stored Stop ledger.
func EncodeStopLedger(b Binding, value journal.StopLedger) ([]byte, error) {
	if !value.Valid() {
		return nil, fault.Unavailable()
	}
	raw, err := json.Marshal(stopLedgerRow{
		Schema:     1,
		ProfileID:  b.ProfileID,
		OwnerID:    b.OwnerID,
		ComputerID: b.ComputerID,
		Entries:    stopEntryRows(value.Entries),
	})
	if err != nil || len(raw)+1 > StopLedgerMaxBytes {
		return nil, fault.Refuse(err)
	}
	return append(raw, '\n'), nil
}

// StopCompletionCapacity reports whether the completed form of entry still fits
// beside raw. Reserve the serialized union of all possible later fields, including UNKNOWN
// and refusal metadata. This is sizing only, never a receipt or valid history.
// Fixed request fields retain their actual JSON escaping; future identifiers,
// digests and decimal counters have the closed syntax/limits in StopEntry.Valid.
func StopCompletionCapacity(raw []byte, entry journal.StopEntry) bool {
	admission, err := json.Marshal(storedStopEntry(entry))
	if err != nil {
		return false
	}
	r := entry.Request
	decimal := strings.Repeat("9", 20)
	digest := strings.Repeat("a", 64)
	uuid := "11111111-1111-4111-8111-111111111111"
	entry.Phase = journal.StopComplete
	entry.Closure = &journal.StopClosure{
		EffectID:            r.StopEffectID,
		BackendGeneration:   r.BackendGeneration,
		RuntimeID:           r.RuntimeID,
		LifecycleID:         uuid,
		StopRevision:        decimal,
		PreparationRevision: decimal,
		ClosureOperationID:  uuid,
		ClosureDigest:       digest,
	}
	entry.SettingsIntent = &journal.StopSettingsPlan{
		EffectID:            r.SettingsEffectID,
		ExpectedRevision:    r.ExpectedRevision,
		ExpectedDigest:      r.SettingsDigest,
		NextRevision:        decimal,
		NextDigest:          digest,
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	entry.SettingsAck = &journal.StopSettingsReceipt{
		EffectID:            r.SettingsEffectID,
		Revision:            decimal,
		DocumentDigest:      digest,
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	entry.CleanupAck = &journal.StopCleanupReceipt{
		EffectID:          r.CleanupEffectID,
		BackendGeneration: r.BackendGeneration,
		RuntimeID:         r.RuntimeID,
		Digest:            digest,
	}
	entry.Refusal = "cancelled_before_dispatch"
	entry.UnresolvedAt = journal.StopAdmissionIntent
	entry.Uncertainty = "settings_unconfirmed"
	maximum, err := json.Marshal(storedStopEntry(entry))
	return err == nil && len(raw)-len(admission)+len(maximum) <= StopLedgerMaxBytes
}

// DecodeStopLedger reads the canonical bytes of a Stop ledger.
func DecodeStopLedger(b Binding, raw []byte) (journal.StopLedger, error) {
	empty := journal.StopLedger{}
	if len(raw) == 0 || len(raw) > StopLedgerMaxBytes {
		return empty, fault.Unavailable()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var doc stopLedgerRow
	if decoder.Decode(&doc) != nil || doc.Schema != 1 ||
		doc.ProfileID != b.ProfileID || doc.OwnerID != b.OwnerID ||
		doc.ComputerID != b.ComputerID {
		return empty, fault.Unavailable()
	}
	value := journal.StopLedger{Entries: stopEntries(doc.Entries)}
	// Byte-for-byte canonical equality rejects duplicated keys, excess data,
	// alternate encodings, and keys absent from the closed current schema.
	expected, err := EncodeStopLedger(b, value)
	if err != nil || !bytes.Equal(expected, raw) {
		return empty, fault.Unavailable()
	}
	return value, nil
}
