package session

import (
	"math"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// The bounds of checkpoint content.
const (
	textLimit      = 4096
	listLimit      = 64
	referenceLimit = 32
	evidenceBytes  = 512
	locatorBytes   = 1024
	cursorLimit    = 512
)

// Evidence is finished work and the host receipts that prove it.
type Evidence struct {
	Description  string
	EvidenceRefs []string
}

// Unresolved is a call whose result never arrived.
type Unresolved struct {
	OperationRef string
	Description  string
}

// Reference is an artifact or attachment and whether it can still be read.
type Reference struct {
	Reference    string
	Availability string
}

// Content is what a checkpoint carries into the next epoch.
type Content struct {
	Goal                string
	ActiveConstraints   []string
	LatestCorrections   []string
	KeyDecisions        []string
	CompletedWork       []Evidence
	UnfinishedWork      []string
	UnresolvedQuestions []string
	UnknownOutcomes     []Unresolved
	ArtifactRefs        []Reference
	AttachmentRefs      []Reference
	NextSafeStep        string
}

func list[T any](items []T, spell func(T) any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = spell(item)
	}
	return out
}

func plain(s string) any {
	return s
}

func (e Evidence) value() any {
	return codec.Object{{
		Name:  "description",
		Value: e.Description,
	}, {
		Name:  "evidenceRefs",
		Value: list(e.EvidenceRefs, plain),
	}}
}

func (u Unresolved) value() any {
	return codec.Object{{
		Name:  "operationRef",
		Value: u.OperationRef,
	}, {
		Name:  "description",
		Value: u.Description,
	}}
}

func (r Reference) value() any {
	return codec.Object{{
		Name:  "reference",
		Value: r.Reference,
	}, {
		Name:  "availability",
		Value: r.Availability,
	}}
}

// Value is the content in the key order of its records.
func (c Content) Value() codec.Object {
	return codec.Object{
		{
			Name:  "goal",
			Value: c.Goal,
		},
		{
			Name:  "activeConstraints",
			Value: list(c.ActiveConstraints, plain),
		},
		{
			Name:  "latestCorrections",
			Value: list(c.LatestCorrections, plain),
		},
		{
			Name:  "keyDecisions",
			Value: list(c.KeyDecisions, plain),
		},
		{
			Name:  "completedWork",
			Value: list(c.CompletedWork, Evidence.value),
		},
		{
			Name:  "unfinishedWork",
			Value: list(c.UnfinishedWork, plain),
		},
		{
			Name:  "unresolvedQuestions",
			Value: list(c.UnresolvedQuestions, plain),
		},
		{
			Name:  "unknownOutcomes",
			Value: list(c.UnknownOutcomes, Unresolved.value),
		},
		{
			Name:  "artifactRefs",
			Value: list(c.ArtifactRefs, Reference.value),
		},
		{
			Name:  "attachmentRefs",
			Value: list(c.AttachmentRefs, Reference.value),
		},
		{
			Name:  "nextSafeStep",
			Value: c.NextSafeStep,
		},
	}
}

// schema collects the verdict of one strict parse, so that a reader can name
// its fields in turn and judge once.
type schema struct {
	invalid bool
}

func (s *schema) fields(value any, names ...string) map[string]any {
	found, ok := Fields(value, names...)
	s.invalid = s.invalid || !ok
	return found
}

// trimmed is z.string().trim().min(1).max(maximum).
func (s *schema) trimmed(value any, maximum int) string {
	raw, ok := value.(string)
	text, fits := Text(trim(raw), maximum)
	s.invalid = s.invalid || !ok || !fits
	return text
}

func (s *schema) text(value any, maximum int) string {
	text, ok := Text(value, maximum)
	s.invalid = s.invalid || !ok
	return text
}

func items[T any](s *schema, value any, maximum int, read func(any) T) []T {
	raw, ok := value.([]any)
	s.invalid = s.invalid || !ok || len(raw) > maximum
	out := make([]T, 0, len(raw))
	for _, item := range raw {
		out = append(out, read(item))
	}
	return out
}

