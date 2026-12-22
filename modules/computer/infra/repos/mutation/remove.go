package mutation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/modules/computer/domain/mutation"
)

type ScratchFileCleanupAdmission = repo.ScratchFileCleanupAdmission

var _ repo.ScratchFileCleanupRepository = (*Repository)(nil)

// fileCleanupParents is called under the same exclusive writer lock as cleanup IO.
// Neither the supplied binding nor the presence of a name proves ownership.
func (r *Repository) fileCleanupParents(binding domain.ScratchFileInventory) error {
	if err := r.cleanupParent(binding.Creation); err != nil {
		return err
	}
	key, err := recordKey(binding.Mutation.Identity)
	if err != nil {
		return err
	}
	file, _, err := r.load(key, binding.Mutation.Identity)
	if err != nil {
		return err
	}
	parentKey, err := recordKey(binding.Creation.Creation.Identity)
	if err != nil {
		return err
	}
	parent, _, err := r.load(parentKey, binding.Creation.Creation.Identity)
	if err != nil {
		return err
	}
	witness, err := domain.NewScratchFileInventory(parent, file, binding.File)
	if err != nil || witness == nil || *witness != binding {
		return failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return nil
}

func (r *Repository) loadScratchFileCleanup(key string, binding domain.ScratchFileInventory) (*domain.ScratchFileCleanupState, []byte, error) {
	raw, err := r.disk.read(key)
	if err != nil {
		return nil, nil, unavailable()
	}
	if raw == nil {
		return nil, nil, nil
	}
	state, err := decodeScratchFileCleanup(raw)
	if err != nil {
		return nil, nil, err
	}
	if state.Inventory() != binding {
		return nil, nil, failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return state, raw, nil
}

// AdmitScratchFileCleanup admits one derived key for a completed original, never
// treating existing Prepared/UNKNOWN as authority to execute again.
func (r *Repository) AdmitScratchFileCleanup(ctx context.Context, state *domain.ScratchFileCleanupState) (ScratchFileCleanupAdmission, error) {
	var out ScratchFileCleanupAdmission
	raw, err := encodeScratchFileCleanup(state)
	if err != nil {
		return out, err
	}
	if state.Phase() != domain.Prepared {
		return out, failure("WORKSPACE_MUTATION_ADMISSION_NOT_PREPARED")
	}
	binding := state.Inventory()
	key, err := scratchCleanupKey(binding.Creation.Creation.Identity)
	if err != nil || r == nil {
		return out, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	if err = r.fileCleanupParents(binding); err != nil {
		return out, err
	}
	existing, _, err := r.loadScratchFileCleanup(key, binding)
	if err != nil {
		return out, err
	}
	if existing != nil {
		if err = r.ready(ctx); err != nil {
			return out, err
		}
		if err = r.fileCleanupParents(binding); err != nil {
			return out, err
		}
		return ScratchFileCleanupAdmission{Status: repo.MutationExisting, Record: existing}, nil
	}
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	err = r.disk.create(key, bytes.Clone(raw))
	if errors.Is(err, errExists) {
		existing, _, err = r.loadScratchFileCleanup(key, binding)
		if err == nil && existing != nil && ctx.Err() == nil && r.disk.check() == nil && r.fileCleanupParents(binding) == nil {
			return ScratchFileCleanupAdmission{Status: repo.MutationExisting, Record: existing}, nil
		}
		r.fenced = true
		return out, unknown()
	}
	if err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	observed, observedRaw, err := r.loadScratchFileCleanup(key, binding)
	if err != nil || observed == nil || !bytes.Equal(observedRaw, raw) || ctx.Err() != nil || r.disk.check() != nil || r.fileCleanupParents(binding) != nil {
		r.fenced = true
		return out, unknown()
	}
	return ScratchFileCleanupAdmission{Status: repo.MutationAdmitted, Record: observed}, nil
}

// LoadScratchFileCleanup is observation only; it never dispatches or repairs work.
func (r *Repository) LoadScratchFileCleanup(ctx context.Context, binding domain.ScratchFileInventory) (*domain.ScratchFileCleanupState, error) {
	key, err := scratchCleanupKey(binding.Creation.Creation.Identity)
	if err != nil || !binding.Valid() || r == nil {
		return nil, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	if err = r.fileCleanupParents(binding); err != nil {
		return nil, err
	}
	state, _, err := r.loadScratchFileCleanup(key, binding)
	if err != nil {
		return nil, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	if err = r.fileCleanupParents(binding); err != nil {
		return nil, err
	}
	return state, nil
}

// SaveScratchFileCleanup performs one exact prepared-to-terminal publication. A
// failed replace or readback fences the original writer, never a retry.
func (r *Repository) SaveScratchFileCleanup(ctx context.Context, state *domain.ScratchFileCleanupState) error {
	raw, err := encodeScratchFileCleanup(state)
	if err != nil {
		return err
	}
	binding := state.Inventory()
	key, err := scratchCleanupKey(binding.Creation.Creation.Identity)
	if err != nil || r == nil {
		return unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return err
	}
	if err = r.fileCleanupParents(binding); err != nil {
		return err
	}
	existing, previous, err := r.loadScratchFileCleanup(key, binding)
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
	if err != nil || !bytes.Equal(raw, observed) || ctx.Err() != nil || r.disk.check() != nil || r.fileCleanupParents(binding) != nil {
		r.fenced = true
		return unknown()
	}
	return nil
}

// This envelope is evidence, not an authorization to remove a file. Admission
// must re-read both originals under the repository's exclusive writer lock.
const scratchFileCleanupVersion = 9
const scratchFileCleanupKind = "workspace_owner_selftest_file_cleanup"

type scratchFileCleanupRecord struct {
	Creation  json.RawMessage  `json:"creation"`
	Mutation  json.RawMessage  `json:"mutation"`
	Directory scratchDirectory `json:"directory"`
	File      scratchDirectory `json:"file"`
	SHA256    string           `json:"sha256"`
	Phase     domain.Phase     `json:"phase"`
	Failure   *scratchOutcome  `json:"failure"`
}

type scratchFileCleanupEnvelope struct {
	Version uint8                    `json:"schemaVersion"`
	Kind    string                   `json:"kind"`
	Record  scratchFileCleanupRecord `json:"record"`
}

func encodeScratchFileCleanup(state *domain.ScratchFileCleanupState) ([]byte, error) {
	if state == nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	i := state.Inventory()
	if _, err := domain.RestoreScratchFileCleanup(i, state.Phase(), state.Failure()); err != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	creation, err := domain.NewPrepared(i.Creation.Creation)
	if err != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	file, err := domain.NewPrepared(i.Mutation)
	if err != nil {
		return nil, failure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	creationRaw, err := encode(creation)
	if err != nil {
		return nil, err
	}
	fileRaw, err := encode(file)
	if err != nil {
		return nil, err
	}
	r := scratchFileCleanupRecord{Creation: bytes.TrimSpace(creationRaw), Mutation: bytes.TrimSpace(fileRaw), Directory: scratchDir(i.Creation.Directory), File: scratchDir(i.File), SHA256: i.SHA256, Phase: state.Phase()}
	if f := state.Failure(); f != nil {
		r.Failure = &scratchOutcome{Code: f.Code, Source: f.Source}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(scratchFileCleanupEnvelope{Version: scratchFileCleanupVersion, Kind: scratchFileCleanupKind, Record: r}) != nil {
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

func decodeScratchFileCleanup(raw []byte) (*domain.ScratchFileCleanupState, error) {
	corrupt := func() (*domain.ScratchFileCleanupState, error) {
		return nil, failure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	if len(raw) == 0 || len(raw) > maxRecordBytes || !utf8.Valid(raw) {
		return corrupt()
	}
	var e scratchFileCleanupEnvelope
	if decodeStrict(raw, &e) != nil || e.Version != scratchFileCleanupVersion || e.Kind != scratchFileCleanupKind {
		return corrupt()
	}
	creation, err := decode(append(bytes.Clone(e.Record.Creation), '\n'))
	if err != nil || creation == nil || creation.Phase() != domain.Prepared {
		return corrupt()
	}
	file, err := decode(append(bytes.Clone(e.Record.Mutation), '\n'))
	if err != nil || file == nil || file.Phase() != domain.Prepared {
		return corrupt()
	}
	var f *domain.Failure
	if o := e.Record.Failure; o != nil {
		if o.Receipt != nil || o.Directory != nil {
			return corrupt()
		}
		f = &domain.Failure{Code: o.Code, Source: o.Source}
	}
	i := domain.ScratchFileInventory{Creation: domain.ScratchCleanupBinding{Creation: creation.Binding(), Directory: e.Record.Directory.domain()}, Mutation: file.Binding(), File: e.Record.File.domain(), SHA256: e.Record.SHA256}
	state, err := domain.RestoreScratchFileCleanup(i, e.Record.Phase, f)
	if err != nil {
		return corrupt()
	}
	canonical, err := encodeScratchFileCleanup(state)
	if err != nil || !bytes.Equal(canonical, raw) {
		return corrupt()
	}
	return state, nil
}
