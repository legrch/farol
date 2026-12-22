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

type ScratchCleanupAdmission = repo.ScratchCleanupAdmission

var _ repo.ScratchCleanupRepository = (*Repository)(nil)

// cleanupParent is called under the same exclusive writer lock as cleanup IO.
// Neither the supplied binding nor the presence of a name proves ownership.
func (r *Repository) cleanupParent(binding domain.ScratchCleanupBinding) error {
	id := binding.Creation.Identity
	key, err := recordKey(id)
	if err != nil {
		return err
	}
	parent, _, err := r.load(key, id)
	if err != nil {
		return err
	}
	if parent == nil || parent.Phase() != domain.Completed || parent.Binding() != binding.Creation || parent.Receipt() == nil || parent.Receipt().Operation != domain.ScratchKind || parent.Receipt().Directory != binding.Directory {
		return failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return nil
}

func (r *Repository) loadScratchCleanup(key string, binding domain.ScratchCleanupBinding) (*domain.ScratchCleanupState, []byte, error) {
	raw, err := r.disk.read(key)
	if err != nil {
		return nil, nil, unavailable()
	}
	if raw == nil {
		return nil, nil, nil
	}
	state, err := decodeScratchCleanup(raw)
	if err != nil {
		return nil, nil, err
	}
	if state.Binding() != binding {
		return nil, nil, failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return state, raw, nil
}

// AdmitScratchCleanup admits one derived key for a completed original, never
// treating existing Prepared/UNKNOWN as authority to execute again.
func (r *Repository) AdmitScratchCleanup(ctx context.Context, state *domain.ScratchCleanupState) (ScratchCleanupAdmission, error) {
	var out ScratchCleanupAdmission
	raw, err := encodeScratchCleanup(state)
	if err != nil {
		return out, err
	}
	if state.Phase() != domain.Prepared {
		return out, failure("WORKSPACE_MUTATION_ADMISSION_NOT_PREPARED")
	}
	binding := state.Binding()
	key, err := scratchCleanupKey(binding.Creation.Identity)
	if err != nil || r == nil {
		return out, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	if err = r.cleanupParent(binding); err != nil {
		return out, err
	}
	existing, _, err := r.loadScratchCleanup(key, binding)
	if err != nil {
		return out, err
	}
	if existing != nil {
		if err = r.ready(ctx); err != nil {
			return out, err
		}
		if err = r.cleanupParent(binding); err != nil {
			return out, err
		}
		return ScratchCleanupAdmission{Status: repo.MutationExisting, Record: existing}, nil
	}
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	err = r.disk.create(key, bytes.Clone(raw))
	if errors.Is(err, errExists) {
		existing, _, err = r.loadScratchCleanup(key, binding)
		if err == nil && existing != nil && ctx.Err() == nil && r.disk.check() == nil && r.cleanupParent(binding) == nil {
			return ScratchCleanupAdmission{Status: repo.MutationExisting, Record: existing}, nil
		}
		r.fenced = true
		return out, unknown()
	}
	if err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	observed, observedRaw, err := r.loadScratchCleanup(key, binding)
	if err != nil || observed == nil || !bytes.Equal(observedRaw, raw) || ctx.Err() != nil || r.disk.check() != nil || r.cleanupParent(binding) != nil {
		r.fenced = true
		return out, unknown()
	}
	return ScratchCleanupAdmission{Status: repo.MutationAdmitted, Record: observed}, nil
}

// LoadScratchCleanup is observation only; it never dispatches or repairs work.
func (r *Repository) LoadScratchCleanup(ctx context.Context, binding domain.ScratchCleanupBinding) (*domain.ScratchCleanupState, error) {
	key, err := scratchCleanupKey(binding.Creation.Identity)
	if err != nil || !binding.Valid() || r == nil {
		return nil, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	if err = r.cleanupParent(binding); err != nil {
		return nil, err
	}
	state, _, err := r.loadScratchCleanup(key, binding)
	if err != nil {
		return nil, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	if err = r.cleanupParent(binding); err != nil {
		return nil, err
	}
	return state, nil
}

// SaveScratchCleanup performs one exact prepared-to-terminal publication. A
// failed replace or readback fences the original writer, never a retry.
func (r *Repository) SaveScratchCleanup(ctx context.Context, state *domain.ScratchCleanupState) error {
	raw, err := encodeScratchCleanup(state)
	if err != nil {
		return err
	}
	binding := state.Binding()
	key, err := scratchCleanupKey(binding.Creation.Identity)
	if err != nil || r == nil {
		return unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return err
	}
	if err = r.cleanupParent(binding); err != nil {
		return err
	}
	existing, previous, err := r.loadScratchCleanup(key, binding)
	if err != nil {
		return err
	}
	if existing == nil {
		return failure("WORKSPACE_MUTATION_STATE_MISSING")
	}
	if _, err = existing.Apply(*state); err != nil {
		return failure("WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
	}
	if bytes.Equal(raw, previous) {
		return r.ready(ctx)
	}
	if err = r.ready(ctx); err != nil {
		return err
	}
	if err = r.disk.replace(key, bytes.Clone(raw), bytes.Clone(previous)); err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return unknown()
	}
	observed, err := r.disk.read(key)
	if err != nil || !bytes.Equal(raw, observed) || ctx.Err() != nil || r.disk.check() != nil || r.cleanupParent(binding) != nil {
		r.fenced = true
		return unknown()
	}
	return nil
}

// Separate envelope leaves all existing mutation and process bytes unchanged.
// Repository admission must still compare the original durable creation under
// its exclusive lock; decoding this record never grants deletion authority.
const scratchCleanupVersion = 8
const scratchCleanupKind = "workspace_owner_selftest_cleanup"

type scratchCleanupRecord struct {
	Identity           ownerIdentity    `json:"creationIdentity"`
	ComputerGeneration uint64           `json:"computerGeneration"`
	WorkspaceID        string           `json:"workspaceId"`
	RelativePath       string           `json:"relativePath"`
	RequestDigest      string           `json:"creationDigest"`
	Scratch            scratchSpec      `json:"scratch"`
	Directory          scratchDirectory `json:"directory"`
	Phase              domain.Phase     `json:"phase"`
	Failure            *scratchOutcome  `json:"failure"`
}
type scratchCleanupEnvelope struct {
	Version uint8                `json:"schemaVersion"`
	Kind    string               `json:"kind"`
	Record  scratchCleanupRecord `json:"record"`
}

func encodeScratchCleanup(state *domain.ScratchCleanupState) ([]byte, error) {
	if state == nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	b := state.Binding()
	if _, err := domain.RestoreScratchCleanup(b, state.Phase(), state.Failure()); err != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	c, i, s := b.Creation, b.Creation.Identity, b.Creation.Scratch
	r := scratchCleanupRecord{Identity: ownerIdentity{Scope: i.Scope, OperationID: i.OperationID, OwnerID: i.OwnerID, ProfileID: i.ProfileID, ComputerID: i.ComputerID}, ComputerGeneration: c.ComputerGeneration, WorkspaceID: c.WorkspaceID, RelativePath: c.RelativePath, RequestDigest: c.RequestDigest, Scratch: scratchSpec{RunID: s.RunID, Root: s.Root, RootIdentity: scratchDir(s.RootIdentity), Leaf: s.Leaf, ExpectedInventory: []string{}}, Directory: scratchDir(b.Directory), Phase: state.Phase()}
	if f := state.Failure(); f != nil {
		r.Failure = &scratchOutcome{Code: f.Code, Source: f.Source}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(scratchCleanupEnvelope{Version: scratchCleanupVersion, Kind: scratchCleanupKind, Record: r}) != nil {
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

func decodeScratchCleanup(raw []byte) (*domain.ScratchCleanupState, error) {
	corrupt := func() (*domain.ScratchCleanupState, error) { return nil, failure("WORKSPACE_MUTATION_STATE_CORRUPT") }
	if len(raw) == 0 || len(raw) > maxRecordBytes || !utf8.Valid(raw) {
		return corrupt()
	}
	var e scratchCleanupEnvelope
	if decodeStrict(raw, &e) != nil || e.Version != scratchCleanupVersion || e.Kind != scratchCleanupKind {
		return corrupt()
	}
	r, i, s := e.Record, e.Record.Identity, e.Record.Scratch
	if s.ExpectedInventory == nil || len(s.ExpectedInventory) != 0 || i.Scope != domain.ScopeOwnerSettings {
		return corrupt()
	}
	creation := domain.Binding{Identity: domain.Identity{Scope: i.Scope, OperationID: i.OperationID, OwnerID: i.OwnerID, ProfileID: i.ProfileID, ComputerID: i.ComputerID}, ComputerGeneration: r.ComputerGeneration, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath, RequestDigest: r.RequestDigest, Scratch: domain.ScratchBinding{RunID: s.RunID, Root: s.Root, RootIdentity: s.RootIdentity.domain(), Leaf: s.Leaf, ExpectedInventory: domain.EmptyScratchInventory}}
	var f *domain.Failure
	if r.Failure != nil {
		if r.Failure.Receipt != nil || r.Failure.Directory != nil {
			return corrupt()
		}
		f = &domain.Failure{Code: r.Failure.Code, Source: r.Failure.Source}
	}
	state, err := domain.RestoreScratchCleanup(domain.ScratchCleanupBinding{Creation: creation, Directory: r.Directory.domain()}, r.Phase, f)
	if err != nil {
		return corrupt()
	}
	canonical, err := encodeScratchCleanup(state)
	if err != nil || !bytes.Equal(canonical, raw) {
		return corrupt()
	}
	return state, nil
}

// scratchCleanupKey has a disjoint hash namespace and is selected solely by
// the original creation identity. It is correlation, not cleanup authority.
func scratchCleanupKey(id domain.Identity) (string, error) {
	if !domain.ValidIdentity(id) || id.Scope != domain.ScopeOwnerSettings || !domain.ScratchLeaf(domain.ScratchPath(id.OperationID)) {
		return "", failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	raw := `["owner-selftest-cleanup-v1",` + quoteJS(id.OperationID) + "," + quoteJS(id.OwnerID) + "," + quoteJS(id.ProfileID) + "," + quoteJS(id.ComputerID) + "]"
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:]) + ".json", nil
}