func (s *schema) content(value any) Content {
	f := s.fields(value, "goal", "activeConstraints", "latestCorrections", "keyDecisions", "completedWork",
		"unfinishedWork", "unresolvedQuestions", "unknownOutcomes", "artifactRefs", "attachmentRefs", "nextSafeStep")
	bounded := func(v any) string { return s.trimmed(v, textLimit) }
	reference := func(v any) Reference {
		f := s.fields(v, "reference", "availability")
		r := Reference{Reference: s.trimmed(f["reference"], locatorBytes)}
		r.Availability, _ = f["availability"].(string)
		s.invalid = s.invalid || (r.Availability != "available" && r.Availability != "unavailable")
		return r
	}
	return Content{
		Goal:              bounded(f["goal"]),
		ActiveConstraints: items(s, f["activeConstraints"], listLimit, bounded),
		LatestCorrections: items(s, f["latestCorrections"], listLimit, bounded),
		KeyDecisions:      items(s, f["keyDecisions"], listLimit, bounded),
		CompletedWork: items(s, f["completedWork"], listLimit, func(v any) Evidence {
			f := s.fields(v, "description", "evidenceRefs")
			return Evidence{bounded(f["description"]), items(s, f["evidenceRefs"], referenceLimit, func(v any) string {
				return s.trimmed(v, evidenceBytes)
			})}
		}),
		UnfinishedWork:      items(s, f["unfinishedWork"], listLimit, bounded),
		UnresolvedQuestions: items(s, f["unresolvedQuestions"], listLimit, bounded),
		UnknownOutcomes: items(s, f["unknownOutcomes"], listLimit, func(v any) Unresolved {
			f := s.fields(v, "operationRef", "description")
			return Unresolved{s.trimmed(f["operationRef"], identity), bounded(f["description"])}
		}),
		ArtifactRefs:   items(s, f["artifactRefs"], listLimit, reference),
		AttachmentRefs: items(s, f["attachmentRefs"], referenceLimit, reference),
		NextSafeStep:   bounded(f["nextSafeStep"]),
	}
}

// ValidateContent accepts content of at most maximum bytes as it arrived, and
// returns it with its text trimmed.
func ValidateContent(candidate any, maximum int) (Content, error) {
	if maximum < 1 || int64(maximum) > largest || len(Encode(candidate)) > maximum {
		return Content{}, domain.ErrCheckpointContentOversized
	}
	var s schema
	content := s.content(candidate)
	if s.invalid {
		return Content{}, domain.ErrCheckpointContentInvalid
	}
	return content, nil
}

// owned is a copy that shares no list with its receiver.
func (c Content) owned() Content {
	c.ActiveConstraints = slices.Clone(c.ActiveConstraints)
	c.LatestCorrections = slices.Clone(c.LatestCorrections)
	c.KeyDecisions = slices.Clone(c.KeyDecisions)
	c.CompletedWork = slices.Clone(c.CompletedWork)
	for i := range c.CompletedWork {
		c.CompletedWork[i].EvidenceRefs = slices.Clone(c.CompletedWork[i].EvidenceRefs)
	}
	c.UnfinishedWork = slices.Clone(c.UnfinishedWork)
	c.UnresolvedQuestions = slices.Clone(c.UnresolvedQuestions)
	c.UnknownOutcomes = slices.Clone(c.UnknownOutcomes)
	c.ArtifactRefs = slices.Clone(c.ArtifactRefs)
	c.AttachmentRefs = slices.Clone(c.AttachmentRefs)
	return c
}

func owned(s *string) *string {
	if s == nil {
		return nil
	}
	held := *s
	return &held
}

// Provider is the selection that continues the task.
type Provider struct {
	ProfileID string
	ModelID   string
	Mode      string
}

// Envelope is a validated checkpoint and what it was made from. Schema 2 adds
// the summarizer; a stored schema 1 is read as it is and never rewritten.
type Envelope struct {
	SchemaVersion       int
	CheckpointID        string
	OperationID         string
	ProviderOperationID string
	Binding             Binding
	Epoch               int64
	Source              Source
	SourceBoundary      string
	SourceCursor        string
	ParentCheckpointID  *string
	Provider            Provider
	CreatedAt           float64
	Content             Content
	Summarizer          *Summarizer
}

