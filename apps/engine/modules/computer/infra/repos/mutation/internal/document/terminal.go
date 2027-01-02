package document

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

const processOutputChunkBytes = process.OutputChunkBytes

// v5/v6 results are separate from the unchanged content-free v4 reservation.
// v6 adds explicit supervisor evidence without changing v5 cleanup semantics.
// Original scope/intent retain their exact v4 representation, including uint64 strings.
type processTerminalObservation struct {
	StdoutDropped      uint64                  `json:"stdoutDropped,omitempty"`
	StderrDropped      uint64                  `json:"stderrDropped,omitempty"`
	Supervisor         process.SupervisorState `json:"supervisorState,omitempty"`
	Handle             string                  `json:"handle"`
	Root               process.RootState       `json:"root"`
	Waited             bool                    `json:"waited"`
	ExitCode           *int                    `json:"exitCode"`
	ExitSignal         int                     `json:"exitSignal"`
	GroupCleanup       process.Cleanup         `json:"groupCleanup"`
	DescendantCleanup  process.Cleanup         `json:"descendantCleanup"`
	StdoutOffset       uint64                  `json:"stdoutOffset"`
	StderrOffset       uint64                  `json:"stderrOffset"`
	StdoutNext         uint64                  `json:"stdoutNext"`
	StderrNext         uint64                  `json:"stderrNext"`
	StdoutBytes        uint64                  `json:"stdoutBytes"`
	StderrBytes        uint64                  `json:"stderrBytes"`
	OutputLimitReached bool                    `json:"outputLimitReached"`
	OutputDrained      bool                    `json:"outputDrained"`
	CancelRequested    bool                    `json:"cancelRequested"`
	TimedOut           bool                    `json:"timedOut"`
	AuthorityLost      bool                    `json:"authorityLost"`
}
type ProcessOutputDigest struct {
	Offset uint64 `json:"offset"`
	Bytes  uint32 `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type processTerminalRecord struct {
	Scope       processScope               `json:"scope"`
	Intent      processIntent              `json:"intent"`
	Phase       string                     `json:"phase"`
	Observation processTerminalObservation `json:"observation"`
	Stdout      []ProcessOutputDigest      `json:"stdout"`
	Stderr      []ProcessOutputDigest      `json:"stderr"`
}
type ProcessTerminalEnvelope struct {
	Version uint8                 `json:"schemaVersion"`
	Kind    string                `json:"kind"`
	Record  processTerminalRecord `json:"record"`
}
type processOutputRecord struct {
	Parent string `json:"parent"`
	Stream string `json:"stream"`
	Offset uint64 `json:"offset"`
	SHA256 string `json:"sha256"`
	Data   []byte `json:"data"`
}
type ProcessOutputEnvelope struct {
	Version uint8               `json:"schemaVersion"`
	Kind    string              `json:"kind"`
	Record  processOutputRecord `json:"record"`
}

// ProcessOutputPublication is one output chunk as it is saved: its key and bytes.
type ProcessOutputPublication struct {
	Key string
	Raw []byte
}

func processCanonical(value any) ([]byte, error) {
	raw, err := spell(value)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxRecordBytes {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_OVERSIZED")
	}
	return raw, nil
}

// The explicit namespace prevents output records from sharing per-operation
// identities. Parent, stream, offset and content all participate in the key.
func ProcessOutputKey(parent, stream string, d ProcessOutputDigest) string {
	raw, _ := json.Marshal([]any{"process-output-v5", parent, stream, d.Offset, d.SHA256})
	return digest.Of(raw) + ".json"
}
func validProcessParent(parent string) bool {
	return len(parent) == 69 && parent[64:] == ".json" && mutation.SHA256(parent[:64])
}
func terminalMetadata(o process.Observation) processTerminalObservation {
	return processTerminalObservation{o.StdoutDropped, o.StderrDropped, o.Supervisor, o.Handle, o.Root, o.Waited, o.ExitCode, o.ExitSignal, o.GroupCleanup, o.DescendantCleanup,
		o.StdoutOffset, o.StderrOffset, o.StdoutNext, o.StderrNext, o.StdoutBytes, o.StderrBytes,
		o.OutputLimitReached, o.OutputDrained, o.CancelRequested, o.TimedOut, o.AuthorityLost}
}
func (o processTerminalObservation) observation() process.Observation {
	return process.Observation{
		StdoutDropped:      o.StdoutDropped,
		StderrDropped:      o.StderrDropped,
		Supervisor:         o.Supervisor,
		Handle:             o.Handle,
		Root:               o.Root,
		Waited:             o.Waited,
		ExitCode:           o.ExitCode,
		ExitSignal:         o.ExitSignal,
		GroupCleanup:       o.GroupCleanup,
		DescendantCleanup:  o.DescendantCleanup,
		StdoutOffset:       o.StdoutOffset,
		StderrOffset:       o.StderrOffset,
		StdoutNext:         o.StdoutNext,
		StderrNext:         o.StderrNext,
		StdoutBytes:        o.StdoutBytes,
		StderrBytes:        o.StderrBytes,
		OutputLimitReached: o.OutputLimitReached,
		OutputDrained:      o.OutputDrained,
		CancelRequested:    o.CancelRequested,
		TimedOut:           o.TimedOut,
		AuthorityLost:      o.AuthorityLost,
	}
}
func EncodeProcessTerminal(v process.Completion) ([]byte, []ProcessOutputPublication, error) {
	if !v.Valid() {
		return nil, nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	reserved, err := EncodeProcess(v.Scope, v.Intent)
	if err != nil {
		return nil, nil, err
	}
	var original processEnvelope
	if DecodeStrict(reserved, &original) != nil {
		return nil, nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	parent, err := RecordKey(ProcessIdentity(v.Scope, v.Intent.OperationID))
	if err != nil {
		return nil, nil, err
	}
	e := ProcessTerminalEnvelope{
		Version: 5,
		Kind:    "workspace_connector_process_terminal",
		Record: processTerminalRecord{
			Scope:       original.Record.Scope,
			Intent:      original.Record.Intent,
			Phase:       "terminal",
			Observation: terminalMetadata(v.Observation),
		},
	}
	if v.Observation.Supervisor != "" {
		e.Version = 6
		e.Record.Phase = string(v.State())
	}
	var chunks []ProcessOutputPublication
	for _, stream := range []struct {
		name string
		data []byte
		list *[]ProcessOutputDigest
	}{{"stdout", v.Observation.Stdout, &e.Record.Stdout}, {"stderr", v.Observation.Stderr, &e.Record.Stderr}} {
		*stream.list = make([]ProcessOutputDigest, 0, (len(stream.data)+processOutputChunkBytes-1)/processOutputChunkBytes)
		for offset := 0; offset < len(stream.data); offset += processOutputChunkBytes {
			data := stream.data[offset:min(offset+processOutputChunkBytes, len(stream.data))]
			d := ProcessOutputDigest{uint64(offset), uint32(len(data)), digest.Of(data)}
			raw, err := processCanonical(ProcessOutputEnvelope{5, "workspace_connector_process_output", processOutputRecord{parent, stream.name, d.Offset, d.SHA256, data}})
			if err != nil {
				return nil, nil, err
			}
			*stream.list = append(*stream.list, d)
			chunks = append(chunks, ProcessOutputPublication{ProcessOutputKey(parent, stream.name, d), raw})
		}
	}
	raw, err := processCanonical(e)
	return raw, chunks, err
}
func validProcessDigests(list []ProcessOutputDigest, size uint64) bool {
	if size > process.MaximumOutput || list == nil || len(list) != int((size+processOutputChunkBytes-1)/processOutputChunkBytes) {
		return false
	}
	var next uint64
	for _, d := range list {
		if d.Offset != next || uint64(d.Bytes) != min(uint64(processOutputChunkBytes), size-next) || d.Bytes == 0 || !mutation.SHA256(d.SHA256) {
			return false
		}
		next += uint64(d.Bytes)
	}
	return next == size
}

// Decode validates the bounded layout before output allocation and the complete
// value before chunk IO. Canonical comparison refuses missing, extra and duplicate fields.
func DecodeProcessTerminal(raw []byte) (*process.Completion, *ProcessTerminalEnvelope, error) {
	corrupt := func() (*process.Completion, *ProcessTerminalEnvelope, error) {
		return nil, nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	if len(raw) == 0 || len(raw) > MaxRecordBytes || !utf8.Valid(raw) {
		return corrupt()
	}
	var e ProcessTerminalEnvelope
	if DecodeStrict(raw, &e) != nil || (e.Version != 5 && e.Version != 6) || e.Kind != "workspace_connector_process_terminal" {
		return corrupt()
	}
	// v5 keeps its exact old meaning/bytes. Only v6 can carry the explicit
	// supervisor witness; neither version may silently upgrade an old unknown.
	if e.Version == 5 && (e.Record.Observation.Supervisor != "" || e.Record.Phase != "terminal") ||
		e.Version == 6 && e.Record.Observation.Supervisor != process.SupervisorExited {
		return corrupt()
	}
	original, err := processCanonical(processEnvelope{4, "workspace_connector_process", processRecord{e.Record.Scope, e.Record.Intent, "reserved"}})
	if err != nil {
		return corrupt()
	}
	scope, intent, err := DecodeProcess(original)
	if err != nil {
		return corrupt()
	}
	o := e.Record.Observation.observation()
	if o.StdoutBytes > process.MaximumOutput || o.StderrBytes > process.MaximumOutput || o.StdoutBytes+o.StderrBytes > process.MaximumOutput ||
		!validProcessDigests(e.Record.Stdout, o.StdoutBytes) || !validProcessDigests(e.Record.Stderr, o.StderrBytes) {
		return corrupt()
	}
	canonical, err := processCanonical(e)
	if err != nil || !bytes.Equal(raw, canonical) {
		return corrupt()
	}
	o.Stdout, o.Stderr = make([]byte, int(o.StdoutBytes)), make([]byte, int(o.StderrBytes))
	v := &process.Completion{
		Scope:       scope,
		Intent:      intent,
		Observation: o,
	}
	if !v.Valid() || e.Record.Phase != string(v.State()) {
		return corrupt()
	}
	return v, &e, nil
}
func DecodeProcessOutput(raw []byte, parent, stream string, d ProcessOutputDigest) ([]byte, error) {
	corrupt := func() ([]byte, error) { return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT") }
	if len(raw) == 0 || len(raw) > MaxRecordBytes || !utf8.Valid(raw) || !validProcessParent(parent) ||
		(stream != "stdout" && stream != "stderr") || d.Bytes == 0 || d.Bytes > processOutputChunkBytes || !mutation.SHA256(d.SHA256) {
		return corrupt()
	}
	var e ProcessOutputEnvelope
	if DecodeStrict(raw, &e) != nil || e.Version != 5 || e.Kind != "workspace_connector_process_output" {
		return corrupt()
	}
	r := e.Record
	if r.Parent != parent || r.Stream != stream || r.Offset != d.Offset || r.SHA256 != d.SHA256 ||
		len(r.Data) != int(d.Bytes) || digest.Of(r.Data) != d.SHA256 {
		return corrupt()
	}
	canonical, err := processCanonical(e)
	if err != nil || !bytes.Equal(raw, canonical) {
		return corrupt()
	}
	return bytes.Clone(r.Data), nil
}
