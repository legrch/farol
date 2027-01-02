package mutation

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var errProcessSafetyUnconfirmed = errors.New("FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED")

// FreshHistory is what a fresh start learns from retained processes before any
// method is exposed: whether an earlier write may still be running. A start that
// is not fresh inspects nothing. An unreadable history refuses the start.
func (r *Repo) FreshHistory(ctx context.Context, fresh bool, selection SettledSelection) (bool, error) {
	if !fresh {
		return false, nil
	}
	return r.freshHistory(ctx, selection)
}

// UnsettledWrites names each write that the last inspection found still unsettled
// by the key of its record, which stays the same for the life of the record, and
// tells when it was recorded.
func (r *Repo) UnsettledWrites() map[string]time.Time {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unsettled
}

// historyQualifier is the one qualifier of retained process history. Historical
// uncertainty is an observation, never permission to replay or proof of cleanup:
// fresh startup holds the old core and MCP owner locks. It takes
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
	claims          map[string]processOutputPart
	chunks          map[string]processOutputPart
	// reservations are the processes that have no terminal result.
	reservations map[string]bool
}

// processOutputPart is one output chunk as a terminal names it (claims) or as
// the chunk record describes itself (chunks). The two must agree exactly.
type processOutputPart struct {
	parent string
	stream string
	digest processOutputDigest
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
	if !mutation.Identifier(selection.OwnerID, 160) || !mutation.Identifier(selection.ProfileID, 160) || !mutation.Identifier(selection.ComputerID, 160) {
		return nil, preservedRefusal()
	}
	return &historyQualifier{
		ctx:          ctx,
		selection:    selection,
		seen:         map[string]bool{},
		claims:       map[string]processOutputPart{},
		chunks:       map[string]processOutputPart{},
		reservations: map[string]bool{},
	}, nil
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
	var identity mutation.Identity
	var retiredKey string
	keep := func() error { return nil }
	// Each decoder below requires the exact canonical line, so the version and
	// kind the line starts with choose it and nothing is parsed twice.
	switch version, kind := declared(raw); {
	case version == 2 && kind == "workspace_owner_mutation", version == 3 && kind == "workspace_connector_mutation":
		state, err := decode(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
		identity = state.Binding().Identity
	case retired(version, kind):
		var err error
		identity, retiredKey, _, err = decodeRetired(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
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
				claims = append(claims, processOutputClaim{processOutputKey(key, stream.name, chunk), processOutputPart{
					parent: key,
					stream: stream.name,
					digest: chunk,
				}})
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
		d := processOutputDigest{
			Offset: r.Offset,
			Bytes:  uint32(len(r.Data)),
			SHA256: r.SHA256,
		}
		if _, err := decodeProcessOutput(raw, r.Parent, r.Stream, d); err != nil {
			return nil, preservedRefusal()
		}
		part := processOutputPart{
			parent: r.Parent,
			stream: r.Stream,
			digest: d,
		}
		return func() error { q.chunk(key, part); return nil }, nil
	default:
		return nil, preservedRefusal()
	}
	want, err := recordKey(identity)
	if retiredKey != "" {
		want = retiredKey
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

// finish runs the checks that span records and reports whether any retained
// write-capable process is still unsettled.
func (q *historyQualifier) finish() (bool, error) {
	if q.ctx.Err() != nil {
		return false, unavailable()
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

func preservedRefusal() error {
	return failure("COMPUTER_MUTATION_STORE_NOT_PRESERVED")
}
