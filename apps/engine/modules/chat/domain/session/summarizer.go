package session

import "github.com/legrch/farol/apps/engine/kernel/domain/codec"

// The engines that may summarize, and the provider each one is.
const (
	currentChatGPT = "current_chatgpt"
	codexLuna      = "codex_luna"
	webProvider    = "chatgpt-web"
	codexProvider  = "codex"
)

// Summarizer is evidence of who wrote a checkpoint. It never replaces the
// provider that continues the task.
type Summarizer struct {
	ProviderOperationID string
	SourceBoundary      string
	SourceCursor        string
	Engine              string
	Provider            string
	ObservedModel       *string
	ObservedEffort      *string
}

func (m Summarizer) value() codec.Object {
	return codec.Object{
		{
			Name:  "providerOperationId",
			Value: m.ProviderOperationID,
		}, {
			Name:  "sourceBoundary",
			Value: m.SourceBoundary,
		},
		{
			Name:  "sourceCursor",
			Value: m.SourceCursor,
		}, {
			Name:  "engine",
			Value: m.Engine,
		}, {
			Name:  "provider",
			Value: m.Provider,
		},
		{
			Name:  "observedModel",
			Value: orNull(m.ObservedModel),
		}, {
			Name:  "observedEffort",
			Value: orNull(m.ObservedEffort),
		},
	}
}

func (s *schema) summarizer(value any) *Summarizer {
	f := s.fields(value, "providerOperationId", "sourceBoundary", "sourceCursor", "engine", "provider", "observedModel", "observedEffort")
	m := &Summarizer{
		ProviderOperationID: s.text(f["providerOperationId"], identity),
		SourceBoundary:      s.text(f["sourceBoundary"], identity),
		SourceCursor:        s.text(f["sourceCursor"], cursorLimit),
	}
	m.Engine, _ = f["engine"].(string)
	m.Provider, _ = f["provider"].(string)
	// The web page may not show which model answered; Codex always says.
	observed := func(v any, optional bool) *string {
		if v == nil && optional {
			return nil
		}
		text := s.trimmed(v, identity)
		return &text
	}
	web := m.Engine == currentChatGPT && m.Provider == webProvider
	m.ObservedModel = observed(f["observedModel"], web)
	m.ObservedEffort = observed(f["observedEffort"], web)
	s.invalid = s.invalid || (!web && (m.Engine != codexLuna || m.Provider != codexProvider))
	return m
}

// AttachSummarizer makes the schema 2 form of a checkpoint and validates it
// whole.
func AttachSummarizer(checkpoint Envelope, summarizer any, maximum int) (Envelope, error) {
	checkpoint.SchemaVersion, checkpoint.Summarizer = 2, nil
	return ValidateEnvelope(append(checkpoint.Value(), codec.Member{
		Name:  "summarizer",
		Value: summarizer,
	}), maximum)
}
