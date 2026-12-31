package codex

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// Protocol is the one App Server protocol that Farol reads.
const Protocol = "codex-app-server/v2"

// The kinds of the schema proofs beyond the saved project handoff.
const (
	FollowupKind  = "codex-followup-schema/v1"
	InterruptKind = "codex-interrupt-schema/v1"
	MessageKind   = "codex-message-schema/v1"
)

// Interrupts says that a codex-cli of this version is known to keep a
// turn/interrupt to the turn it names: 0.180.0 or newer, but no prerelease of
// 0.180.0 itself. The schema only says that the turnId field exists. The proof is
// of 31 December 2026, with codex-cli 0.180.0 and a local stand-in model: an
// interrupt that names an ended or an unknown turn while another runs is refused
// with -32600 "expected active turn id X but found Y" and the running turn goes
// on, and one that names the running turn interrupts it. Older versions are
// unproven, and a stop that may end another turn is no stop.
// tests/integration/handoff/interrupt_test.go repeats the proof.
func Interrupts(version string) bool {
	release, _, _ := strings.Cut(version, "+")
	release, _, early := strings.Cut(release, "-")
	fields := strings.Split(release, ".")
	if len(fields) != 3 {
		return false
	}
	var numbers [3]uint64
	for i, field := range fields {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return false
		}
		numbers[i] = n
	}
	order := slices.Compare(numbers[:], []uint64{0, 180, 0})
	return order > 0 || order == 0 && !early
}

// The codes of a check of a Codex executable, as the desktop has always spelled
// them.
const (
	SelectionInvalid      = "CODEX_HOST_SELECTION_INVALID"
	ExecutableUnsafe      = "CODEX_HOST_EXECUTABLE_UNSAFE"
	CandidateStale        = "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"
	ProbeFailed           = "CODEX_HOST_PROBE_FAILED"
	Incompatible          = "CODEX_HOST_INCOMPATIBLE"
	VersionInvalid        = "CODEX_HOST_VERSION_INVALID"
	DynamicToolsLacking   = "CODEX_HOST_DYNAMIC_TOOLS_UNAVAILABLE"
	CorrelationLacking    = "CODEX_HOST_TOOL_CORRELATION_UNAVAILABLE"
	DescendantsLacking    = "CODEX_HOST_DESCENDANT_OBSERVATION_UNAVAILABLE"
	AgentsLacking         = "CODEX_HOST_AGENT_OBSERVATION_UNAVAILABLE"
	CompactionLacking     = "CODEX_HOST_COMPACTION_UNAVAILABLE"
	SchemaUnsafe          = "CODEX_HOST_SCHEMA_UNSAFE"
	SchemaInvalid         = "CODEX_HOST_SCHEMA_INVALID"
	HandoffLacking        = "CODEX_HOST_HANDOFF_UNAVAILABLE"
	FollowupLacking       = "CODEX_HOST_FOLLOWUP_UNAVAILABLE"
	MessageLacking        = "CODEX_HOST_MESSAGE_UNAVAILABLE"
	InterruptLacking      = "CODEX_HOST_INTERRUPT_UNAVAILABLE"
	TaskSourceChanged     = "CODEX_HOST_TASK_SOURCE_CHANGED"
	TaskSourceUnconfirmed = "CODEX_HOST_TASK_SOURCE_UNCONFIRMED"
)

// Failure is one closed code. Detail narrows it by another closed word: the
// check that refused a route, or the baseline check that found a Codex
// incompatible. Version is the refused one, where it was read. No path, process
// output or provider payload is in any of them.
type Failure struct{ Code, Detail, Version string }

func (f *Failure) Error() string {
	if f == nil {
		return ProbeFailed
	}
	return f.Code
}

// Witness is one schema proof: a digest over the files that were read, or the
// code of why there is none. It grants nothing. The zero value says that nothing
// was asked.
type Witness struct{ Code, BaseSchemaSHA256, SchemaSHA256 string }

// Supported reports a proof.
func (w Witness) Supported() bool {
	return w.Code == "" && w.SchemaSHA256 != ""
}

// Expected is the file that a search offered and the digest it read there. A pick
// that leads to anything else is stale.
type Expected struct{ Path, SHA256 string }