const validation = "validated"

// Value is the envelope in the key order of its record.
func (e Envelope) Value() codec.Object {
	value := codec.Object{
		{
			Name:  "schemaVersion",
			Value: float64(e.SchemaVersion),
		}, {
			Name:  "checkpointId",
			Value: e.CheckpointID,
		},
		{
			Name:  "operationId",
			Value: e.OperationID,
		}, {
			Name:  "providerOperationId",
			Value: e.ProviderOperationID,
		},
		{
			Name:  "binding",
			Value: e.Binding.Value(),
		}, {
			Name:  "epoch",
			Value: float64(e.Epoch),
		}, {
			Name:  "source",
			Value: string(e.Source),
		},
		{
			Name:  "sourceBoundary",
			Value: e.SourceBoundary,
		}, {
			Name:  "sourceCursor",
			Value: e.SourceCursor,
		},
		{
			Name:  "parentCheckpointId",
			Value: orNull(e.ParentCheckpointID),
		},
		{
			Name: "provider",
			Value: codec.Object{{
				Name:  "profileId",
				Value: e.Provider.ProfileID,
			}, {
				Name:  "modelId",
				Value: e.Provider.ModelID,
			}, {
				Name:  "mode",
				Value: e.Provider.Mode,
			}},
		},
		{
			Name:  "createdAt",
			Value: e.CreatedAt,
		}, {
			Name:  "validation",
			Value: validation,
		}, {
			Name:  "content",
			Value: e.Content.Value(),
		},
	}
	if e.Summarizer != nil {
		value = append(value, codec.Member{
			Name:  "summarizer",
			Value: e.Summarizer.value(),
		})
	}
	return value
}

// Admission is the exact request and epoch this checkpoint can prove.
func (e Envelope) Admission() Admission {
	return Admission{
		Binding:     e.Binding,
		SourceEpoch: e.Epoch,
		Request: Request{
			OperationID:    e.OperationID,
			Source:         e.Source,
			SourceBoundary: e.SourceBoundary,
		},
	}
}

// Identity is what the session compares a checkpoint with.
func (e Envelope) Identity() CheckpointIdentity {
	return CheckpointIdentity{
		CheckpointID:   e.CheckpointID,
		OperationID:    e.OperationID,
		Binding:        e.Binding,
		Epoch:          e.Epoch,
		Source:         e.Source,
		SourceBoundary: e.SourceBoundary,
	}
}

func (s *schema) envelope(value any) Envelope {
	names := []string{"schemaVersion", "checkpointId", "operationId", "providerOperationId", "binding", "epoch",
		"source", "sourceBoundary", "sourceCursor", "parentCheckpointId", "provider", "createdAt", "validation", "content"}
	var e Envelope
	object, _ := value.(codec.Object)
	for _, member := range object {
		if member.Name != "schemaVersion" {
			continue
		}
		switch member.Value {
		case float64(1):
			e.SchemaVersion = 1
		case float64(2):
			e.SchemaVersion, names = 2, append(names, "summarizer")
		}
	}
	f := s.fields(value, names...)
	var ok [4]bool
	e.CheckpointID = s.text(f["checkpointId"], identity)
	e.OperationID = s.text(f["operationId"], identity)
	e.ProviderOperationID = s.text(f["providerOperationId"], identity)
	e.Binding, ok[0] = ReadBinding(f["binding"])
	e.Epoch, ok[1] = Positive(f["epoch"])
	source, _ := f["source"].(string)
	e.Source = Source(source)
	e.SourceBoundary = s.text(f["sourceBoundary"], identity)
	e.SourceCursor = s.text(f["sourceCursor"], cursorLimit)
	e.ParentCheckpointID, ok[2] = Nullable(f["parentCheckpointId"], identity)
	provider := s.fields(f["provider"], "profileId", "modelId", "mode")
	e.Provider = Provider{s.text(provider["profileId"], identity), s.text(provider["modelId"], identity), s.text(provider["mode"], identity)}
	e.CreatedAt, ok[3] = f["createdAt"].(float64)
	e.Content = s.content(f["content"])
	if e.SchemaVersion == 2 {
		e.Summarizer = s.summarizer(f["summarizer"])
	}
	s.invalid = s.invalid || ok != [4]bool{true, true, true, true} || e.SchemaVersion == 0 || !e.Source.Valid() ||
		f["validation"] != validation || !(e.CreatedAt >= 0) || math.IsInf(e.CreatedAt, 1)
	return e
}

