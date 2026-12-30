package mutation

import (
	"context"
	"errors"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var errProcessSafetyUnconfirmed = errors.New("FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED")

// FreshHistory is what a fresh start learns from retained processes before any
// method is exposed: whether an earlier write may still be running. A start that
// is not fresh inspects nothing. An unreadable history refuses the start.
func (r *Repository) FreshHistory(ctx context.Context, fresh bool, selection SettledSelection) (bool, error) {
	if !fresh {
		return false, nil
	}
	return r.freshHistory(ctx, selection)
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
	q.fetch = func(key string) ([]byte, error) {
		for _, entry := range entries {
			if entry.key == key {
				return entry.raw, nil
			}
		}
		return nil, unavailable()
	}
	for _, entry := range entries {
		if err := q.add(entry.key, entry.raw); err != nil {
			return false, err
		}
	}
	return q.finish()
}

// historyQualifier is the one qualifier of retained process history. It takes
// records one at a time and keeps only what a later cross-record check needs:
// the unfinished processes, the parents and children that are checked against
// each other, and the output chunks and names that have not met yet. Record
// bytes are never kept, and an ordinary settled write leaves only its key.
// Whatever order the records arrive in, finish reaches the verdict that one pass
// over all of them would reach.
type historyQualifier struct {
	ctx             context.Context
	selection       SettledSelection
	unsettledWrites []string
	seen            map[string]bool
	// fetch reads the record under a key again, for the few that a later one
	// asks for.
	fetch               func(key string) ([]byte, error)
	scratchParents      map[string]*domain.State
	cleanupChildren     map[string]*domain.ScratchCleanupState
	fileCleanupChildren map[string]*domain.ScratchFileCleanupState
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

// processOutputClaim is a chunk a terminal names, under the key it must have.
type processOutputClaim struct {
	key  string
	part processOutputPart
}

// recordStep counts one decoded record. Steps run one at a time.
type recordStep func() error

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
		scratchParents:      map[string]*domain.State{},
		cleanupChildren:     map[string]*domain.ScratchCleanupState{},
		fileCleanupChildren: map[string]*domain.ScratchFileCleanupState{},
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
	return q.read(key, raw)()
}

// read decodes and checks one record on its own and returns what is left to
// count. It changes nothing, so several records are read at once.
func (q *historyQualifier) read(key string, raw []byte) recordStep {
	keep, err := q.decoded(key, raw)
	return func() error {
		if q.ctx.Err() != nil {
			return unavailable()
		}
		if q.seen[key] {
			return preservedRefusal()
		}
		q.seen[key] = true
		if err != nil {
			return err
		}
		return keep()
	}
}

// decoded is the part of read that needs only the record.
func (q *historyQualifier) decoded(key string, raw []byte) (func() error, error) {
	if q.ctx.Err() != nil {
		return nil, unavailable()
	}
	var identity domain.Identity
	var cleanupKey string
	keep := func() error { return nil }
	// Each decoder below requires the exact canonical line, so the version and
	// kind the line starts with choose it and nothing is parsed twice.
	switch version, kind := declared(raw); {
	case version == 2 && kind == "workspace_owner_mutation", version == 3 && kind == "workspace_connector_mutation", version == scratchVersion && kind == scratchKind:
		state, err := decode(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
		identity = state.Binding().Identity
		if version == scratchVersion && kind == scratchKind {
			keep = func() error { q.scratchParents[key] = state; return nil }
		}
	case version == scratchCleanupVersion && kind == scratchCleanupKind:
		state, err := decodeScratchCleanup(raw)
		if err != nil || state == nil {
			return nil, preservedRefusal()
		}
		identity = state.Binding().Creation.Identity
		cleanupKey, err = scratchCleanupKey(identity)
		if err != nil {
			return nil, preservedRefusal()
		}
		keep = func() error { q.cleanupChildren[key] = state; return nil }
	case version == scratchFileCleanupVersion && kind == scratchFileCleanupKind:
		state, err := decodeScratchFileCleanup(raw)
		if err != nil || state == nil {
			return nil, preservedRefusal()
		}
		identity = state.Inventory().Creation.Creation.Identity
		cleanupKey, err = scratchCleanupKey(identity)
		if err != nil {
			return nil, preservedRefusal()
		}
		keep = func() error { q.fileCleanupChildren[key] = state; return nil }
	case version == selfTestVersion && kind == selfTestKind:
		state, err := decodeSelfTest(raw)
		if err != nil || state == nil {
			return nil, preservedRefusal()
		}
		identity = state.Binding().Identity
		cleanupKey, err = selfTestKey(identity)
		if err != nil {
			return nil, preservedRefusal()
		}
		keep = func() error { q.selfTestParents[key] = state; return nil }
	case version == selfTestMarkerVersion && kind == selfTestMarkerKind:
		marker, err := decodeSelfTestMarker(raw)
		if err != nil || marker == nil {
			return nil, preservedRefusal()
		}
		identity = marker.Binding().Identity
		cleanupKey, err = selfTestMarkerKey(marker.Binding())
		if err != nil {
			return nil, preservedRefusal()
		}
		keep = func() error { q.selfTestMarkers[key] = marker; return nil }
	case version == 4 && kind == "workspace_connector_process":
		scope, intent, err := decodeProcess(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
		identity = processIdentity(scope, intent.OperationID)
		write := intent.Seal.Write
		keep = func() error {
			q.reservations[key] = true
			if write {
				q.unsettledWrites = append(q.unsettledWrites, key)
			}
			return nil
		}
	case (version == 5 || version == 6) && kind == "workspace_connector_process_terminal":
		result, terminal, err := decodeProcessTerminal(raw)
		if err != nil || result == nil {
			return nil, preservedRefusal()
		}
		identity = processIdentity(result.Scope, result.Intent.OperationID)
		unsettled := result.Intent.Seal.Write && !processTerminalGroupConfirmed(result)
		// Name every chunk this terminal publishes.
		var claims []processOutputClaim
		for _, stream := range []struct {
			name   string
			chunks []processOutputDigest
		}{{"stdout", terminal.Record.Stdout}, {"stderr", terminal.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				claims = append(claims, processOutputClaim{processOutputKey(key, stream.name, chunk), processOutputPart{parent: key, stream: stream.name, digest: chunk}})
			}
		}
		keep = func() error {
			if unsettled {
				q.unsettledWrites = append(q.unsettledWrites, key)
			}
			return q.claim(claims)
		}
	case version == 5 && kind == "workspace_connector_process_output":
		// A chunk is validated against its own description here, and finish binds
		// that description to the terminal that names it.
		var envelope processOutputEnvelope
		if decodeStrict(raw, &envelope) != nil {
			return nil, preservedRefusal()
		}
		r := envelope.Record
		d := processOutputDigest{Offset: r.Offset, Bytes: uint32(len(r.Data)), SHA256: r.SHA256}
		if _, err := decodeProcessOutput(raw, r.Parent, r.Stream, d); err != nil {
			return nil, preservedRefusal()
		}
		part := processOutputPart{parent: r.Parent, stream: r.Stream, digest: d}
		return func() error { q.chunk(key, part); return nil }, nil
	default:
		return nil, preservedRefusal()
	}
	want, err := recordKey(identity)
	if cleanupKey != "" {
		want = cleanupKey
	}
	if err != nil || want != key || identity.OwnerID != q.selection.OwnerID || identity.ProfileID != q.selection.ProfileID || identity.ComputerID != q.selection.ComputerID {
		return nil, preservedRefusal()
	}
	return keep, nil
}

// claim takes the chunks one terminal names. A chunk may be named once; a named
// chunk that is already here and agrees needs nothing more.
func (q *historyQualifier) claim(claims []processOutputClaim) error {
	for _, c := range claims {
		if q.ctx.Err() != nil {
			return unavailable()
		}
		if _, named := q.claims[c.key]; named {
			return preservedRefusal()
		}
		q.claims[c.key] = c.part
	}
	for _, c := range claims {
		if q.chunks[c.key] == c.part {
			delete(q.chunks, c.key)
			delete(q.claims, c.key)
		}
	}
	return nil
}

// chunk takes one output chunk. One that agrees with its name needs nothing
// more.
func (q *historyQualifier) chunk(key string, part processOutputPart) {
	if claim, named := q.claims[key]; named && claim == part {
		delete(q.claims, key)
		return
	}
	q.chunks[key] = part
}

// written is the workspace write retained under key, nil when there is none.
func (q *historyQualifier) written(key string) (*domain.State, error) {
	if !q.seen[key] {
		return nil, nil
	}
	if q.fetch == nil {
		return nil, unavailable()
	}
	raw, err := q.fetch(key)
	if err != nil {
		return nil, err
	}
	state, err := decode(raw)
	if err != nil {
		return nil, nil
	}
	return state, nil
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
		file, err := q.written(fileKey)
		if err != nil {
			return false, err
		}
		witness, err := domain.NewScratchFileInventory(q.scratchParents[parentKey], file, inventory.File)
		if err != nil || witness == nil || *witness != inventory {
			return false, preservedRefusal()
		}
	}
	// A terminal and each chunk it names have met and left both sets, so a name
	// still here has no chunk, or one that differs.
	if len(q.claims) != 0 {
		return false, preservedRefusal()
	}
	// A chunk no terminal names is admitted only under its own key below a
	// process that is still a reservation: an engine killed while it saved an
	// output leaves those, the operation stays unknown and nothing reads them as
	// a result. Every other orphan and partial publication refuses.
	for key, chunk := range q.chunks {
		if q.ctx.Err() != nil {
			return false, unavailable()
		}
		if !q.reservations[chunk.parent] || processOutputKey(chunk.parent, chunk.stream, chunk.digest) != key {
			return false, preservedRefusal()
		}
	}
	if q.ctx.Err() != nil {
		return false, unavailable()
	}
	return len(q.unsettledWrites) != 0, nil
}

// maxPreservedRecords bounds the inventory of the staging baseline; a fresh start streams past it.
const maxPreservedRecords = 128

func preservedRefusal() error { return failure("COMPUTER_MUTATION_STORE_NOT_PRESERVED") }
