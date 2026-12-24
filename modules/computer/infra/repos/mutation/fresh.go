package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	domain "github.com/legrch/farol/modules/computer/domain/mutation"
)

var errProcessSafetyUnconfirmed = errors.New("FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED")

// FreshHistory is what a fresh start learns from retained processes before any
// method is exposed: whether an earlier write may still be running. A start that
// is not fresh inspects nothing. An unreadable history refuses the start.
func (r *Repository) FreshHistory(ctx context.Context, fresh bool, selection SettledSelection) (bool, error) {
	if !fresh {
		return false, nil
	}
	if err := r.setAsideStages(ctx); err != nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, settledRefusal(), err)
	}
	unknown, err := r.InspectFreshProcesses(ctx, selection)
	if err != nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, err)
	}
	return unknown, nil
}

// UnsettledWrites names each write that the last inspection found still unsettled
// by the key of its record, which stays the same for the life of the record, and
// tells when it was recorded.
func (r *Repository) UnsettledWrites() map[string]time.Time {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unsettled
}

// Historical process uncertainty is an observation, never permission to replay
// or proof of cleanup. Fresh startup holds the old core and MCP owner locks.
func qualifyFreshProcessHistory(entries []settledBytes, selection SettledSelection) (bool, error) {
	return qualifyProcessHistoryBounded(entries, selection, len(entries))
}

func qualifyProcessHistoryBounded(entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	return qualifyProcessHistoryBoundedContext(context.Background(), entries, selection, limit)
}

func qualifyProcessHistoryBoundedContext(ctx context.Context, entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, unavailable()
	}
	if len(entries) > limit {
		return false, preservedRefusal()
	}
	q, err := newHistoryQualifier(ctx, selection)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if err := q.add(entry.key, entry.raw); err != nil {
			return false, err
		}
	}
	return q.finish()
}

// historyQualifier is the one qualifier of retained process history. It takes
// records one at a time and keeps only what a later cross-record check needs: a
// decoded parent or child, a terminal identity and the description of each
// output chunk. It never keeps record bytes, so memory follows the number of
// records and not their size. Whatever order the records arrive in, finish
// reaches the verdict that one pass over all of them would reach.
type historyQualifier struct {
	ctx                 context.Context
	selection           SettledSelection
	unsettledWrites     []string
	seen                map[string]bool
	parents             map[string]domain.Identity
	scratchParents      map[string]*domain.State
	cleanupChildren     map[string]*domain.ScratchCleanupState
	fileCleanupChildren map[string]*domain.ScratchFileCleanupState
	mutationParents     map[string]*domain.State
	selfTestParents     map[string]*domain.SelfTestState
	selfTestMarkers     map[string]*domain.SelfTestMarker
	claims              map[string]processOutputPart
	chunks              map[string]processOutputPart
	// reservations are the processes that have no terminal result.
	reservations map[string]bool
}

// processOutputPart is one output chunk as a terminal names it (claims) or as
// the chunk record describes itself (chunks). The two must agree exactly.
type processOutputPart struct {
	parent, stream string
	digest         processOutputDigest
}

func newHistoryQualifier(ctx context.Context, selection SettledSelection) (*historyQualifier, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, unavailable()
	}
	if !domain.Identifier(selection.OwnerID, 160) || !domain.Identifier(selection.ProfileID, 160) || !domain.Identifier(selection.ComputerID, 160) {
		return nil, preservedRefusal()
	}
	return &historyQualifier{
		ctx:                 ctx,
		selection:           selection,
		seen:                map[string]bool{},
		parents:             map[string]domain.Identity{},
		scratchParents:      map[string]*domain.State{},
		cleanupChildren:     map[string]*domain.ScratchCleanupState{},
		fileCleanupChildren: map[string]*domain.ScratchFileCleanupState{},
		mutationParents:     map[string]*domain.State{},
		selfTestParents:     map[string]*domain.SelfTestState{},
		selfTestMarkers:     map[string]*domain.SelfTestMarker{},
		claims:              map[string]processOutputPart{},
		chunks:              map[string]processOutputPart{},
		reservations:        map[string]bool{},
	}, nil
}