// Probed is what one check found of one executable: its canonical path, the
// digest of its bytes before and after it ran, and what its own schema proves.
type Probed struct {
	Path, SHA256, Version, Protocol, SchemaSHA256 string
	// Handoff and Followup are the two proofs of a Task source.
	Handoff, Followup Witness
	// Message and Interrupt are the further controls of a handed off task. Both
	// are zero where the handoff itself is not proven.
	Message, Interrupt Witness
	// Unattended is the proof that a turn can be told to ask nobody and to leave
	// both temporary directories closed. It is zero where the handoff is not
	// proven. A saved source does not need it.
	Unattended Witness
}

// Joined keeps the proofs that stand together. A proof stands only over the
// handoff it was read with, and files that moved while one of the two proofs of a
// Task source was read withdraw both.
func (p Probed) Joined() Probed {
	if p.Followup.Code == TaskSourceChanged || p.Handoff.Code == TaskSourceChanged ||
		p.Followup.Supported() && p.Followup.BaseSchemaSHA256 != p.Handoff.SchemaSHA256 {
		moved := Witness{Code: TaskSourceChanged}
		p.Handoff, p.Followup = moved, moved
	}
	p.Message, p.Interrupt, p.Unattended = p.over(p.Message), p.over(p.Interrupt), p.over(p.Unattended)
	return p
}

func (p Probed) over(control Witness) Witness {
	switch {
	case !p.Handoff.Supported():
		return Witness{}
	case control.Supported() && control.BaseSchemaSHA256 != p.Handoff.SchemaSHA256:
		return Witness{Code: TaskSourceChanged}
	}
	return control
}

// Delegable is nil where every proof stands that a new task, which nobody
// watches, needs. A follow-up is not one of them.
func (p Probed) Delegable() *Failure {
	for _, needed := range []Witness{p.Handoff, p.Message, p.Interrupt, p.Unattended} {
		if !needed.Supported() {
			return &Failure{Code: cmp.Or(needed.Code, Incompatible), Version: p.Version}
		}
	}
	return nil
}

// Stoppable is nil where the proofs stand that a stop of a running turn needs,
// the handoff and the interrupt. It asks none that only a start needs.
func (p Probed) Stoppable() *Failure {
	joined := p.Joined()
	for _, needed := range []Witness{joined.Handoff, joined.Interrupt} {
		if !needed.Supported() {
			return &Failure{Code: cmp.Or(needed.Code, Incompatible), Version: p.Version}
		}
	}
	return nil
}

// SchemaRefusal names the first schema proof that refused an executable, in the
// order they are read, and its code.
type SchemaRefusal struct{ Proof, Code string }

// The schema proofs, as a refusal names them.
const (
	baseProof      = "base"
	handoffProof   = "handoff"
	followupProof  = "followup"
	messageProof   = "message"
	interruptProof = "interrupt"
)

// Refused is nil where every proof stands.
func (p Probed) Refused() *SchemaRefusal {
	for _, read := range []struct {
		proof   string
		witness Witness
	}{{handoffProof, p.Handoff}, {followupProof, p.Followup}, {messageProof, p.Message}, {interruptProof, p.Interrupt}} {
		if read.witness.Code != "" {
			return &SchemaRefusal{Proof: read.proof, Code: read.witness.Code}
		}
	}
	return nil
}

// Refused is the baseline's refusal, under the check that refused. It is nil for
// any other failure: a stale file or a failed run says nothing of a schema.
func (f *Failure) Refused() *SchemaRefusal {
	if f == nil || f.Code != Incompatible {
		return nil
	}
	return &SchemaRefusal{Proof: baseProof, Code: cmp.Or(f.Detail, f.Code)}
}

// Selected is the Codex that the saved settings name, with its saved proof.
type Selected struct {
	Path, SHA256, Version, Protocol, SchemaSHA256, HandoffSHA256 string
}

// Proves reports a check of exactly the saved executable that proves exactly what
// was saved of it.
func (p Probed) Proves(s Selected) bool {
	return p.Handoff.Supported() && s == Selected{Path: p.Path, SHA256: p.SHA256, Version: p.Version,
		Protocol: p.Protocol, SchemaSHA256: p.SchemaSHA256, HandoffSHA256: p.Handoff.SchemaSHA256}
}
