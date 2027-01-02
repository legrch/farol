package session

import "github.com/legrch/farol/apps/engine/kernel/domain/codec"

// identity bounds the identities the session accepts, in UTF-16 units.
const identity = 160

func named(value string) bool {
	return value != "" && units(value) <= identity
}

// Named reports whether value can be an identity: the store refuses another
// before it looks.
func Named(value string) bool {
	return named(value)
}

// Binding names the one conversation context a session belongs to.
type Binding struct {
	OwnerID           string
	TaskID            string
	HostThreadID      string
	SessionID         string
	ProviderProfileID string
	ModelID           string
	Mode              string
}

func (b Binding) Valid() bool {
	return named(b.OwnerID) && named(b.TaskID) && named(b.HostThreadID) && named(b.SessionID) &&
		named(b.ProviderProfileID) && named(b.ModelID) && named(b.Mode)
}

// SameSession ignores the provider selection, which may change within a session.
func (b Binding) SameSession(other Binding) bool {
	return b.OwnerID == other.OwnerID && b.TaskID == other.TaskID &&
		b.HostThreadID == other.HostThreadID && b.SessionID == other.SessionID
}

// Value is the binding in the key order of its records.
func (b Binding) Value() codec.Object {
	return codec.Object{
		{
			Name:  "ownerId",
			Value: b.OwnerID,
		}, {
			Name:  "taskId",
			Value: b.TaskID,
		}, {
			Name:  "hostThreadId",
			Value: b.HostThreadID,
		},
		{
			Name:  "sessionId",
			Value: b.SessionID,
		}, {
			Name:  "providerProfileId",
			Value: b.ProviderProfileID,
		},
		{
			Name:  "modelId",
			Value: b.ModelID,
		}, {
			Name:  "mode",
			Value: b.Mode,
		},
	}
}

// ReadBinding reads the record schema of a binding.
func ReadBinding(value any) (Binding, bool) {
	f, ok := Fields(value, "ownerId", "taskId", "hostThreadId", "sessionId", "providerProfileId", "modelId", "mode")
	if !ok {
		return Binding{}, false
	}
	var b Binding
	for _, field := range []struct {
		name string
		into *string
	}{
		{"ownerId", &b.OwnerID}, {"taskId", &b.TaskID}, {"hostThreadId", &b.HostThreadID},
		{"sessionId", &b.SessionID}, {"providerProfileId", &b.ProviderProfileID},
		{"modelId", &b.ModelID}, {"mode", &b.Mode},
	} {
		if *field.into, ok = Text(f[field.name], identity); !ok {
			return Binding{}, false
		}
	}
	return b, true
}

// The names under which earlier versions stored contexts. They are part of the
// key of every stored context: a changed one loses it.
const (
	storedOwner   = "owner-desktop"
	storedProfile = "profile-isolated-farol"
	storedModel   = "chatgpt"
)

// StoredBinding is the context of a task as earlier versions stored it.
func StoredBinding(task string) Binding {
	return ThreadBinding(storedOwner, storedProfile, task, storedModel)
}

// Source is where a compaction takes its history from.
type Source string

const (
	RetainedAgent    Source = "retained_agent"
	CanonicalHistory Source = "canonical_history"
)

func (s Source) Valid() bool {
	return s == RetainedAgent || s == CanonicalHistory
}

// Request is one compaction the caller asks for. All three fields are its
// identity.
type Request struct {
	OperationID    string
	Source         Source
	SourceBoundary string
}

func (r Request) Valid() bool {
	return named(r.OperationID) && named(r.SourceBoundary) && r.Source.Valid()
}

// Value is the request in the key order of its records.
func (r Request) Value() codec.Object {
	return codec.Object{
		{
			Name:  "operationId",
			Value: r.OperationID,
		}, {
			Name:  "source",
			Value: string(r.Source),
		}, {
			Name:  "sourceBoundary",
			Value: r.SourceBoundary,
		},
	}
}

// ReadRequest reads the record schema of a request.
func ReadRequest(value any) (Request, bool) {
	f, ok := Fields(value, "operationId", "source", "sourceBoundary")
	if !ok {
		return Request{}, false
	}
	return readRequest(f)
}

func readRequest(f map[string]any) (Request, bool) {
	operation, first := Text(f["operationId"], identity)
	source, _ := f["source"].(string)
	boundary, second := Text(f["sourceBoundary"], identity)
	r := Request{operation, Source(source), boundary}
	return r, first && second && r.Source.Valid()
}
