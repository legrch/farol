package mutation

import (
	"bytes"
	"context"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// PublishProcessTerminal shares the existing repository's storage, lock, fence
// and Close lifetime. It never admits, spawns, renews or repairs an operation.
// The returned digest acknowledges only a known durable complete final readback.
func (r *Repo) PublishProcessTerminal(ctx context.Context, result process.Completion) (string, error) {
	if !result.Valid() {
		return "", fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	result = result.Clone()
	raw, chunks, err := document.EncodeProcessTerminal(result)
	if err != nil {
		return "", err
	}
	reserved, err := document.EncodeProcess(result.Scope, result.Intent)
	if err != nil {
		return "", err
	}
	id := document.ProcessIdentity(result.Scope, result.Intent.OperationID)
	key, err := document.RecordKey(id)
	if err != nil {
		return "", err
	}
	if r == nil {
		return "", fault.Unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return "", err
	}
	owner := repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   result.Scope.Host.Client,
	}
	previous, err := r.disk.Read(key)
	if err != nil {
		return "", fault.Unavailable()
	}
	if previous == nil {
		if err = r.ready(ctx); err != nil {
			return "", err
		}
		return "", fault.NewFailure("WORKSPACE_MUTATION_STATE_MISSING")
	}
	if _, _, err = document.DecodeProcess(previous); err != nil {
		terminal, _, decodeErr := document.DecodeProcessTerminal(previous)
		if decodeErr != nil {
			return "", decodeErr
		}
		original, encodeErr := document.EncodeProcess(terminal.Scope, terminal.Intent)
		if encodeErr != nil || !bytes.Equal(original, reserved) {
			return "", fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
		}
		if !bytes.Equal(raw, previous) {
			return "", fault.NewFailure("WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
		}
		// An identical manifest alone is insufficient: all chunks must still
		// match. A failed confirmation cannot be upgraded by a later reload.
		if checked, readErr := r.readProcessTerminal(ctx, key, owner, previous); readErr != nil || checked == nil || r.ready(ctx) != nil {
			return r.processPublicationUnknown()
		}
		return digest.Of(raw), nil
	}
	if !bytes.Equal(previous, reserved) {
		return "", fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	if err = r.ready(ctx); err != nil {
		return "", err
	}
	for _, chunk := range chunks {
		// No EEXIST salvage, partial repair, deletion or second create. Once
		// any publication may have happened, every late failure fences r.
		if r.ready(ctx) != nil {
			return r.processPublicationUnknown()
		}
		if err = r.disk.Create(chunk.Key, bytes.Clone(chunk.Raw)); err != nil || ctx.Err() != nil || r.disk.Check() != nil {
			return r.processPublicationUnknown()
		}
		observed, readErr := r.disk.Read(chunk.Key)
		if readErr != nil || !bytes.Equal(observed, chunk.Raw) || ctx.Err() != nil || r.disk.Check() != nil {
			return r.processPublicationUnknown()
		}
	}
	if r.ready(ctx) != nil {
		return r.processPublicationUnknown()
	}
	if err = r.disk.Replace(key, bytes.Clone(raw), bytes.Clone(reserved)); err != nil || ctx.Err() != nil || r.disk.Check() != nil {
		return r.processPublicationUnknown()
	}
	observed, err := r.disk.Read(key)
	if err != nil || !bytes.Equal(raw, observed) || ctx.Err() != nil || r.disk.Check() != nil {
		return r.processPublicationUnknown()
	}
	if checked, readErr := r.readProcessTerminal(ctx, key, owner, observed); readErr != nil || checked == nil || r.ready(ctx) != nil {
		return r.processPublicationUnknown()
	}
	return digest.Of(raw), nil
}
func (r *Repo) processPublicationUnknown() (string, error) {
	r.fenced = true
	return "", fault.Unknown()
}

// Caller holds r.mu. Every read is bounded and guarded; corruption never means
// absence. A validated result held by another client answers as missing
// before any output read. This helper never clears the writer's sticky fence.
func (r *Repo) readProcessTerminal(ctx context.Context, key string, params repoport.LoadProcessTerminalParams, raw []byte) (*process.Completion, error) {
	v, e, err := document.DecodeProcessTerminal(raw)
	if err != nil {
		return nil, err
	}
	if document.ProcessIdentity(v.Scope, v.Intent.OperationID) != params.Identity {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	if v.Scope.Host.Client != params.Client {
		return nil, nil
	}
	for _, stream := range []struct {
		name string
		data []byte
		list []document.ProcessOutputDigest
	}{{"stdout", v.Observation.Stdout, e.Record.Stdout}, {"stderr", v.Observation.Stderr, e.Record.Stderr}} {
		for _, d := range stream.list {
			if err = r.ready(ctx); err != nil {
				return nil, err
			}
			raw, readErr := r.disk.Read(document.ProcessOutputKey(key, stream.name, d))
			if readErr != nil {
				return nil, fault.Unavailable()
			}
			data, decodeErr := document.DecodeProcessOutput(raw, key, stream.name, d)
			if decodeErr != nil {
				return nil, decodeErr
			}
			copy(stream.data[d.Offset:d.Offset+uint64(d.Bytes)], data)
		}
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	return v, nil
}

// LoadProcessOutput reads the chosen chunks of the result published with this
// digest, one slice each. It is for a caller that holds the published facts and
// the digest of every chunk, which prove what it returns: it writes nothing and
// confirms no publication, so a writer fenced by an unrelated uncertain write
// still answers, and the fence stays. A cold read is LoadProcessTerminal.
func (r *Repo) LoadProcessOutput(ctx context.Context, p repoport.LoadProcessOutputParams) ([][]byte, error) {
	if p.Identity.Scope != mutation.ScopeConnector {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	key, err := document.RecordKey(p.Identity)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fault.Unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.readable(ctx); err != nil {
		return nil, err
	}
	raw, err := r.disk.Read(key)
	if err != nil {
		return nil, fault.Unavailable()
	}
	if digest.Of(raw) != p.Digest {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	out := make([][]byte, len(p.Chunks))
	for i, c := range p.Chunks {
		if err = r.readable(ctx); err != nil {
			return nil, err
		}
		d := document.ProcessOutputDigest{
			Offset: c.Offset,
			Bytes:  c.Bytes,
			SHA256: hex.EncodeToString(c.SHA256[:]),
		}
		stored, readErr := r.disk.Read(document.ProcessOutputKey(key, c.Stream, d))
		if readErr != nil {
			return nil, fault.Unavailable()
		}
		if out[i], err = document.DecodeProcessOutput(stored, key, c.Stream, d); err != nil {
			return nil, err
		}
	}
	if err = r.readable(ctx); err != nil {
		return nil, err
	}
	return out, nil
}