// add qualifies one record on its own. Checks that need another record wait
// for finish.
func (q *historyQualifier) add(key string, raw []byte) error {
	if q.ctx.Err() != nil {
		return unavailable()
	}
	if q.seen[key] {
		return preservedRefusal()
	}
	q.seen[key] = true
	var header struct {
		Version uint8           `json:"schemaVersion"`
		Kind    string          `json:"kind"`
		Record  json.RawMessage `json:"record"`
	}
	if decodeStrict(raw, &header) != nil {
		return preservedRefusal()
	}
	var identity domain.Identity
	var cleanupKey string
	switch {
	case header.Version == 2 && header.Kind == "workspace_owner_mutation", header.Version == 3 && header.Kind == "workspace_connector_mutation", header.Version == scratchVersion && header.Kind == scratchKind:
		state, err := decode(raw)
		if err != nil {
			return preservedRefusal()
		}
		identity = state.Binding().Identity
		q.mutationParents[key] = state
		if header.Version == scratchVersion && header.Kind == scratchKind {
			q.scratchParents[key] = state
		}
	case header.Version == scratchCleanupVersion && header.Kind == scratchCleanupKind:
		state, err := decodeScratchCleanup(raw)
		if err != nil || state == nil {
			return preservedRefusal()
		}
		identity = state.Binding().Creation.Identity
		cleanupKey, err = scratchCleanupKey(identity)
		if err != nil {
			return preservedRefusal()
		}
		q.cleanupChildren[key] = state
	case header.Version == scratchFileCleanupVersion && header.Kind == scratchFileCleanupKind:
		state, err := decodeScratchFileCleanup(raw)
		if err != nil || state == nil {
			return preservedRefusal()
		}
		identity = state.Inventory().Creation.Creation.Identity
		cleanupKey, err = scratchCleanupKey(identity)
		if err != nil {
			return preservedRefusal()
		}
		q.fileCleanupChildren[key] = state
	case header.Version == selfTestVersion && header.Kind == selfTestKind:
		state, err := decodeSelfTest(raw)
		if err != nil || state == nil {
			return preservedRefusal()
		}
		identity = state.Binding().Identity
		q.selfTestParents[key] = state
		cleanupKey, err = selfTestKey(identity)
		if err != nil {
			return preservedRefusal()
		}
	case header.Version == selfTestMarkerVersion && header.Kind == selfTestMarkerKind:
		marker, err := decodeSelfTestMarker(raw)
		if err != nil || marker == nil {
			return preservedRefusal()
		}
		identity = marker.Binding().Identity
		cleanupKey, err = selfTestMarkerKey(marker.Binding())
		if err != nil {
			return preservedRefusal()
		}
		q.selfTestMarkers[key] = marker
	case header.Version == 4 && header.Kind == "workspace_connector_process":
		scope, intent, err := decodeProcess(raw)
		if err != nil {
			return preservedRefusal()
		}
		identity = processIdentity(scope, intent.OperationID)
		q.reservations[key] = true
		if intent.Seal.Write {
			q.unsettledWrites = append(q.unsettledWrites, key)
		}
	case (header.Version == 5 || header.Version == 6) && header.Kind == "workspace_connector_process_terminal":
		result, terminal, err := decodeProcessTerminal(raw)
		if err != nil || result == nil {
			return preservedRefusal()
		}
		identity = processIdentity(result.Scope, result.Intent.OperationID)
		q.parents[key] = identity
		if result.Intent.Seal.Write && !processTerminalGroupConfirmed(result) {
			q.unsettledWrites = append(q.unsettledWrites, key)
		}
		// Name every chunk this terminal publishes. A chunk may be named once.
		for _, stream := range []struct {
			name   string
			chunks []processOutputDigest
		}{{"stdout", terminal.Record.Stdout}, {"stderr", terminal.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				if q.ctx.Err() != nil {
					return unavailable()
				}
				chunkKey := processOutputKey(key, stream.name, chunk)
				if _, named := q.claims[chunkKey]; named {
					return preservedRefusal()
				}
				q.claims[chunkKey] = processOutputPart{parent: key, stream: stream.name, digest: chunk}
			}
		}
	case header.Version == 5 && header.Kind == "workspace_connector_process_output":
		// A chunk is validated against its own description here, and finish binds
		// that description to the terminal that names it.
		var envelope processOutputEnvelope
		if decodeStrict(raw, &envelope) != nil {
			return preservedRefusal()
		}
		r := envelope.Record
		d := processOutputDigest{Offset: r.Offset, Bytes: uint32(len(r.Data)), SHA256: r.SHA256}
		if _, err := decodeProcessOutput(raw, r.Parent, r.Stream, d); err != nil {
			return preservedRefusal()
		}
		q.chunks[key] = processOutputPart{parent: r.Parent, stream: r.Stream, digest: d}
		return nil
	default:
		return preservedRefusal()
	}
	want, err := recordKey(identity)
	if cleanupKey != "" {
		want = cleanupKey
	}
	if err != nil || want != key || identity.OwnerID != q.selection.OwnerID || identity.ProfileID != q.selection.ProfileID || identity.ComputerID != q.selection.ComputerID {
		return preservedRefusal()
	}
	return nil
}

