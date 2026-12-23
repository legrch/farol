package session

import (
	"math"
	"slices"
)

// The refusals of checkpoint validation and reconciliation.
const (
	ContentInvalid     Code = "CHECKPOINT_CONTENT_INVALID"
	ContentOversized   Code = "CHECKPOINT_CONTENT_OVERSIZED"
	EnvelopeInvalid    Code = "CHECKPOINT_ENVELOPE_INVALID"
	ProviderMismatch   Code = "CHECKPOINT_PROVIDER_BINDING_MISMATCH"
	SummarizerMismatch Code = "CHECKPOINT_SUMMARIZER_BINDING_MISMATCH"
	QuestionsOverflow  Code = "CHECKPOINT_QUESTIONS_OVERFLOW"
	SessionIdle        Code = "CHECKPOINT_SESSION_NOT_REQUESTED"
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
type Unresolved struct{ OperationRef, Description string }

// Reference is an artifact or attachment and whether it can still be read.
type Reference struct{ Reference, Availability string }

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

func plain(s string) any { return s }

func (e Evidence) value() any {
	return Object{{"description", e.Description}, {"evidenceRefs", list(e.EvidenceRefs, plain)}}
}

func (u Unresolved) value() any {
	return Object{{"operationRef", u.OperationRef}, {"description", u.Description}}
}

func (r Reference) value() any {
	return Object{{"reference", r.Reference}, {"availability", r.Availability}}
}

// Value is the content in the key order of its records.
func (c Content) Value() Object {
	return Object{
		{"goal", c.Goal},
		{"activeConstraints", list(c.ActiveConstraints, plain)},
		{"latestCorrections", list(c.LatestCorrections, plain)},
		{"keyDecisions", list(c.KeyDecisions, plain)},
		{"completedWork", list(c.CompletedWork, Evidence.value)},
		{"unfinishedWork", list(c.UnfinishedWork, plain)},
		{"unresolvedQuestions", list(c.UnresolvedQuestions, plain)},
		{"unknownOutcomes", list(c.UnknownOutcomes, Unresolved.value)},
		{"artifactRefs", list(c.ArtifactRefs, Reference.value)},
		{"attachmentRefs", list(c.AttachmentRefs, Reference.value)},
		{"nextSafeStep", c.NextSafeStep},
	}
}

// schema collects the verdict of one strict parse, so that a reader can name
// its fields in turn and judge once.
type schema struct{ invalid bool }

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
		return Content{}, ContentOversized
	}
	var s schema
	content := s.content(candidate)
	if s.invalid {
		return Content{}, ContentInvalid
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
type Provider struct{ ProfileID, ModelID, Mode string }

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
func (e Envelope) Value() Object {
	value := Object{
		{"schemaVersion", float64(e.SchemaVersion)}, {"checkpointId", e.CheckpointID},
		{"operationId", e.OperationID}, {"providerOperationId", e.ProviderOperationID},
		{"binding", e.Binding.Value()}, {"epoch", float64(e.Epoch)}, {"source", string(e.Source)},
		{"sourceBoundary", e.SourceBoundary}, {"sourceCursor", e.SourceCursor},
		{"parentCheckpointId", orNull(e.ParentCheckpointID)},
		{"provider", Object{{"profileId", e.Provider.ProfileID}, {"modelId", e.Provider.ModelID}, {"mode", e.Provider.Mode}}},
		{"createdAt", e.CreatedAt}, {"validation", validation}, {"content", e.Content.Value()},
	}
	if e.Summarizer != nil {
		value = append(value, Member{"summarizer", e.Summarizer.value()})
	}
	return value
}

// Identity is what the session compares a checkpoint with.
func (e Envelope) Identity() CheckpointIdentity {
	return CheckpointIdentity{
		CheckpointID: e.CheckpointID, OperationID: e.OperationID, Binding: e.Binding,
		Epoch: e.Epoch, Source: e.Source, SourceBoundary: e.SourceBoundary,
	}
}

func (s *schema) envelope(value any) Envelope {
	names := []string{"schemaVersion", "checkpointId", "operationId", "providerOperationId", "binding", "epoch",
		"source", "sourceBoundary", "sourceCursor", "parentCheckpointId", "provider", "createdAt", "validation", "content"}
	var e Envelope
	object, _ := value.(Object)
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
		return Envelope{}, EnvelopeInvalid
	}
	content, err := ValidateContent(envelope.Content.Value(), maximum)
	if err != nil {
		return Envelope{}, err
	}
	envelope.Content = content
	if envelope.Provider != (Provider{envelope.Binding.ProviderProfileID, envelope.Binding.ModelID, envelope.Binding.Mode}) {
		return Envelope{}, ProviderMismatch
	}
	if m := envelope.Summarizer; m != nil && (m.ProviderOperationID != envelope.ProviderOperationID ||
		m.SourceBoundary != envelope.SourceBoundary || m.SourceCursor != envelope.SourceCursor) {
		return Envelope{}, SummarizerMismatch
	}
	return envelope, nil
}

// Metadata is what the caller of a summary knows and the session does not.
type Metadata struct {
	CheckpointID, ProviderOperationID string
	ParentCheckpointID                *string
	SourceCursor                      string
	CreatedAt                         float64
}

// NewEnvelope binds validated content to the compaction the session asked it
// for.
func NewEnvelope(s Session, content Content, metadata Metadata) (Envelope, error) {
	if (s.Phase != CheckpointRequested && s.Phase != Validated) || s.Operation == nil {
		return Envelope{}, SessionIdle
	}
	return Envelope{
		SchemaVersion: 1, CheckpointID: metadata.CheckpointID, OperationID: s.Operation.OperationID,
		ProviderOperationID: metadata.ProviderOperationID, Binding: s.Binding, Epoch: s.Epoch,
		Source: s.Operation.Source, SourceBoundary: s.Operation.SourceBoundary,
		SourceCursor: metadata.SourceCursor, ParentCheckpointID: owned(metadata.ParentCheckpointID),
		Provider:  Provider{s.Binding.ProviderProfileID, s.Binding.ModelID, s.Binding.Mode},
		CreatedAt: metadata.CreatedAt, Content: content.owned(),
	}, nil
}
