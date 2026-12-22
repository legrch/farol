package checkpoint

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
	"github.com/legrch/farol/modules/chat/domain/owner"
	opaque "github.com/legrch/farol/pkg/kernel/domain/id"
)

const MaxOperations = 1024
const MaxPreparedBytes = 16 * 1024 * 1024

type Dependencies struct {
	Gate      owner.Gate
	Source    client.CheckpointSource
	Digests   client.IntentDigester
	Estimator budget.Estimator
	Codec     capability.CheckpointCodec
	Store     CheckpointStore // optional; nil permits portable selection only
	Summary   Summarizer      // optional; never selected automatically
}
type Service struct {
	deps          Dependencies
	operations    map[string]*Prepared
	ids           map[string]bool
	preparedBytes int
}
type Prepared struct {
	owner                               *Service
	id, operation                       string
	policy                              budget.Policy
	window                              budget.Window
	summaryStarted, publishing, unknown bool
	publication                         *Publication
	publishFailure                      error
}

func New(d Dependencies) (*Service, error) {
	if d.Gate == nil || d.Source == nil || d.Digests == nil || d.Estimator == nil || d.Codec == nil {
		return nil, domaincheckpoint.Invalid
	}
	return &Service{deps: d, operations: map[string]*Prepared{}, ids: map[string]bool{}}, nil
}
func cloneWindow(w budget.Window) budget.Window {
	w.Events = append([]budget.Event{}, w.Events...)
	w.Unresolved = append([]budget.UnknownReference{}, w.Unresolved...)
	if w.Summary != nil {
		copy := *w.Summary
		w.Summary = &copy
	}
	return w
}
func reference(source budget.Source, d client.IntentDigester) (budget.SourceRef, error) {
	raw, err := budget.CanonicalSource(source)
	if err != nil {
		return budget.SourceRef{}, err
	}
	if len(raw) > budget.MaxSourceBytes {
		return budget.SourceRef{}, budget.SourceLimit
	}
	digest, err := d.Digest(raw)
	if err != nil || !budget.Digest(digest) {
		return budget.SourceRef{}, domaincheckpoint.Invalid
	}
	first, last := source.Events[0], source.Events[len(source.Events)-1]
	return budget.SourceRef{Binding: source.Binding, Revision: source.Revision, FirstSequence: first.Sequence, LastSequence: last.Sequence, FirstEventID: first.ID, LastEventID: last.ID, SHA256: digest}, nil
}

// PrepareCommand names the owner-issued identities of one selection.
type PrepareCommand struct {
	Binding                   budget.Binding
	CheckpointID, OperationID string
	Policy                    budget.Policy
}

// PrepareResult holds the retained plan; only its own service accepts it.
type PrepareResult struct{ Prepared *Prepared }

// Prepare performs no summary, provider dispatch or storage effect. Source
// reads and current checks run outside the service gate. IDs come from the owner.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	b, id, operation, p := cmd.Binding, cmd.CheckpointID, cmd.OperationID, cmd.Policy
	if s == nil || ctx == nil || ctx.Err() != nil || !b.Valid() || !opaque.Valid(id) || !opaque.Valid(operation) || !p.Valid() {
		return nil, domaincheckpoint.Invalid
	}
	// Reserve bounded operation identity before external IO. A failed preparation
	// keeps its identity reserved; it cannot be reused with changed intent.
	s.deps.Gate.Lock()
	if _, exists := s.operations[operation]; exists || s.ids[id] {
		s.deps.Gate.Unlock()
		return nil, domaincheckpoint.Conflict
	}
	if len(s.operations) >= MaxOperations {
		s.deps.Gate.Unlock()
		return nil, domaincheckpoint.Capacity
	}
	s.operations[operation] = nil
	s.ids[id] = true
	s.deps.Gate.Unlock()
	// Restart cannot silently redispatch an original operation. The accepted
	// store must preserve durable admission/UNKNOWN intent and prove absence.
	if s.deps.Store != nil {
		existing, err := s.deps.Store.Observe(ctx, id, operation)
		if err != nil || ctx.Err() != nil {
			return nil, domaincheckpoint.Unavailable
		}
		if existing != nil {
			return nil, domaincheckpoint.Conflict
		}
	}
	source, err := s.deps.Source.Read(ctx, b)
	if err != nil {
		return nil, domaincheckpoint.Unavailable
	}
	if ctx.Err() != nil || source.Binding != b {
		return nil, budget.Stale
	}
	if len(source.Events) > budget.MaxEvents {
		return nil, budget.SourceLimit
	}
	source.Events = append([]budget.Event{}, source.Events...)
	ref, err := reference(source, s.deps.Digests)
	if err != nil {
		return nil, err
	}
	if s.deps.Source.Check(ctx, ref) != nil || ctx.Err() != nil {
		return nil, budget.Stale
	}
	w, err := budget.Select(source, ref, p, s.deps.Estimator)
	if err != nil {
		return nil, err
	}
	if s.deps.Source.Check(ctx, ref) != nil || ctx.Err() != nil {
		return nil, budget.Stale
	}
	prepared := &Prepared{owner: s, id: id, operation: operation, policy: p, window: w}
	size := s.deps.Codec.WindowSize(w)
	s.deps.Gate.Lock()
	if size > MaxCheckpointBytes || size > MaxPreparedBytes-s.preparedBytes {
		s.deps.Gate.Unlock()
		return nil, domaincheckpoint.Capacity
	}
	s.preparedBytes += size
	s.operations[operation] = prepared
	s.deps.Gate.Unlock()
	return &PrepareResult{Prepared: prepared}, nil
}
func (s *Service) capture(p *Prepared) (budget.Window, error) {
	if p == nil || p.owner != s || s.operations[p.operation] != p {
		return budget.Window{}, domaincheckpoint.Invalid
	}
	return cloneWindow(p.window), nil
}