// ValidateEnvelope accepts a checkpoint whose content fits maximum bytes and
// whose provider and summarizer agree with what it binds.
func ValidateEnvelope(candidate any, maximum int) (Envelope, error) {
	var s schema
	envelope := s.envelope(candidate)
	if s.invalid {
		return Envelope{}, domain.ErrCheckpointEnvelopeInvalid
	}
	content, err := ValidateContent(envelope.Content.Value(), maximum)
	if err != nil {
		return Envelope{}, err
	}
	envelope.Content = content
	if envelope.Provider != (Provider{envelope.Binding.ProviderProfileID, envelope.Binding.ModelID, envelope.Binding.Mode}) {
		return Envelope{}, domain.ErrCheckpointProviderMismatch
	}
	if m := envelope.Summarizer; m != nil && (m.ProviderOperationID != envelope.ProviderOperationID ||
		m.SourceBoundary != envelope.SourceBoundary || m.SourceCursor != envelope.SourceCursor) {
		return Envelope{}, domain.ErrCheckpointSummarizerMismatch
	}
	return envelope, nil
}

// Metadata is what the caller of a summary knows and the session does not.
type Metadata struct {
	CheckpointID        string
	ProviderOperationID string
	ParentCheckpointID  *string
	SourceCursor        string
	CreatedAt           float64
}

// NewEnvelope binds validated content to the compaction the session asked it
// for.
func NewEnvelope(s Session, content Content, metadata Metadata) (Envelope, error) {
	if (s.phase != CheckpointRequested && s.phase != Validated) || s.operation == nil {
		return Envelope{}, domain.ErrCheckpointSessionIdle
	}
	return Envelope{
		SchemaVersion:       1,
		CheckpointID:        metadata.CheckpointID,
		OperationID:         s.operation.OperationID,
		ProviderOperationID: metadata.ProviderOperationID,
		Binding:             s.binding,
		Epoch:               s.epoch,
		Source:              s.operation.Source,
		SourceBoundary:      s.operation.SourceBoundary,
		SourceCursor:        metadata.SourceCursor,
		ParentCheckpointID:  owned(metadata.ParentCheckpointID),
		Provider:            Provider{s.binding.ProviderProfileID, s.binding.ModelID, s.binding.Mode},
		CreatedAt:           metadata.CreatedAt,
		Content:             content.owned(),
	}, nil
}

func (s Session) RequestCheckpoint() (Session, error) {
	return s.move(Quiescing, CheckpointRequested)
}

// CheckpointIdentity is what a validated checkpoint says it was made for.
type CheckpointIdentity struct {
	CheckpointID   string
	OperationID    string
	Binding        Binding
	Epoch          int64
	Source         Source
	SourceBoundary string
}

func (s Session) RecordValidatedCheckpoint(checkpoint CheckpointIdentity) (Session, error) {
	if !s.in(CheckpointRequested) {
		return Session{}, domain.ErrContextTransition
	}
	switch {
	case s.binding != checkpoint.Binding:
		return Session{}, domain.ErrCheckpointBindingMismatch
	case checkpoint.Epoch != s.epoch:
		return Session{}, domain.ErrCheckpointStaleEpoch
	case checkpoint.OperationID != s.operation.OperationID:
		return Session{}, domain.ErrCheckpointOperationMismatch
	case checkpoint.Source != s.operation.Source || checkpoint.SourceBoundary != s.operation.SourceBoundary:
		return Session{}, domain.ErrCheckpointSourceMismatch
	}
	s.phase = Validated
	return s.amend(func(o *Operation) {
		o.SummaryDispatch, o.CheckpointID = ResultReceived, &checkpoint.CheckpointID
	}), nil
}

func (s Session) MarkCheckpointStored() (Session, error) {
	return s.move(Validated, DurablyStored)
}