// finish runs the checks that span records and reports whether any retained
// write-capable process is still unsettled.
func (q *historyQualifier) finish() (bool, error) {
	if q.ctx.Err() != nil {
		return false, unavailable()
	}
	for _, marker := range q.selfTestMarkers {
		if q.ctx.Err() != nil {
			return false, unavailable()
		}
		key, err := selfTestKey(marker.Binding().Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		parent := q.selfTestParents[key]
		if parent != nil && parent.Binding() != marker.Binding() {
			return false, preservedRefusal()
		}
		if marker.Phase() == domain.SelfTestMarkerSelected {
			continue
		}
		if parent == nil || parent.Binding() != marker.Binding() || (parent.Phase() != domain.Completed && parent.Phase() != domain.Failed) {
			return false, preservedRefusal()
		}
	}
	for _, cleanup := range q.cleanupChildren {
		if q.ctx.Err() != nil {
			return false, unavailable()
		}
		binding := cleanup.Binding()
		parentKey, err := recordKey(binding.Creation.Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		parent := q.scratchParents[parentKey]
		if parent == nil || parent.Phase() != domain.Completed || parent.Binding() != binding.Creation || parent.Receipt() == nil || parent.Receipt().Operation != domain.ScratchKind || parent.Receipt().Directory != binding.Directory {
			return false, preservedRefusal()
		}
	}
	for _, cleanup := range q.fileCleanupChildren {
		if q.ctx.Err() != nil {
			return false, unavailable()
		}
		inventory := cleanup.Inventory()
		parentKey, err := recordKey(inventory.Creation.Creation.Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		fileKey, err := recordKey(inventory.Mutation.Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		witness, err := domain.NewScratchFileInventory(q.scratchParents[parentKey], q.mutationParents[fileKey], inventory.File)
		if err != nil || witness == nil || *witness != inventory {
			return false, preservedRefusal()
		}
	}
	// Every named chunk describes itself exactly as its terminal names it. A
	// chunk no terminal names is admitted only under its own key below a process
	// that is still a reservation: an engine killed while it saved an output
	// leaves those, the operation stays unknown and nothing reads them as a
	// result. Every other orphan and partial publication refuses.
	for key, claim := range q.claims {
		if q.ctx.Err() != nil {
			return false, unavailable()
		}
		if q.chunks[key] != claim {
			return false, preservedRefusal()
		}
	}
	for key, chunk := range q.chunks {
		if q.ctx.Err() != nil {
			return false, unavailable()
		}
		if _, named := q.claims[key]; !named {
			if !q.reservations[chunk.parent] || processOutputKey(chunk.parent, chunk.stream, chunk.digest) != key {
				return false, preservedRefusal()
			}
		} else if _, ok := q.parents[chunk.parent]; !ok {
			return false, preservedRefusal()
		}
	}
	if q.ctx.Err() != nil {
		return false, unavailable()
	}
	return len(q.unsettledWrites) != 0, nil
}
