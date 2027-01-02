// Package history judges what the retained records of earlier runs say. It is
// given one record at a time and reads no disk.
package history

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

// HistoryQualifier is the one qualifier of retained process history. Historical
// uncertainty is an observation, never permission to replay or proof of cleanup:
// fresh startup holds the old core and MCP owner locks. It takes
// records one at a time and keeps only what a later cross-record check needs:
// the unfinished processes, the parents and children that are checked against
// each other, and the output chunks and names that have not met yet. Record
// bytes are never kept, and an ordinary settled write leaves only its key.
// Whatever order the records arrive in, finish reaches the verdict that one pass
// over all of them would reach.
type HistoryQualifier struct {
	ctx             context.Context
	selection       disk.SettledSelection
	UnsettledWrites []string `json:"-"`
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
	digest document.ProcessOutputDigest
}

// processOutputClaim is a chunk a terminal names, under the key it must have.
type processOutputClaim struct {
	key  string
	part processOutputPart
}

func NewHistoryQualifier(ctx context.Context, selection disk.SettledSelection) (*HistoryQualifier, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, fault.Unavailable()
	}
	if !mutation.Identifier(selection.OwnerID, 160) || !mutation.Identifier(selection.ProfileID, 160) || !mutation.Identifier(selection.ComputerID, 160) {
		return nil, preservedRefusal()
	}
	return &HistoryQualifier{
		ctx:          ctx,
		selection:    selection,
		seen:         map[string]bool{},
		claims:       map[string]processOutputPart{},
		chunks:       map[string]processOutputPart{},
		reservations: map[string]bool{},
	}, nil
}

// Read decodes and checks one record on its own and returns what is left to
// count. It changes nothing, so several records are read at once.
func (q *HistoryQualifier) Read(key string, raw []byte) disk.RecordStep {
	keep, err := q.decoded(key, raw)
	return func() error {
		if q.ctx.Err() != nil {
			return fault.Unavailable()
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
func (q *HistoryQualifier) decoded(key string, raw []byte) (func() error, error) {
	if q.ctx.Err() != nil {
		return nil, fault.Unavailable()
	}
	var identity mutation.Identity
	var retiredKey string
	keep := func() error { return nil }
	// Each decoder below requires the exact canonical line, so the version and
	// kind the line starts with choose it and nothing is parsed twice.
	switch version, kind := document.Declared(raw); {
	case version == 2 && kind == "workspace_owner_mutation", version == 3 && kind == "workspace_connector_mutation":
		state, err := document.Decode(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
		identity = state.Binding().Identity
	case document.Retired(version, kind):
		var err error
		identity, retiredKey, _, err = document.DecodeRetired(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
	case version == 4 && kind == "workspace_connector_process":
		scope, intent, err := document.DecodeProcess(raw)
		if err != nil {
			return nil, preservedRefusal()
		}
		identity = document.ProcessIdentity(scope, intent.OperationID)
		write := intent.Seal.Write
		keep = func() error {
			q.reservations[key] = true
			if write {
				q.UnsettledWrites = append(q.UnsettledWrites, key)
			}
			return nil
		}
	case (version == 5 || version == 6) && kind == "workspace_connector_process_terminal":
		result, terminal, err := document.DecodeProcessTerminal(raw)
		if err != nil || result == nil {
			return nil, preservedRefusal()
		}
		identity = document.ProcessIdentity(result.Scope, result.Intent.OperationID)
		unsettled := result.Intent.Seal.Write && !processTerminalGroupConfirmed(result)
		// Name every chunk this terminal publishes.
		var claims []processOutputClaim
		for _, stream := range []struct {
			name   string
			chunks []document.ProcessOutputDigest
		}{{"stdout", terminal.Record.Stdout}, {"stderr", terminal.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				claims = append(claims, processOutputClaim{document.ProcessOutputKey(key, stream.name, chunk), processOutputPart{
					parent: key,
					stream: stream.name,
					digest: chunk,
				}})
			}
		}
		keep = func() error {
			if unsettled {
				q.UnsettledWrites = append(q.UnsettledWrites, key)
			}
			return q.claim(claims)
		}
	case version == 5 && kind == "workspace_connector_process_output":
		// A chunk is validated against its own description here, and finish binds
		// that description to the terminal that names it.
		var envelope document.ProcessOutputEnvelope
		if document.DecodeStrict(raw, &envelope) != nil {
			return nil, preservedRefusal()
		}
		r := envelope.Record
		d := document.ProcessOutputDigest{
			Offset: r.Offset,
			Bytes:  uint32(len(r.Data)),
			SHA256: r.SHA256,
		}
		if _, err := document.DecodeProcessOutput(raw, r.Parent, r.Stream, d); err != nil {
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
	want, err := document.RecordKey(identity)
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
func (q *HistoryQualifier) claim(claims []processOutputClaim) error {
	for _, c := range claims {
		if q.ctx.Err() != nil {
			return fault.Unavailable()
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
func (q *HistoryQualifier) chunk(key string, part processOutputPart) {
	if claim, named := q.claims[key]; named && claim == part {
		delete(q.claims, key)
		return
	}
	q.chunks[key] = part
}

// Finish runs the checks that span records and reports whether any retained
// write-capable process is still unsettled.
func (q *HistoryQualifier) Finish() (bool, error) {
	if q.ctx.Err() != nil {
		return false, fault.Unavailable()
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
			return false, fault.Unavailable()
		}
		if !q.reservations[chunk.parent] || document.ProcessOutputKey(chunk.parent, chunk.stream, chunk.digest) != key {
			return false, preservedRefusal()
		}
	}
	if q.ctx.Err() != nil {
		return false, fault.Unavailable()
	}
	return len(q.UnsettledWrites) != 0, nil
}

func preservedRefusal() error {
	return fault.NewFailure("COMPUTER_MUTATION_STORE_NOT_PRESERVED")
}

// A valid stored exit remains separate from the positive owned-group witness.
func processTerminalGroupConfirmed(result *process.Completion) bool {
	return result != nil && result.Observation.GroupCleanup == process.CleanupConfirmed
}
