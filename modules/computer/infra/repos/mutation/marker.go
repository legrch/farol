package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/modules/computer/domain/mutation"
)

var _ repo.SelfTestMarkerRepository = (*Repository)(nil)

func (r *Repository) loadSelfTestMarker(key string, binding domain.SelfTestBinding) (*domain.SelfTestMarker, []byte, error) {
	raw, err := r.disk.read(key)
	if err != nil {
		return nil, nil, unavailable()
	}
	if raw == nil {
		return nil, nil, nil
	}
	marker, err := decodeSelfTestMarker(raw)
	if err != nil {
		return nil, nil, err
	}
	if marker.Binding() != binding {
		return nil, nil, failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return marker, raw, nil
}

func (r *Repository) AdmitSelfTestMarker(ctx context.Context, marker *domain.SelfTestMarker) (repo.SelfTestMarkerAdmission, error) {
	var out repo.SelfTestMarkerAdmission
	raw, err := encodeSelfTestMarker(marker)
	if err != nil {
		return out, err
	}
	if marker.Phase() != domain.SelfTestMarkerSelected {
		return out, failure("WORKSPACE_MUTATION_ADMISSION_NOT_PREPARED")
	}
	binding := marker.Binding()
	key, err := selfTestMarkerKey(binding)
	if err != nil || r == nil {
		return out, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	existing, _, err := r.loadSelfTestMarker(key, binding)
	if err != nil {
		return out, err
	}
	if existing != nil {
		return repo.SelfTestMarkerAdmission{Status: repo.MutationExisting, Record: existing}, r.ready(ctx)
	}
	markers := make([]repo.SelfTestMarkerHistoryEntry, 0)
	var stats selfTestInventoryStats
	entries, err := r.listSelfTestInventoryLocked(ctx, binding.Identity.OwnerID, binding.Identity.ProfileID, binding.Identity.ComputerID, &markers, &stats)
	if err != nil {
		return out, err
	}
	// Never publish a record that would make the next complete inventory
	// unreadable. Capacity refusal does not delete or reinterpret history.
	if len(markers) >= maxSelfTestHistory || len(stats.names) >= maxSelfTestInventory || stats.bytes+len(raw) > maxSelfTestInventoryBytes {
		return out, failure("COMPUTER_SELFTEST_HISTORY_FULL")
	}
	for _, prior := range markers {
		if prior.Binding.WorkspaceID == binding.WorkspaceID && !selfTestMarkerHasKnownTerminal(prior, entries) {
			return out, failure("COMPUTER_SELFTEST_UNRESOLVED")
		}
	}
	for _, prior := range entries {
		if prior.Binding.WorkspaceID == binding.WorkspaceID && (prior.Phase == domain.Prepared || prior.Phase == domain.OutcomeUnknown) {
			return out, failure("COMPUTER_SELFTEST_UNRESOLVED")
		}
	}
	if err = r.disk.create(key, bytes.Clone(raw)); errors.Is(err, errExists) {
		// Collision can never confer an admission permit.
		existing, _, err = r.loadSelfTestMarker(key, binding)
		if err == nil && existing != nil && ctx.Err() == nil && r.disk.check() == nil {
			return repo.SelfTestMarkerAdmission{Status: repo.MutationExisting, Record: existing}, nil
		}
		r.fenced = true
		return out, unknown()
	}
	if err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	observed, observedRaw, err := r.loadSelfTestMarker(key, binding)
	if err != nil || observed == nil || !bytes.Equal(raw, observedRaw) || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	return repo.SelfTestMarkerAdmission{Status: repo.MutationAdmitted, Record: observed}, nil
}

func (r *Repository) LoadSelfTestMarker(ctx context.Context, binding domain.SelfTestBinding) (*domain.SelfTestMarker, error) {
	key, err := selfTestMarkerKey(binding)
	if err != nil || r == nil {
		return nil, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ready(ctx); err != nil {
		return nil, err
	}
	marker, _, err := r.loadSelfTestMarker(key, binding)
	if err != nil {
		return nil, err
	}
	if err := r.ready(ctx); err != nil {
		return nil, err
	}
	return marker, nil
}

func (r *Repository) beginSelfTestMarkerSettlement(ctx context.Context, binding domain.SelfTestBinding) error {
	return r.transitionSelfTestMarker(ctx, binding, false)
}

func (r *Repository) finishSelfTestMarker(ctx context.Context, binding domain.SelfTestBinding) error {
	return r.transitionSelfTestMarker(ctx, binding, true)
}

func (r *Repository) transitionSelfTestMarker(ctx context.Context, binding domain.SelfTestBinding, finish bool) error {
	key, err := selfTestMarkerKey(binding)
	if err != nil || r == nil {
		return unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return err
	}
	marker, previous, err := r.loadSelfTestMarker(key, binding)
	if err != nil {
		return err
	}
	if marker == nil {
		return failure("WORKSPACE_MUTATION_STATE_MISSING")
	}
	parentKey, err := selfTestKey(binding.Identity)
	if err != nil {
		return err
	}
	parent, _, err := r.loadSelfTest(parentKey, binding)
	if err != nil {
		return err
	}
	if parent == nil || (parent.Phase() != domain.Completed && parent.Phase() != domain.Failed) {
		return failure("WORKSPACE_MUTATION_STATE_MISSING")
	}
	var next *domain.SelfTestMarker
	if finish {
		next, err = marker.ConfirmSettlement(parent)
	} else {
		next, err = marker.BeginSettlement()
	}
	if err != nil {
		return failure("WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
	}
	raw, err := encodeSelfTestMarker(next)
	if err != nil {
		return err
	}
	if err = r.ready(ctx); err != nil {
		return err
	}
	if err = r.disk.replace(key, bytes.Clone(raw), bytes.Clone(previous)); err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return unknown()
	}
	observed, err := r.disk.read(key)
	if err != nil || !bytes.Equal(raw, observed) || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return unknown()
	}
	return nil
}

const selfTestMarkerVersion = 11
const selfTestMarkerKind = "workspace_owner_selftest_marker"

type selfTestMarkerRecord struct {
	Identity           ownerIdentity              `json:"identity"`
	WorkspaceID        string                     `json:"workspaceId"`
	ComputerGeneration uint64                     `json:"computerGeneration"`
	PlanVersion        uint8                      `json:"planVersion"`
	Phase              domain.SelfTestMarkerPhase `json:"phase"`
}
type selfTestMarkerEnvelope struct {
	Version uint8                `json:"schemaVersion"`
	Kind    string               `json:"kind"`
	Record  selfTestMarkerRecord `json:"record"`
}

func selfTestMarkerKey(b domain.SelfTestBinding) (string, error) {
	if !b.Valid() {
		return "", failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	i := b.Identity
	raw := `["owner-selftest-marker-v1",` + quoteJS(i.OperationID) + "," + quoteJS(i.OwnerID) + "," + quoteJS(i.ProfileID) + "," + quoteJS(i.ComputerID) + "]"
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:]) + ".json", nil
}

func encodeSelfTestMarker(marker *domain.SelfTestMarker) ([]byte, error) {
	if marker == nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	b := marker.Binding()
	if _, err := domain.RestoreSelfTestMarker(b, marker.Phase()); err != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	i := b.Identity
	r := selfTestMarkerRecord{Identity: ownerIdentity{Scope: i.Scope, OperationID: i.OperationID, OwnerID: i.OwnerID, ProfileID: i.ProfileID, ComputerID: i.ComputerID}, WorkspaceID: b.WorkspaceID, ComputerGeneration: b.ComputerGeneration, PlanVersion: b.Version, Phase: marker.Phase()}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(selfTestMarkerEnvelope{Version: selfTestMarkerVersion, Kind: selfTestMarkerKind, Record: r}) != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	raw, err := jsSeparators(buf.Bytes())
	if err != nil || len(raw) > maxRecordBytes {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	return raw, nil
}

func decodeSelfTestMarker(raw []byte) (*domain.SelfTestMarker, error) {
	corrupt := func() (*domain.SelfTestMarker, error) { return nil, failure("WORKSPACE_MUTATION_STATE_CORRUPT") }
	if len(raw) == 0 || len(raw) > maxRecordBytes || !utf8.Valid(raw) {
		return corrupt()
	}
	var e selfTestMarkerEnvelope
	if decodeStrict(raw, &e) != nil || e.Version != selfTestMarkerVersion || e.Kind != selfTestMarkerKind {
		return corrupt()
	}
	r, i := e.Record, e.Record.Identity
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: i.Scope, OperationID: i.OperationID, OwnerID: i.OwnerID, ProfileID: i.ProfileID, ComputerID: i.ComputerID}, WorkspaceID: r.WorkspaceID, ComputerGeneration: r.ComputerGeneration, Version: r.PlanVersion}
	marker, err := domain.RestoreSelfTestMarker(b, r.Phase)
	if err != nil {
		return corrupt()
	}
	canonical, err := encodeSelfTestMarker(marker)
	if err != nil || !bytes.Equal(raw, canonical) {
		return corrupt()
	}
	return marker, nil
}

// This predicate is used only after the complete inventory and record graph
// have been qualified. It never changes a marker or authorizes a replay.
func selfTestMarkerHasKnownTerminal(marker repo.SelfTestMarkerHistoryEntry, parents []repo.SelfTestHistoryEntry) bool {
	if marker.Phase == domain.SelfTestMarkerSettling {
		return false
	}
	for _, parent := range parents {
		if parent.Binding == marker.Binding && (parent.Phase == domain.Completed || parent.Phase == domain.Failed) {
			return true
		}
	}
	return false
}