// WindowQuery names one retained plan.
type WindowQuery struct{ Prepared *Prepared }

type WindowResult struct{ Window budget.Window }

// Window exposes an independent value. Editing it cannot change a publish plan.
func (s *Service) Window(ctx context.Context, query WindowQuery) (*WindowResult, error) {
	p := query.Prepared
	if s == nil || ctx == nil || ctx.Err() != nil {
		return nil, domaincheckpoint.Invalid
	}
	s.deps.Gate.Lock()
	w, err := s.capture(p)
	s.deps.Gate.Unlock()
	if err != nil {
		return nil, err
	}
	if s.deps.Source.Check(ctx, w.Source) != nil || ctx.Err() != nil {
		return nil, budget.Stale
	}
	return &WindowResult{Window: w}, nil
}

// AddSummaryCommand asks for one summary of a retained plan.
type AddSummaryCommand struct {
	Prepared      *Prepared
	PromptVersion string
}

type AddSummaryResult struct{}

// AddSummary is optional and one-shot per original operation, including errors.
// Safe original context remains available after invalid/interrupted summaries.
func (s *Service) AddSummary(ctx context.Context, cmd AddSummaryCommand) (*AddSummaryResult, error) {
	p, version := cmd.Prepared, cmd.PromptVersion
	if s == nil || ctx == nil || ctx.Err() != nil || !opaque.Valid(version) || s.deps.Summary == nil {
		return nil, domaincheckpoint.Invalid
	}
	s.deps.Gate.Lock()
	w, err := s.capture(p)
	if err == nil && (p.summaryStarted || p.publishing || p.unknown || p.publication != nil || p.publishFailure != nil) {
		err = domaincheckpoint.Conflict
	}
	if err == nil {
		p.summaryStarted = true
	}
	s.deps.Gate.Unlock()
	if err != nil {
		return nil, err
	}
	if s.deps.Source.Check(ctx, w.Source) != nil || ctx.Err() != nil {
		return nil, budget.Stale
	}
	summary, err := s.deps.Summary.Summarize(ctx, SummaryInput{p.id, p.operation, w.Source, version, append([]budget.Event{}, w.Events...)})
	if err != nil || summary == nil {
		return nil, domaincheckpoint.SummaryFailed
	}
	returnedSummary := *summary
	if ctx.Err() != nil || s.deps.Source.Check(ctx, w.Source) != nil {
		return nil, budget.Stale
	}
	if returnedSummary.PromptVersion != version {
		return nil, domaincheckpoint.SummaryFailed
	}
	next, err := budget.WithSummary(w, returnedSummary, p.policy, s.deps.Estimator)
	if err != nil {
		return nil, err
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if p.publishing || p.unknown || p.publication != nil || p.publishFailure != nil {
		return nil, domaincheckpoint.Conflict
	}
	after := s.deps.Codec.WindowSize(next)
	delta := after - s.deps.Codec.WindowSize(p.window)
	if after > MaxCheckpointBytes || delta > MaxPreparedBytes-s.preparedBytes {
		return nil, domaincheckpoint.Capacity
	}
	s.preparedBytes += delta
	p.window = next
	return &AddSummaryResult{}, nil
}

// PublishCommand names the retained plan to publish.
type PublishCommand struct{ Prepared *Prepared }

type PublishResult struct{ Publication Publication }

// Publish calls the accepted storage owner once. Errors, nil/mismatched receipts
// or loss of the current source after IO retain UNKNOWN, never a retry or ACK.
func (s *Service) Publish(ctx context.Context, cmd PublishCommand) (*PublishResult, error) {
	p := cmd.Prepared
	if s == nil || ctx == nil || ctx.Err() != nil || s.deps.Store == nil {
		return nil, domaincheckpoint.Invalid
	}
	s.deps.Gate.Lock()
	w, err := s.capture(p)
	if err == nil && p.unknown {
		err = domaincheckpoint.PublicationUnknown
	}
	if err == nil && p.publishFailure != nil {
		err = p.publishFailure
	}
	if err == nil && p.publishing {
		err = domaincheckpoint.Conflict
	}
	if err == nil && p.publication != nil {
		copy := *p.publication
		s.deps.Gate.Unlock()
		if s.deps.Source.Check(ctx, w.Source) != nil || ctx.Err() != nil {
			return nil, budget.Stale
		}
		return &PublishResult{Publication: copy}, nil
	}
	if err == nil {
		p.publishing = true
	}
	s.deps.Gate.Unlock()
	if err != nil {
		return nil, err
	}
	if s.deps.Source.Check(ctx, w.Source) != nil || ctx.Err() != nil {
		s.deps.Gate.Lock()
		p.publishing = false
		s.deps.Gate.Unlock()
		return nil, budget.Stale
	}
	checkpoint := budget.Checkpoint{Version: 1, ID: p.id, OperationID: p.operation, Window: w}
	raw, err := s.deps.Codec.Encode(checkpoint)
	if err != nil || len(raw) > MaxCheckpointBytes {
		return nil, s.notPublished(p, domaincheckpoint.Invalid)
	}
	digest, err := s.deps.Digests.Digest(raw)
	if err != nil || !budget.Digest(digest) {
		return nil, s.notPublished(p, domaincheckpoint.Invalid)
	}
	receipt, err := s.deps.Store.Publish(ctx, Intent{checkpoint, w.Source, digest})
	if errors.Is(err, domaincheckpoint.PublishRefused) && receipt == nil {
		return nil, s.notPublished(p, domaincheckpoint.PublishRefused)
	}
	if err != nil || receipt == nil {
		return nil, s.uncertain(p)
	}
	// Snapshot adapter-owned data BEFORE calling any external current check.
	retained := *receipt
	if retained != (Publication{p.id, p.operation, digest, w.Source}) || ctx.Err() != nil || s.deps.Source.Check(ctx, w.Source) != nil {
		return nil, s.uncertain(p)
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	p.publication = &retained
	p.publishing = false
	return &PublishResult{Publication: retained}, nil
}
func (s *Service) notPublished(p *Prepared, err error) error {
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	p.publishFailure = err
	p.publishing = false
	return err
}
func (s *Service) uncertain(p *Prepared) error {
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	p.unknown = true
	p.publishing = false
	return domaincheckpoint.PublicationUnknown
}

// RecoverQuery names one published operation and the policy to recompute with.
type RecoverQuery struct {
	Binding                   budget.Binding
	CheckpointID, OperationID string
	Policy                    budget.Policy
}

type RecoverResult struct{ Window budget.Window }

// Recover observes only. It verifies the stored digest, reloads original source,
// and recomputes the selected window. It cannot republish or restore authority.
func (s *Service) Recover(ctx context.Context, query RecoverQuery) (*RecoverResult, error) {
	b, id, operation, p := query.Binding, query.CheckpointID, query.OperationID, query.Policy
	if s == nil || ctx == nil || ctx.Err() != nil || s.deps.Store == nil || !b.Valid() || !opaque.Valid(id) || !opaque.Valid(operation) || !p.Valid() {
		return nil, domaincheckpoint.Invalid
	}
	saved, err := s.deps.Store.Observe(ctx, id, operation)
	if err != nil || saved == nil {
		return nil, domaincheckpoint.Unavailable
	}
	if !opaque.Valid(saved.Checkpoint.ID) || !opaque.Valid(saved.Checkpoint.OperationID) || !budget.Digest(saved.SHA256) || !saved.Expected.Valid() || !boundedWindow(saved.Checkpoint.Window) {
		return nil, domaincheckpoint.Invalid
	}
	// Take independent bytes before further external calls.
	copy := *saved
	copy.Checkpoint.Window = cloneWindow(saved.Checkpoint.Window)
	if copy.Checkpoint.ID != id || copy.Checkpoint.OperationID != operation || copy.Expected != copy.Checkpoint.Window.Source || copy.Expected.Binding != b {
		return nil, budget.Stale
	}
	raw, err := s.deps.Codec.Encode(copy.Checkpoint)
	if err != nil || len(raw) > MaxCheckpointBytes {
		return nil, domaincheckpoint.Invalid
	}
	digest, err := s.deps.Digests.Digest(raw)
	if err != nil || !budget.Digest(digest) || digest != copy.SHA256 {
		return nil, domaincheckpoint.Invalid
	}
	source, err := s.deps.Source.Read(ctx, b)
	if err != nil {
		return nil, domaincheckpoint.Unavailable
	}
	ref, err := reference(source, s.deps.Digests)
	if err != nil {
		return nil, err
	}
	if ref != copy.Expected || ctx.Err() != nil || s.deps.Source.Check(ctx, ref) != nil {
		return nil, budget.Stale
	}
	w, err := budget.Recover(copy.Checkpoint, source, ref, p, s.deps.Estimator)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || s.deps.Source.Check(ctx, ref) != nil {
		return nil, budget.Stale
	}
	return &RecoverResult{Window: w}, nil
}
