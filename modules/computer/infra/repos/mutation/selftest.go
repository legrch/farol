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

var _ repo.SelfTestRepository = (*Repository)(nil)

func (r *Repository) loadSelfTest(key string, binding domain.SelfTestBinding) (*domain.SelfTestState, []byte, error) {
	raw, err := r.disk.read(key)
	if err != nil {
		return nil, nil, unavailable()
	}
	if raw == nil {
		return nil, nil, nil
	}
	state, err := decodeSelfTest(raw)
	if err != nil {
		return nil, nil, err
	}
	if state.Binding() != binding {
		return nil, nil, failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return state, raw, nil
}

func (r *Repository) AdmitSelfTest(ctx context.Context, state *domain.SelfTestState) (repo.SelfTestAdmission, error) {
	var out repo.SelfTestAdmission
	raw, err := encodeSelfTest(state)
	if err != nil {
		return out, err
	}
	if state.Phase() != domain.Prepared {
		return out, failure("WORKSPACE_MUTATION_ADMISSION_NOT_PREPARED")
	}
	binding := state.Binding()
	key, err := selfTestKey(binding.Identity)
	if err != nil || r == nil {
		return out, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	existing, _, err := r.loadSelfTest(key, binding)
	if err != nil {
		return out, err
	}
	if existing != nil {
		if err = r.ready(ctx); err != nil {
			return out, err
		}
		return repo.SelfTestAdmission{Status: repo.MutationExisting, Record: existing}, nil
	}
	if binding.Version >= 2 {
		markerKey, err := selfTestMarkerKey(binding)
		if err != nil {
			return out, err
		}
		marker, _, err := r.loadSelfTestMarker(markerKey, binding)
		if err != nil {
			return out, err
		}
		if marker == nil || marker.Phase() != domain.SelfTestMarkerSelected {
			return out, failure("COMPUTER_SELFTEST_MARKER_REQUIRED")
		}
		markers := make([]repo.SelfTestMarkerHistoryEntry, 0)
		var stats selfTestInventoryStats
		history, err := r.listSelfTestInventoryLocked(ctx, binding.Identity.OwnerID, binding.Identity.ProfileID, binding.Identity.ComputerID, &markers, &stats)
		if err != nil {
			return out, err
		}
		if len(history) >= maxSelfTestHistory || len(stats.names) >= maxSelfTestInventory || stats.bytes+len(raw) > maxSelfTestInventoryBytes {
			return out, failure("COMPUTER_SELFTEST_HISTORY_FULL")
		}
		for _, other := range markers {
			if other.Binding.WorkspaceID == binding.WorkspaceID && other.Binding != binding && !selfTestMarkerHasKnownTerminal(other, history) {
				return out, failure("COMPUTER_SELFTEST_UNRESOLVED")
			}
		}
		for _, other := range history {
			if other.Binding.WorkspaceID == binding.WorkspaceID && (other.Phase == domain.Prepared || other.Phase == domain.OutcomeUnknown) {
				return out, failure("COMPUTER_SELFTEST_UNRESOLVED")
			}
		}
	}
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	err = r.disk.create(key, bytes.Clone(raw))
	if errors.Is(err, errExists) {
		existing, _, err = r.loadSelfTest(key, binding)
		if err == nil && existing != nil && ctx.Err() == nil && r.disk.check() == nil {
			return repo.SelfTestAdmission{Status: repo.MutationExisting, Record: existing}, nil
		}
		r.fenced = true
		return out, unknown()
	}
	if err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	observed, observedRaw, err := r.loadSelfTest(key, binding)
	if err != nil || observed == nil || !bytes.Equal(observedRaw, raw) || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	return repo.SelfTestAdmission{Status: repo.MutationAdmitted, Record: observed}, nil
}

func (r *Repository) LoadSelfTest(ctx context.Context, binding domain.SelfTestBinding) (*domain.SelfTestState, error) {
	key, err := selfTestKey(binding.Identity)
	if err != nil || !binding.Valid() || r == nil {
		return nil, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	state, _, err := r.loadSelfTest(key, binding)
	if err != nil {
		return nil, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	return state, nil
}

// One terminal save only; lost publication fences this writer and must never
// cause another save or execution of the original attempt.
func (r *Repository) SaveSelfTest(ctx context.Context, state *domain.SelfTestState) error {
	raw, err := encodeSelfTest(state)
	if err != nil {
		return err
	}
	binding := state.Binding()
	key, err := selfTestKey(binding.Identity)
	if err != nil || r == nil {
		return unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return err
	}
	existing, previous, err := r.loadSelfTest(key, binding)
	if err != nil {
		return err
	}
	if existing == nil {
		return failure("WORKSPACE_MUTATION_STATE_MISSING")
	}
	if _, err = existing.Apply(*state); err != nil {
		return failure("WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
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

const selfTestVersion = 10
const selfTestKind = "workspace_owner_selftest_run"

type selfTestStepRecord struct {
	Name              string `json:"name"`
	Status            string `json:"status"`
	Code              string `json:"code"`
	Operation         string `json:"operation"`
	Handle            string `json:"handle"`
	CancelOperation   string `json:"cancelOperation"`
	DescendantCleanup string `json:"descendantCleanup"`
}
type selfTestResultRecord struct {
	Status string               `json:"status"`
	Steps  []selfTestStepRecord `json:"steps"`
}
type selfTestRecord struct {
	Identity           ownerIdentity         `json:"identity"`
	WorkspaceID        string                `json:"workspaceId"`
	ComputerGeneration uint64                `json:"computerGeneration"`
	PlanVersion        uint8                 `json:"planVersion"`
	Phase              domain.Phase          `json:"phase"`
	Result             *selfTestResultRecord `json:"result"`
}
type selfTestEnvelope struct {
	Version uint8          `json:"schemaVersion"`
	Kind    string         `json:"kind"`
	Record  selfTestRecord `json:"record"`
}

func selfTestKey(id domain.Identity) (string, error) {
	if !domain.ValidIdentity(id) || id.Scope != domain.ScopeOwnerSettings || !domain.ScratchLeaf(domain.ScratchPath(id.OperationID)) {
		return "", failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	raw := `["owner-selftest-run-v1",` + quoteJS(id.OperationID) + "," + quoteJS(id.OwnerID) + "," + quoteJS(id.ProfileID) + "," + quoteJS(id.ComputerID) + "]"
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:]) + ".json", nil
}

func encodeSelfTest(s *domain.SelfTestState) ([]byte, error) {
	if s == nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	b, result := s.Binding(), s.Result()
	if _, err := domain.RestoreSelfTest(b, s.Phase(), result); err != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	i := b.Identity
	r := selfTestRecord{Identity: ownerIdentity{Scope: i.Scope, OperationID: i.OperationID, OwnerID: i.OwnerID, ProfileID: i.ProfileID, ComputerID: i.ComputerID}, WorkspaceID: b.WorkspaceID, ComputerGeneration: b.ComputerGeneration, PlanVersion: b.Version, Phase: s.Phase()}
	if result != nil {
		r.Result = &selfTestResultRecord{Status: result.Status, Steps: make([]selfTestStepRecord, 0, len(result.Steps))}
		for _, step := range result.Steps {
			r.Result.Steps = append(r.Result.Steps, selfTestStepRecord{Name: step.Name, Status: step.Status, Code: step.Code, Operation: step.Operation, Handle: step.Handle, CancelOperation: step.CancelOperation, DescendantCleanup: step.DescendantCleanup})
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(selfTestEnvelope{Version: selfTestVersion, Kind: selfTestKind, Record: r}) != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	raw, err := jsSeparators(buf.Bytes())
	if err != nil {
		return nil, err
	}
	if len(raw) > maxRecordBytes {
		return nil, failure("WORKSPACE_MUTATION_STATE_OVERSIZED")
	}
	return raw, nil
}

func decodeSelfTest(raw []byte) (*domain.SelfTestState, error) {
	corrupt := func() (*domain.SelfTestState, error) { return nil, failure("WORKSPACE_MUTATION_STATE_CORRUPT") }
	if len(raw) == 0 || len(raw) > maxRecordBytes || !utf8.Valid(raw) {
		return corrupt()
	}
	var e selfTestEnvelope
	if decodeStrict(raw, &e) != nil || e.Version != selfTestVersion || e.Kind != selfTestKind {
		return corrupt()
	}
	r, i := e.Record, e.Record.Identity
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: i.Scope, OperationID: i.OperationID, OwnerID: i.OwnerID, ProfileID: i.ProfileID, ComputerID: i.ComputerID}, WorkspaceID: r.WorkspaceID, ComputerGeneration: r.ComputerGeneration, Version: r.PlanVersion}
	var result *domain.SelfTestResult
	if r.Result != nil {
		if r.Result.Steps == nil {
			return corrupt()
		}
		result = &domain.SelfTestResult{Status: r.Result.Status, Steps: make([]domain.SelfTestStep, 0, len(r.Result.Steps))}
		for _, step := range r.Result.Steps {
			result.Steps = append(result.Steps, domain.SelfTestStep{Name: step.Name, Status: step.Status, Code: step.Code, Operation: step.Operation, Handle: step.Handle, CancelOperation: step.CancelOperation, DescendantCleanup: step.DescendantCleanup})
		}
	}
	s, err := domain.RestoreSelfTest(b, r.Phase, result)
	if err != nil {
		return corrupt()
	}
	canonical, err := encodeSelfTest(s)
	if err != nil || !bytes.Equal(canonical, raw) {
		return corrupt()
	}
	return s, nil
}
