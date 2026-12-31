// Package audit owns the operations log: the closed shape of one recorded
// operation, the bytes its files hold and the rules that read, keep and drop
// them. The files predate this package, so every name, key order and limit here
// is the one that history already has.
package audit

import (
	"bytes"
	"encoding/json"
)

// Entry is one recorded operation, its fields in the order a stored line holds.
type Entry struct {
	ID                string      `json:"id"`
	At                int64       `json:"at"`
	Source            string      `json:"source"`
	Kind              string      `json:"kind"`
	Target            Target      `json:"target"`
	RequestID         *string     `json:"requestId,omitempty"`
	ReadDiagnostic    *Diagnostic `json:"readDiagnostic,omitempty"`
	DiagnosticBinding *string     `json:"diagnosticBinding,omitempty"`
	Outcome           string      `json:"outcome"`
	Code              *string     `json:"code"`
	DurationMs        *int64      `json:"durationMs"`
	Lifecycle         *Lifecycle  `json:"lifecycle,omitempty"`
	// Execution is set for schema 2 alone.
	*Execution
}

// Target is what an operation was about. It never holds command text.
type Target struct {
	Workspace         *string `json:"workspace,omitempty"`
	WorkspaceIdentity *string `json:"workspaceIdentity,omitempty"`
	RelativePath      *string `json:"relativePath,omitempty"`
	Command           *string `json:"command,omitempty"`
	Handle            *string `json:"handle,omitempty"`
	Start             *string `json:"start,omitempty"`
}

// Diagnostic is the path-free category of one refused workspace read.
type Diagnostic struct {
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
}

// Lifecycle joins the start of an operation to its observation.
type Lifecycle struct {
	ID    string `json:"id"`
	Phase string `json:"phase"`
}

// Execution is what schema 2 adds: bounded identities and observed facts.
type Execution struct {
	Schema              string     `json:"schema"`
	OperationRef        *Reference `json:"operationRef"`
	SubjectRef          *Reference `json:"subjectRef"`
	Timing              *Timing    `json:"timing"`
	Exit                *Exit      `json:"exit"`
	ExecutionFacts      *Facts     `json:"executionFacts"`
	NativeRefusalReason *string    `json:"nativeRefusalReason,omitempty"`
	AuditDetails        *Details   `json:"auditDetails,omitempty"`
}

// Reference names one operation of an owner.
type Reference struct {
	Owner             string  `json:"owner"`
	OperationID       string  `json:"operationId"`
	BuildID           string  `json:"buildId"`
	RuntimeID         string  `json:"runtimeId"`
	BackendGeneration *string `json:"backendGeneration,omitempty"`
	Binding           string  `json:"binding"`
}

// Timing is when an execution was requested, started and ended.
type Timing struct {
	RequestedAt int64  `json:"requestedAt"`
	StartedAt   *int64 `json:"startedAt"`
	EndedAt     *int64 `json:"endedAt"`
}

// Exit is how a process ended.
type Exit struct {
	Kind  string `json:"kind"`
	Value int64  `json:"value"`
}

// Facts is what was observed of a process when it settled.
type Facts struct {
	Mode              string `json:"mode,omitempty"`
	RootWaited        bool   `json:"rootWaited"`
	OutputDrained     bool   `json:"outputDrained"`
	GroupCleanup      string `json:"groupCleanup"`
	DescendantCleanup string `json:"descendantCleanup"`
	TimedOut          bool   `json:"timedOut"`
	AuthorityLost     bool   `json:"authorityLost"`
}

// Details are the filtered excerpts of one process. They stay on this Mac.
type Details struct {
	Command Excerpt `json:"command"`
	Stdout  Excerpt `json:"stdout"`
	Stderr  Excerpt `json:"stderr"`
}

// Excerpt is one filtered stream, or why there is none.
type Excerpt struct {
	State  string  `json:"state"`
	Text   *string `json:"text,omitempty"`
	Reason *string `json:"reason,omitempty"`
}

// Marshal writes value as the files hold it: the bytes JSON.stringify writes,
// without the line's newline.
func Marshal(value any) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// Every value here is a closed struct of strings, numbers and booleans.
	if encoder.Encode(value) != nil {
		return nil
	}
	return bytes.TrimSuffix(out.Bytes(), []byte{'\n'})
}

// Line is the stored line of entry, its newline included.
func Line(entry Entry) []byte {
	return append(Marshal(entry), '\n')
}
